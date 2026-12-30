package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unjess-daemon/internal/llm"
	"unjess-daemon/internal/modelreg"
	"unjess-daemon/internal/tools"
	"unjess-daemon/internal/workspace"
)

// CreateConversation creates a new conversation and prepends it to the list.
func (hm *HarnessManager) CreateConversation(title, workspacePath, mode string) map[string]any {
	isQuick := (workspacePath == "__quick__") || (strings.EqualFold(strings.TrimSpace(mode), "quick") && strings.TrimSpace(workspacePath) == "")
	if isQuick {
		// Use the shared lightweight quick-chat scratchpad instead of spawning a new project folder per chat
		if def, err := workspace.DefaultQuickWorkspace(); err == nil && def != "" {
			workspacePath = def
		} else {
			home, err := os.UserHomeDir()
			if err != nil {
				home = "."
			}
			wsDir := filepath.Join(home, ".unjess", "workspaces", "quick-chat")
			_ = os.MkdirAll(wsDir, 0755)
			absDir, _ := filepath.Abs(wsDir)
			workspacePath = absDir
		}
		// Do NOT call SelectWorkspace or AddWorkspace here to avoid polluting hm.state["workspaces"]
	} else if workspacePath != "" {
		_, _ = hm.AddWorkspace(workspacePath, "")
		workspacePath = hm.ActiveWorkspace()
	} else {
		workspacePath = hm.ActiveWorkspace()
	}

	if workspacePath == "" {
		if def, err := workspace.DefaultQuickWorkspace(); err == nil {
			workspacePath = def
		}
	}

	wsName := filepath.Base(workspacePath)
	if wsName == "" || wsName == "." {
		wsName = "workspace"
	}

	convID := "conv_" + generateID(8)
	convTitle := strings.TrimSpace(title)
	if convTitle == "" {
		if isQuick {
			convTitle = "Quick Chat"
		} else {
			convTitle = fmt.Sprintf("Session in %s", wsName)
		}
	}

	model := ""
	if hm.settings != nil {
		model = hm.settings.Model
	}

	convMode := "workspace"
	if isQuick {
		convMode = "quick"
	}

	conv := map[string]any{
		"id":         convID,
		"title":      convTitle,
		"workspace":  workspacePath,
		"model":      model,
		"mode":       convMode,
		"created_at": time.Now().Unix(),
		"updated_at": time.Now().Unix(),
		"turns":      make([]any, 0),
		"messages":   make([]any, 0),
	}

	hm.mu.Lock()
	defer hm.mu.Unlock()

	if isQuick {
		hm.state["active_workspace"] = workspacePath
	}

	convs, _ := hm.state["conversations"].([]any)
	hm.state["conversations"] = append([]any{conv}, convs...)
	hm.state["active_conversation_id"] = convID
	_ = hm.saveStateLocked()

	return map[string]any{
		"status":           "ok",
		"conversation":     conv,
		"active_workspace": hm.state["active_workspace"],
		"workspaces":       hm.state["workspaces"],
		"workspace_files":  workspace.ListWorkspaceFiles(workspacePath, 400),
	}
}

// DeleteConversation removes a conversation by ID, ensuring at least one remains.
func (hm *HarnessManager) DeleteConversation(convID string) map[string]any {
	hm.mu.Lock()
	convs, _ := hm.state["conversations"].([]any)
	newConvs := make([]any, 0, len(convs))
	for _, c := range convs {
		if cm, ok := c.(map[string]any); ok {
			if cm["id"] != convID {
				newConvs = append(newConvs, c)
			}
		}
	}

	if len(newConvs) == 0 {
		hm.state["conversations"] = make([]any, 0)
		hm.mu.Unlock()
		hm.CreateConversation("", "", "")
		hm.mu.Lock()
	} else {
		hm.state["conversations"] = newConvs
		if hm.state["active_conversation_id"] == convID {
			if firstConv, ok := newConvs[0].(map[string]any); ok {
				hm.state["active_conversation_id"] = firstConv["id"]
			}
		}
		_ = hm.saveStateLocked()
	}
	hm.mu.Unlock()

	hm.subagentsMu.Lock()
	filteredRuns := make([]*SubagentRun, 0, len(hm.subagentRuns))
	for _, sr := range hm.subagentRuns {
		if sr != nil && sr.ConvID != convID {
			filteredRuns = append(filteredRuns, sr)
		}
	}
	hm.subagentRuns = filteredRuns
	hm.subagentsMu.Unlock()

	hm.mu.RLock()
	defer hm.mu.RUnlock()

	return map[string]any{
		"status":                 "ok",
		"conversations":          hm.state["conversations"],
		"active_conversation_id": hm.state["active_conversation_id"],
	}
}

// DeleteConversations removes multiple conversations atomically, ensuring at least one remains.
func (hm *HarnessManager) DeleteConversations(convIDs []string) map[string]any {
	toDelete := make(map[string]bool, len(convIDs))
	for _, id := range convIDs {
		clean := strings.TrimSpace(id)
		if clean != "" {
			toDelete[clean] = true
		}
	}

	if len(toDelete) == 0 {
		hm.mu.RLock()
		defer hm.mu.RUnlock()
		return map[string]any{
			"status":                 "ok",
			"deleted_count":          0,
			"conversations":          hm.state["conversations"],
			"active_conversation_id": hm.state["active_conversation_id"],
		}
	}

	hm.mu.Lock()
	convs, _ := hm.state["conversations"].([]any)
	newConvs := make([]any, 0, len(convs))
	deletedCount := 0
	for _, c := range convs {
		if cm, ok := c.(map[string]any); ok {
			cid := fmt.Sprint(cm["id"])
			if toDelete[cid] {
				deletedCount++
				continue
			}
		}
		newConvs = append(newConvs, c)
	}

	if len(newConvs) == 0 {
		hm.state["conversations"] = make([]any, 0)
		hm.mu.Unlock()
		hm.CreateConversation("", "", "")
		hm.mu.Lock()
	} else {
		hm.state["conversations"] = newConvs
		activeID := fmt.Sprint(hm.state["active_conversation_id"])
		if toDelete[activeID] || strings.TrimSpace(activeID) == "" || activeID == "<nil>" {
			if firstConv, ok := newConvs[0].(map[string]any); ok {
				hm.state["active_conversation_id"] = firstConv["id"]
			}
		}
		_ = hm.saveStateLocked()
	}
	hm.mu.Unlock()

	hm.subagentsMu.Lock()
	filteredRuns := make([]*SubagentRun, 0, len(hm.subagentRuns))
	for _, sr := range hm.subagentRuns {
		if sr != nil && !toDelete[sr.ConvID] {
			filteredRuns = append(filteredRuns, sr)
		}
	}
	hm.subagentRuns = filteredRuns
	hm.subagentsMu.Unlock()

	hm.mu.RLock()
	defer hm.mu.RUnlock()

	return map[string]any{
		"status":                 "ok",
		"deleted_count":          deletedCount,
		"conversations":          hm.state["conversations"],
		"active_conversation_id": hm.state["active_conversation_id"],
	}
}

// ClearConversation empties the turns and messages of a conversation.
func (hm *HarnessManager) ClearConversation(convID string) map[string]any {
	hm.mu.Lock()
	convs, _ := hm.state["conversations"].([]any)
	for _, c := range convs {
		if cm, ok := c.(map[string]any); ok {
			if cm["id"] == convID {
				cm["turns"] = make([]any, 0)
				cm["messages"] = make([]any, 0)
				delete(cm, "compacted_summary")
				delete(cm, "compacted_up_to")
				delete(cm, "compacted_at")
				cm["updated_at"] = time.Now().Unix()
				break
			}
		}
	}
	_ = hm.saveStateLocked()
	hm.mu.Unlock()

	hm.subagentsMu.Lock()
	filteredRuns := make([]*SubagentRun, 0, len(hm.subagentRuns))
	for _, sr := range hm.subagentRuns {
		if sr != nil && sr.ConvID != convID {
			filteredRuns = append(filteredRuns, sr)
		}
	}
	hm.subagentRuns = filteredRuns
	hm.subagentsMu.Unlock()

	return map[string]any{"status": "ok"}
}

// RenameConversation updates the title of a conversation.
func (hm *HarnessManager) RenameConversation(convID, newTitle string) map[string]any {
	hm.mu.Lock()
	defer hm.mu.Unlock()

	trimmed := strings.TrimSpace(newTitle)
	if trimmed == "" {
		trimmed = "Untitled Session"
	}

	convs, _ := hm.state["conversations"].([]any)
	var updatedConv map[string]any
	for _, c := range convs {
		if cm, ok := c.(map[string]any); ok {
			if cm["id"] == convID {
				cm["title"] = trimmed
				cm["updated_at"] = time.Now().Unix()
				updatedConv = cm
				break
			}
		}
	}
	_ = hm.saveStateLocked()

	return map[string]any{
		"status":        "ok",
		"conversation":  updatedConv,
		"conversations": convs,
	}
}

// CompactConversation summarizes old turns into conv["compacted_summary"] and advances conv["compacted_up_to"]
// using real LLM summarization (with deterministic fallback only when LLM is unavailable/fails),
// returning a shallow copy of the conversation enriched with status, before_tokens, after_tokens, compaction_mode, and summary_len.
func (hm *HarnessManager) CompactConversation(convID string) (map[string]any, error) {
	hm.mu.RLock()
	if strings.TrimSpace(convID) == "" {
		convID, _ = hm.state["active_conversation_id"].(string)
	}
	targetConv := hm.findConversationLocked(convID)
	if targetConv == nil {
		hm.mu.RUnlock()
		return nil, fmt.Errorf("conversation '%s' not found", convID)
	}
	turns, _ := targetConv["turns"].([]any)
	if len(turns) == 0 {
		out := make(map[string]any, len(targetConv)+5)
		for k, v := range targetConv {
			out[k] = v
		}
		tok := estimateConversationUncompactedTokens(targetConv)
		out["status"] = "ok"
		out["before_tokens"] = tok
		out["after_tokens"] = tok
		out["compaction_mode"] = "noop"
		out["summary_len"] = 0
		hm.mu.RUnlock()
		return out, nil
	}

	compactedUpTo := 0
	switch v := targetConv["compacted_up_to"].(type) {
	case int:
		compactedUpTo = v
	case int64:
		compactedUpTo = int(v)
	case float64:
		compactedUpTo = int(v)
	}
	if compactedUpTo < 0 || compactedUpTo > len(turns) {
		compactedUpTo = 0
	}
	beforeTokens := estimateConversationUncompactedTokens(targetConv)

	cutoff := len(turns) - 2
	if cutoff < 0 {
		cutoff = 0
	}
	remainingBytes := 0
	for i := cutoff; i < len(turns); i++ {
		if b, err := json.Marshal(turns[i]); err == nil {
			remainingBytes += len(b)
		}
	}
	if remainingBytes > 32*1024 || cutoff <= compactedUpTo {
		maxCutoff := len(turns)
		if lastTm, ok := turns[len(turns)-1].(map[string]any); ok {
			if role, _ := lastTm["role"].(string); role == "user" && maxCutoff > 1 {
				maxCutoff = len(turns) - 1
			}
		}
		if maxCutoff > cutoff {
			cutoff = maxCutoff
		}
	}
	if cutoff <= compactedUpTo {
		out := make(map[string]any, len(targetConv)+5)
		for k, v := range targetConv {
			out[k] = v
		}
		out["status"] = "ok"
		out["before_tokens"] = beforeTokens
		out["after_tokens"] = beforeTokens
		out["compaction_mode"] = "noop"
		out["summary_len"] = 0
		hm.mu.RUnlock()
		return out, nil
	}

	oldTurns := make([]any, cutoff-compactedUpTo)
	copy(oldTurns, turns[compactedUpTo:cutoff])
	prevSummary, _ := targetConv["compacted_summary"].(string)
	wsPath := fmt.Sprint(targetConv["workspace"])
	if wsPath == "<nil>" {
		wsPath = ""
	}
	cModel := strings.TrimSpace(fmt.Sprint(targetConv["model"]))
	if cModel == "" || cModel == "<nil>" {
		if hm.settings != nil {
			cModel = strings.TrimSpace(hm.settings.Model)
		}
	}
	if cModel == "" {
		cModel = modelreg.DefaultModel
	}
	cProvider := ""
	cEffort := "high"
	ollamaURL := ""
	ollamaAPIURL := ""
	var baseURLs map[string]string
	if hm.settings != nil {
		cProvider = hm.settings.Provider
		if strings.TrimSpace(hm.settings.ReasoningEffort) != "" {
			cEffort = hm.settings.ReasoningEffort
		}
		ollamaURL = hm.settings.OllamaBaseURL
		ollamaAPIURL = hm.settings.OllamaAPIBaseURL
		baseURLs = map[string]string{
			"ollama":     hm.settings.OllamaBaseURL,
			"ollama-api": hm.settings.OllamaAPIBaseURL,
			"llamacpp":   hm.settings.LlamaCppBaseURL,
			"lmstudio":   hm.settings.LMStudioBaseURL,
			"kimi":       hm.settings.KimiBaseURL,
			"qwen":       hm.settings.QwenBaseURL,
		}
	}
	hm.mu.RUnlock()

	cProvider = modelreg.DetectProvider(cModel, cProvider)
	apiKeys := hm.getAPIKeysSnapshot()

	// Build rich deterministic transcript & structured fallback (also fed to the LLM summarizer).
	deterministicBody := buildDeterministicConversationSummary(oldTurns, prevSummary)
	summaryBody := deterministicBody
	compactionMode := "fallback_deterministic"

	// Attempt real LLM summarization OUTSIDE hm.mu when either local provider or a cloud API key is configured.
	canCallLLM := modelreg.IsLocalProvider(cProvider) || strings.TrimSpace(apiKeys[strings.ToLower(cProvider)]) != ""
	if canCallLLM {
		convPrompt := buildConversationCompactionTranscript(oldTurns, prevSummary)
		opts := llm.ChatOptions{
			Model:            cModel,
			Provider:         cProvider,
			SystemPrompt:     "You are a precision context-compaction assistant for an autonomous software engineering harness. Summarize the provided conversation history into a lossless structured <summary> checkpoint with all 9 sections. Preserve verbatim goals, negative constraints, exact file paths/line ranges, failing errors/traces, commands/tests, pending tasks, and next step. Do not call any tools.",
			Messages:         []llm.Message{{Role: "user", Content: convPrompt + "\n\n" + eightSectionCompactionPrompt}},
			ToolChoice:       "none",
			MaxTokens:        minWarmCompactionMaxTokens,
			ReasoningEffort:  llm.ResolveProviderEffort(cEffort, cModel, cProvider),
			TimeoutSec:       warmCompactionTimeout.Seconds(),
			PromptCacheKey:   buildPromptCacheKey(convID),
			OllamaBaseURL:    ollamaURL,
			OllamaAPIBaseURL: ollamaAPIURL,
			APIKeys:          apiKeys,
			BaseURLs:         baseURLs,
		}
		if modelreg.IsLocalProvider(cProvider) {
			opts.KeepAlive = "15m"
		}
		llmCtx, cancel := context.WithTimeout(context.Background(), warmCompactionTimeout)
		res, err := llm.ChatStream(llmCtx, opts, llm.StreamCallbacks{})
		cancel()
		if res != nil && (res.InputTokens > 0 || res.OutputTokens > 0 || res.CacheReadTokens > 0 || res.CacheWriteTokens > 0) {
			cost, saved, _, _ := EstimateModelCostWithCacheUSD(cModel, cProvider, res.InputTokens, res.OutputTokens, res.CacheReadTokens, res.CacheWriteTokens)
			hm.RecordUsage(UsageRecord{
				ID:               "use_cmp_" + generateID(8),
				Timestamp:        time.Now().Unix(),
				ConvID:           convID,
				Workspace:        wsPath,
				Model:            cModel,
				Provider:         cProvider,
				InputTokens:      res.InputTokens,
				OutputTokens:     res.OutputTokens,
				CacheReadTokens:  res.CacheReadTokens,
				CacheWriteTokens: res.CacheWriteTokens,
				TotalTokens:      res.InputTokens + res.OutputTokens,
				CostUSD:          cost,
				CacheSavedUSD:    saved,
			})
		}
		if err != nil {
			log.Printf("[compact] LLM conversation compaction failed (%s/%s), using deterministic fallback: %v", cProvider, cModel, err)
		} else if res != nil {
			cand := extractSummaryBlock(res.Content)
			if len(cand) > 40 {
				summaryBody = cand
				compactionMode = "llm"
			} else {
				log.Printf("[compact] LLM conversation compaction returned short summary (%d chars), using deterministic fallback", len(cand))
			}
		}
	}

	summaryText := "[Compacted Session Summary]\n\n" + summaryBody

	hm.mu.Lock()
	defer hm.mu.Unlock()
	targetConv = hm.findConversationLocked(convID)
	if targetConv == nil {
		return nil, fmt.Errorf("conversation '%s' not found", convID)
	}
	curTurns, _ := targetConv["turns"].([]any)
	if cutoff > len(curTurns) {
		cutoff = len(curTurns)
	}

	targetConv["compacted_summary"] = summaryText
	targetConv["compacted_up_to"] = cutoff
	targetConv["compacted_at"] = time.Now().Unix()
	targetConv["compacted_mode"] = compactionMode
	targetConv["updated_at"] = time.Now().Unix()

	if msgs, ok := targetConv["messages"].([]any); ok && len(msgs) > 4 {
		recentMsgs := msgs[len(msgs)-4:]
		summaryMsg := map[string]any{
			"role":    "system",
			"content": "[Compacted Session Summary]\n" + summaryBody,
		}
		newMsgs := make([]any, 0, len(recentMsgs)+1)
		newMsgs = append(newMsgs, summaryMsg)
		newMsgs = append(newMsgs, recentMsgs...)
		targetConv["messages"] = newMsgs
	}

	afterTokens := estimateConversationUncompactedTokens(targetConv)
	_ = hm.saveStateLocked()

	out := make(map[string]any, len(targetConv)+5)
	for k, v := range targetConv {
		out[k] = v
	}
	out["status"] = "ok"
	out["before_tokens"] = beforeTokens
	out["after_tokens"] = afterTokens
	out["compaction_mode"] = compactionMode
	out["summary_len"] = len(summaryText)
	return out, nil
}

func buildConversationCompactionTranscript(oldTurns []any, prevSummary string) string {
	var sb strings.Builder
	if strings.TrimSpace(prevSummary) != "" {
		sb.WriteString("[Previous Compacted Summary]\n")
		sb.WriteString(truncateStr(prevSummary, 8000))
		sb.WriteString("\n\n")
	}
	sb.WriteString("[Turns to Compact]\n")
	for i, t := range oldTurns {
		tm, ok := t.(map[string]any)
		if !ok {
			continue
		}
		role, _ := tm["role"].(string)
		text, _ := tm["text"].(string)
		ts, _ := tm["timestamp"].(string)
		sb.WriteString(fmt.Sprintf("\n--- Turn %d (%s @ %s) ---\n", i+1, role, ts))
		if strings.TrimSpace(text) != "" {
			sb.WriteString(truncateStr(text, 3000) + "\n")
		}
		if tcs, ok := tm["toolCalls"].([]any); ok && len(tcs) > 0 {
			for _, item := range tcs {
				if m, ok := item.(map[string]any); ok {
					argsMap, _ := m["arguments"].(map[string]any)
					resStr := truncateStr(fmt.Sprint(m["result"]), 320)
					sb.WriteString(fmt.Sprintf("  tool %s(%s) [%s]: %s\n", fmt.Sprint(m["name"]), extractFilePathArg(argsMap), fmt.Sprint(m["status"]), resStr))
				}
			}
		} else if tcsLegacy, ok := tm["tool_calls"].([]any); ok && len(tcsLegacy) > 0 {
			for _, item := range tcsLegacy {
				if m, ok := item.(map[string]any); ok {
					argsMap, _ := m["arguments"].(map[string]any)
					resStr := truncateStr(fmt.Sprint(m["result"]), 320)
					sb.WriteString(fmt.Sprintf("  tool %s(%s) [%s]: %s\n", fmt.Sprint(m["name"]), extractFilePathArg(argsMap), fmt.Sprint(m["status"]), resStr))
				}
			}
		}
	}
	raw := sb.String()
	if len(raw) > 120000 {
		raw = raw[:60000] + "\n... [middle turns omitted for compaction request] ...\n" + raw[len(raw)-55000:]
	}
	return raw
}

func buildDeterministicConversationSummary(oldTurns []any, prevSummary string) string {
	var (
		primaryIntent string
		userRequests  []string
		techConcepts  []string
		conceptsSeen  = make(map[string]bool)
		filesModified []string
		filesSeen     = make(map[string]bool)
		cmdsRun       []string
		errorsAndFix  []string
		pendingTodos  []string
		agentNotes    []string
		constraints   []string
		consSeen      = make(map[string]bool)
	)
	if strings.TrimSpace(prevSummary) != "" {
		for _, line := range strings.Split(prevSummary, "\n") {
			trimmedLine := strings.TrimSpace(line)
			if strings.HasPrefix(trimmedLine, "- `") && strings.Contains(trimmedLine, "` (") {
				if !filesSeen[trimmedLine] {
					filesSeen[trimmedLine] = true
					filesModified = append(filesModified, trimmedLine)
				}
			}
		}
	}
	for _, t := range oldTurns {
		tm, ok := t.(map[string]any)
		if !ok {
			continue
		}
		role, _ := tm["role"].(string)
		text, _ := tm["text"].(string)
		ts, _ := tm["timestamp"].(string)
		if ts == "" {
			ts = "past"
		}
		if m, _ := tm["model"].(string); m != "" && !conceptsSeen["model:"+m] {
			conceptsSeen["model:"+m] = true
			techConcepts = append(techConcepts, fmt.Sprintf("- Active Model: `%s`", m))
		}
		if mode, _ := tm["agent_mode"].(string); mode != "" && !conceptsSeen["mode:"+mode] {
			conceptsSeen["mode:"+mode] = true
			techConcepts = append(techConcepts, fmt.Sprintf("- Execution Mode: `%s`", mode))
		}
		if role == "user" {
			clean := strings.TrimSpace(text)
			for _, line := range strings.Split(clean, "\n") {
				low := strings.ToLower(strings.TrimSpace(line))
				if strings.Contains(low, "do not ") || strings.Contains(low, "never ") || strings.Contains(low, "must not ") || strings.Contains(low, "don't ") {
					tl := truncateStr(strings.TrimSpace(line), 220)
					if tl != "" && !consSeen[tl] {
						consSeen[tl] = true
						constraints = append(constraints, "- "+tl)
					}
				}
			}
			isGenericPrompt := clean == "" ||
				strings.EqualFold(clean, "Please analyze the attached file(s)/image(s).") ||
				strings.HasPrefix(clean, "[Compacted Session Summary]")
			if !isGenericPrompt && (primaryIntent == "" || (len(primaryIntent) < 24 && len(clean) > len(primaryIntent))) {
				primaryIntent = clean
				if len(primaryIntent) > 600 {
					primaryIntent = primaryIntent[:600] + "..."
				}
			}
			if len(clean) > 1200 {
				clean = clean[:1200] + "..."
			}
			if clean != "" {
				userRequests = append(userRequests, fmt.Sprintf("- (%s) %s", ts, clean))
			}
		} else {
			clean := strings.TrimSpace(text)
			if strings.HasPrefix(clean, "[Compacted Session Summary]") {
				for _, line := range strings.Split(clean, "\n") {
					trimmedLine := strings.TrimSpace(line)
					if strings.HasPrefix(trimmedLine, "- `") && strings.Contains(trimmedLine, "` (") {
						if !filesSeen[trimmedLine] {
							filesSeen[trimmedLine] = true
							filesModified = append(filesModified, trimmedLine)
						}
					}
				}
			} else {
				if len(clean) > 800 {
					clean = clean[:800] + "..."
				}
				if clean != "" {
					agentNotes = append(agentNotes, fmt.Sprintf("- (%s) %s", ts, clean))
				}
			}
		}
		recordFileEntry := func(p, act string) {
			p = strings.TrimSpace(p)
			if p == "" || p == "<nil>" {
				return
			}
			key := p + ":" + act
			if !filesSeen[key] {
				filesSeen[key] = true
				filesModified = append(filesModified, fmt.Sprintf("- `%s` (%s)", p, act))
			}
		}
		if diffs, ok := tm["diffs"].([]any); ok {
			for _, d := range diffs {
				if dm, ok := d.(map[string]any); ok {
					recordFileEntry(fmt.Sprint(dm["path"]), fmt.Sprint(dm["action"]))
				}
			}
		} else if diffsTyped, ok := tm["diffs"].([]tools.FileDiff); ok {
			for _, d := range diffsTyped {
				recordFileEntry(d.Path, d.Action)
			}
		}
		if fcList, ok := tm["filesCreated"].([]any); ok {
			for _, f := range fcList {
				if fm, ok := f.(map[string]any); ok {
					recordFileEntry(fmt.Sprint(fm["path"]), fmt.Sprint(fm["action"]))
				}
			}
		} else if fcMaps, ok := tm["filesCreated"].([]map[string]any); ok {
			for _, fm := range fcMaps {
				recordFileEntry(fmt.Sprint(fm["path"]), fmt.Sprint(fm["action"]))
			}
		} else if fcTyped, ok := tm["filesCreated"].([]tools.FileTouch); ok {
			for _, ft := range fcTyped {
				recordFileEntry(ft.Path, ft.Action)
			}
		}

		var normalizedTCs []map[string]any
		if tcs, ok := tm["toolCalls"].([]any); ok {
			for _, item := range tcs {
				if m, ok := item.(map[string]any); ok {
					normalizedTCs = append(normalizedTCs, m)
				}
			}
		} else if tcsTyped, ok := tm["toolCalls"].([]tools.ToolCallRecord); ok {
			for _, tc := range tcsTyped {
				normalizedTCs = append(normalizedTCs, map[string]any{
					"name":      tc.Name,
					"status":    tc.Status,
					"result":    tc.Result,
					"arguments": tc.Arguments,
				})
			}
		} else if tcs, ok := tm["tool_calls"].([]any); ok {
			for _, item := range tcs {
				if m, ok := item.(map[string]any); ok {
					normalizedTCs = append(normalizedTCs, m)
				}
			}
		}
		for _, tcMap := range normalizedTCs {
			name, _ := tcMap["name"].(string)
			status, _ := tcMap["status"].(string)
			resStr, _ := tcMap["result"].(string)
			argsMap, _ := tcMap["arguments"].(map[string]any)
			switch name {
			case "read_file", "edit_file", "write_file", "ast_edit_symbol", "ast_rename_symbol":
				if p := extractFilePathArg(argsMap); p != "" && !filesSeen[p+":"+name] {
					filesSeen[p+":"+name] = true
					filesModified = append(filesModified, fmt.Sprintf("- `%s` (via `%s`)", p, name))
					ext := strings.ToLower(filepath.Ext(p))
					if ext != "" && !conceptsSeen["ext:"+ext] {
						conceptsSeen["ext:"+ext] = true
						techConcepts = append(techConcepts, fmt.Sprintf("- File/Language type: `%s`", ext))
					}
				}
			case "run_command":
				if cmd, _ := argsMap["command"].(string); cmd != "" {
					if len(cmd) > 160 {
						cmd = cmd[:160] + "..."
					}
					cmdsRun = append(cmdsRun, fmt.Sprintf("- `%s` [%s]", cmd, status))
				}
			case "todo_write":
				if rawTodos, ok := argsMap["todos"].([]any); ok {
					pendingTodos = nil
					for _, item := range rawTodos {
						if im, ok := item.(map[string]any); ok {
							c := strings.TrimSpace(fmt.Sprint(im["content"]))
							st := strings.TrimSpace(fmt.Sprint(im["status"]))
							if c != "" {
								pendingTodos = append(pendingTodos, fmt.Sprintf("- [%s] %s", st, c))
							}
						}
					}
				}
			}
			if status == "error" || strings.HasPrefix(resStr, "Error") {
				errSnippet := strings.TrimSpace(resStr)
				if len(errSnippet) > 240 {
					errSnippet = errSnippet[:240] + "..."
				}
				errorsAndFix = append(errorsAndFix, fmt.Sprintf("- `%s`: %s", name, errSnippet))
			}
		}
	}

	var summaryBuilder strings.Builder
	summaryBuilder.WriteString("<summary>\n")
	summaryBuilder.WriteString("### 1. Primary Request and Intent\n")
	if primaryIntent != "" {
		summaryBuilder.WriteString("- " + primaryIntent + "\n\n")
	} else {
		summaryBuilder.WriteString("- Continue autonomous engineering session in workspace.\n\n")
	}

	summaryBuilder.WriteString("### 2. Key Technical Concepts\n")
	if len(techConcepts) > 0 {
		summaryBuilder.WriteString(strings.Join(techConcepts, "\n") + "\n\n")
	} else {
		summaryBuilder.WriteString("- Unjess autonomous workspace session\n\n")
	}

	summaryBuilder.WriteString("### 3. Files and Code Sections Examined or Modified\n")
	if len(filesModified) > 0 {
		summaryBuilder.WriteString(strings.Join(filesModified, "\n") + "\n\n")
	} else {
		summaryBuilder.WriteString("- (No files examined or modified yet)\n\n")
	}

	summaryBuilder.WriteString("### 4. Errors and Fixes\n")
	if len(errorsAndFix) > 0 {
		if len(errorsAndFix) > 10 {
			errorsAndFix = errorsAndFix[len(errorsAndFix)-10:]
		}
		summaryBuilder.WriteString(strings.Join(errorsAndFix, "\n") + "\n\n")
	} else {
		summaryBuilder.WriteString("- None\n\n")
	}

	summaryBuilder.WriteString("### 5. Problem Solving & Verifications Executed\n")
	if len(cmdsRun) > 0 {
		if len(cmdsRun) > 20 {
			cmdsRun = cmdsRun[len(cmdsRun)-20:]
		}
		summaryBuilder.WriteString(strings.Join(cmdsRun, "\n") + "\n\n")
	} else {
		summaryBuilder.WriteString("- (No shell commands executed in compacted turns)\n\n")
	}

	summaryBuilder.WriteString("### 6. All User Messages\n")
	if len(userRequests) > 0 {
		summaryBuilder.WriteString(strings.Join(userRequests, "\n") + "\n\n")
	} else {
		summaryBuilder.WriteString("- (No prior user messages recorded)\n\n")
	}

	summaryBuilder.WriteString("### 7. Pending Tasks\n")
	if len(pendingTodos) > 0 {
		summaryBuilder.WriteString(strings.Join(pendingTodos, "\n") + "\n\n")
	} else {
		summaryBuilder.WriteString("- Refer to recent turns for remaining items.\n\n")
	}

	summaryBuilder.WriteString("### 8. Current Work & Next Step\n")
	if len(agentNotes) > 0 {
		if len(agentNotes) > 8 {
			agentNotes = agentNotes[len(agentNotes)-8:]
		}
		summaryBuilder.WriteString(strings.Join(agentNotes, "\n") + "\n\n")
	} else {
		summaryBuilder.WriteString("- Continue from preserved recent turns.\n\n")
	}

	summaryBuilder.WriteString("### 9. Active Constraints & Scratch Paths\n")
	if len(constraints) > 0 {
		summaryBuilder.WriteString(strings.Join(constraints, "\n") + "\n")
	} else {
		summaryBuilder.WriteString("- Preserve existing workspace constraints and verify edits before concluding.\n")
	}
	summaryBuilder.WriteString("</summary>\n")
	return summaryBuilder.String()
}

// UndoToTurn reverts file modifications made during turns from the target turn up to the latest turn,
// and truncates the conversation turn history to before the undone turn.
func (hm *HarnessManager) UndoToTurn(convID string, turnID string, turnIndex int) (map[string]any, error) {
	hm.mu.Lock()
	defer hm.mu.Unlock()

	targetConvID := convID
	if targetConvID == "" {
		targetConvID = fmt.Sprint(hm.state["active_conversation_id"])
	}

	convs, _ := hm.state["conversations"].([]any)
	var conv map[string]any
	for _, c := range convs {
		if cm, ok := c.(map[string]any); ok {
			if cm["id"] == targetConvID {
				conv = cm
				break
			}
		}
	}
	if conv == nil {
		return nil, fmt.Errorf("conversation not found")
	}

	turns, _ := conv["turns"].([]any)
	if len(turns) == 0 {
		return nil, fmt.Errorf("conversation has no turns to undo")
	}

	targetIdx := -1
	if turnID != "" {
		for i, t := range turns {
			if tm, ok := t.(map[string]any); ok {
				if fmt.Sprint(tm["id"]) == turnID {
					targetIdx = i
					break
				}
			}
		}
	}
	if targetIdx == -1 && turnIndex >= 0 && turnIndex < len(turns) {
		targetIdx = turnIndex
	}
	if targetIdx == -1 {
		return nil, fmt.Errorf("target turn not found")
	}

	targetRole := ""
	if tm, ok := turns[targetIdx].(map[string]any); ok {
		targetRole = fmt.Sprint(tm["role"])
	}

	cutoffIdx := targetIdx
	if (targetRole == "assistant" || targetRole == "agent") && targetIdx > 0 {
		if prevTm, ok := turns[targetIdx-1].(map[string]any); ok {
			if fmt.Sprint(prevTm["role"]) == "user" {
				cutoffIdx = targetIdx - 1
			}
		}
	}

	wsPath := fmt.Sprint(conv["workspace"])
	if wsPath == "" || wsPath == "<nil>" {
		wsPath = hm.ActiveWorkspace()
	}
	if wsPath == "" {
		wsPath = "."
	}
	if abs, err := filepath.Abs(wsPath); err == nil {
		wsPath = abs
	}

	var restoredFiles []string
	var deletedFiles []string
	restoredSet := make(map[string]bool)
	deletedSet := make(map[string]bool)

	// Walk backwards from the most recent turn down to cutoffIdx
	for i := len(turns) - 1; i >= cutoffIdx; i-- {
		tm, ok := turns[i].(map[string]any)
		if !ok {
			continue
		}

		type snapItem struct {
			path          string
			existedBefore bool
			beforeContent string
		}
		var snaps []snapItem

		if rawSnaps, ok := tm["snapshots"].([]tools.FileSnapshot); ok {
			for _, s := range rawSnaps {
				snaps = append(snaps, snapItem{
					path:          s.Path,
					existedBefore: s.ExistedBefore,
					beforeContent: s.BeforeContent,
				})
			}
		} else if rawAny, ok := tm["snapshots"].([]any); ok {
			for _, item := range rawAny {
				if sm, ok := item.(map[string]any); ok {
					p := fmt.Sprint(sm["path"])
					eb, _ := sm["existed_before"].(bool)
					bc, _ := sm["before_content"].(string)
					snaps = append(snaps, snapItem{
						path:          p,
						existedBefore: eb,
						beforeContent: bc,
					})
				}
			}
		}

		if len(snaps) > 0 {
			// Iterate snapshots in reverse order within the turn
			for sIdx := len(snaps) - 1; sIdx >= 0; sIdx-- {
				snap := snaps[sIdx]
				if strings.TrimSpace(snap.path) == "" {
					continue
				}
				safePath, err := workspace.ResolveSafePath(wsPath, snap.path)
				if err != nil {
					continue
				}
				cleanRel := filepath.ToSlash(snap.path)

				if snap.existedBefore {
					if err := os.MkdirAll(filepath.Dir(safePath), 0755); err == nil {
						if err := os.WriteFile(safePath, []byte(snap.beforeContent), 0644); err == nil {
							delete(deletedSet, cleanRel)
							if !restoredSet[cleanRel] {
								restoredSet[cleanRel] = true
								restoredFiles = append(restoredFiles, cleanRel)
							}
						}
					}
				} else {
					_ = os.Remove(safePath)
					delete(restoredSet, cleanRel)
					if !deletedSet[cleanRel] {
						deletedSet[cleanRel] = true
						deletedFiles = append(deletedFiles, cleanRel)
					}
				}
			}
		} else {
			// Fallback: check files_touched, filesCreated, files_created for created files
			checkLists := []any{tm["files_touched"], tm["filesCreated"], tm["files_created"]}
			for _, cl := range checkLists {
				if ftList, ok := cl.([]tools.FileTouch); ok {
					for _, ft := range ftList {
						if ft.Action == "created" {
							if safePath, err := workspace.ResolveSafePath(wsPath, ft.Path); err == nil {
								_ = os.Remove(safePath)
								cleanRel := filepath.ToSlash(ft.Path)
								if !deletedSet[cleanRel] {
									deletedSet[cleanRel] = true
									deletedFiles = append(deletedFiles, cleanRel)
								}
							}
						}
					}
				} else if anyList, ok := cl.([]any); ok {
					for _, item := range anyList {
						if fm, ok := item.(map[string]any); ok {
							act := fmt.Sprint(fm["action"])
							p := fmt.Sprint(fm["path"])
							if act == "created" && p != "" {
								if safePath, err := workspace.ResolveSafePath(wsPath, p); err == nil {
									_ = os.Remove(safePath)
									cleanRel := filepath.ToSlash(p)
									if !deletedSet[cleanRel] {
										deletedSet[cleanRel] = true
										deletedFiles = append(deletedFiles, cleanRel)
									}
								}
							}
						}
					}
				}
			}
		}
	}

	var finalRestored []string
	for _, p := range restoredFiles {
		if restoredSet[p] {
			finalRestored = append(finalRestored, p)
		}
	}
	var finalDeleted []string
	for _, p := range deletedFiles {
		if deletedSet[p] {
			finalDeleted = append(finalDeleted, p)
		}
	}

	turnsRemoved := len(turns) - cutoffIdx
	conv["turns"] = turns[:cutoffIdx]
	compactedUpTo := 0
	switch v := conv["compacted_up_to"].(type) {
	case int:
		compactedUpTo = v
	case int64:
		compactedUpTo = int(v)
	case float64:
		compactedUpTo = int(v)
	}
	if compactedUpTo > cutoffIdx {
		delete(conv, "compacted_summary")
		delete(conv, "compacted_up_to")
		delete(conv, "compacted_at")
	}

	var newMsgs []any
	for _, t := range turns[:cutoffIdx] {
		if tm, ok := t.(map[string]any); ok {
			role := fmt.Sprint(tm["role"])
			text := fmt.Sprint(tm["text"])
			if role == "agent" {
				role = "assistant"
			}
			if (role == "user" || role == "assistant") && text != "" && text != "<nil>" {
				newMsgs = append(newMsgs, map[string]any{"role": role, "content": text})
			}
		}
	}
	conv["messages"] = newMsgs
	conv["updated_at"] = time.Now().Unix()

	_ = hm.saveStateLocked()

	return map[string]any{
		"status":          "ok",
		"conversation":    conv,
		"restored_files":  finalRestored,
		"deleted_files":   finalDeleted,
		"turns_removed":   turnsRemoved,
		"workspace_files": workspace.ListWorkspaceFiles(wsPath, 400),
		"git_info":        workspace.GetGitInfo(wsPath),
	}, nil
}

// findConversationLocked returns the conversation map with the matching ID while hm.mu is held.
func (hm *HarnessManager) findConversationLocked(convID string) map[string]any {
	convs, _ := hm.state["conversations"].([]any)
	for _, c := range convs {
		if cm, ok := c.(map[string]any); ok && cm["id"] == convID {
			return cm
		}
	}
	return nil
}
