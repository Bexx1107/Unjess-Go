package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unjess-daemon/internal/codeintel"
	"unjess-daemon/internal/llm"
	"unjess-daemon/internal/mcp"
	"unjess-daemon/internal/memory"
	"unjess-daemon/internal/modelreg"
	"unjess-daemon/internal/skills"
	"unjess-daemon/internal/tools"
	"unjess-daemon/internal/workspace"
)

type settingsSnapshot struct {
	model                  string
	provider               string
	llmTimeout             float64
	contextWindowOverride  int
	autoCompactTokens      int
	autoCompactOverrides   map[string]int
	maxTokensPerMessage    int
	reasoningEffort        string
	commandTimeout         int
	subagentMaxTurns       int
	enableCompaction       bool
	strictWorkspaceSandbox bool
	ollamaBaseURL          string
	ollamaAPIBaseURL       string
	llamaCppBaseURL        string
	lmStudioBaseURL        string
	kimiBaseURL            string
	qwenBaseURL            string
	apiKeys                map[string]string
}

func (hm *HarnessManager) snapshotSettings() settingsSnapshot {
	snap := settingsSnapshot{
		reasoningEffort:  "high",
		commandTimeout:   120,
		subagentMaxTurns: 300,
		enableCompaction: true,
	}
	hm.mu.RLock()
	if hm.settings != nil {
		snap.model = hm.settings.Model
		snap.provider = hm.settings.Provider
		snap.llmTimeout = hm.settings.LLMTimeout
		snap.contextWindowOverride = hm.settings.ContextWindowOverride
		snap.autoCompactTokens = hm.settings.AutoCompactTokens
		if len(hm.settings.AutoCompactOverrides) > 0 {
			snap.autoCompactOverrides = make(map[string]int, len(hm.settings.AutoCompactOverrides))
			for k, v := range hm.settings.AutoCompactOverrides {
				snap.autoCompactOverrides[k] = v
			}
		}
		snap.maxTokensPerMessage = hm.settings.MaxTokensPerMessage
		if strings.TrimSpace(hm.settings.ReasoningEffort) != "" {
			snap.reasoningEffort = hm.settings.ReasoningEffort
		}
		if hm.settings.CommandTimeout > 0 {
			snap.commandTimeout = hm.settings.CommandTimeout
		}
		if hm.settings.SubagentMaxTurns > 0 {
			snap.subagentMaxTurns = hm.settings.SubagentMaxTurns
		}
		snap.enableCompaction = hm.settings.EnableCompaction
		snap.strictWorkspaceSandbox = hm.settings.StrictWorkspaceSandbox
		snap.ollamaBaseURL = hm.settings.OllamaBaseURL
		snap.ollamaAPIBaseURL = hm.settings.OllamaAPIBaseURL
		snap.llamaCppBaseURL = hm.settings.LlamaCppBaseURL
		snap.lmStudioBaseURL = hm.settings.LMStudioBaseURL
		snap.kimiBaseURL = hm.settings.KimiBaseURL
		snap.qwenBaseURL = hm.settings.QwenBaseURL
	}
	hm.mu.RUnlock()
	snap.apiKeys = hm.getAPIKeysSnapshot()
	return snap
}

func (s settingsSnapshot) baseURLs() map[string]string {
	return map[string]string{
		"ollama":     s.ollamaBaseURL,
		"ollama-api": s.ollamaAPIBaseURL,
		"llamacpp":   s.llamaCppBaseURL,
		"lmstudio":   s.lmStudioBaseURL,
		"kimi":       s.kimiBaseURL,
		"qwen":       s.qwenBaseURL,
	}
}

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

	cfg := hm.snapshotSettings()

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
	if model == "" {
		model = cfg.model
	}
	provider := strings.TrimSpace(fmt.Sprint(targetAgent["provider"]))
	if provider == "" || provider == "<nil>" {
		provider = cfg.provider
	}
	provider = modelreg.DetectProvider(model, provider)

	executor := tools.NewToolExecutor(wsPath, cfg.commandTimeout)
	executor.StrictWorkspaceSandbox = cfg.strictWorkspaceSandbox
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
	if cfg.strictWorkspaceSandbox {
		sys.WriteString("Workspace Isolation: STRICT SANDBOX ENABLED — confine all file reads, writes, searches, and shell command paths strictly to this workspace.\n")
	}
	if runtime.GOOS == "windows" {
		sys.WriteString("Tool execution environment: Windows PowerShell (powershell.exe).\n")
	} else {
		sys.WriteString("Tool execution environment: bash / sh shell.\n")
	}
	sys.WriteString("Tool Usage Rules: Prefer `edit_file` over `write_file` for modifying existing files. Clean up temporary scratch scripts before finishing.\n")
	catalog := skills.CatalogForPrompt(allSkills)
	if catalog != "" {
		sys.WriteString("\n" + catalog + "\n")
	}
	systemPrompt := sys.String()

	var dyn strings.Builder
	if mem := strings.TrimSpace(memory.FormatRelevantForSystemPrompt(wsPath, taskPrompt, 6)); mem != "" {
		dyn.WriteString(mem + "\n\n")
	}
	if len(matchedSkills) > 0 {
		dyn.WriteString("Matched Skill Instructions:\n")
		for _, sk := range matchedSkills {
			dyn.WriteString(fmt.Sprintf("### Skill: %s\n%s\n\n", sk.Name, sk.Instructions))
		}
	}
	userContent := taskPrompt
	if dynText := strings.TrimSpace(dyn.String()); dynText != "" {
		userContent += "\n\n<system-reminder>\n" + dynText + "\n</system-reminder>"
	}
	messages := []llm.Message{{Role: "user", Content: userContent}}

	maxTurns := cfg.subagentMaxTurns
	var replyText string
	var tokIn, tokOut, cacheRead, cacheWrite int
	defer func() {
		recIn, recOut := tokIn, tokOut
		if recIn == 0 {
			recIn = estimateFullTurnTokens(systemPrompt, toolDefs, messages, provider, model)
		}
		if recOut == 0 {
			recOut = len(replyText) / 4
			if recOut < 5 {
				recOut = 5
			}
		}
		cost, saved, _, _ := EstimateModelCostWithCacheUSD(model, provider, recIn, recOut, cacheRead, cacheWrite)
		hm.RecordUsage(UsageRecord{
			ID:               "use_sub_" + generateID(8),
			Timestamp:        time.Now().Unix(),
			ConvID:           "",
			Workspace:        wsPath,
			Model:            model,
			Provider:         provider,
			InputTokens:      recIn,
			OutputTokens:     recOut,
			CacheReadTokens:  cacheRead,
			CacheWriteTokens: cacheWrite,
			TotalTokens:      recIn + recOut,
			CostUSD:          cost,
			CacheSavedUSD:    saved,
		})
	}()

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
			PromptCacheKey:        buildPromptCacheKey("subtask-" + agentID),
			TimeoutSec:            cfg.llmTimeout,
			ContextWindowOverride: cfg.contextWindowOverride,
			MaxTokens:             cfg.maxTokensPerMessage,
			ReasoningEffort:       llm.ResolveProviderEffort(cfg.reasoningEffort, model, provider),
			OllamaBaseURL:         cfg.ollamaBaseURL,
			OllamaAPIBaseURL:      cfg.ollamaAPIBaseURL,
			APIKeys:               cfg.apiKeys,
			BaseURLs:              cfg.baseURLs(),
		}
		if strings.EqualFold(provider, "anthropic") {
			chatOpts.CacheTTL = "1h"
		}
		if modelreg.IsLocalProvider(provider) {
			chatOpts.KeepAlive = "15m"
		}

		res, err := llm.ChatStream(ctx, chatOpts, llm.StreamCallbacks{})
		if err != nil {
			replyText = fmt.Sprintf("Error: %v", err)
			break
		}
		if res != nil {
			tokIn += res.InputTokens
			tokOut += res.OutputTokens
			cacheRead += res.CacheReadTokens
			cacheWrite += res.CacheWriteTokens
		}

		if len(res.ToolCalls) == 0 {
			replyText = res.Content
			break
		}

		messages = append(messages, llm.Message{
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
	toolCallsSnap, filesTouchedSnap, diffsSnap := executor.Snapshot()

	hm.mu.Lock()
	targetAgent["status"] = "idle"
	targetAgent["current_task"] = fmt.Sprintf("Last completed: %s", taskPrompt)
	subLogs, _ := targetAgent["logs"].([]any)
	subLogs = append([]any{
		map[string]any{
			"time":  time.Now().Format("15:04:05"),
			"event": fmt.Sprintf("Completed subagent task (%d tool calls, %d files touched, %.2fs).", len(toolCallsSnap), len(filesTouchedSnap), elapsedS),
		},
	}, subLogs...)
	targetAgent["logs"] = subLogs
	_ = hm.saveStateLocked()
	hm.mu.Unlock()

	return map[string]any{
		"status":        "ok",
		"agent":         targetAgent,
		"result":        replyText,
		"tool_calls":    toolCallsSnap,
		"files_touched": filesTouchedSnap,
		"diffs":         diffsSnap,
		"elapsed_s":     elapsedS,
	}, nil
}

// executeSubagentLoop runs the autonomous tool-use and thinking loop for a single subagent run.
func (hm *HarnessManager) executeSubagentLoop(parentCtx context.Context, sr *SubagentRun, userPrompt string, isFollowUp bool) {
	subCtx, cancel := context.WithCancel(parentCtx)
	defer cancel()

	cfg := hm.snapshotSettings()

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
	srID := sr.ID
	srConvID := sr.ConvID
	srWS := sr.Workspace
	srRole := sr.Role
	srTypeName := sr.TypeName
	srPrompt := sr.Prompt
	srPrevResult := sr.Result
	srMaxTurns := sr.MaxTurns
	srModel := sr.Model
	srProvider := modelreg.DetectProvider(sr.Model, sr.Provider)
	sr.Provider = srProvider
	sr.mu.Unlock()

	isReadOnlySub := strings.EqualFold(srTypeName, "research") || strings.EqualFold(srTypeName, "explore") || strings.EqualFold(srTypeName, "readonly") || strings.EqualFold(srTypeName, "read_only") || strings.EqualFold(srTypeName, "plan") || strings.EqualFold(srTypeName, "architect")
	if isReadOnlySub && sr.Executor != nil {
		sr.Executor.ReadOnly = true
	}

	mcpMgr := mcp.NewManager(srWS)
	mcpMgr.ConnectAllContext(subCtx)
	defer mcpMgr.DisconnectAll()

	eagerMCPTools := mcpMgr.EagerTools()
	mcpSummaries := mcpMgr.ServerSummaries()
	hasMCP := len(mcpSummaries) > 0 || len(eagerMCPTools) > 0

	allSkills := skills.DiscoverSkills(srWS)
	matchedSkills := skills.Match(allSkills, userPrompt)

	// Static cacheable system prefix (skills catalog + compact MCP summaries — NO dynamic memory/matchedSkills/Caveman here!).
	var sys strings.Builder
	sys.WriteString(fmt.Sprintf("You are %s (%s), a specialized autonomous subagent in Unjess.\n", srRole, srTypeName))
	sys.WriteString(fmt.Sprintf("Workspace root: %s\n", srWS))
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

	if cfg.strictWorkspaceSandbox {
		sys.WriteString("Workspace Isolation: STRICT SANDBOX ENABLED — stay strictly within the active workspace directory; never read, write, search, or execute shell commands against external paths outside this workspace.\n\n")
	}
	sys.WriteString("Capabilities: You have workspace file/shell/git tools, live internet access via web_search and read_url, and persistent workspace-scoped memory via memory_save and memory_recall.\n\n")
	if catalog := skills.CatalogForPrompt(allSkills); catalog != "" {
		sys.WriteString(catalog + "\n\n")
	}
	if hasMCP {
		sys.WriteString(formatCompactMCPServerSummaries(mcpSummaries))
	} else {
		sys.WriteString("<connected_mcp_servers>\nNo external MCP servers are currently connected.\n</connected_mcp_servers>\n\n")
	}
	systemPrompt := sys.String()

	// Lazy MCP tool definitions (read-only subagents omit mcp_call!).
	toolDefs := buildActiveToolDefinitionsForSubagent(isReadOnlySub, eagerMCPTools, hasMCP)

	hm.mu.RLock()
	subCaveman := hm.cavemanMode
	subPonytail := hm.ponytailMode
	hm.mu.RUnlock()

	var dyn strings.Builder
	if mem := strings.TrimSpace(memory.FormatRelevantForSystemPrompt(srWS, userPrompt, 6)); mem != "" {
		dyn.WriteString(mem + "\n\n")
	}
	if recSummary := hm.buildRecentSessionsSummary("", srWS, 5); recSummary != "" {
		dyn.WriteString(recSummary)
	}
	if len(matchedSkills) > 0 {
		dyn.WriteString("Matched Skill Instructions:\n")
		for _, sk := range matchedSkills {
			dyn.WriteString(fmt.Sprintf("### Skill: %s\n%s\n\n", sk.Name, sk.Instructions))
		}
	}
	if modBlock := buildPromptModifiersBlock(subCaveman, subPonytail); modBlock != "" {
		dyn.WriteString(modBlock)
	}
	effectiveUserPrompt := userPrompt
	if dynText := strings.TrimSpace(dyn.String()); dynText != "" {
		effectiveUserPrompt += "\n\n<system-reminder>\n" + dynText + "\n</system-reminder>"
	}

	var messages []llm.Message
	if isFollowUp {
		messages = append(messages, llm.Message{Role: "user", Content: srPrompt})
		if srPrevResult != "" {
			messages = append(messages, llm.Message{Role: "assistant", Content: srPrevResult})
		}
		messages = append(messages, llm.Message{Role: "user", Content: effectiveUserPrompt})
	} else {
		messages = append(messages, llm.Message{Role: "user", Content: effectiveUserPrompt})
	}

	maxTurns := cfg.subagentMaxTurns
	if srMaxTurns > 0 {
		maxTurns = srMaxTurns
	}

	var (
		subLastToolKey          string
		subSameToolCount        int
		subFailStreak           int
		subTokensIn             int
		subTokensOut            int
		subCacheReadTokens      int
		subCacheWriteTokens     int
		subLastPromptTokens     int
		subLastWatermarkTok     int
		subLastAutoCompactTurn  = -1
		subLastCompactAfterTok  int
		subLastCompactMsgCount  int
		subLastCompactFailedTok int
		subPreExitDone          bool
	)

	// Record usage ALWAYS — whether completing normally, hitting an error, aborting, or maxTurns!
	defer func() {
		recInput := subTokensIn
		recOutput := subTokensOut
		if recInput == 0 {
			recInput = estimateFullTurnTokens(systemPrompt, toolDefs, messages, srProvider, srModel)
			if recInput < 10 {
				recInput = 10
			}
		}
		if recOutput == 0 {
			sr.mu.RLock()
			recOutput = (len(sr.Text) + len(sr.Thinking)) / 4
			sr.mu.RUnlock()
			if recOutput < 20 {
				recOutput = 20
			}
		}
		subCost, subSaved, _, _ := EstimateModelCostWithCacheUSD(srModel, srProvider, recInput, recOutput, subCacheReadTokens, subCacheWriteTokens)
		hm.RecordUsage(UsageRecord{
			ID:               "use_sub_" + generateID(8),
			Timestamp:        time.Now().Unix(),
			ConvID:           srConvID,
			Workspace:        srWS,
			Model:            srModel,
			Provider:         srProvider,
			InputTokens:      recInput,
			OutputTokens:     recOutput,
			CacheReadTokens:  subCacheReadTokens,
			CacheWriteTokens: subCacheWriteTokens,
			TotalTokens:      recInput + recOutput,
			CostUSD:          subCost,
			CacheSavedUSD:    subSaved,
		})
	}()

	compactUsageFn := hm.recordCompactionUsage(srConvID, srWS)

	for turn := 0; turn < maxTurns; turn++ {
		if subCtx.Err() != nil {
			break
		}

		sr.mu.Lock()
		sr.CurrentAction = "Thinking..."
		model := sr.Model
		provider := modelreg.DetectProvider(sr.Model, sr.Provider)
		srModel = model
		srProvider = provider
		sr.mu.Unlock()

		autoOv := cfg.autoCompactTokens
		if len(cfg.autoCompactOverrides) > 0 {
			if v, ok := cfg.autoCompactOverrides[strings.ToLower(strings.TrimSpace(model))]; ok && v > 0 {
				autoOv = v
			}
		}
		spec := modelreg.LookupWithOverrides(provider, model, modelreg.Overrides{
			ContextWindowOverride: cfg.contextWindowOverride,
			AutoCompactOverride:   autoOv,
		})
		modelLimit := spec.ContextWindow
		if modelLimit <= 0 {
			modelLimit = modelreg.DefaultContextLimit
		}
		autoCompactTokens, s1Chars, s2Chars := computeCompactionBudgetsWithOverrides(provider, model, cfg.contextWindowOverride, autoOv)
		charsPerTok := spec.CharsPerToken
		if charsPerTok <= 0 {
			charsPerTok = 4.0
		}
		stage1TriggerTok := int(float64(s1Chars) / charsPerTok)
		if stage1TriggerTok >= autoCompactTokens {
			stage1TriggerTok = int(float64(autoCompactTokens) * 0.65)
		}

		if cfg.enableCompaction {
			estTok := estimateFullTurnTokens(systemPrompt, toolDefs, messages, provider, model)
			if subLastPromptTokens > estTok {
				estTok = subLastPromptTokens
			}
			watermarkStep := autoCompactTokens / 5
			if watermarkStep < 16000 {
				watermarkStep = 16000
			}
			if stage1TriggerTok > 0 && estTok >= stage1TriggerTok && (subLastWatermarkTok == 0 || estTok >= subLastWatermarkTok+watermarkStep) {
				compactMessagesSmartlyWithThresholds(messages, s1Chars, s2Chars)
				estTok = estimateFullTurnTokens(systemPrompt, toolDefs, messages, provider, model)
				subLastWatermarkTok = estTok
			}
			cooldownOK := subLastAutoCompactTurn < 0 || (turn-subLastAutoCompactTurn >= 2) || (estTok >= subLastCompactAfterTok+watermarkStep)
			notStalled := subLastCompactFailedTok == 0 || estTok >= subLastCompactFailedTok+16000
			sameMsgStall := subLastAutoCompactTurn >= 0 && subLastCompactMsgCount == len(messages) && (turn-subLastAutoCompactTurn < 3)
			if estTok >= autoCompactTokens && len(messages) > 4 && cooldownOK && notStalled && !sameMsgStall {
				compactOpts := llm.ChatOptions{
					Model:                 model,
					Provider:              provider,
					SystemPrompt:          systemPrompt,
					Messages:              messages,
					Tools:                 toolDefs,
					ToolChoice:            "none",
					PromptCacheKey:        buildPromptCacheKey("sub-" + srID),
					TimeoutSec:            warmCompactionTimeout.Seconds(),
					ContextWindowOverride: cfg.contextWindowOverride,
					MaxTokens:             minWarmCompactionMaxTokens,
					ReasoningEffort:       llm.ResolveProviderEffort(cfg.reasoningEffort, model, provider),
					OllamaBaseURL:         cfg.ollamaBaseURL,
					OllamaAPIBaseURL:      cfg.ollamaAPIBaseURL,
					APIKeys:               cfg.apiKeys,
					BaseURLs:              cfg.baseURLs(),
				}
				if strings.EqualFold(provider, "anthropic") {
					compactOpts.CacheTTL = "1h"
				}
				cRes := compactLiveLoopMessagesDetailed(subCtx, compactOpts, messages, systemPrompt, toolDefs, false, compactUsageFn)
				if cRes.Compacted {
					subLastAutoCompactTurn = turn
					subLastCompactMsgCount = len(cRes.Messages)
					if cRes.AfterTokens < int(float64(cRes.BeforeTokens)*0.95) {
						messages = cRes.Messages
						subLastPromptTokens = 0
						subLastWatermarkTok = cRes.AfterTokens
						subLastCompactAfterTok = cRes.AfterTokens
						subLastCompactFailedTok = 0
					} else {
						subLastCompactFailedTok = estTok
					}
				}
			}
		}

		// Hard context ceiling (80% of model window) so subagents can NEVER grow unbounded.
		enforceHardContextBudget(systemPrompt, messages, int(float64(modelLimit)*0.80))

		chatOpts := llm.ChatOptions{
			Model:                 model,
			Provider:              provider,
			SystemPrompt:          systemPrompt,
			Messages:              messages,
			Tools:                 toolDefs,
			PromptCacheKey:        buildPromptCacheKey("sub-" + srID),
			TimeoutSec:            cfg.llmTimeout,
			ContextWindowOverride: cfg.contextWindowOverride,
			MaxTokens:             cfg.maxTokensPerMessage,
			ReasoningEffort:       llm.ResolveProviderEffort(cfg.reasoningEffort, model, provider),
			OllamaBaseURL:         cfg.ollamaBaseURL,
			OllamaAPIBaseURL:      cfg.ollamaAPIBaseURL,
			APIKeys:               cfg.apiKeys,
			BaseURLs:              cfg.baseURLs(),
		}
		if strings.EqualFold(provider, "anthropic") {
			chatOpts.CacheTTL = "1h"
		}
		if modelreg.IsLocalProvider(provider) {
			chatOpts.KeepAlive = "15m"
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

		// Single call into llm.ChatStream (which already owns transient/429 retry with backoff & jitter — no nested 16x retry storm!).
		res, err := llm.ChatStream(subCtx, chatOpts, callbacks)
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
			subCacheReadTokens += res.CacheReadTokens
			subCacheWriteTokens += res.CacheWriteTokens
			if res.InputTokens > 0 {
				subLastPromptTokens = res.InputTokens
			}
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

		isCvetkaSub := strings.Contains(strings.ToLower(model), "cvetka")
		if len(res.ToolCalls) == 0 && strings.TrimSpace(res.Content) != "" {
			if extracted := tools.ExtractToolCallsFromTextForModel(res.Content, model, !isCvetkaSub); len(extracted) > 0 {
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
			if !subPreExitDone && sr.Executor != nil && !isReadOnlySub && turn < maxTurns-1 {
				_, touchedSnap, _ := sr.Executor.Snapshot()
				if len(touchedSnap) > 0 {
					subPreExitDone = true
					var syntaxErrors []string
					for _, ft := range touchedSnap {
						if ft.Action == "modified" || ft.Action == "created" {
							feedback := codeintel.RunPostEditCheck(subCtx, srWS, ft.Path)
							if strings.Contains(feedback, "SELF-HEAL REQUIRED") || strings.Contains(feedback, "SyntaxError") {
								syntaxErrors = append(syntaxErrors, fmt.Sprintf("- `%s`: %s", ft.Path, feedback))
							}
						}
					}
					if len(syntaxErrors) > 0 {
						rejectionMsg := fmt.Sprintf("<pre_exit_verification_failure>\n[Pre-Exit Sanity Check FAILED — Syntax Errors Detected in Modified Files]\nBefore completing your subagent task, you MUST fix the following syntax errors:\n%s\nPlease use `edit_file` to fix these syntax errors immediately.\n</pre_exit_verification_failure>", strings.Join(syntaxErrors, "\n"))
						messages = append(messages, llm.Message{
							Role:               "assistant",
							Content:            res.Content,
							Thinking:           res.Thinking,
							ThoughtSignature:   res.ThoughtSignature,
							EncryptedReasoning: res.EncryptedReasoning,
							ReasoningDetails:   res.ReasoningDetails,
							RawParts:           res.RawParts,
							ResponseID:         res.ResponseID,
						})
						messages = append(messages, llm.Message{
							Role:    "user",
							Content: rejectionMsg,
						})
						continue
					}
				}
			}

			content := res.Content
			if content == "" {
				sr.mu.RLock()
				content = sr.Text
				sr.mu.RUnlock()
			}
			var tcCount, ftCount, dfCount int
			if sr.Executor != nil {
				tcs, fts, dfs := sr.Executor.Snapshot()
				tcCount, ftCount, dfCount = len(tcs), len(fts), len(dfs)
			}
			if content == "" && tcCount > 0 {
				content = fmt.Sprintf("[Subagent successfully executed %d tool calls across the workspace (%d files touched, %d diffs). Task completed without trailing message.]", tcCount, ftCount, dfCount)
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

		repairUnicode := tools.ShouldExtractToolCallsFromText(model, !isCvetkaSub)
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

		messages = append(messages, llm.Message{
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

		for tcIdx, tc := range res.ToolCalls {
			if subCtx.Err() != nil {
				break
			}
			if normErr, hasErr := normErrors[tcIdx]; hasErr {
				messages = append(messages, llm.Message{
					Role:       "tool",
					ToolCallID: tc.ID,
					ToolName:   tc.Name,
					Content:    fmt.Sprintf("Error: invalid tool call arguments for '%s': %v", tc.Name, normErr),
				})
				continue
			}
			toolMsg := hm.executeSubagentToolCall(subCtx, sr, mcpMgr, tc, isReadOnlySub, turn, maxTurns, &subLastToolKey, &subSameToolCount, &subFailStreak)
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
				var tcCount, ftCount, dfCount int
				if sr.Executor != nil {
					tcs, fts, dfs := sr.Executor.Snapshot()
					tcCount, ftCount, dfCount = len(tcs), len(fts), len(dfs)
				}
				if tcCount > 0 {
					lastActivity = fmt.Sprintf("executed %d tool calls across workspace (%d files touched, %d diffs)", tcCount, ftCount, dfCount)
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
	case "mcp_search":
		return fmt.Sprintf("Search MCP tools: %s", truncateStr(fmt.Sprint(tc.Arguments["query"]), 32))
	case "mcp_call":
		return fmt.Sprintf("Call MCP %s/%s", fmt.Sprint(tc.Arguments["server"]), fmt.Sprint(tc.Arguments["tool"]))
	default:
		return tc.Name
	}
}

func (hm *HarnessManager) executeSubagentToolCall(
	subCtx context.Context,
	sr *SubagentRun,
	mcpMgr *mcp.Manager,
	tc llm.ToolCall,
	isReadOnlySub bool,
	turn, maxTurns int,
	lastToolKey *string,
	sameToolCount, failStreak *int,
) llm.Message {
	stepTitle := formatSubagentStepTitle(tc)
	stepID := "step_" + generateID(6)
	toolStart := time.Now()
	_, _, prevDiffs := sr.Executor.Snapshot()
	prevDiffLen := len(prevDiffs)

	sr.mu.Lock()
	sr.CurrentAction = stepTitle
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
	srWS := sr.Workspace
	sr.mu.Unlock()

	var out string
	var success bool
	switch {
	case tc.Name == "mcp_search":
		idx := sr.Executor.BeginToolCall(tc.Name, tc.Arguments)
		if mcpMgr == nil {
			out = `{"count":0,"total_tools":0,"tools":[]}`
			success = true
		} else {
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
			results := mcpMgr.SearchTools(query, server, limit)
			raw, err := json.Marshal(map[string]any{
				"count":       len(results),
				"total_tools": len(mcpMgr.AvailableTools()),
				"tools":       results,
			})
			if err != nil {
				out = fmt.Sprintf("Error marshaling mcp_search results: %v", err)
				success = false
			} else {
				out = string(raw)
				success = true
			}
		}
		sr.Executor.CompleteToolCall(idx, out, success)
	case tc.Name == "mcp_call":
		idx := sr.Executor.BeginToolCall(tc.Name, tc.Arguments)
		if isReadOnlySub || sr.Executor.ReadOnly {
			out = "Error: mcp_call is blocked in read-only subagents. Use mcp_search to inspect schemas only."
			success = false
		} else if mcpMgr == nil {
			out = "Error: no MCP servers connected."
			success = false
		} else {
			server := strings.TrimSpace(fmt.Sprint(tc.Arguments["server"]))
			if server == "<nil>" {
				server = ""
			}
			toolName := strings.TrimSpace(fmt.Sprint(tc.Arguments["tool"]))
			if toolName == "<nil>" || toolName == "" {
				out = "Error: 'tool' parameter is required."
				success = false
			} else {
				var argsRaw json.RawMessage
				if rawArg, exists := tc.Arguments["arguments"]; exists && rawArg != nil {
					if s, ok := rawArg.(string); ok {
						argsRaw = json.RawMessage(strings.TrimSpace(s))
					} else if b, err := json.Marshal(rawArg); err == nil {
						argsRaw = json.RawMessage(b)
					}
				}
				mcpRes, mcpErr := mcpMgr.CallToolContext(subCtx, server, toolName, argsRaw)
				if mcpErr != nil {
					out = fmt.Sprintf("Error: %v", mcpErr)
					success = false
				} else {
					out = mcp.InterceptAndSavePayloads(srWS, mcpRes)
					success = true
				}
			}
		}
		sr.Executor.CompleteToolCall(idx, out, success)
	case strings.HasPrefix(tc.Name, "mcp_") && tc.Name != "mcp_status":
		idx := sr.Executor.BeginToolCall(tc.Name, tc.Arguments)
		if isReadOnlySub || sr.Executor.ReadOnly {
			out = "Error: MCP tool invocation is blocked in read-only subagents."
			success = false
		} else {
			argsRaw, _ := json.Marshal(tc.Arguments)
			mcpRes, mcpErr := mcpMgr.CallToolContext(subCtx, "", tc.Name, argsRaw)
			if mcpErr != nil {
				out = fmt.Sprintf("Error: %v", mcpErr)
				success = false
			} else {
				out = mcp.InterceptAndSavePayloads(srWS, mcpRes)
				success = true
			}
		}
		sr.Executor.CompleteToolCall(idx, out, success)
	default:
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

	subRemainingSteps := maxTurns - (turn + 1)
	if subRemainingSteps <= 3 && subRemainingSteps > 0 {
		out += fmt.Sprintf("\n\n<budget_warning>\n[Subagent Step Budget Alert — %d step(s) remaining out of %d]\nYou are approaching your turn limit. Cease exploratory commands or unnecessary trials. Immediately finalize your code changes, delete any temporary test/scratch scripts to keep the workspace clean, run a final syntax check, and conclude.\n</budget_warning>", subRemainingSteps, maxTurns)
	}

	tcSnap, ftSnap, dfSnap := sr.Executor.Snapshot()
	sr.mu.Lock()
	sr.ToolCalls = tcSnap
	sr.FilesTouched = ftSnap
	sr.Diffs = dfSnap

	if stepIdx >= 0 && stepIdx < len(sr.Steps) {
		status := "completed"
		if !success {
			status = "error"
		}
		sr.Steps[stepIdx].Status = status
		sr.Steps[stepIdx].Result = out
		sr.Steps[stepIdx].DurationSec = toolDur

		if (tc.Name == "write_file" || tc.Name == "edit_file" || tc.Name == "ast_edit_symbol" || tc.Name == "ast_rename_symbol") && len(dfSnap) > prevDiffLen {
			d := dfSnap[len(dfSnap)-1]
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
