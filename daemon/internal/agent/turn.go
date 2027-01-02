package agent

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unjess-daemon/internal/frontier"
	"unjess-daemon/internal/llm"
	"unjess-daemon/internal/mcp"
	"unjess-daemon/internal/memory"
	"unjess-daemon/internal/modelreg"
	"unjess-daemon/internal/skills"
	"unjess-daemon/internal/tools"
	"unjess-daemon/internal/workspace"
)

type turnLoopState struct {
	convID                     string
	wsPath                     string
	req                        ChatTurnRequest
	live                       *LiveTurn
	executor                   *tools.ToolExecutor
	mcpMgr                     *mcp.Manager
	model                      string
	provider                   string
	systemPrompt               string
	toolDefs                   []map[string]any
	disabledTools              map[string]bool
	activeEffort               string
	ctxOverride                int
	autoCompactTokens          int
	cliffTokens                int
	stage1Chars                int
	stage2Chars                int
	stage1TriggerTokens        int
	lastWatermarkTokens        int
	enableCompaction           bool
	isChatMode                 bool
	isFreehandMode             bool
	isCvetkaModel              bool
	maxIter                    int
	iter                       int
	messages                   []llm.Message
	totalTokensIn              int
	totalTokensOut             int
	totalCacheReadTokens       int
	totalCacheWriteTokens      int
	lastPromptTokens           int
	lastResponseID             string
	modelCompactsThisTurn      int
	autoCompactsThisTurn       int
	lastAutoCompactIter        int
	lastAutoCompactAfterTok    int
	lastAutoCompactMsgCount    int
	lastAutoCompactFailedAtTok int
	lastCompactionMode         string
	lastCompactionFallback     bool
	contextOverflowRecoveries  int
	finalAssistantText         string
	lastCommentary             string
	loopErr                    error
	lastToolKey                string
	sameToolCount              int
	failStreak                 int
	preExitCheckCount          int
	preExitTestCheckCount      int
	preExitScratchCleanDone    bool
	consecutiveTextNudges      int
	maxTokenRecoveries         int
	mcpEagerCount              int
	mcpLazyCount               int
	systemPromptTokens         int
	toolSchemaTokens           int
	memoryTokens               int
}

// RunAgentTurn executes an autonomous multi-turn coding agent loop for a user turn.
func (hm *HarnessManager) RunAgentTurn(ctx context.Context, req ChatTurnRequest) (map[string]any, error) {
	wsPath, reqIsQuick, err := resolveTurnWorkspace(hm, req)
	if err != nil {
		return nil, err
	}

	hm.mu.Lock()
	convID := strings.TrimSpace(req.ConversationID)
	if convID == "" {
		convID, _ = hm.state["active_conversation_id"].(string)
	}

	var conv map[string]any
	convs, _ := hm.state["conversations"].([]any)
	for _, c := range convs {
		if cm, ok := c.(map[string]any); ok && cm["id"] == convID {
			conv = cm
			break
		}
	}

	if conv == nil {
		convID = "conv_" + generateID(8)
		conv = map[string]any{
			"id":         convID,
			"title":      "New Coding Session",
			"workspace":  wsPath,
			"model":      hm.settings.Model,
			"created_at": time.Now().Unix(),
			"updated_at": time.Now().Unix(),
			"turns":      make([]any, 0),
			"messages":   make([]any, 0),
		}
		convs = append([]any{conv}, convs...)
		hm.state["conversations"] = convs
	}

	convMode, _ := conv["mode"].(string)
	if convMode == "quick" {
		// Preserve quick-chat isolation: never let an active project workspace overwrite a quick chat's scratchpad
		if cw, _ := conv["workspace"].(string); cw != "" && !workspace.IsInternalUnjessDir(cw) {
			wsPath = cw
		} else if def, err := workspace.DefaultQuickWorkspace(); err == nil && def != "" {
			wsPath = def
		}
	} else if strings.TrimSpace(req.Workspace) == "" || reqIsQuick {
		if cw, _ := conv["workspace"].(string); cw != "" && !workspace.IsInternalUnjessDir(cw) {
			wsPath = cw
		}
	}

	conv["workspace"] = wsPath
	if strings.TrimSpace(req.Model) != "" {
		conv["model"] = strings.TrimSpace(req.Model)
	} else if hm.settings != nil && strings.TrimSpace(hm.settings.Model) != "" {
		conv["model"] = strings.TrimSpace(hm.settings.Model)
	}
	hm.state["active_workspace"] = wsPath
	hm.state["active_conversation_id"] = convID
	conv["updated_at"] = time.Now().Unix()

	title, _ := conv["title"].(string)
	turns, _ := conv["turns"].([]any)
	cleanPrompt := strings.TrimSpace(req.Prompt)
	if shortcutResp, handled, shortcutErr := handleImmediateSlashCommand(hm, convID, wsPath, cleanPrompt, conv); handled {
		return shortcutResp, shortcutErr
	}

	isDuelSlash, isFreehandSlash, isPlanSlash, isCavemanSlash, isPonytailSlash := parsePromptSlashModifiers(&req, cleanPrompt)

	if title == "New Coding Session" || title == "" || len(turns) == 0 {
		promptSnippet := strings.TrimSpace(req.Prompt)
		if isPlanSlash {
			promptSnippet = "[Plan] " + promptSnippet
		} else if isDuelSlash {
			promptSnippet = "[Duel] " + promptSnippet
		} else if isCavemanSlash {
			promptSnippet = "[Caveman] " + promptSnippet
		} else if isPonytailSlash {
			promptSnippet = "[Ponytail] " + promptSnippet
		}
		if promptSnippet != "" {
			firstLine := strings.TrimSpace(strings.Split(promptSnippet, "\n")[0])
			if len(firstLine) > 42 {
				firstLine = firstLine[:42] + "..."
			}
			conv["title"] = firstLine
		}
	}
	if req.CavemanMode || isCavemanSlash {
		hm.cavemanMode = true
	} else {
		hm.cavemanMode = req.CavemanMode
	}
	if req.PonytailMode || isPonytailSlash {
		hm.ponytailMode = true
	} else {
		hm.ponytailMode = req.PonytailMode
	}
	activeCaveman := hm.cavemanMode
	activePonytail := hm.ponytailMode
	_ = hm.saveStateLocked()
	hm.mu.Unlock()

	effectivePrompt := resolveMentions(wsPath, req.Prompt)
	attPrompt, attSummaries := processAttachments(wsPath, req.Attachments)
	effectivePrompt += attPrompt
	imgPrompt, llmImages, previewImages := processImages(wsPath, req.Images)
	effectivePrompt += imgPrompt
	// Caveman / Ponytail modifiers are injected strictly ONCE inside buildTurnDynamicReminder (<system-reminder>).

	userTurn := map[string]any{
		"id":          "turn_" + generateID(8),
		"role":        "user",
		"text":        req.Prompt,
		"timestamp":   time.Now().Format("15:04"),
		"images":      previewImages,
		"attachments": attSummaries,
	}

	hm.mu.Lock()
	turns, _ = conv["turns"].([]any)
	conv["turns"] = append(turns, userTurn)
	conv["updated_at"] = time.Now().Unix()
	_ = hm.saveStateLocked()
	turnCountNow := len(conv["turns"].([]any))
	compactedUpToNow := 0
	switch v := conv["compacted_up_to"].(type) {
	case int:
		compactedUpToNow = v
	case int64:
		compactedUpToNow = int(v)
	case float64:
		compactedUpToNow = int(v)
	}
	uncompactedTurns := turnCountNow - compactedUpToNow
	enableAutoHistoryCompact := hm.settings != nil && hm.settings.EnableCompaction
	preModel := req.Model
	preProvider := req.Provider
	preCtxOverride := 0
	preAutoCompactOverride := 0
	if hm.settings != nil {
		if preModel == "" {
			preModel = hm.settings.Model
		}
		if preProvider == "" {
			preProvider = hm.settings.Provider
		}
		preCtxOverride = hm.settings.ContextWindowOverride
		preAutoCompactOverride = hm.settings.EffectiveAutoCompactOverride(preModel)
	}
	preProvider = modelreg.DetectProvider(preModel, preProvider)
	preAutoCompactBudget, _, _ := computeCompactionBudgetsWithOverrides(preProvider, preModel, preCtxOverride, preAutoCompactOverride)
	estHistoryTokens := estimateConversationUncompactedTokens(conv)
	hm.mu.Unlock()

	var preTurnCompactNotice string
	if enableAutoHistoryCompact && (uncompactedTurns > 25 || (uncompactedTurns >= 2 && estHistoryTokens >= preAutoCompactBudget)) {
		if cConv, cErr := hm.CompactConversation(convID); cErr == nil {
			hm.mu.RLock()
			if refreshed := hm.findConversationLocked(convID); refreshed != nil {
				conv = refreshed
			}
			afterTok := estimateConversationUncompactedTokens(conv)
			hm.mu.RUnlock()
			cMode, _ := cConv["compaction_mode"].(string)
			if afterTok < estHistoryTokens {
				preTurnCompactNotice = fmt.Sprintf("Auto-compacted conversation history (~%dk -> ~%dk tokens, budget %dk, mode: %s)", estHistoryTokens/1000, afterTok/1000, preAutoCompactBudget/1000, cMode)
			}
		}
	}

	turnCtx, cancelFunc := context.WithCancel(ctx)
	defer cancelFunc()

	turnMode, isChatMode, isFreehandMode, isSupervised := resolveTurnMode(hm, req, cleanPrompt, isPlanSlash, isFreehandSlash, isDuelSlash)
	disabledTools := buildDisabledToolsMap(req, isSupervised)

	hm.mu.RLock()
	settingsModel := ""
	settingsProvider := ""
	settingsEffort := "high"
	cmdTimeout := 120
	strictSandbox := false
	maxIter := 200
	enableCompaction := true
	ctxOverride := 0
	if hm.settings != nil {
		settingsModel = hm.settings.Model
		settingsProvider = hm.settings.Provider
		if strings.TrimSpace(hm.settings.ReasoningEffort) != "" {
			settingsEffort = hm.settings.ReasoningEffort
		}
		if hm.settings.CommandTimeout > 0 {
			cmdTimeout = hm.settings.CommandTimeout
		}
		strictSandbox = hm.settings.StrictWorkspaceSandbox
		if hm.settings.MaxIterations > 0 {
			maxIter = hm.settings.MaxIterations
		}
		enableCompaction = hm.settings.EnableCompaction
		ctxOverride = hm.settings.ContextWindowOverride
	}
	hm.mu.RUnlock()

	model := req.Model
	if model == "" {
		model = settingsModel
	}
	provider := req.Provider
	if provider == "" {
		provider = settingsProvider
	}
	provider = modelreg.DetectProvider(model, provider)
	isCvetkaModel := strings.Contains(strings.ToLower(model), "cvetka")

	var mcpMgr *mcp.Manager
	var eagerMCPTools []mcp.ToolInfo
	var mcpSummaries []mcp.ServerSummary
	var mcpEagerCount, mcpLazyCount int
	if !isChatMode && !isCvetkaModel {
		mcpMgr = mcp.NewManager(wsPath)
		mcpMgr.ConnectAllContext(turnCtx)
		defer mcpMgr.DisconnectAll()
		eagerMCPTools = mcpMgr.EagerTools()
		mcpSummaries = mcpMgr.ServerSummaries()
		allMCPCount := len(mcpMgr.AvailableTools())
		mcpEagerCount = len(eagerMCPTools)
		if allMCPCount > mcpEagerCount {
			mcpLazyCount = allMCPCount - mcpEagerCount
		}
	}

	allSkills := skills.DiscoverSkills(wsPath)
	matchedSkills := skills.Match(allSkills, effectivePrompt)

	var toolDefs []map[string]any
	if isCvetkaModel {
		// Cvetka-R1-27B's official Jinja chat template rejects requests containing tools.
		toolDefs = nil
	} else if isChatMode {
		toolDefs = buildActiveToolDefinitions("Chat", effectivePrompt, len(llmImages) > 0, nil, nil, disabledTools, false)
	} else {
		toolDefs = buildActiveToolDefinitions(turnMode, effectivePrompt, len(llmImages) > 0, nil, eagerMCPTools, disabledTools, len(mcpSummaries) > 0)
	}

	// Never mutate global hm.settings.ReasoningEffort on a per-turn request override.
	activeEffort := modelreg.NormalizeEffort(settingsEffort)
	if strings.TrimSpace(req.ReasoningEffort) != "" {
		activeEffort = modelreg.NormalizeEffort(req.ReasoningEffort)
	}
	nativeThinkingActive := modelreg.SupportsEffort(provider, model) && activeEffort != "none"

	var protectedPaths []string
	if !isChatMode && !isFreehandMode {
		protectedPaths = extractProtectedPathsFromPrompt(req.Prompt)
	}

	promptParams := turnPromptParams{
		wsPath:               wsPath,
		convID:               convID,
		model:                model,
		provider:             provider,
		turnMode:             turnMode,
		effectivePrompt:      effectivePrompt,
		isChatMode:           isChatMode,
		isFreehandMode:       isFreehandMode,
		isCvetkaModel:        isCvetkaModel,
		nativeThinkingActive: nativeThinkingActive,
		activeEffort:         activeEffort,
		activeCaveman:        activeCaveman,
		activePonytail:       activePonytail,
		mcpSummaries:         mcpSummaries,
		protectedPaths:       protectedPaths,
		workflowID:           req.WorkflowID,
		agentID:              req.AgentID,
		matchedSkills:        matchedSkills,
		allSkills:            allSkills,
	}
	// Static cacheable prefix ONLY — all dynamic per-turn deltas live in <system-reminder> at the tail.
	systemPrompt := buildTurnSystemPrompt(hm, promptParams)
	dynamicReminder := buildTurnDynamicReminder(hm, promptParams)

	executor := tools.NewToolExecutor(wsPath, cmdTimeout)
	executor.EnforceReadBeforeEdit = !isFreehandMode
	executor.StrictWorkspaceSandbox = strictSandbox
	if len(protectedPaths) > 0 {
		executor.SetProtectedPaths(protectedPaths)
	}

	autoCompactOverride := 0
	if hm.settings != nil {
		autoCompactOverride = hm.settings.EffectiveAutoCompactOverride(model)
	}
	spec := modelreg.LookupWithOverrides(provider, model, modelreg.Overrides{
		ContextWindowOverride: ctxOverride,
		AutoCompactOverride:   autoCompactOverride,
	})
	autoCompactTokens, stage1Chars, stage2Chars := computeCompactionBudgetsWithOverrides(provider, model, ctxOverride, autoCompactOverride)
	charsPerTok := spec.CharsPerToken
	if charsPerTok <= 0 {
		charsPerTok = 4.0
	}
	sysTok := int(float64(len(systemPrompt)) / charsPerTok)
	toolTok := estimateToolDefsTokens(toolDefs, charsPerTok)
	memTok := len(memory.FormatRelevantForSystemPrompt(wsPath, effectivePrompt, 6)) / 4
	stage1TriggerTokens := int(float64(stage1Chars) / charsPerTok)
	if stage1TriggerTokens < 16000 {
		stage1TriggerTokens = 16000
	}
	if stage1TriggerTokens >= autoCompactTokens {
		stage1TriggerTokens = int(float64(autoCompactTokens) * 0.65)
	}

	live := &LiveTurn{
		Running:            true,
		ConvID:             convID,
		Model:              model,
		Provider:           provider,
		ContextLimit:       spec.ContextWindow,
		AutoCompactBudget:  autoCompactTokens,
		CliffTokens:        spec.Pricing.LongContextThreshold,
		SystemPromptTokens: sysTok,
		ToolSchemaTokens:   toolTok,
		MemoryTokens:       memTok,
		MCPEagerCount:      mcpEagerCount,
		MCPLazyCount:       mcpLazyCount,
		StartedAt:          time.Now(),
		Thinking:           "",
		Text:               "",
		PlanningSteps:      make([]map[string]any, 0),
		AgentMode:          turnMode,
		ReasoningEffort:    activeEffort,
		CavemanMode:        activeCaveman,
		PonytailMode:       activePonytail,
		Subagents:          make([]*SubagentRun, 0),
		Aborted:            false,
		CancelFunc:         cancelFunc,
		Executor:           executor,
	}

	hm.liveMu.Lock()
	if preTurnCompactNotice != "" {
		live.PlanningSteps = append(live.PlanningSteps, map[string]any{
			"id":     "step_autocompact_" + generateID(6),
			"type":   "compaction",
			"text":   preTurnCompactNotice,
			"status": "completed",
		})
	}
	hm.liveTurn = live
	hm.liveMu.Unlock()

	defer func() {
		hm.liveMu.Lock()
		if hm.liveTurn == live {
			hm.liveTurn.Running = false
		}
		hm.liveMu.Unlock()
	}()

	useXMLToolHistory := isCvetkaModel && !strings.Contains(strings.ToLower(model), "gemma-4") && !strings.Contains(strings.ToLower(model), "gemma4")
	turnUserContent := effectivePrompt
	if dynamicReminder != "" {
		turnUserContent = effectivePrompt + "\n\n" + dynamicReminder
	}
	messages := buildConversationHistoryMessages(conv, turnUserContent, llmImages, !useXMLToolHistory)

	s := &turnLoopState{
		convID:              convID,
		wsPath:              wsPath,
		req:                 req,
		live:                live,
		executor:            executor,
		mcpMgr:              mcpMgr,
		model:               model,
		provider:            provider,
		systemPrompt:        systemPrompt,
		toolDefs:            toolDefs,
		disabledTools:       disabledTools,
		activeEffort:        activeEffort,
		ctxOverride:         ctxOverride,
		autoCompactTokens:   autoCompactTokens,
		cliffTokens:         spec.Pricing.LongContextThreshold,
		stage1Chars:         stage1Chars,
		stage2Chars:         stage2Chars,
		stage1TriggerTokens: stage1TriggerTokens,
		enableCompaction:    enableCompaction,
		isChatMode:          isChatMode,
		isFreehandMode:      isFreehandMode,
		isCvetkaModel:       isCvetkaModel,
		maxIter:             maxIter,
		lastAutoCompactIter: -1,
		messages:            messages,
		mcpEagerCount:       mcpEagerCount,
		mcpLazyCount:        mcpLazyCount,
		systemPromptTokens:  sysTok,
		toolSchemaTokens:    toolTok,
		memoryTokens:        memTok,
	}

	unlockedCount := 0
	for iter := 0; iter < s.maxIter; iter++ {
		s.iter = iter
		if turnCtx.Err() != nil || hm.isLiveTurnAborted(s.live) {
			break
		}

		// Refresh active tool surface ONLY when newly unlocked deferred tools appear via tool_search
		if !s.isChatMode && !s.isFreehandMode && !s.isCvetkaModel && len(s.executor.UnlockedDeferredTools) > unlockedCount {
			unlockedCount = len(s.executor.UnlockedDeferredTools)
			s.toolDefs = buildActiveToolDefinitions(turnMode, effectivePrompt, len(llmImages) > 0, s.executor.UnlockedDeferredTools, eagerMCPTools, s.disabledTools, len(mcpSummaries) > 0)
			s.toolSchemaTokens = estimateToolDefsTokens(s.toolDefs, charsPerTok)
			hm.liveMu.Lock()
			s.live.ToolSchemaTokens = s.toolSchemaTokens
			hm.liveMu.Unlock()
		}

		modelLimit := hm.runPreFlightCompaction(turnCtx, s)

		hm.mu.RLock()
		maxPerMsg := 0
		if hm.settings != nil {
			maxPerMsg = hm.settings.MaxTokensPerMessage
		}
		hm.mu.RUnlock()
		chatOpts := hm.buildTurnChatOptions(s, s.messages, maxPerMsg, s.activeEffort)

		iterStart := time.Now()
		var iterThinking, iterText string
		thinkStepLabel := "Thinking & analyzing..."
		if iter > 0 {
			thinkStepLabel = fmt.Sprintf("Analyzing tool results (step %d)...", iter+1)
		}

		hm.liveMu.Lock()
		if iter > 0 {
			s.live.Text = ""
			if s.live.Thinking != "" && !strings.HasSuffix(s.live.Thinking, "\n\n") {
				s.live.Thinking += "\n\n"
			}
		}
		s.live.PlanningSteps = append(s.live.PlanningSteps, map[string]any{
			"id":         "step_think_" + generateID(6),
			"type":       "thinking",
			"text":       thinkStepLabel,
			"status":     "running",
			"started_at": iterStart.Unix(),
			"started_ms": iterStart.UnixMilli(),
		})
		thinkStepIdx := len(s.live.PlanningSteps) - 1
		hm.liveMu.Unlock()

		callbacks := hm.buildTurnStreamCallbacks(s, thinkStepIdx, &iterText, &iterThinking)
		res, err := llm.ChatStream(turnCtx, chatOpts, callbacks)
		thinkDur := time.Since(iterStart).Seconds()
		if err != nil {
			if isContextLengthError(err) && hm.recoverFromContextOverflow(turnCtx, s, chatOpts, modelLimit) {
				continue
			}
			s.loopErr = err
			hm.liveMu.Lock()
			if thinkStepIdx >= 0 && thinkStepIdx < len(s.live.PlanningSteps) {
				s.live.PlanningSteps[thinkStepIdx]["status"] = "error"
				s.live.PlanningSteps[thinkStepIdx]["text"] = fmt.Sprintf("Error after %.1fs: %v", thinkDur, err)
				s.live.PlanningSteps[thinkStepIdx]["duration_s"] = thinkDur
			}
			hm.liveMu.Unlock()
			break
		}

		thoughtContent, commentaryContent := hm.recordTurnStepOutcome(s, thinkStepIdx, thinkDur, res, iterText, iterThinking)

		// Guard text tool-call extraction so frontier native-tool models never get regex-scraped.
		if len(res.ToolCalls) == 0 && strings.TrimSpace(res.Content) != "" {
			if extracted := tools.ExtractToolCallsFromTextForModel(res.Content, s.model, !s.isCvetkaModel); len(extracted) > 0 {
				for idx, ext := range extracted {
					res.ToolCalls = append(res.ToolCalls, llm.ToolCall{
						ID:        fmt.Sprintf("call_text_%d_%d", iter, idx),
						Name:      ext.Name,
						Arguments: ext.Arguments,
					})
				}
				if thinkStepIdx >= 0 && thinkStepIdx < len(s.live.PlanningSteps) {
					hm.liveMu.Lock()
					s.live.PlanningSteps[thinkStepIdx]["text"] = fmt.Sprintf("Planned %d tool call(s) (%.1fs)", len(res.ToolCalls), thinkDur)
					hm.liveMu.Unlock()
				}
			}
		}

		// Always strip any raw <tool_call> or <|tool_call tokens leaked into live.Text / res.Content
		stripLeakedToolCallTags(s.live, &hm.liveMu, res, &commentaryContent)

		if len(res.ToolCalls) == 0 {
			action := hm.evaluateNoToolCallOutcome(turnCtx, s, iter, thinkStepIdx, res, thoughtContent, &commentaryContent)
			if action == "continue" {
				continue
			}
			if action == "break" {
				break
			}
		}

		hm.executeTurnToolBatch(turnCtx, s, iter, res)
	}

	if turnCtx.Err() != nil || hm.isLiveTurnAborted(s.live) {
		_ = frontier.CloseBrowserSession()
	}

	return hm.finalizeAgentTurn(turnFinalizeParams{
		conv:                  conv,
		convID:                convID,
		wsPath:                wsPath,
		req:                   req,
		live:                  s.live,
		executor:              s.executor,
		model:                 s.model,
		provider:              s.provider,
		activeEffort:          s.activeEffort,
		activeCaveman:         activeCaveman,
		activePonytail:        activePonytail,
		systemPrompt:          s.systemPrompt,
		toolDefs:              s.toolDefs,
		messages:              s.messages,
		finalAssistantText:    s.finalAssistantText,
		lastCommentary:        s.lastCommentary,
		loopErr:               s.loopErr,
		totalTokensIn:         s.totalTokensIn,
		totalTokensOut:        s.totalTokensOut,
		totalCacheReadTokens:  s.totalCacheReadTokens,
		totalCacheWriteTokens: s.totalCacheWriteTokens,
		lastCompactionMode:    s.lastCompactionMode,
		autoCompactsThisTurn:  s.autoCompactsThisTurn,
		modelLimit:            modelreg.ContextWindow(s.provider, s.model, s.ctxOverride),
		autoCompactBudget:     s.autoCompactTokens,
		cliffTokens:           s.cliffTokens,
	}), nil
}
