package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unjess-daemon/internal/codeintel"
	"unjess-daemon/internal/llm"
	"unjess-daemon/internal/mcp"
	"unjess-daemon/internal/modelreg"
	"unjess-daemon/internal/tools"
	"unjess-daemon/internal/worktree"
)

func isManageUnjessMutation(args map[string]any) bool {
	act := strings.ToLower(strings.TrimSpace(fmt.Sprint(args["action"])))
	switch act {
	case "", "<nil>", "list_providers", "list_mcp", "list_skills", "status", "get_settings", "info":
		return false
	default:
		return true
	}
}

func isMutatingToolForGate(name string, args map[string]any) bool {
	switch name {
	case "run_command", "edit_file", "ast_edit_symbol", "ast_rename_symbol", "synthesize_tool", "mcp_call":
		return true
	case "write_file":
		return !isScratchWritePath(args)
	case "manage_unjess":
		return isManageUnjessMutation(args)
	default:
		return strings.HasPrefix(name, "mcp_") && name != "mcp_status" && name != "mcp_search"
	}
}

func formatApprovalSummary(name string, args map[string]any) string {
	switch name {
	case "run_command":
		return fmt.Sprint(args["command"])
	case "mcp_call":
		return fmt.Sprintf("mcp_call %s/%s %v", fmt.Sprint(args["server"]), fmt.Sprint(args["tool"]), args["arguments"])
	case "manage_unjess":
		return fmt.Sprintf("manage_unjess %s (%v)", fmt.Sprint(args["action"]), args["name"])
	case "edit_file", "write_file":
		return fmt.Sprintf("%s %s", name, extractFilePathArg(args))
	case "ast_edit_symbol", "ast_rename_symbol":
		return fmt.Sprintf("%s %s (%s)", name, extractFilePathArg(args), fmt.Sprint(args["symbol"]))
	default:
		return name
	}
}

func (hm *HarnessManager) handleMCPSearchTool(s *turnLoopState, tc llm.ToolCall) (string, bool) {
	idx := s.executor.BeginToolCall(tc.Name, tc.Arguments)
	if s.mcpMgr == nil {
		msg := `{"count":0,"total_tools":0,"tools":[],"note":"No MCP servers are currently connected."}`
		s.executor.CompleteToolCall(idx, msg, true)
		return msg, true
	}
	query := strings.TrimSpace(fmt.Sprint(tc.Arguments["query"]))
	if query == "<nil>" || query == "*" || strings.EqualFold(query, "all") {
		query = ""
	}
	server := strings.TrimSpace(fmt.Sprint(tc.Arguments["server"]))
	if server == "<nil>" {
		server = ""
	}
	limit := mcp.DefaultSearchLimit
	switch v := tc.Arguments["limit"].(type) {
	case int:
		limit = v
	case int64:
		limit = int(v)
	case float64:
		limit = int(v)
	}
	if limit <= 0 {
		limit = mcp.DefaultSearchLimit
	}
	results := s.mcpMgr.SearchTools(query, server, limit)
	payload := map[string]any{
		"count":       len(results),
		"total_tools": len(s.mcpMgr.AvailableTools()),
		"tools":       results,
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		msg := fmt.Sprintf("Error marshaling mcp_search results: %v", err)
		s.executor.CompleteToolCall(idx, msg, false)
		return msg, false
	}
	out := string(raw)
	s.executor.CompleteToolCall(idx, out, true)
	return out, true
}

func (hm *HarnessManager) handleMCPCallTool(turnCtx context.Context, s *turnLoopState, tc llm.ToolCall) (string, bool) {
	idx := s.executor.BeginToolCall(tc.Name, tc.Arguments)
	if s.executor.ReadOnly {
		msg := "Error: mcp_call is blocked in read-only mode. Use mcp_search to inspect schemas only."
		s.executor.CompleteToolCall(idx, msg, false)
		return msg, false
	}
	if s.mcpMgr == nil {
		msg := "Error: no MCP servers are currently connected."
		s.executor.CompleteToolCall(idx, msg, false)
		return msg, false
	}
	server := strings.TrimSpace(fmt.Sprint(tc.Arguments["server"]))
	if server == "<nil>" {
		server = ""
	}
	toolName := strings.TrimSpace(fmt.Sprint(tc.Arguments["tool"]))
	if toolName == "<nil>" || toolName == "" {
		msg := "Error: 'tool' parameter is required for mcp_call."
		s.executor.CompleteToolCall(idx, msg, false)
		return msg, false
	}
	var argsRaw json.RawMessage
	if rawArg, exists := tc.Arguments["arguments"]; exists && rawArg != nil {
		switch v := rawArg.(type) {
		case string:
			trimmed := strings.TrimSpace(v)
			if trimmed != "" {
				argsRaw = json.RawMessage(trimmed)
			}
		default:
			b, err := json.Marshal(v)
			if err != nil {
				msg := fmt.Sprintf("Error marshaling mcp_call arguments: %v", err)
				s.executor.CompleteToolCall(idx, msg, false)
				return msg, false
			}
			argsRaw = json.RawMessage(b)
		}
	}
	resStr, err := s.mcpMgr.CallToolContext(turnCtx, server, toolName, argsRaw)
	if err != nil {
		msg := fmt.Sprintf("Error: %v", err)
		s.executor.CompleteToolCall(idx, msg, false)
		return msg, false
	}
	out := mcp.InterceptAndSavePayloads(s.wsPath, resStr)
	s.executor.CompleteToolCall(idx, out, true)
	return out, true
}

func (hm *HarnessManager) executeTurnToolBatch(turnCtx context.Context, s *turnLoopState, iter int, res *llm.ChatResult) {
	// Normalize tool call names & coerce/repair arguments; only repair double-escaped unicode for non-native local models.
	repairUnicode := tools.ShouldExtractToolCallsFromText(s.model, !s.isCvetkaModel)
	normErrors := make(map[int]error)
	for i := range res.ToolCalls {
		normName, normArgs, normErr := tools.NormalizeToolCallWithOptions(res.ToolCalls[i].Name, res.ToolCalls[i].Arguments, repairUnicode)
		if normErr != nil {
			normErrors[i] = normErr
		} else {
			res.ToolCalls[i].Name = normName
			res.ToolCalls[i].Arguments = normArgs
		}
	}

	s.messages = append(s.messages, llm.Message{
		Role:               "assistant",
		Content:            res.Content,
		Thinking:           res.Thinking,
		ToolCalls:          res.ToolCalls,
		ThoughtSignature:   res.ThoughtSignature,
		EncryptedReasoning: res.EncryptedReasoning,
		ReasoningDetails:   res.ReasoningDetails,
		RawParts:           res.RawParts,
		ResponseID:         res.ResponseID,
	})
	s.consecutiveTextNudges = 0

	for tcIdx, tc := range res.ToolCalls {
		if turnCtx.Err() != nil || hm.isLiveTurnAborted(s.live) {
			break
		}

		hm.liveMu.RLock()
		currentlySupervised := strings.EqualFold(s.live.AgentMode, "Supervised") || strings.EqualFold(s.live.AgentMode, "Review")
		currentlyPlanMode := strings.EqualFold(s.live.AgentMode, "Plan")
		planApproved := s.live.PlanApproved
		hm.liveMu.RUnlock()

		toolStart := time.Now()
		stepTitle := formatToolStepTitle(tc.Name, tc.Arguments)
		_, _, prevDiffs := s.executor.Snapshot()
		prevDiffCount := len(prevDiffs)

		hm.liveMu.Lock()
		s.live.PlanningSteps = append(s.live.PlanningSteps, map[string]any{
			"id":         "step_tool_" + generateID(6),
			"type":       "tool",
			"tool":       tc.Name,
			"text":       stepTitle,
			"status":     "running",
			"started_at": toolStart.Unix(),
			"started_ms": toolStart.UnixMilli(),
		})
		toolStepIdx := len(s.live.PlanningSteps) - 1
		hm.liveMu.Unlock()

		if normErr, hasErr := normErrors[tcIdx]; hasErr {
			idx := s.executor.BeginToolCall(tc.Name, tc.Arguments)
			toolResult := fmt.Sprintf("Error: invalid tool call arguments for '%s': %v", tc.Name, normErr)
			s.executor.CompleteToolCall(idx, toolResult, false)
			toolDur := time.Since(toolStart).Seconds()
			hm.liveMu.Lock()
			markStepCompletedError(s, toolStepIdx, stepTitle+" (invalid arguments)", toolDur)
			hm.liveMu.Unlock()
			appendTurnToolResult(s, tc, toolResult)
			continue
		}

		if currentlyPlanMode && !planApproved && isMutatingToolForGate(tc.Name, tc.Arguments) {
			idx := s.executor.BeginToolCall(tc.Name, tc.Arguments)
			toolResult := fmt.Sprintf("Plan Mode Gate: '%s' is locked in Plan Mode until a formal implementation plan is proposed and approved by the user. (Note: You may freely use read-only inspection tools like read_file, grep_search, mcp_search, or write temporary diagnostic scripts under scratch/ or .tmp/.) Please call propose_plan to present your plan for approval first.", tc.Name)
			s.executor.CompleteToolCall(idx, toolResult, false)
			toolDur := time.Since(toolStart).Seconds()
			hm.liveMu.Lock()
			markStepCompletedError(s, toolStepIdx, stepTitle+" (locked in Plan mode)", toolDur)
			hm.liveMu.Unlock()
			appendTurnToolResult(s, tc, toolResult)
			continue
		}

		var toolResult string
		var success bool
		var cancelledEarly bool

		if s.disabledTools[tc.Name] {
			idx := s.executor.BeginToolCall(tc.Name, tc.Arguments)
			toolResult = fmt.Sprintf("Tool '%s' is disabled in Active Tools and cannot be executed.", tc.Name)
			success = false
			s.executor.CompleteToolCall(idx, toolResult, false)
		} else {
			switch tc.Name {
			case "invoke_subagent":
				toolResult, success, cancelledEarly = hm.handleInvokeSubagentTool(turnCtx, s, tc, toolStart, stepTitle, toolStepIdx)
			case "speculative_execute":
				toolResult, success = hm.handleSpeculativeExecuteTool(turnCtx, s, tc)
			case "ask_question":
				toolResult, success = hm.handleAskQuestionTool(turnCtx, s, tc)
			case "propose_plan":
				toolResult, success = hm.handleProposePlanTool(turnCtx, s, tc)
			case "compact_context":
				toolResult, success = hm.handleCompactContextTool(turnCtx, s, tc)
			case "mcp_search":
				toolResult, success = hm.handleMCPSearchTool(s, tc)
			case "mcp_call":
				if currentlySupervised {
					toolResult, success = hm.handleSupervisedToolApproval(turnCtx, s, tc, func() (string, bool) {
						return hm.handleMCPCallTool(turnCtx, s, tc)
					})
				} else {
					toolResult, success = hm.handleMCPCallTool(turnCtx, s, tc)
				}
			default:
				if currentlySupervised && isMutatingToolForGate(tc.Name, tc.Arguments) {
					if strings.HasPrefix(tc.Name, "mcp_") && tc.Name != "mcp_status" && tc.Name != "mcp_search" {
						toolResult, success = hm.handleSupervisedToolApproval(turnCtx, s, tc, func() (string, bool) {
							return hm.executeLegacyMCPCall(turnCtx, s, tc)
						})
					} else {
						toolResult, success = hm.handleSupervisedRunCommand(turnCtx, s, tc)
					}
				} else if strings.HasPrefix(tc.Name, "mcp_") && tc.Name != "mcp_status" {
					toolResult, success = hm.executeLegacyMCPCall(turnCtx, s, tc)
				} else {
					toolResult, success = s.executor.Execute(turnCtx, tc.Name, tc.Arguments)
				}
			}
		}

		if cancelledEarly {
			appendTurnToolResult(s, tc, toolResult)
			continue
		}

		toolDur := time.Since(toolStart).Seconds()
		updateRepeatToolState(tc.Name, tc.Arguments, &s.lastToolKey, &s.sameToolCount)
		if !success {
			s.failStreak++
		} else {
			s.failStreak = 0
		}

		if reminder := formatRepeatToolReminder(tc.Name, s.sameToolCount, s.failStreak); reminder != "" {
			toolResult += reminder
		}
		if s.failStreak >= 4 && len(s.executor.Snapshots) > 0 {
			toolResult += "\n\n<trajectory_pivot_recovery>\n[Pass@k Trajectory Pivot Advisory]\nYou have encountered 4+ consecutive tool/verification failures. Stop applying incremental guesses to a failing hypothesis. Re-read the target file around the modified lines, check `git_diff` to see if earlier edits introduced a regression, and pivot to a clean, well-verified implementation strategy.\n</trajectory_pivot_recovery>"
		}

		// Dynamic Step Budget Awareness (Claude Code Parity Standard)
		remainingSteps := s.maxIter - (iter + 1)
		if remainingSteps <= 5 && remainingSteps > 0 {
			toolResult += fmt.Sprintf("\n\n<budget_warning>\n[Execution Budget Alert — %d step(s) remaining out of %d]\nYou are approaching your step budget limit. Cease exploratory commands or unnecessary trials. Immediately finalize your code changes, delete any temporary test/scratch scripts to keep the workspace clean, run a final syntax/build check, and formulate your final response.\n</budget_warning>", remainingSteps, s.maxIter)
		}

		toolStatus := "completed"
		if !success {
			toolStatus = "error"
		}
		completedTitle := stepTitle
		_, _, curDiffs := s.executor.Snapshot()
		if (tc.Name == "write_file" || tc.Name == "edit_file" || tc.Name == "ast_edit_symbol" || tc.Name == "ast_rename_symbol") && len(curDiffs) > prevDiffCount {
			lastDiff := curDiffs[len(curDiffs)-1]
			completedTitle = fmt.Sprintf("%s (+%d -%d)", stepTitle, lastDiff.Additions, lastDiff.Deletions)
		}
		resultSnippet := truncateStr(strings.TrimSpace(toolResult), 400)

		hm.liveMu.Lock()
		if toolStepIdx >= 0 && toolStepIdx < len(s.live.PlanningSteps) {
			s.live.PlanningSteps[toolStepIdx]["status"] = toolStatus
			s.live.PlanningSteps[toolStepIdx]["text"] = completedTitle
			s.live.PlanningSteps[toolStepIdx]["duration_s"] = toolDur
			if resultSnippet != "" {
				s.live.PlanningSteps[toolStepIdx]["detail"] = resultSnippet
			}
		}
		hm.liveMu.Unlock()

		appendTurnToolResult(s, tc, toolResult)
	}

	// Live Resource Meter (appended to the last tool result of the batch — never mutates systemPrompt/KV prefix cache)
	if len(res.ToolCalls) > 0 && len(s.messages) > 0 && s.messages[len(s.messages)-1].Role == "tool" {
		curCtxTok := estimateFullTurnTokens(s.systemPrompt, s.toolDefs, s.messages, s.provider, s.model)
		if s.lastPromptTokens > curCtxTok {
			curCtxTok = s.lastPromptTokens
		}
		curModelLimit := modelreg.ContextWindow(s.provider, s.model, s.ctxOverride)
		curCostUSD, _, _, _ := EstimateModelCostWithCacheUSD(s.model, s.provider, s.totalTokensIn, s.totalTokensOut, s.totalCacheReadTokens, s.totalCacheWriteTokens)
		elapsedSec := int(time.Since(s.live.StartedAt).Seconds())
		s.messages[len(s.messages)-1].Content += "\n\n" + formatLiveResourceMeter(curCtxTok, curModelLimit, s.autoCompactTokens, curCostUSD, elapsedSec, iter+1, s.maxIter)
	}

	if msg, ok := drainVisionAttachmentMessage(s.executor); ok {
		s.messages = append(s.messages, msg)
	}
}

func (hm *HarnessManager) executeLegacyMCPCall(turnCtx context.Context, s *turnLoopState, tc llm.ToolCall) (string, bool) {
	idx := s.executor.BeginToolCall(tc.Name, tc.Arguments)
	if s.executor.ReadOnly {
		msg := "Error: MCP tool invocation is blocked in read-only mode."
		s.executor.CompleteToolCall(idx, msg, false)
		return msg, false
	}
	if s.mcpMgr == nil {
		msg := "Error: no MCP servers are currently connected."
		s.executor.CompleteToolCall(idx, msg, false)
		return msg, false
	}
	argsRaw, _ := json.Marshal(tc.Arguments)
	mcpRes, mcpErr := s.mcpMgr.CallToolContext(turnCtx, "", tc.Name, argsRaw)
	var out string
	var success bool
	if mcpErr != nil {
		out = fmt.Sprintf("Error: %v", mcpErr)
		success = false
	} else {
		out = mcp.InterceptAndSavePayloads(s.wsPath, mcpRes)
		success = true
	}
	s.executor.CompleteToolCall(idx, out, success)
	return out, success
}

func (hm *HarnessManager) handleInvokeSubagentTool(turnCtx context.Context, s *turnLoopState, tc llm.ToolCall, toolStart time.Time, stepTitle string, toolStepIdx int) (string, bool, bool) {
	idx := s.executor.BeginToolCall(tc.Name, tc.Arguments)
	var specs []map[string]any
	if rawSub, ok := tc.Arguments["subagents"].([]any); ok {
		for _, item := range rawSub {
			if m, ok := item.(map[string]any); ok {
				specs = append(specs, m)
			}
		}
	} else if rawSubMap, ok := tc.Arguments["subagents"].([]map[string]any); ok {
		specs = rawSubMap
	}

	askUser, _ := tc.Arguments["ask_user"].(bool)
	if !askUser && fmt.Sprint(tc.Arguments["ask_user"]) == "true" {
		askUser = true
	}
	if askUser || (hm.settings != nil && (hm.settings.AskBeforeSubagentSpawn || hm.settings.SubagentModel == "ask")) {
		for _, spec := range specs {
			m := strings.TrimSpace(fmt.Sprint(spec["model"]))
			if m == "" || m == "<nil>" || m == "inherit" {
				if hm.settings != nil && hm.settings.SubagentModel != "" && hm.settings.SubagentModel != "inherit" && hm.settings.SubagentModel != "ask" {
					spec["model"] = hm.settings.SubagentModel
				} else {
					spec["model"] = s.model
				}
			}
		}

		apprCh := make(chan []map[string]any, 1)
		hm.liveMu.Lock()
		s.live.PendingSubagentApproval = &PendingSubagentApproval{
			ID:           "appr_" + generateID(6),
			Specs:        specs,
			DefaultModel: s.model,
			CreatedAt:    time.Now().Unix(),
		}
		s.live.SubagentApprovalCh = apprCh
		hm.liveMu.Unlock()

		var approvedSpecs []map[string]any
		var approvalCancelled bool

		select {
		case approvedSpecs = <-apprCh:
			if approvedSpecs == nil {
				approvalCancelled = true
			}
		case <-turnCtx.Done():
			approvalCancelled = true
		}

		hm.liveMu.Lock()
		s.live.PendingSubagentApproval = nil
		s.live.SubagentApprovalCh = nil
		hm.liveMu.Unlock()

		if approvalCancelled {
			toolResult := "Subagent spawn cancelled by user."
			s.executor.CompleteToolCall(idx, toolResult, false)
			toolDur := time.Since(toolStart).Seconds()
			hm.liveMu.Lock()
			markStepCompletedError(s, toolStepIdx, stepTitle+" (cancelled)", toolDur)
			hm.liveMu.Unlock()
			return toolResult, false, true
		}
		specs = approvedSpecs
	}

	runs := hm.SpawnSubagents(turnCtx, s.convID, s.wsPath, specs, true)
	for _, r := range runs {
		r.mu.RLock()
		s.executor.FilesTouched = append(s.executor.FilesTouched, r.FilesTouched...)
		s.executor.Diffs = append(s.executor.Diffs, r.Diffs...)
		if r.Executor != nil {
			s.executor.MergeSnapshots(r.Executor.Snapshots)
		}
		r.mu.RUnlock()
	}

	var rep strings.Builder
	for _, r := range runs {
		r.mu.RLock()
		rep.WriteString(fmt.Sprintf("### Subagent Report: %s (%s)\nStatus: %s\n%s\n\n", r.Role, r.TypeName, r.Status, r.Result))
		r.mu.RUnlock()
	}
	toolResult := strings.TrimSpace(rep.String())
	s.executor.CompleteToolCall(idx, toolResult, true)
	return toolResult, true, false
}

func (hm *HarnessManager) handleSpeculativeExecuteTool(turnCtx context.Context, s *turnLoopState, tc llm.ToolCall) (string, bool) {
	idx := s.executor.BeginToolCall(tc.Name, tc.Arguments)
	var rawStrategies []map[string]any
	if rawList, ok := tc.Arguments["strategies"].([]any); ok {
		for _, item := range rawList {
			if m, ok := item.(map[string]any); ok {
				rawStrategies = append(rawStrategies, m)
			}
		}
	} else if rawMapList, ok := tc.Arguments["strategies"].([]map[string]any); ok {
		rawStrategies = rawMapList
	}

	if len(rawStrategies) == 0 {
		toolResult := "Error: 'strategies' array is required and must contain at least 1 strategy."
		s.executor.CompleteToolCall(idx, toolResult, false)
		return toolResult, false
	}

	candidates := make([]*worktree.SpeculativeCandidate, len(rawStrategies))
	var stratWg sync.WaitGroup

	for i, strat := range rawStrategies {
		stratWg.Add(1)
		go func(stratIdx int, sMap map[string]any) {
			defer stratWg.Done()
			stratName := fmt.Sprint(sMap["name"])
			if stratName == "" || stratName == "<nil>" {
				stratName = fmt.Sprintf("strategy-%d", stratIdx+1)
			}
			promptText := fmt.Sprint(sMap["prompt"])
			stratModel := fmt.Sprint(sMap["model"])
			if stratModel == "" || stratModel == "<nil>" || stratModel == "inherit" {
				stratModel = s.model
			}

			startT := time.Now()
			cand := &worktree.SpeculativeCandidate{
				Index:        stratIdx,
				StrategyName: stratName,
				Prompt:       promptText,
				Model:        stratModel,
			}
			candidates[stratIdx] = cand

			sb, err := worktree.CreateShadowSandbox(s.wsPath, stratName)
			if err != nil {
				cand.ResultText = fmt.Sprintf("Error creating shadow sandbox: %v", err)
				cand.DurationSec = time.Since(startT).Seconds()
				return
			}
			cand.Sandbox = sb

			specs := []map[string]any{
				{
					"role":      fmt.Sprintf("Speculative Branch [%s]", stratName),
					"prompt":    promptText,
					"model":     stratModel,
					"type_name": "self",
				},
			}
			subRuns := hm.SpawnSubagents(turnCtx, s.convID, sb.ShadowPath, specs, true)
			if len(subRuns) > 0 {
				sr := subRuns[0]
				sr.mu.RLock()
				cand.ResultText = sr.Result
				if cand.ResultText == "" {
					cand.ResultText = sr.Text
				}
				sr.mu.RUnlock()
			}

			passed, buildOut := codeintel.VerifyWorkspaceBuild(turnCtx, sb.ShadowPath)
			cand.BuildPassed = passed
			cand.BuildOutput = buildOut

			mod, cr, del, _ := worktree.ComputeSandboxDiffs(sb)
			cand.FilesChanged = len(mod) + len(cr) + len(del)
			cand.DurationSec = time.Since(startT).Seconds()
		}(i, strat)
	}
	stratWg.Wait()

	winner := worktree.PickSpeculativeWinner(candidates)
	var appliedFiles []string
	var promoteErr error

	if winner != nil && winner.Sandbox != nil {
		appliedFiles, promoteErr = worktree.PromoteSandbox(winner.Sandbox)
	}

	var repBuilder strings.Builder
	repBuilder.WriteString("### Speculative Multi-Branch Execution Report\n\n")
	if winner != nil {
		repBuilder.WriteString(fmt.Sprintf("[WINNER] **Winner Promoted**: `%s` (Score: %d, Files Changed: %d, Build Passed: %v)\n\n",
			winner.StrategyName, winner.Score, winner.FilesChanged, winner.BuildPassed))
		if len(appliedFiles) > 0 {
			repBuilder.WriteString(fmt.Sprintf("Promoted %d file(s) into workspace root:\n", len(appliedFiles)))
			for _, af := range appliedFiles {
				repBuilder.WriteString(fmt.Sprintf("- `%s`\n", af))
				s.executor.TouchFile(af, "modified", false)
			}
			repBuilder.WriteString("\n")
		}
		if promoteErr != nil {
			repBuilder.WriteString(fmt.Sprintf("[WARN] Promotion warning: %v\n\n", promoteErr))
		}
	} else {
		repBuilder.WriteString("[WARN] No winning strategy qualified for workspace promotion.\n\n")
	}

	repBuilder.WriteString("| Strategy | Build Check | Files Changed | Duration | Score | Result |\n")
	repBuilder.WriteString("|---|---|---|---|---|---|\n")
	for _, c := range candidates {
		if c == nil {
			continue
		}
		status := "Discarded"
		if c.Winner {
			status = "[WINNER] Promoted Winner"
		}
		repBuilder.WriteString(fmt.Sprintf("| `%s` | %v | %d | %.2fs | %d | %s |\n",
			c.StrategyName, c.BuildPassed, c.FilesChanged, c.DurationSec, c.Score, status))
	}

	for _, c := range candidates {
		if c != nil && c.Sandbox != nil {
			_ = worktree.DiscardSandbox(c.Sandbox)
		}
	}

	toolResult := repBuilder.String()
	success := (winner != nil && promoteErr == nil)
	s.executor.CompleteToolCall(idx, toolResult, success)
	return toolResult, success
}

func (hm *HarnessManager) handleSupervisedRunCommand(turnCtx context.Context, s *turnLoopState, tc llm.ToolCall) (string, bool) {
	return hm.handleSupervisedToolApproval(turnCtx, s, tc, func() (string, bool) {
		return s.executor.Execute(turnCtx, tc.Name, tc.Arguments)
	})
}

func (hm *HarnessManager) handleSupervisedToolApproval(turnCtx context.Context, s *turnLoopState, tc llm.ToolCall, execFn func() (string, bool)) (string, bool) {
	cmdStr := formatApprovalSummary(tc.Name, tc.Arguments)
	cmdCh := make(chan bool, 1)

	hm.liveMu.Lock()
	s.live.PendingCommandApproval = &PendingCommandApproval{
		ID:        "cmd_" + generateID(6),
		ToolName:  tc.Name,
		Command:   cmdStr,
		Arguments: tc.Arguments,
		Workspace: s.wsPath,
		CreatedAt: time.Now().Unix(),
	}
	s.live.CommandApprovalCh = cmdCh
	hm.liveMu.Unlock()

	var approved bool
	select {
	case approved = <-cmdCh:
	case <-turnCtx.Done():
		approved = false
	}

	hm.liveMu.Lock()
	s.live.PendingCommandApproval = nil
	s.live.CommandApprovalCh = nil
	hm.liveMu.Unlock()

	if !approved {
		idx := s.executor.BeginToolCall(tc.Name, tc.Arguments)
		toolResult := fmt.Sprintf("Action '%s' was denied by the user in Supervised/Review mode. Do not retry unless explicitly asked.", tc.Name)
		s.executor.CompleteToolCall(idx, toolResult, false)
		return toolResult, false
	}
	return execFn()
}

func (hm *HarnessManager) handleAskQuestionTool(turnCtx context.Context, s *turnLoopState, tc llm.ToolCall) (string, bool) {
	idx := s.executor.BeginToolCall(tc.Name, tc.Arguments)
	var questions []map[string]any
	if rawQ, ok := tc.Arguments["questions"].([]any); ok {
		for _, item := range rawQ {
			if qm, ok := item.(map[string]any); ok {
				questions = append(questions, qm)
			}
		}
	} else if rawQM, ok := tc.Arguments["questions"].([]map[string]any); ok {
		questions = rawQM
	}

	if len(questions) == 0 {
		toolResult := "Error: 'questions' array is empty. Please provide at least one question."
		s.executor.CompleteToolCall(idx, toolResult, false)
		return toolResult, false
	}

	qCh := make(chan string, 1)
	hm.liveMu.Lock()
	s.live.PendingQuestion = &PendingQuestionApproval{
		ID:        "q_" + generateID(6),
		Questions: questions,
		CreatedAt: time.Now().Unix(),
	}
	s.live.QuestionAnswerCh = qCh
	hm.liveMu.Unlock()

	var answer string
	select {
	case answer = <-qCh:
	case <-turnCtx.Done():
		answer = "[Question cancelled: turn aborted or context timed out]"
	}

	hm.liveMu.Lock()
	s.live.PendingQuestion = nil
	s.live.QuestionAnswerCh = nil
	hm.liveMu.Unlock()

	if answer == "" {
		answer = "[User did not provide an answer or cancelled the prompt. Proceed using best professional judgment.]"
	}
	toolResult := fmt.Sprintf("User Response to Questions:\n%s", answer)
	s.executor.CompleteToolCall(idx, toolResult, true)
	return toolResult, true
}

func (hm *HarnessManager) handleProposePlanTool(turnCtx context.Context, s *turnLoopState, tc llm.ToolCall) (string, bool) {
	idx := s.executor.BeginToolCall(tc.Name, tc.Arguments)
	title := fmt.Sprint(tc.Arguments["title"])
	if title == "" || title == "<nil>" {
		title = "Implementation Plan"
	}
	summary := fmt.Sprint(tc.Arguments["summary"])
	if summary == "<nil>" {
		summary = ""
	}
	var steps []string
	if rawSteps, ok := tc.Arguments["steps"].([]any); ok {
		for _, st := range rawSteps {
			steps = append(steps, fmt.Sprint(st))
		}
	} else if strSteps, ok := tc.Arguments["steps"].([]string); ok {
		steps = strSteps
	}
	var openQuestions []string
	if rawOQ, ok := tc.Arguments["open_questions"].([]any); ok {
		for _, q := range rawOQ {
			openQuestions = append(openQuestions, fmt.Sprint(q))
		}
	} else if strOQ, ok := tc.Arguments["open_questions"].([]string); ok {
		openQuestions = strOQ
	}

	var planMD strings.Builder
	planMD.WriteString(fmt.Sprintf("# Implementation Plan: %s\n\n", title))
	planMD.WriteString(fmt.Sprintf("> Generated at: %s\n\n", time.Now().Format("2006-01-02 15:04:05")))
	if summary != "" {
		planMD.WriteString("## Executive Summary\n")
		planMD.WriteString(summary + "\n\n")
	}
	if len(steps) > 0 {
		planMD.WriteString("## Action Steps\n")
		for i, st := range steps {
			planMD.WriteString(fmt.Sprintf("%d. %s\n", i+1, st))
		}
		planMD.WriteString("\n")
	}
	if len(openQuestions) > 0 {
		planMD.WriteString("## Open Questions & Considerations\n")
		for _, q := range openQuestions {
			planMD.WriteString(fmt.Sprintf("- %s\n", q))
		}
		planMD.WriteString("\n")
	}

	planFilePath := filepath.Join(s.wsPath, "PLAN.md")
	_ = os.WriteFile(planFilePath, []byte(planMD.String()), 0644)
	s.executor.TouchFile("PLAN.md", "created", false)

	pCh := make(chan map[string]any, 1)
	hm.liveMu.Lock()
	s.live.PendingPlan = &PendingPlanApproval{
		ID:            "plan_" + generateID(6),
		Title:         title,
		Summary:       summary,
		Steps:         steps,
		OpenQuestions: openQuestions,
		CreatedAt:     time.Now().Unix(),
	}
	s.live.PlanApprovalCh = pCh
	hm.liveMu.Unlock()

	var planResult map[string]any
	select {
	case planResult = <-pCh:
	case <-turnCtx.Done():
		planResult = map[string]any{"approved": false, "feedback": "Turn cancelled or timed out"}
	}

	hm.liveMu.Lock()
	s.live.PendingPlan = nil
	s.live.PlanApprovalCh = nil
	hm.liveMu.Unlock()

	approved, _ := planResult["approved"].(bool)
	feedback, _ := planResult["feedback"].(string)

	var toolResult string
	var success bool
	if approved {
		hm.liveMu.Lock()
		s.live.PlanApproved = true
		hm.liveMu.Unlock()
		toolResult = fmt.Sprintf("Plan '%s' APPROVED by the user! You may now proceed with file modifications and execution.\nPLAN.md has been saved to the workspace root.", title)
		if feedback != "" {
			toolResult += fmt.Sprintf("\nUser Notes/Feedback: %s", feedback)
		}
		success = true
	} else {
		toolResult = fmt.Sprintf("Plan '%s' was NOT approved by the user.\nUser Feedback: %s\nPlease revise your plan or ask clarifying questions before proceeding.", title, feedback)
		success = false
	}
	s.executor.CompleteToolCall(idx, toolResult, success)
	return toolResult, success
}

func (hm *HarnessManager) handleCompactContextTool(turnCtx context.Context, s *turnLoopState, tc llm.ToolCall) (string, bool) {
	idx := s.executor.BeginToolCall(tc.Name, tc.Arguments)
	reason := strings.TrimSpace(fmt.Sprint(tc.Arguments["reason"]))
	if reason == "<nil>" {
		reason = ""
	}
	var toolResult string
	success := true

	// Find the trailing assistant(tool_calls) message index by walking back past any sibling tool results
	// emitted earlier in the same parallel tool call batch.
	assistantIdx := len(s.messages) - 1
	for assistantIdx > 0 && s.messages[assistantIdx].Role == "tool" {
		assistantIdx--
	}

	if s.modelCompactsThisTurn >= 4 {
		toolResult = "Self-compaction limit (4 per turn) reached. Continue directly with your task."
	} else if assistantIdx <= 3 {
		toolResult = "Context is already small — no compaction needed right now."
	} else {
		trailingSlice := make([]llm.Message, len(s.messages[assistantIdx:]))
		copy(trailingSlice, s.messages[assistantIdx:])
		priorMsgs := s.messages[:assistantIdx]

		// Use REAL LLM summarization (emergencyDeterministicOnly: false), preserving active effort,
		// >= 8192 MaxTokens, ToolChoice: "none", and billing compaction tokens via RecordUsage.
		compactBaseOpts := hm.buildTurnChatOptions(s, priorMsgs, minWarmCompactionMaxTokens, s.activeEffort)
		compactBaseOpts.ToolChoice = "none"
		compactBaseOpts.TimeoutSec = warmCompactionTimeout.Seconds()

		cRes := compactLiveLoopMessagesDetailed(
			turnCtx,
			compactBaseOpts,
			priorMsgs,
			s.systemPrompt,
			s.toolDefs,
			false,
			hm.recordCompactionUsage(s.convID, s.wsPath),
		)
		if cRes.Compacted {
			s.messages = append(cRes.Messages, trailingSlice...)
			s.modelCompactsThisTurn++
			s.lastPromptTokens = 0
			s.lastWatermarkTokens = cRes.AfterTokens
			s.lastCompactionMode = cRes.Mode
			s.lastCompactionFallback = cRes.UsedFallback
			note := fmt.Sprintf("Model self-compacted context (~%dk -> ~%dk tokens, mode: %s)", cRes.BeforeTokens/1000, cRes.AfterTokens/1000, cRes.Mode)
			if cRes.UsedFallback {
				note = fmt.Sprintf("Model self-compacted context via deterministic fallback (~%dk -> ~%dk tokens — LLM summary failed)", cRes.BeforeTokens/1000, cRes.AfterTokens/1000)
			}
			if reason != "" {
				note += " — " + reason
			}
			uTok, aTok, tTok, imTok := estimateMessageRoleBreakdown(s.messages)
			hm.liveMu.Lock()
			s.live.ContextTokens = cRes.AfterTokens
			s.live.UserTokens = uTok
			s.live.AssistantTokens = aTok
			s.live.ToolOutputTokens = tTok
			s.live.AttachmentTokens = imTok
			s.live.CompactionMode = cRes.Mode
			s.live.CompactionFallback = cRes.UsedFallback
			s.live.PlanningSteps = append(s.live.PlanningSteps, map[string]any{
				"id":     "step_self_compact_" + generateID(6),
				"type":   "compaction",
				"text":   note,
				"status": "completed",
			})
			hm.liveMu.Unlock()
			toolResult = fmt.Sprintf("Context compacted (~%dk -> ~%dk tokens, mode: %s). Continue with your task.", cRes.BeforeTokens/1000, cRes.AfterTokens/1000, cRes.Mode)
		} else {
			toolResult = "Context is already concise enough; no compaction applied."
		}
	}
	s.executor.CompleteToolCall(idx, toolResult, success)
	return toolResult, success
}
