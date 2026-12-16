package agent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unjess-daemon/internal/codeintel"
	"unjess-daemon/internal/llm"
	"unjess-daemon/internal/tools"
	"unjess-daemon/internal/worktree"
)

func (hm *HarnessManager) executeTurnToolBatch(turnCtx context.Context, s *turnLoopState, iter int, res *llm.ChatResult) {
	// #6 Normalize tool call names & coerce/repair arguments before recording or executing
	for i := range res.ToolCalls {
		if normName, normArgs, normErr := tools.NormalizeToolCall(res.ToolCalls[i].Name, res.ToolCalls[i].Arguments); normErr == nil {
			res.ToolCalls[i].Name = normName
			res.ToolCalls[i].Arguments = normArgs
		}
	}

	s.messages = append(s.messages, llm.Message{
		Role:             "assistant",
		Content:          res.Content,
		Thinking:         res.Thinking,
		ToolCalls:        res.ToolCalls,
		ThoughtSignature: res.ThoughtSignature,
		RawParts:         res.RawParts,
	})
	s.consecutiveTextNudges = 0

	for _, tc := range res.ToolCalls {
		if turnCtx.Err() != nil || s.live.Aborted {
			break
		}

		hm.liveMu.RLock()
		currentlySupervised := strings.EqualFold(s.live.AgentMode, "Supervised")
		currentlyPlanMode := strings.EqualFold(s.live.AgentMode, "Plan")
		planApproved := s.live.PlanApproved
		hm.liveMu.RUnlock()

		toolStart := time.Now()
		stepTitle := formatToolStepTitle(tc.Name, tc.Arguments)
		prevDiffCount := len(s.executor.Diffs)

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

		isScratch := tc.Name == "write_file" && isScratchWritePath(tc.Arguments)
		if currentlyPlanMode && !planApproved && (tc.Name == "edit_file" || (tc.Name == "write_file" && !isScratch)) {
			idx := s.executor.BeginToolCall(tc.Name, tc.Arguments)
			toolResult := "Plan Mode Gate: Modifying project source files is locked in Plan Mode until a formal implementation plan is proposed and approved by the user. (Note: You may freely write temporary diagnostic scripts under scratch/ or .tmp/ if needed to investigate). Please inspect the code with read_file/grep_search, ask questions with ask_question if needed, and call propose_plan to present your plan to the user for approval first."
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
			default:
				if currentlySupervised && tc.Name == "run_command" {
					toolResult, success = hm.handleSupervisedRunCommand(turnCtx, s, tc)
				} else if strings.HasPrefix(tc.Name, "mcp_") && tc.Name != "mcp_status" {
					idx := s.executor.BeginToolCall(tc.Name, tc.Arguments)
					mcpRes, mcpErr := s.mcpMgr.CallTool(tc.Name, tc.Arguments)
					if mcpErr != nil {
						toolResult = fmt.Sprintf("Error: %v", mcpErr)
						success = false
					} else {
						toolResult = mcpRes
						success = true
					}
					s.executor.CompleteToolCall(idx, toolResult, success)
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
		if (tc.Name == "write_file" || tc.Name == "edit_file") && len(s.executor.Diffs) > prevDiffCount {
			lastDiff := s.executor.Diffs[len(s.executor.Diffs)-1]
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
		curCtxTok := estimateMessagesTokens(s.systemPrompt, s.messages)
		if s.lastPromptTokens > curCtxTok {
			curCtxTok = s.lastPromptTokens
		}
		curModelLimit := GetModelContextLimit(s.model, s.ctxOverride)
		curCostUSD, _, _, _ := EstimateModelCostWithCacheUSD(s.model, s.provider, s.totalTokensIn, s.totalTokensOut, s.totalCacheReadTokens, s.totalCacheWriteTokens)
		elapsedSec := int(time.Since(s.live.StartedAt).Seconds())
		s.messages[len(s.messages)-1].Content += "\n\n" + formatLiveResourceMeter(curCtxTok, curModelLimit, s.autoCompactTokens, curCostUSD, elapsedSec, iter+1, s.maxIter)
	}

	if msg, ok := drainVisionAttachmentMessage(s.executor); ok {
		s.messages = append(s.messages, msg)
	}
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
	cmdStr := fmt.Sprint(tc.Arguments["command"])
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
		toolResult := "Command execution was denied by the user in Supervised mode. Do not re-run this command unless asked."
		s.executor.CompleteToolCall(idx, toolResult, false)
		return toolResult, false
	}
	return s.executor.Execute(turnCtx, tc.Name, tc.Arguments)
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
	s.executor.FilesTouched = append(s.executor.FilesTouched, tools.FileTouch{
		Path:   "PLAN.md",
		Action: "created",
		IsDir:  false,
	})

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
	if s.modelCompactsThisTurn >= 4 {
		toolResult = "Self-compaction limit (4 per turn) reached. Continue directly with your task."
	} else if len(s.messages) <= 3 {
		toolResult = "Context is already small — no compaction needed right now."
	} else {
		// Compact everything BEFORE the trailing assistant tool-call message so
		// assistant(tool_call) -> tool(tool_result) alternation stays 100% valid.
		trailingAssistant := s.messages[len(s.messages)-1]
		priorMsgs := s.messages[:len(s.messages)-1]
		compactBaseOpts := hm.buildTurnChatOptions(s, priorMsgs, 1800, "low")
		compacted, summaryUsed, beforeTok, afterTok := compactLiveLoopMessages(turnCtx, compactBaseOpts, priorMsgs, s.systemPrompt, true)
		if summaryUsed {
			s.messages = append(compacted, trailingAssistant)
			s.modelCompactsThisTurn++
			s.lastPromptTokens = 0
			note := fmt.Sprintf("Model self-compacted context (~%dk → ~%dk tokens)", beforeTok/1000, afterTok/1000)
			if reason != "" {
				note += " — " + reason
			}
			hm.liveMu.Lock()
			s.live.ContextTokens = afterTok
			s.live.PlanningSteps = append(s.live.PlanningSteps, map[string]any{
				"id":     "step_self_compact_" + generateID(6),
				"type":   "compaction",
				"text":   note,
				"status": "completed",
			})
			hm.liveMu.Unlock()
			toolResult = fmt.Sprintf("Context compacted (~%dk → ~%dk tokens). Continue with your task.", beforeTok/1000, afterTok/1000)
		} else {
			toolResult = "Context is already concise enough; no compaction applied."
		}
	}
	s.executor.CompleteToolCall(idx, toolResult, success)
	return toolResult, success
}
