package agent

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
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
// so the LLM context stays lean while ALL original turns remain intact and visible in conv["turns"].
func (hm *HarnessManager) CompactConversation(convID string) (map[string]any, error) {
	hm.mu.Lock()
	defer hm.mu.Unlock()

	if strings.TrimSpace(convID) == "" {
		convID, _ = hm.state["active_conversation_id"].(string)
	}

	var targetConv map[string]any
	convs, _ := hm.state["conversations"].([]any)
	for _, c := range convs {
		if cm, ok := c.(map[string]any); ok && cm["id"] == convID {
			targetConv = cm
			break
		}
	}

	if targetConv == nil {
		return nil, fmt.Errorf("conversation '%s' not found", convID)
	}

	turns, _ := targetConv["turns"].([]any)
	if len(turns) == 0 {
		return targetConv, nil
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

	// Default: keep the latest 2 turns verbatim so recent dialogue stays crisp.
	// However, if those recent turns contain a giant tool-heavy turn (> 32 KB) or
	// the user explicitly clicks Compact when <= 2 turns remain uncompacted, advance
	// cutoff past completed heavy turns so Compact actually frees context space.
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
		// Compact all completed turns (leave a trailing user prompt uncompacted if it's currently running).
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
		return targetConv, nil
	}

	oldTurns := turns[compactedUpTo:cutoff]
	prevSummary, _ := targetConv["compacted_summary"].(string)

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
	)
	// Preserve prior compacted files & intent across multi-compaction cycles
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
				// Preserve prior compacted files & requests so multi-compaction never suffers amnesia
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
		if tcs, ok := tm["tool_calls"].([]any); ok {
			for _, item := range tcs {
				if m, ok := item.(map[string]any); ok {
					normalizedTCs = append(normalizedTCs, m)
				}
			}
		} else if tcs, ok := tm["toolCalls"].([]any); ok {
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
		}
		for _, tcMap := range normalizedTCs {
			name, _ := tcMap["name"].(string)
			status, _ := tcMap["status"].(string)
			resStr, _ := tcMap["result"].(string)
			argsMap, _ := tcMap["arguments"].(map[string]any)
			switch name {
			case "read_file", "edit_file", "write_file":
				if p, _ := argsMap["path"].(string); p != "" && !filesSeen[p+":"+name] {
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
		summaryBuilder.WriteString(strings.Join(agentNotes, "\n") + "\n")
	} else {
		summaryBuilder.WriteString("- Continue from preserved recent turns.\n")
	}
	summaryBuilder.WriteString("</summary>\n")

	summaryText := "[Compacted Session Summary]\n\n" + summaryBuilder.String()

	// Preserve ALL visible turns in targetConv["turns"] so long conversations are NEVER deleted from the UI.
	// Store the compacted LLM context checkpoint separately so buildConversationHistoryMessages stays lean.
	targetConv["compacted_summary"] = summaryText
	targetConv["compacted_up_to"] = cutoff
	targetConv["compacted_at"] = time.Now().Unix()
	targetConv["updated_at"] = time.Now().Unix()

	// Also compact messages history if present
	if msgs, ok := targetConv["messages"].([]any); ok && len(msgs) > 4 {
		recentMsgs := msgs[len(msgs)-4:]
		summaryMsg := map[string]any{
			"role":    "system",
			"content": "[Compacted Session Summary]\n" + summaryBuilder.String(),
		}
		newMsgs := make([]any, 0, len(recentMsgs)+1)
		newMsgs = append(newMsgs, summaryMsg)
		newMsgs = append(newMsgs, recentMsgs...)
		targetConv["messages"] = newMsgs
	}

	_ = hm.saveStateLocked()
	return targetConv, nil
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
