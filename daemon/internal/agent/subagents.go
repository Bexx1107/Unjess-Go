package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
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

// serializeSubagentRun thread-safely serializes sr into a map[string]any.
func serializeSubagentRun(sr *SubagentRun) map[string]any {
	if sr == nil {
		return nil
	}
	sr.mu.RLock()
	defer sr.mu.RUnlock()

	elapsed := sr.ElapsedSec
	if sr.Status == "running" && !sr.startedTime.IsZero() {
		elapsed = time.Since(sr.startedTime).Seconds()
	}

	steps := sr.Steps
	if steps == nil {
		steps = make([]SubagentStep, 0)
	} else {
		stepsCopy := make([]SubagentStep, len(steps))
		for i, s := range steps {
			sCopy := s
			if len(sCopy.Result) > 2500 {
				sCopy.Result = sCopy.Result[:2500] + "\n... [truncated]"
			}
			if sCopy.Type != "reply" && len(sCopy.Content) > 2500 {
				sCopy.Content = sCopy.Content[:2500] + "\n... [truncated]"
			}
			if len(sCopy.Diff) > 8000 {
				sCopy.Diff = sCopy.Diff[:8000] + "\n... [truncated]"
			}
			sCopy.Arguments = compactArgsMap(sCopy.Arguments)
			stepsCopy[i] = sCopy
		}
		steps = stepsCopy
	}

	toolCalls := sr.ToolCalls
	if toolCalls == nil {
		toolCalls = make([]tools.ToolCallRecord, 0)
	} else {
		tcCopy := make([]tools.ToolCallRecord, len(toolCalls))
		for i, tc := range toolCalls {
			tCopy := tc
			if len(tCopy.Result) > 500 {
				tCopy.Result = tCopy.Result[:500] + "..."
			}
			tCopy.Arguments = compactArgsMap(tCopy.Arguments)
			tcCopy[i] = tCopy
		}
		toolCalls = tcCopy
	}

	filesTouched := sr.FilesTouched
	if filesTouched == nil {
		filesTouched = make([]tools.FileTouch, 0)
	} else {
		ftCopy := make([]tools.FileTouch, len(filesTouched))
		copy(ftCopy, filesTouched)
		filesTouched = ftCopy
	}

	diffs := sr.Diffs
	if diffs == nil {
		diffs = make([]tools.FileDiff, 0)
	} else {
		dCopy := make([]tools.FileDiff, len(diffs))
		for i, d := range diffs {
			dItem := d
			if len(dItem.Diff) > 8000 {
				dItem.Diff = dItem.Diff[:8000] + "\n... [truncated]"
			}
			dCopy[i] = dItem
		}
		diffs = dCopy
	}

	thinking := sr.Thinking
	if len(thinking) > 4000 {
		thinking = thinking[:4000] + "\n... [truncated]"
	}

	return map[string]any{
		"id":             sr.ID,
		"conv_id":        sr.ConvID,
		"role":           sr.Role,
		"type_name":      sr.TypeName,
		"model":          sr.Model,
		"provider":       sr.Provider,
		"workspace":      sr.Workspace,
		"prompt":         sr.Prompt,
		"status":         sr.Status,
		"current_action": sr.CurrentAction,
		"started_at":     sr.StartedAt,
		"elapsed_s":      elapsed,
		"thinking":       thinking,
		"text":           sr.Text,
		"result":         sr.Result,
		"steps":          steps,
		"tool_calls":     toolCalls,
		"files_touched":  filesTouched,
		"diffs":          diffs,
	}
}

// SerializeSubagentRun exports serializeSubagentRun for use across packages.
func (hm *HarnessManager) SerializeSubagentRun(sr *SubagentRun) map[string]any {
	return serializeSubagentRun(sr)
}

// subagentRunFromMap deserializes a subagent run from a JSON map (e.g. from persisted turns).
func subagentRunFromMap(m map[string]any, defaultConvID string) *SubagentRun {
	if m == nil {
		return nil
	}
	id := fmt.Sprint(m["id"])
	if id == "" || id == "<nil>" {
		id = "sub_" + generateID(8)
	}
	convID := fmt.Sprint(m["conv_id"])
	if convID == "" || convID == "<nil>" {
		convID = defaultConvID
	}
	role := fmt.Sprint(m["role"])
	if role == "<nil>" {
		role = ""
	}
	typeName := fmt.Sprint(m["type_name"])
	if typeName == "<nil>" {
		typeName = ""
	}
	model := fmt.Sprint(m["model"])
	if model == "<nil>" {
		model = ""
	}
	provider := fmt.Sprint(m["provider"])
	if provider == "<nil>" {
		provider = ""
	}
	workspacePath := fmt.Sprint(m["workspace"])
	if workspacePath == "<nil>" {
		workspacePath = ""
	}
	prompt := fmt.Sprint(m["prompt"])
	if prompt == "<nil>" {
		prompt = ""
	}
	status := fmt.Sprint(m["status"])
	if status == "running" || status == "" || status == "<nil>" {
		status = "completed"
	}
	currentAction := fmt.Sprint(m["current_action"])
	if currentAction == "<nil>" {
		currentAction = ""
	}
	var startedAt int64
	switch v := m["started_at"].(type) {
	case float64:
		startedAt = int64(v)
	case int64:
		startedAt = v
	case int:
		startedAt = int64(v)
	}
	var elapsedSec float64
	switch v := m["elapsed_s"].(type) {
	case float64:
		elapsedSec = v
	case int:
		elapsedSec = float64(v)
	}
	thinking := fmt.Sprint(m["thinking"])
	if thinking == "<nil>" {
		thinking = ""
	}
	text := fmt.Sprint(m["text"])
	if text == "<nil>" {
		text = ""
	}
	result := fmt.Sprint(m["result"])
	if result == "<nil>" {
		result = ""
	}

	var steps []SubagentStep
	if rawSteps, ok := m["steps"].([]any); ok {
		b, _ := json.Marshal(rawSteps)
		_ = json.Unmarshal(b, &steps)
	}
	if steps == nil {
		steps = make([]SubagentStep, 0)
	}

	var toolCalls []tools.ToolCallRecord
	if rawTC, ok := m["tool_calls"].([]any); ok {
		b, _ := json.Marshal(rawTC)
		_ = json.Unmarshal(b, &toolCalls)
	}
	if toolCalls == nil {
		toolCalls = make([]tools.ToolCallRecord, 0)
	}

	var filesTouched []tools.FileTouch
	if rawFT, ok := m["files_touched"].([]any); ok {
		b, _ := json.Marshal(rawFT)
		_ = json.Unmarshal(b, &filesTouched)
	}
	if filesTouched == nil {
		filesTouched = make([]tools.FileTouch, 0)
	}

	var diffs []tools.FileDiff
	if rawDiffs, ok := m["diffs"].([]any); ok {
		b, _ := json.Marshal(rawDiffs)
		_ = json.Unmarshal(b, &diffs)
	}
	if diffs == nil {
		diffs = make([]tools.FileDiff, 0)
	}

	return &SubagentRun{
		ID:            id,
		ConvID:        convID,
		Role:          role,
		TypeName:      typeName,
		Model:         model,
		Provider:      provider,
		Workspace:     workspacePath,
		Prompt:        prompt,
		Status:        status,
		CurrentAction: currentAction,
		StartedAt:     startedAt,
		ElapsedSec:    elapsedSec,
		Thinking:      thinking,
		Text:          text,
		Result:        result,
		Steps:         steps,
		ToolCalls:     toolCalls,
		FilesTouched:  filesTouched,
		Diffs:         diffs,
	}
}

// SpawnSubagents launches one or more subagents concurrently in parallel goroutines.
// If wait is true, blocks until all subagents in this batch finish.
func (hm *HarnessManager) SpawnSubagents(ctx context.Context, convID, wsPath string, specs []map[string]any, wait bool) []*SubagentRun {
	if wsPath == "" {
		wsPath = hm.ActiveWorkspace()
	}
	if strings.TrimSpace(convID) == "" || convID == "<nil>" {
		convID = hm.ActiveConversationID()
	}
	cmdTimeout := 120
	if hm.settings != nil && hm.settings.CommandTimeout > 0 {
		cmdTimeout = hm.settings.CommandTimeout
	}
	defaultModel := ""
	defaultProvider := ""
	if hm.settings != nil {
		defaultModel = hm.settings.Model
		defaultProvider = hm.settings.Provider
	}

	runs := make([]*SubagentRun, 0, len(specs))
	for _, spec := range specs {
		role := strings.TrimSpace(fmt.Sprint(spec["role"]))
		if role == "" || role == "<nil>" {
			role = "Autonomous Subagent"
		}
		prompt := strings.TrimSpace(fmt.Sprint(spec["prompt"]))
		if prompt == "" || prompt == "<nil>" {
			prompt = strings.TrimSpace(fmt.Sprint(spec["task"]))
		}
		model := strings.TrimSpace(fmt.Sprint(spec["model"]))
		if model == "" || model == "<nil>" || model == "inherit" {
			if hm.settings != nil && hm.settings.SubagentModel != "" && hm.settings.SubagentModel != "inherit" && hm.settings.SubagentModel != "ask" {
				model = hm.settings.SubagentModel
			} else {
				model = defaultModel
			}
		}
		typeName := strings.TrimSpace(fmt.Sprint(spec["type_name"]))
		if typeName == "" || typeName == "<nil>" {
			typeName = strings.TrimSpace(fmt.Sprint(spec["type"]))
		}
		if typeName == "" || typeName == "<nil>" {
			typeName = "self"
		}
		provider := llm.DetectProvider(model, defaultProvider)

		maxTurns := 0
		if mt, ok := spec["max_turns"].(float64); ok && mt > 0 {
			maxTurns = int(mt)
		} else if mt, ok := spec["max_turns"].(int); ok && mt > 0 {
			maxTurns = mt
		} else if mtStr := strings.TrimSpace(fmt.Sprint(spec["max_turns"])); mtStr != "" && mtStr != "<nil>" {
			if n, err := strconv.Atoi(mtStr); err == nil && n > 0 {
				maxTurns = n
			}
		}

		now := time.Now()
		sr := &SubagentRun{
			ID:            "sub_" + generateID(8),
			ConvID:        convID,
			Role:          role,
			TypeName:      typeName,
			Model:         model,
			Provider:      provider,
			Workspace:     wsPath,
			Prompt:        prompt,
			Status:        "running",
			CurrentAction: "Initializing...",
			MaxTurns:      maxTurns,
			StartedAt:     now.Unix(),
			startedTime:   now,
			Steps: []SubagentStep{
				{
					ID:        "step_" + generateID(6),
					Type:      "parent_message",
					Title:     "Message from Parent Agent",
					Content:   prompt,
					Status:    "completed",
					Timestamp: now.Format("15:04:05"),
				},
			},
			ToolCalls:    make([]tools.ToolCallRecord, 0),
			FilesTouched: make([]tools.FileTouch, 0),
			Diffs:        make([]tools.FileDiff, 0),
			Executor: func() *tools.ToolExecutor {
				exec := tools.NewToolExecutor(wsPath, cmdTimeout)
				exec.StrictWorkspaceSandbox = hm.settings != nil && hm.settings.StrictWorkspaceSandbox
				if strings.EqualFold(typeName, "research") || strings.EqualFold(typeName, "readonly") || strings.EqualFold(typeName, "read_only") {
					exec.ReadOnly = true
				}
				return exec
			}(),
		}

		runs = append(runs, sr)

		hm.subagentsMu.Lock()
		hm.subagentRuns = append([]*SubagentRun{sr}, hm.subagentRuns...)
		hm.subagentsMu.Unlock()

		hm.liveMu.Lock()
		if hm.liveTurn != nil {
			hm.liveTurn.Subagents = append(hm.liveTurn.Subagents, sr)
		}
		hm.liveMu.Unlock()
	}

	const maxConcurrentSubagents = 3
	sem := make(chan struct{}, maxConcurrentSubagents)

	if wait {
		var wg sync.WaitGroup
		for _, sr := range runs {
			wg.Add(1)
			go func(s *SubagentRun) {
				defer wg.Done()
				s.mu.Lock()
				s.CurrentAction = "Queued..."
				s.mu.Unlock()
				select {
				case sem <- struct{}{}:
					defer func() { <-sem }()
				case <-ctx.Done():
					return
				}
				hm.executeSubagentLoop(ctx, s, s.Prompt, false)
			}(sr)
		}
		wg.Wait()
	} else {
		for _, sr := range runs {
			go func(s *SubagentRun) {
				s.mu.Lock()
				s.CurrentAction = "Queued..."
				s.mu.Unlock()
				sem <- struct{}{}
				defer func() { <-sem }()
				hm.executeSubagentLoop(context.Background(), s, s.Prompt, false)
			}(sr)
		}
	}

	return runs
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

			var stepTitle string
			switch tc.Name {
			case "read_file":
				stepTitle = fmt.Sprintf("Check %s", filepath.Base(fmt.Sprint(tc.Arguments["path"])))
			case "write_file":
				stepTitle = fmt.Sprintf("Creating %s", filepath.Base(fmt.Sprint(tc.Arguments["path"])))
			case "edit_file":
				stepTitle = fmt.Sprintf("Editing %s", filepath.Base(fmt.Sprint(tc.Arguments["path"])))
			case "run_command":
				stepTitle = fmt.Sprintf("Run command: %s", truncateStr(fmt.Sprint(tc.Arguments["command"]), 36))
			case "grep_search":
				stepTitle = fmt.Sprintf("Search '%s'", truncateStr(fmt.Sprint(tc.Arguments["pattern"]), 30))
			case "find_by_name":
				stepTitle = fmt.Sprintf("Find '%s'", fmt.Sprint(tc.Arguments["pattern"]))
			case "list_dir":
				stepTitle = fmt.Sprintf("List %s", fmt.Sprint(tc.Arguments["path"]))
			case "memory_save":
				stepTitle = fmt.Sprintf("Save memory: %s", fmt.Sprint(tc.Arguments["key"]))
			case "memory_recall":
				q := fmt.Sprint(tc.Arguments["query"])
				if q != "" && q != "<nil>" {
					stepTitle = fmt.Sprintf("Recall memory: %s", truncateStr(q, 30))
				} else {
					stepTitle = "Recall memory"
				}
			case "memory_delete":
				stepTitle = fmt.Sprintf("Delete memory: %s", fmt.Sprint(tc.Arguments["key"]))
			case "web_search":
				stepTitle = fmt.Sprintf("Web search: %s", truncateStr(fmt.Sprint(tc.Arguments["query"]), 36))
			case "read_url":
				stepTitle = fmt.Sprintf("Read URL: %s", truncateStr(fmt.Sprint(tc.Arguments["url"]), 36))
			case "view_image":
				p := fmt.Sprint(tc.Arguments["path"])
				if p != "" && p != "<nil>" {
					stepTitle = fmt.Sprintf("View image: %s", filepath.Base(p))
				} else {
					stepTitle = "View images"
				}
			case "visual_qa_screenshot":
				stepTitle = fmt.Sprintf("Visual QA: %s", truncateStr(fmt.Sprint(tc.Arguments["target"]), 36))
			default:
				stepTitle = tc.Name
			}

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

			updateRepeatToolState(tc.Name, tc.Arguments, &subLastToolKey, &subSameToolCount)

			if !success {
				subFailStreak++
			} else {
				subFailStreak = 0
			}

			if reminder := formatRepeatToolReminder(tc.Name, subSameToolCount, subFailStreak); reminder != "" {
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

			messages = append(messages, llm.Message{
				Role:       "tool",
				ToolCallID: tc.ID,
				ToolName:   tc.Name,
				Content:    out,
			})
		}

		if sr.Executor != nil {
			visionItems := sr.Executor.DrainVisionImages()
			if len(visionItems) > 0 {
				var atts []llm.ImageAttachment
				var names []string
				for _, item := range visionItems {
					rawURI := item.DataURI
					mimeType := "image/jpeg"
					cleanData := rawURI
					if commaIdx := strings.Index(cleanData, ","); commaIdx != -1 && strings.HasPrefix(cleanData, "data:") {
						header := cleanData[5:commaIdx]
						if semiIdx := strings.Index(header, ";"); semiIdx != -1 {
							mimeType = header[:semiIdx]
						}
						cleanData = cleanData[commaIdx+1:]
					}
					atts = append(atts, llm.ImageAttachment{
						Name:     item.Name,
						MimeType: mimeType,
						Data:     cleanData,
					})
					names = append(names, item.Name)
				}
				messages = append(messages, llm.Message{
					Role:    "user",
					Content: fmt.Sprintf("Attached %d image(s) for Vision inspection (%s):", len(atts), strings.Join(names, ", ")),
					Images:  atts,
				})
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

// ListSubagentRuns returns all subagent runs, optionally filtered by conversation ID.
func (hm *HarnessManager) ListSubagentRuns(convID string) []map[string]any {
	hm.subagentsMu.RLock()
	defer hm.subagentsMu.RUnlock()

	res := make([]map[string]any, 0, len(hm.subagentRuns))
	for _, sr := range hm.subagentRuns {
		if convID != "" && sr.ConvID != convID {
			continue
		}
		res = append(res, serializeSubagentRun(sr))
	}
	return res
}

// GetSubagentRun looks up a single subagent run by ID.
func (hm *HarnessManager) GetSubagentRun(subID string) (map[string]any, bool) {
	hm.subagentsMu.RLock()
	defer hm.subagentsMu.RUnlock()

	for _, sr := range hm.subagentRuns {
		if sr.ID == subID {
			return serializeSubagentRun(sr), true
		}
	}
	return nil, false
}

// SendSubagentMessage sends a follow-up prompt to a running or completed subagent.
func (hm *HarnessManager) SendSubagentMessage(ctx context.Context, subID, message, modelOverride string) (map[string]any, error) {
	hm.subagentsMu.RLock()
	var target *SubagentRun
	for _, sr := range hm.subagentRuns {
		if sr.ID == subID {
			target = sr
			break
		}
	}
	hm.subagentsMu.RUnlock()

	if target == nil {
		return nil, fmt.Errorf("subagent run '%s' not found", subID)
	}

	target.mu.Lock()
	if modelOverride != "" && modelOverride != "inherit" {
		target.Model = modelOverride
		if hm.settings != nil {
			target.Provider = llm.DetectProvider(modelOverride, hm.settings.Provider)
		}
	}
	target.mu.Unlock()

	go hm.executeSubagentLoop(context.Background(), target, message, true)
	return serializeSubagentRun(target), nil
}

// AbortSubagentRun cancels an in-progress subagent run.
func (hm *HarnessManager) AbortSubagentRun(subID string) map[string]any {
	hm.subagentsMu.RLock()
	var target *SubagentRun
	for _, sr := range hm.subagentRuns {
		if sr.ID == subID {
			target = sr
			break
		}
	}
	hm.subagentsMu.RUnlock()

	if target == nil {
		return map[string]any{
			"status":  "error",
			"message": fmt.Sprintf("subagent run '%s' not found", subID),
		}
	}

	target.mu.Lock()
	if target.CancelFunc != nil {
		target.CancelFunc()
	}
	target.Status = "aborted"
	target.CurrentAction = "Aborted"
	if !target.startedTime.IsZero() {
		target.ElapsedSec = time.Since(target.startedTime).Seconds()
	}
	target.mu.Unlock()

	return map[string]any{
		"status":   "ok",
		"subagent": serializeSubagentRun(target),
	}
}
