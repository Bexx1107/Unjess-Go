package agent

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"
	"unjess-daemon/internal/codeintel"
	"unjess-daemon/internal/llm"
	"unjess-daemon/internal/mcp"
	"unjess-daemon/internal/memory"
	"unjess-daemon/internal/skills"
	"unjess-daemon/internal/tools"
	"unjess-daemon/internal/workspace"
)

// RunSubagentTask executes a focused task turn using the subagent's system prompt and workspace tools.
func (hm *HarnessManager) RunSubagentTask(ctx context.Context, agentID, taskPrompt, modelOverride, workspacePath string) (map[string]any, error) {
	startTime := time.Now()

	var targetAgent map[string]any
	for _, a := range hm.ListAgents() {
		if a["id"] == agentID {
			targetAgent = a
			break
		}
	}
	if targetAgent == nil {
		return nil, fmt.Errorf("subagent '%s' not found", agentID)
	}

	wsPath := strings.TrimSpace(workspacePath)
	if wsPath == "" {
		wsPath = hm.ActiveWorkspace()
	}
	if wsPath == "" {
		var err error
		wsPath, err = workspace.DefaultQuickWorkspace()
		if err != nil {
			return nil, err
		}
	}
	absWS, err := filepath.Abs(wsPath)
	if err != nil {
		return nil, err
	}
	wsPath = absWS

	hm.mu.Lock()
	targetAgent["status"] = "running"
	targetAgent["current_task"] = taskPrompt
	logs, _ := targetAgent["logs"].([]any)
	logs = append([]any{
		map[string]any{
			"time":  time.Now().Format("15:04:05"),
			"event": fmt.Sprintf("Started subagent task: %s", taskPrompt),
		},
	}, logs...)
	targetAgent["logs"] = logs
	_ = hm.saveStateLocked()
	hm.mu.Unlock()

	model := strings.TrimSpace(modelOverride)
	if model == "" {
		agModel := strings.TrimSpace(fmt.Sprint(targetAgent["model"]))
		if agModel != "" && agModel != "inherit" && agModel != "<nil>" {
			model = agModel
		}
	}
	if model == "" && hm.settings != nil {
		model = hm.settings.Model
	}
	provider := strings.TrimSpace(fmt.Sprint(targetAgent["provider"]))
	if (provider == "" || provider == "<nil>") && hm.settings != nil {
		provider = hm.settings.Provider
	}
	provider = llm.DetectProvider(model, provider)

	cmdTimeout := 120
	if hm.settings != nil && hm.settings.CommandTimeout > 0 {
		cmdTimeout = hm.settings.CommandTimeout
	}
	strictSandbox := hm.settings != nil && hm.settings.StrictWorkspaceSandbox
	executor := tools.NewToolExecutor(wsPath, cmdTimeout)
	executor.StrictWorkspaceSandbox = strictSandbox
	if protected := extractProtectedPathsFromPrompt(taskPrompt); len(protected) > 0 {
		executor.SetProtectedPaths(protected)
	}
	toolDefs := tools.CoreToolDefinitions()

	allSkills := skills.DiscoverSkills(wsPath)
	matchedSkills := skills.Match(allSkills, taskPrompt)

	var sys strings.Builder
	sys.WriteString(fmt.Sprintf("You are %s, an expert autonomous subagent in Unjess.\n", targetAgent["name"]))
	sys.WriteString(fmt.Sprintf("System instructions:\n%s\n\n", targetAgent["system_prompt"]))
	sys.WriteString(fmt.Sprintf("Workspace root: %s\n", wsPath))
	if strictSandbox {
		sys.WriteString("Workspace Isolation: STRICT SANDBOX ENABLED — confine all file reads, writes, searches, and shell command paths strictly to this workspace.\n")
	}
	if runtime.GOOS == "windows" {
		sys.WriteString("Tool execution environment: Windows PowerShell (powershell.exe).\n")
	} else {
		sys.WriteString("Tool execution environment: bash / sh shell.\n")
	}
	sys.WriteString("Tool Usage Rules: Prefer `edit_file` over `write_file` for modifying existing files. Clean up temporary scratch scripts before finishing.\n")
	if len(matchedSkills) > 0 {
		sys.WriteString("\nMatched Skill Instructions:\n")
		for _, sk := range matchedSkills {
			sys.WriteString(fmt.Sprintf("### Skill: %s\n%s\n\n", sk.Name, sk.Instructions))
		}
	}
	catalog := skills.CatalogForPrompt(allSkills)
	if catalog != "" {
		sys.WriteString("\n" + catalog + "\n")
	}

	systemPrompt := sys.String()
	messages := []llm.Message{
		{
			Role:    "user",
			Content: taskPrompt,
		},
	}

	maxTurns := 300
	if hm.settings != nil && hm.settings.SubagentMaxTurns > 0 {
		maxTurns = hm.settings.SubagentMaxTurns
	}

	var replyText string
	for turn := 0; turn < maxTurns; turn++ {
		if ctx.Err() != nil {
			break
		}

		chatOpts := llm.ChatOptions{
			Model:                 model,
			Provider:              provider,
			SystemPrompt:          systemPrompt,
			Messages:              messages,
			Tools:                 toolDefs,
			TimeoutSec:            hm.settings.LLMTimeout,
			ContextWindowOverride: hm.settings.ContextWindowOverride,
			MaxTokens:             hm.settings.MaxTokensPerMessage,
			OllamaBaseURL:         hm.settings.OllamaBaseURL,
			OllamaAPIBaseURL:      hm.settings.OllamaAPIBaseURL,
			APIKeys:               hm.settings.APIKeys,
		}

		res, err := llm.ChatStream(ctx, chatOpts, llm.StreamCallbacks{})
		if err != nil {
			replyText = fmt.Sprintf("Error: %v", err)
			break
		}

		if len(res.ToolCalls) == 0 {
			replyText = res.Content
			break
		}

		messages = append(messages, llm.Message{
			Role:             "assistant",
			Content:          res.Content,
			Thinking:         res.Thinking,
			ToolCalls:        res.ToolCalls,
			ThoughtSignature: res.ThoughtSignature,
			RawParts:         res.RawParts,
		})

		for _, tc := range res.ToolCalls {
			if ctx.Err() != nil {
				break
			}
			out, _ := executor.Execute(ctx, tc.Name, tc.Arguments)
			messages = append(messages, llm.Message{
				Role:       "tool",
				ToolCallID: tc.ID,
				ToolName:   tc.Name,
				Content:    out,
			})
		}
	}

	elapsedS := time.Since(startTime).Seconds()

	hm.mu.Lock()
	targetAgent["status"] = "idle"
	targetAgent["current_task"] = fmt.Sprintf("Last completed: %s", taskPrompt)
	subLogs, _ := targetAgent["logs"].([]any)
	subLogs = append([]any{
		map[string]any{
			"time":  time.Now().Format("15:04:05"),
			"event": fmt.Sprintf("Completed subagent task (%d tool calls, %d files touched, %.2fs).", len(executor.ToolCalls), len(executor.FilesTouched), elapsedS),
		},
	}, subLogs...)
	targetAgent["logs"] = subLogs
	_ = hm.saveStateLocked()
	hm.mu.Unlock()

	return map[string]any{
		"status":        "ok",
		"agent":         targetAgent,
		"result":        replyText,
		"tool_calls":    executor.ToolCalls,
		"files_touched": executor.FilesTouched,
		"diffs":         executor.Diffs,
		"elapsed_s":     elapsedS,
	}, nil
}

// executeSubagentLoop runs the autonomous tool-use and thinking loop for a single subagent run.
func (hm *HarnessManager) executeSubagentLoop(parentCtx context.Context, sr *SubagentRun, userPrompt string, isFollowUp bool) {
	subCtx, cancel := context.WithCancel(parentCtx)
	sr.mu.Lock()
	sr.CancelFunc = cancel
	if isFollowUp {
		sr.Steps = append(sr.Steps, SubagentStep{
			ID:        "step_" + generateID(6),
			Type:      "user_message",
			Title:     "Message from User",
			Content:   userPrompt,
			Status:    "completed",
			Timestamp: time.Now().Format("15:04:05"),
		})
		sr.Status = "running"
		sr.startedTime = time.Now()
		sr.CurrentAction = "Resuming..."
	}
	sr.mu.Unlock()
	defer cancel()

	isReadOnlySub := strings.EqualFold(sr.TypeName, "research") || strings.EqualFold(sr.TypeName, "explore") || strings.EqualFold(sr.TypeName, "readonly") || strings.EqualFold(sr.TypeName, "read_only") || strings.EqualFold(sr.TypeName, "plan") || strings.EqualFold(sr.TypeName, "architect")
	if isReadOnlySub && sr.Executor != nil {
		sr.Executor.ReadOnly = true
	}

	var sys strings.Builder
	sys.WriteString(fmt.Sprintf("You are %s (%s), a specialized autonomous subagent in Unjess.\n", sr.Role, sr.TypeName))
	sys.WriteString(fmt.Sprintf("Workspace root: %s\n", sr.Workspace))
	if runtime.GOOS == "windows" {
		sys.WriteString("Tool execution environment: Windows PowerShell (powershell.exe). Use PowerShell syntax for commands.\n")
	} else {
		sys.WriteString("Tool execution environment: bash / sh shell.\n")
	}
	if isReadOnlySub {
		sys.WriteString("\n=== CRITICAL: READ-ONLY MODE - NO FILE MODIFICATIONS ===\n")
		sys.WriteString("You are a fast read-only codebase search and architecture specialist. You are STRICTLY PROHIBITED from creating, modifying, moving, or deleting any files.\n")
		sys.WriteString("- Use `find_by_name` for broad file pattern matching, `grep_search` for searching file contents with regex, and `read_file` when you know the specific file path.\n")
		sys.WriteString("- Spawn parallel tool calls for grepping and reading files whenever possible to return accurate answers quickly.\n")
		sys.WriteString("- Report exact file paths, 1-indexed line numbers, type signatures, and architectural findings directly in your final response.\n\n")
	} else {
		sys.WriteString("Execute your assigned task autonomously using workspace tools. Inspect existing files before editing, keep `old_string` minimal and exact, and self-verify by running relevant tests or compilers before reporting done.\n")
		sys.WriteString("Tool Usage Rules: Prefer `edit_file` over `write_file` for existing files. Do not re-read a file immediately after editing it just to check if the edit succeeded. Never use raw shell redirection (`cat << EOF`, `echo >`) to edit files. Clean up any temporary scratch files before finishing.\n")
		sys.WriteString("In your final response, state clearly what you changed and what you verified (commands run, behavior observed).\n\n")
	}

	if hm.settings != nil && hm.settings.StrictWorkspaceSandbox {
		sys.WriteString("Workspace Isolation: STRICT SANDBOX ENABLED — stay strictly within the active workspace directory; never read, write, search, or execute shell commands against external paths outside this workspace.\n\n")
	}

	hm.mu.RLock()
	subCaveman := hm.cavemanMode
	subPonytail := hm.ponytailMode
	hm.mu.RUnlock()
	if modBlock := buildPromptModifiersBlock(subCaveman, subPonytail); modBlock != "" {
		sys.WriteString(modBlock + "\n")
	}
	sys.WriteString("Capabilities: You have full workspace file/shell/git tools, live internet access via web_search and read_url, and persistent workspace-scoped memory across sessions (defaults to active workspace; use scope='global' only for user-wide preferences) via memory_save and memory_recall.\n\n")
	sys.WriteString(memory.FormatForSystemPrompt(sr.Workspace, 30) + "\n")
	if recSummary := hm.buildRecentSessionsSummary("", sr.Workspace, 5); recSummary != "" {
		sys.WriteString(recSummary)
	}

	allSkills := skills.DiscoverSkills(sr.Workspace)
	matchedSkills := skills.Match(allSkills, userPrompt)
	if len(matchedSkills) > 0 {
		sys.WriteString("Matched Skill Instructions:\n")
		for _, sk := range matchedSkills {
			sys.WriteString(fmt.Sprintf("### Skill: %s\n%s\n\n", sk.Name, sk.Instructions))
		}
	}
	catalog := skills.CatalogForPrompt(allSkills)
	if catalog != "" {
		sys.WriteString(catalog + "\n")
	}
	mcpMgr := mcp.NewManager(sr.Workspace)
	mcpMgr.ConnectAll()
	defer mcpMgr.DisconnectAll()

	mcpTools := mcpMgr.AvailableTools()
	serverToolsMap := make(map[string][]string)
	for _, t := range mcpTools {
		serverToolsMap[t.Server] = append(serverToolsMap[t.Server], t.Name)
	}

	var mcpPromptBlock strings.Builder
	mcpPromptBlock.WriteString("<connected_mcp_servers>\n")
	if len(serverToolsMap) > 0 {
		mcpPromptBlock.WriteString("Currently connected MCP servers and their tools:\n")
		var sNames []string
		for sn := range serverToolsMap {
			sNames = append(sNames, sn)
		}
		sort.Strings(sNames)
		for _, sn := range sNames {
			mcpPromptBlock.WriteString(fmt.Sprintf("- %s (tools: %s)\n", sn, strings.Join(serverToolsMap[sn], ", ")))
		}
	} else {
		mcpPromptBlock.WriteString("No external MCP servers are currently connected.\n")
	}
	mcpPromptBlock.WriteString("You can also call the mcp_status tool anytime to inspect MCP status.\n")
	mcpPromptBlock.WriteString("</connected_mcp_servers>\n\n")
	sys.WriteString(mcpPromptBlock.String())
	if modBlock := buildPromptModifiersBlock(subCaveman, subPonytail); modBlock != "" {
		sys.WriteString("\nREMINDER — VOICE AND CODING TOGGLE OVERRIDES:\n" + modBlock + "\n")
	}
	systemPrompt := sys.String()

	var toolDefs []map[string]any
	if isReadOnlySub {
		toolDefs = tools.ReadOnlySubagentToolDefinitions()
	} else {
		toolDefs = tools.SubagentToolDefinitions()
	}
	for _, t := range mcpTools {
		toolDefs = append(toolDefs, map[string]any{
			"type":        "function",
			"name":        t.PrefixedName,
			"description": t.Description,
			"function": map[string]any{
				"name":        t.PrefixedName,
				"description": t.Description,
				"parameters":  t.Parameters,
			},
			"parameters": t.Parameters,
		})
	}

	var messages []llm.Message
	if isFollowUp {
		messages = append(messages, llm.Message{
			Role:    "user",
			Content: sr.Prompt,
		})
		if sr.Result != "" {
			messages = append(messages, llm.Message{
				Role:    "assistant",
				Content: sr.Result,
			})
		}
		messages = append(messages, llm.Message{
			Role:    "user",
			Content: userPrompt,
		})
	} else {
		messages = append(messages, llm.Message{
			Role:    "user",
			Content: userPrompt,
		})
	}

	maxTurns := 300
	if hm.settings != nil && hm.settings.SubagentMaxTurns > 0 {
		maxTurns = hm.settings.SubagentMaxTurns
	}
	if sr != nil && sr.MaxTurns > 0 {
		maxTurns = sr.MaxTurns
	}

	var subLastToolKey string
	var subSameToolCount int
	var subFailStreak int
	var subTokensIn, subTokensOut int
	var subPreExitDone bool

	for turn := 0; turn < maxTurns; turn++ {
		if subCtx.Err() != nil {
			break
		}

		sr.mu.Lock()
		sr.CurrentAction = "Thinking..."
		model := sr.Model
		provider := sr.Provider
		sr.mu.Unlock()

		if hm.settings == nil || hm.settings.EnableCompaction {
			subOverride := 0
			if hm.settings != nil {
				subOverride = hm.settings.ContextWindowOverride
			}
			_, s1, s2 := computeCompactionBudgets(model, subOverride)
			compactMessagesSmartlyWithThresholds(messages, s1, s2)
		}

		chatOpts := llm.ChatOptions{
			Model:                 model,
			Provider:              provider,
			SystemPrompt:          systemPrompt,
			Messages:              messages,
			Tools:                 toolDefs,
			TimeoutSec:            hm.settings.LLMTimeout,
			ContextWindowOverride: hm.settings.ContextWindowOverride,
			MaxTokens:             hm.settings.MaxTokensPerMessage,
			ReasoningEffort:       hm.settings.ReasoningEffort,
			OllamaBaseURL:         hm.settings.OllamaBaseURL,
			OllamaAPIBaseURL:      hm.settings.OllamaAPIBaseURL,
			APIKeys:               hm.getAPIKeysSnapshot(),
			BaseURLs: map[string]string{
				"ollama":     hm.settings.OllamaBaseURL,
				"ollama-api": hm.settings.OllamaAPIBaseURL,
				"llamacpp":   hm.settings.LlamaCppBaseURL,
				"lmstudio":   hm.settings.LMStudioBaseURL,
				"kimi":       hm.settings.KimiBaseURL,
				"qwen":       hm.settings.QwenBaseURL,
			},
		}

		thinkStart := time.Now()
		callbacks := llm.StreamCallbacks{
			OnThinking: func(chunk string) {
				sr.mu.Lock()
				sr.Thinking += chunk
				sr.mu.Unlock()
			},
			OnText: func(chunk string) {
				sr.mu.Lock()
				sr.Text += chunk
				sr.mu.Unlock()
			},
			OnToolStream: func(toolName string, totalBytes int, preview string) {
				sr.mu.Lock()
				hint := extractStreamingToolHint(preview)
				if hint != "" {
					sr.CurrentAction = fmt.Sprintf("Generating %s (%s) — %.1f KB...", toolName, hint, float64(totalBytes)/1024.0)
				} else if totalBytes > 0 {
					sr.CurrentAction = fmt.Sprintf("Generating %s — %.1f KB...", toolName, float64(totalBytes)/1024.0)
				} else {
					sr.CurrentAction = fmt.Sprintf("Preparing tool: %s...", toolName)
				}
				sr.mu.Unlock()
			},
		}

		var res *llm.ChatResult
		var err error
		for attempt := 0; attempt < 4; attempt++ {
			res, err = llm.ChatStream(subCtx, chatOpts, callbacks)
			if err == nil || subCtx.Err() != nil {
				break
			}
			errLower := strings.ToLower(err.Error())
			if strings.Contains(errLower, "429") || strings.Contains(errLower, "too many concurrent") || strings.Contains(errLower, "rate limit") {
				backoff := time.Duration(1500*(attempt+1)) * time.Millisecond
				sr.mu.Lock()
				sr.CurrentAction = fmt.Sprintf("Rate limit (429), retrying in %v...", backoff)
				sr.mu.Unlock()
				select {
				case <-time.After(backoff):
					continue
				case <-subCtx.Done():
					break
				}
			}
			break
		}
		thinkElapsed := time.Since(thinkStart).Seconds()

		if err != nil {
			sr.mu.Lock()
			if subCtx.Err() != nil {
				sr.Status = "aborted"
				sr.CurrentAction = "Aborted"
			} else {
				sr.Status = "error"
				sr.CurrentAction = "Error: " + err.Error()
				sr.Result = "Error: " + err.Error()
				sr.Steps = append(sr.Steps, SubagentStep{
					ID:        "step_" + generateID(6),
					Type:      "status",
					Title:     "Error executing step",
					Content:   err.Error(),
					Status:    "error",
					Timestamp: time.Now().Format("15:04:05"),
				})
			}
			if !sr.startedTime.IsZero() {
				sr.ElapsedSec = time.Since(sr.startedTime).Seconds()
			}
			sr.mu.Unlock()
			return
		}

		if res != nil {
			subTokensIn += res.InputTokens
			subTokensOut += res.OutputTokens
		}

		if res.Thinking != "" {
			durSec := thinkElapsed
			if durSec < 1 {
				durSec = 1
			}
			sr.mu.Lock()
			sr.Steps = append(sr.Steps, SubagentStep{
				ID:          "step_" + generateID(6),
				Type:        "thinking",
				Title:       fmt.Sprintf("Thought for %.0fs", durSec),
				Content:     res.Thinking,
				DurationSec: thinkElapsed,
				Status:      "completed",
				Timestamp:   time.Now().Format("15:04:05"),
			})
			sr.mu.Unlock()
		}

		if len(res.ToolCalls) == 0 && strings.TrimSpace(res.Content) != "" {
			if extracted := tools.ExtractToolCallsFromText(res.Content); len(extracted) > 0 {
				for idx, ext := range extracted {
					res.ToolCalls = append(res.ToolCalls, llm.ToolCall{
						ID:        fmt.Sprintf("call_sub_text_%d_%d", turn, idx),
						Name:      ext.Name,
						Arguments: ext.Arguments,
					})
				}
			}
		}

		if len(res.ToolCalls) == 0 {
			// Pre-Exit Syntax Sanity Check (Claude Code Parity Standard)
			if !subPreExitDone && sr.Executor != nil && len(sr.Executor.FilesTouched) > 0 && turn < maxTurns-1 {
				subPreExitDone = true
				var syntaxErrors []string
				for _, ft := range sr.Executor.FilesTouched {
					if ft.Action == "modified" || ft.Action == "created" {
						feedback := codeintel.RunPostEditCheck(subCtx, sr.Workspace, ft.Path)
						if strings.Contains(feedback, "SELF-HEAL REQUIRED") || strings.Contains(feedback, "SyntaxError") {
							syntaxErrors = append(syntaxErrors, fmt.Sprintf("- `%s`: %s", ft.Path, feedback))
						}
					}
				}
				if len(syntaxErrors) > 0 {
					rejectionMsg := fmt.Sprintf("<pre_exit_verification_failure>\n[Pre-Exit Sanity Check FAILED — Syntax Errors Detected in Modified Files]\nBefore completing your subagent task, you MUST fix the following syntax errors:\n%s\nPlease use `edit_file` to fix these syntax errors immediately.\n</pre_exit_verification_failure>", strings.Join(syntaxErrors, "\n"))
					messages = append(messages, llm.Message{
						Role:    "assistant",
						Content: res.Content,
					})
					messages = append(messages, llm.Message{
						Role:    "user",
						Content: rejectionMsg,
					})
					continue
				}
			}

			content := res.Content
			if content == "" {
				sr.mu.RLock()
				content = sr.Text
				sr.mu.RUnlock()
			}
			if content == "" && len(sr.ToolCalls) > 0 {
				content = fmt.Sprintf("[Subagent successfully executed %d tool calls across the workspace (%d files touched, %d diffs). Task completed without trailing message.]", len(sr.ToolCalls), len(sr.FilesTouched), len(sr.Diffs))
			}
			sr.mu.Lock()
			sr.Result = content
			sr.Text = content
			sr.Status = "completed"
			sr.CurrentAction = "Completed"
			if !sr.startedTime.IsZero() {
				sr.ElapsedSec = time.Since(sr.startedTime).Seconds()
			}
			sr.Steps = append(sr.Steps, SubagentStep{
				ID:        "step_" + generateID(6),
				Type:      "reply",
				Title:     fmt.Sprintf("Message from %s (%s)", sr.Role, sr.TypeName),
				Content:   content,
				Status:    "completed",
				Timestamp: time.Now().Format("15:04:05"),
			})
			sr.mu.Unlock()
			return
		}

		for i := range res.ToolCalls {
			if normName, normArgs, normErr := tools.NormalizeToolCall(res.ToolCalls[i].Name, res.ToolCalls[i].Arguments); normErr == nil {
				res.ToolCalls[i].Name = normName
				res.ToolCalls[i].Arguments = normArgs
			}
		}

		messages = append(messages, llm.Message{
			Role:             "assistant",
			Content:          res.Content,
			Thinking:         res.Thinking,
			ToolCalls:        res.ToolCalls,
			ThoughtSignature: res.ThoughtSignature,
			RawParts:         res.RawParts,
		})

		for _, tc := range res.ToolCalls {
			if subCtx.Err() != nil {
				break
			}
			toolMsg := hm.executeSubagentToolCall(subCtx, sr, mcpMgr, tc, turn, maxTurns, &subLastToolKey, &subSameToolCount, &subFailStreak)
			messages = append(messages, toolMsg)
		}

		if sr.Executor != nil {
			if msg, ok := drainVisionAttachmentMessage(sr.Executor); ok {
				messages = append(messages, msg)
			}
		}

		sr.mu.Lock()
		sr.Text = ""
		sr.mu.Unlock()
	}

	sr.mu.Lock()
	if sr.Status == "running" {
		if subCtx.Err() != nil {
			sr.Status = "aborted"
			sr.CurrentAction = "Aborted"
		} else {
			sr.Status = "completed"
			sr.CurrentAction = "Completed"
			if sr.Result == "" {
				var lastActivity string
				if len(sr.ToolCalls) > 0 {
					lastActivity = fmt.Sprintf("executed %d tool calls across workspace (%d files touched, %d diffs)", len(sr.ToolCalls), len(sr.FilesTouched), len(sr.Diffs))
				} else {
					lastActivity = "no tools called"
				}
				sr.Result = fmt.Sprintf("[Subagent reached maximum turn limit (%d turns; %s). Final synthesis step was not generated before limit.]", maxTurns, lastActivity)
			}
		}
		if !sr.startedTime.IsZero() {
			sr.ElapsedSec = time.Since(sr.startedTime).Seconds()
		}
	}
	sr.mu.Unlock()

	recInput := subTokensIn
	recOutput := subTokensOut
	if recInput == 0 {
		recInput = len(systemPrompt)/4 + 100
	}
	if recOutput == 0 {
		sr.mu.Lock()
		recOutput = (len(sr.Text) + len(sr.Thinking)) / 4
		sr.mu.Unlock()
		if recOutput < 20 {
			recOutput = 20
		}
	}
	subCost, _, _ := EstimateModelCostUSD(sr.Model, sr.Provider, recInput, recOutput)
	hm.RecordUsage(UsageRecord{
		ID:           "use_" + generateID(8),
		Timestamp:    time.Now().Unix(),
		ConvID:       sr.ConvID,
		Workspace:    sr.Workspace,
		Model:        sr.Model,
		Provider:     sr.Provider,
		InputTokens:  recInput,
		OutputTokens: recOutput,
		TotalTokens:  recInput + recOutput,
		CostUSD:      subCost,
	})
}

func formatSubagentStepTitle(tc llm.ToolCall) string {
	switch tc.Name {
	case "read_file":
		return fmt.Sprintf("Check %s", filepath.Base(fmt.Sprint(tc.Arguments["path"])))
	case "write_file":
		return fmt.Sprintf("Creating %s", filepath.Base(fmt.Sprint(tc.Arguments["path"])))
	case "edit_file":
		return fmt.Sprintf("Editing %s", filepath.Base(fmt.Sprint(tc.Arguments["path"])))
	case "run_command":
		return fmt.Sprintf("Run command: %s", truncateStr(fmt.Sprint(tc.Arguments["command"]), 36))
	case "grep_search":
		return fmt.Sprintf("Search '%s'", truncateStr(fmt.Sprint(tc.Arguments["pattern"]), 30))
	case "find_by_name":
		return fmt.Sprintf("Find '%s'", fmt.Sprint(tc.Arguments["pattern"]))
	case "list_dir":
		return fmt.Sprintf("List %s", fmt.Sprint(tc.Arguments["path"]))
	case "memory_save":
		return fmt.Sprintf("Save memory: %s", fmt.Sprint(tc.Arguments["key"]))
	case "memory_recall":
		q := fmt.Sprint(tc.Arguments["query"])
		if q != "" && q != "<nil>" {
			return fmt.Sprintf("Recall memory: %s", truncateStr(q, 30))
		}
		return "Recall memory"
	case "memory_delete":
		return fmt.Sprintf("Delete memory: %s", fmt.Sprint(tc.Arguments["key"]))
	case "web_search":
		return fmt.Sprintf("Web search: %s", truncateStr(fmt.Sprint(tc.Arguments["query"]), 36))
	case "read_url":
		return fmt.Sprintf("Read URL: %s", truncateStr(fmt.Sprint(tc.Arguments["url"]), 36))
	case "view_image":
		p := fmt.Sprint(tc.Arguments["path"])
		if p != "" && p != "<nil>" {
			return fmt.Sprintf("View image: %s", filepath.Base(p))
		}
		return "View images"
	case "visual_qa_screenshot":
		return fmt.Sprintf("Visual QA: %s", truncateStr(fmt.Sprint(tc.Arguments["target"]), 36))
	default:
		return tc.Name
	}
}

func (hm *HarnessManager) executeSubagentToolCall(
	subCtx context.Context,
	sr *SubagentRun,
	mcpMgr *mcp.Manager,
	tc llm.ToolCall,
	turn, maxTurns int,
	lastToolKey *string,
	sameToolCount, failStreak *int,
) llm.Message {
	stepTitle := formatSubagentStepTitle(tc)
	stepID := "step_" + generateID(6)
	toolStart := time.Now()
	sr.mu.Lock()
	sr.CurrentAction = stepTitle
	prevDiffLen := 0
	if sr.Executor != nil {
		prevDiffLen = len(sr.Executor.Diffs)
	}
	sr.Steps = append(sr.Steps, SubagentStep{
		ID:        stepID,
		Type:      "tool_call",
		Title:     stepTitle,
		ToolName:  tc.Name,
		Arguments: tc.Arguments,
		Status:    "running",
		Timestamp: toolStart.Format("15:04:05"),
	})
	stepIdx := len(sr.Steps) - 1
	sr.mu.Unlock()

	var out string
	var success bool
	if strings.HasPrefix(tc.Name, "mcp_") && tc.Name != "mcp_status" {
		idx := sr.Executor.BeginToolCall(tc.Name, tc.Arguments)
		mcpRes, mcpErr := mcpMgr.CallTool(tc.Name, tc.Arguments)
		if mcpErr != nil {
			out = fmt.Sprintf("Error: %v", mcpErr)
			success = false
		} else {
			out = mcpRes
			success = true
		}
		sr.Executor.CompleteToolCall(idx, out, success)
	} else {
		out, success = sr.Executor.Execute(subCtx, tc.Name, tc.Arguments)
	}
	toolDur := time.Since(toolStart).Seconds()

	updateRepeatToolState(tc.Name, tc.Arguments, lastToolKey, sameToolCount)

	if !success {
		*failStreak++
	} else {
		*failStreak = 0
	}

	if reminder := formatRepeatToolReminder(tc.Name, *sameToolCount, *failStreak); reminder != "" {
		out += reminder
	}

	// Dynamic Subagent Budget Warning (Claude Code Parity Standard)
	subRemainingSteps := maxTurns - (turn + 1)
	if subRemainingSteps <= 3 && subRemainingSteps > 0 {
		out += fmt.Sprintf("\n\n<budget_warning>\n[Subagent Step Budget Alert — %d step(s) remaining out of %d]\nYou are approaching your turn limit. Cease exploratory commands or unnecessary trials. Immediately finalize your code changes, delete any temporary test/scratch scripts to keep the workspace clean, run a final syntax check, and conclude.\n</budget_warning>", subRemainingSteps, maxTurns)
	}

	sr.mu.Lock()
	sr.ToolCalls = sr.Executor.ToolCalls
	sr.FilesTouched = sr.Executor.FilesTouched
	sr.Diffs = sr.Executor.Diffs

	if stepIdx >= 0 && stepIdx < len(sr.Steps) {
		status := "completed"
		if !success {
			status = "error"
		}
		sr.Steps[stepIdx].Status = status
		sr.Steps[stepIdx].Result = out
		sr.Steps[stepIdx].DurationSec = toolDur

		if (tc.Name == "write_file" || tc.Name == "edit_file") && len(sr.Executor.Diffs) > prevDiffLen {
			d := sr.Executor.Diffs[len(sr.Executor.Diffs)-1]
			sr.Steps[stepIdx].Type = "edit"
			sr.Steps[stepIdx].Title = fmt.Sprintf("Edited %s", filepath.Base(d.Path))
			sr.Steps[stepIdx].FilePath = d.Path
			sr.Steps[stepIdx].Additions = d.Additions
			sr.Steps[stepIdx].Deletions = d.Deletions
			sr.Steps[stepIdx].Diff = d.Diff
			sr.CurrentAction = fmt.Sprintf("Edited %s +%d -%d", filepath.Base(d.Path), d.Additions, d.Deletions)
		}
	}
	sr.mu.Unlock()

	return llm.Message{
		Role:       "tool",
		ToolCallID: tc.ID,
		ToolName:   tc.Name,
		Content:    out,
	}
}
