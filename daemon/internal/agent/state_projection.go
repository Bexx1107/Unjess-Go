package agent

import (
	"fmt"
	"path/filepath"
	"strings"
	"unjess-daemon/internal/mcp"
	"unjess-daemon/internal/skills"
	"unjess-daemon/internal/tools"
	"unjess-daemon/internal/workspace"
)

// normalizeWorkspaceKey canonicalizes workspace paths across Windows/POSIX separators.
func normalizeWorkspaceKey(ws string) string {
	clean := strings.TrimSpace(ws)
	if clean == "" {
		return ""
	}
	clean = strings.ReplaceAll(clean, "\\", "/")
	for strings.Contains(clean, "//") {
		clean = strings.ReplaceAll(clean, "//", "/")
	}
	for len(clean) > 1 && strings.HasSuffix(clean, "/") {
		if len(clean) == 3 && clean[1] == ':' {
			break
		}
		clean = strings.TrimSuffix(clean, "/")
	}
	return strings.ToLower(clean)
}

// buildRecentSessionsSummary builds a concise Markdown block of recent conversations
// scoped strictly to activeWorkspace so unrelated project context never leaks across workspaces.
func (hm *HarnessManager) buildRecentSessionsSummary(currentConvID, activeWorkspace string, maxSessions int) string {
	hm.mu.RLock()
	defer hm.mu.RUnlock()

	rawConvs, ok := hm.state["conversations"].([]any)
	if !ok || len(rawConvs) == 0 {
		return ""
	}
	if maxSessions <= 0 {
		maxSessions = 5
	}
	targetWS := normalizeWorkspaceKey(activeWorkspace)

	var lines []string
	for _, rc := range rawConvs {
		cm, ok := rc.(map[string]any)
		if !ok {
			continue
		}
		id, _ := cm["id"].(string)
		if id != "" && id == currentConvID {
			continue
		}

		ws, _ := cm["workspace"].(string)
		if normalizeWorkspaceKey(ws) != targetWS {
			continue
		}

		turns, _ := cm["turns"].([]any)
		if len(turns) == 0 {
			continue
		}

		title, _ := cm["title"].(string)
		if strings.TrimSpace(title) == "" {
			title = "Untitled Session"
		}

		lastSnippet := ""
		for i := len(turns) - 1; i >= 0; i-- {
			tm, ok := turns[i].(map[string]any)
			if !ok {
				continue
			}
			txt, _ := tm["text"].(string)
			txt = strings.TrimSpace(txt)
			if txt != "" {
				txt = strings.ReplaceAll(txt, "\r", " ")
				txt = strings.ReplaceAll(txt, "\n", " ")
				if len(txt) > 180 {
					txt = txt[:180] + "..."
				}
				role, _ := tm["role"].(string)
				if role == "" {
					role = "user"
				}
				lastSnippet = fmt.Sprintf("[%s] %s", role, txt)
				break
			}
		}

		wsStr := ""
		if ws != "" {
			wsStr = fmt.Sprintf(" (workspace: %s)", filepath.Base(ws))
		}
		if lastSnippet != "" {
			lines = append(lines, fmt.Sprintf("- Session '%s'%s: %s", title, wsStr, lastSnippet))
		} else {
			lines = append(lines, fmt.Sprintf("- Session '%s'%s", title, wsStr))
		}

		if len(lines) >= maxSessions {
			break
		}
	}

	if len(lines) == 0 {
		return ""
	}

	var sb strings.Builder
	sb.WriteString("<recent_sessions_context>\n")
	sb.WriteString("Recent sessions in this workspace:\n")
	for _, l := range lines {
		sb.WriteString(l + "\n")
	}
	sb.WriteString("</recent_sessions_context>\n\n")
	return sb.String()
}

func compactArgsMap(args map[string]any) map[string]any {
	if args == nil {
		return nil
	}
	out := make(map[string]any, len(args))
	for k, v := range args {
		switch val := v.(type) {
		case string:
			maxLen := 300
			if k == "html" {
				maxLen = 64000
			}
			if len(val) > maxLen {
				out[k] = val[:maxLen] + "..."
			} else {
				out[k] = val
			}
		case []any:
			if k == "subagents" {
				trimmed := make([]any, 0, len(val))
				for _, item := range val {
					if m, ok := item.(map[string]any); ok {
						trimmed = append(trimmed, compactArgsMap(m))
					} else {
						trimmed = append(trimmed, item)
					}
				}
				out[k] = trimmed
			} else {
				out[k] = val
			}
		default:
			out[k] = v
		}
	}
	return out
}

func compactTurnInPlace(tm map[string]any) {
	if tm == nil {
		return
	}

	// 1. thinking
	if think, ok := tm["thinking"].(string); ok && len(think) > 6000 {
		tm["thinking"] = think[:6000] + "\n... [truncated]"
	}

	// 2. planningSteps
	truncateDetail := func(m map[string]any) {
		if d, ok := m["detail"].(string); ok && len(d) > 1200 {
			m["detail"] = d[:1200] + "..."
		}
	}
	if pSteps, ok := tm["planningSteps"].([]map[string]any); ok {
		for _, s := range pSteps {
			truncateDetail(s)
		}
	} else if pStepsRaw, ok := tm["planningSteps"].([]any); ok {
		for _, s := range pStepsRaw {
			if sm, ok := s.(map[string]any); ok {
				truncateDetail(sm)
			}
		}
	}

	// 3. toolCalls
	if tcs, ok := tm["toolCalls"].([]tools.ToolCallRecord); ok {
		tcCopy := make([]tools.ToolCallRecord, len(tcs))
		for i, tc := range tcs {
			if len(tc.Result) > 2500 {
				tc.Result = tc.Result[:2500] + "\n... [truncated]"
			}
			tc.Arguments = compactArgsMap(tc.Arguments)
			tcCopy[i] = tc
		}
		tm["toolCalls"] = tcCopy
	} else if tcsRaw, ok := tm["toolCalls"].([]any); ok {
		for _, item := range tcsRaw {
			if tcm, ok := item.(map[string]any); ok {
				if res, ok := tcm["result"].(string); ok && len(res) > 2500 {
					tcm["result"] = res[:2500] + "\n... [truncated]"
				}
				if args, ok := tcm["arguments"].(map[string]any); ok {
					tcm["arguments"] = compactArgsMap(args)
				}
			}
		}
	}

	// 4. diffs
	if diffs, ok := tm["diffs"].([]tools.FileDiff); ok {
		dCopy := make([]tools.FileDiff, len(diffs))
		for i, d := range diffs {
			if len(d.Diff) > 10000 {
				d.Diff = d.Diff[:10000] + "\n... [truncated]"
			}
			dCopy[i] = d
		}
		tm["diffs"] = dCopy
	} else if diffsRaw, ok := tm["diffs"].([]any); ok {
		for _, item := range diffsRaw {
			if dm, ok := item.(map[string]any); ok {
				if dStr, ok := dm["diff"].(string); ok && len(dStr) > 10000 {
					dm["diff"] = dStr[:10000] + "\n... [truncated]"
				}
			}
		}
	}

	// 5. subagents
	compactSubagentMap := func(sm map[string]any) {
		if th, ok := sm["thinking"].(string); ok && len(th) > 4000 {
			sm["thinking"] = th[:4000] + "\n... [truncated]"
		}

		// steps
		if steps, ok := sm["steps"].([]SubagentStep); ok {
			sCopy := make([]SubagentStep, len(steps))
			for i, st := range steps {
				if len(st.Result) > 2500 {
					st.Result = st.Result[:2500] + "\n... [truncated]"
				}
				if st.Type != "reply" && len(st.Content) > 2500 {
					st.Content = st.Content[:2500] + "\n... [truncated]"
				}
				if len(st.Diff) > 8000 {
					st.Diff = st.Diff[:8000] + "\n... [truncated]"
				}
				st.Arguments = compactArgsMap(st.Arguments)
				sCopy[i] = st
			}
			sm["steps"] = sCopy
		} else if stepsRaw, ok := sm["steps"].([]any); ok {
			for _, item := range stepsRaw {
				if stm, ok := item.(map[string]any); ok {
					if res, ok := stm["result"].(string); ok && len(res) > 2500 {
						stm["result"] = res[:2500] + "\n... [truncated]"
					} else if res, ok := stm["Result"].(string); ok && len(res) > 2500 {
						stm["Result"] = res[:2500] + "\n... [truncated]"
					}
					sType := fmt.Sprint(stm["type"])
					if sType != "reply" {
						if c, ok := stm["content"].(string); ok && len(c) > 2500 {
							stm["content"] = c[:2500] + "\n... [truncated]"
						}
					}
					if d, ok := stm["diff"].(string); ok && len(d) > 8000 {
						stm["diff"] = d[:8000] + "\n... [truncated]"
					} else if d, ok := stm["Diff"].(string); ok && len(d) > 8000 {
						stm["Diff"] = d[:8000] + "\n... [truncated]"
					}
					if args, ok := stm["arguments"].(map[string]any); ok {
						stm["arguments"] = compactArgsMap(args)
					}
				}
			}
		}

		// tool_calls
		if tcs, ok := sm["tool_calls"].([]tools.ToolCallRecord); ok {
			tcCopy := make([]tools.ToolCallRecord, len(tcs))
			for i, tc := range tcs {
				if len(tc.Result) > 500 {
					tc.Result = tc.Result[:500] + "..."
				}
				tc.Arguments = compactArgsMap(tc.Arguments)
				tcCopy[i] = tc
			}
			sm["tool_calls"] = tcCopy
		} else if tcsRaw, ok := sm["tool_calls"].([]any); ok {
			for _, item := range tcsRaw {
				if tcm, ok := item.(map[string]any); ok {
					if res, ok := tcm["result"].(string); ok && len(res) > 500 {
						tcm["result"] = res[:500] + "..."
					} else if res, ok := tcm["Result"].(string); ok && len(res) > 500 {
						tcm["Result"] = res[:500] + "..."
					}
					if args, ok := tcm["arguments"].(map[string]any); ok {
						tcm["arguments"] = compactArgsMap(args)
					}
				}
			}
		}

		// diffs
		if diffs, ok := sm["diffs"].([]tools.FileDiff); ok {
			dCopy := make([]tools.FileDiff, len(diffs))
			for i, d := range diffs {
				if len(d.Diff) > 8000 {
					d.Diff = d.Diff[:8000] + "\n... [truncated]"
				}
				dCopy[i] = d
			}
			sm["diffs"] = dCopy
		} else if diffsRaw, ok := sm["diffs"].([]any); ok {
			for _, item := range diffsRaw {
				if dm, ok := item.(map[string]any); ok {
					if dStr, ok := dm["diff"].(string); ok && len(dStr) > 8000 {
						dm["diff"] = dStr[:8000] + "\n... [truncated]"
					} else if dStr, ok := dm["Diff"].(string); ok && len(dStr) > 8000 {
						dm["Diff"] = dStr[:8000] + "\n... [truncated]"
					}
				}
			}
		}
	}

	if subList, ok := tm["subagents"].([]map[string]any); ok {
		for _, sm := range subList {
			compactSubagentMap(sm)
		}
	} else if subListRaw, ok := tm["subagents"].([]any); ok {
		for _, item := range subListRaw {
			if sm, ok := item.(map[string]any); ok {
				compactSubagentMap(sm)
			}
		}
	}
}

func slimSubagentsForClient(v any) any {
	slimOne := func(sm map[string]any) map[string]any {
		copySm := make(map[string]any, 14)
		allowedKeys := []string{
			"id", "conv_id", "role", "type_name", "model", "provider",
			"status", "current_action", "started_at", "elapsed_s", "result", "text", "workspace", "prompt",
		}
		for _, k := range allowedKeys {
			if val, ok := sm[k]; ok {
				copySm[k] = val
			}
		}
		return copySm
	}

	if subList, ok := v.([]map[string]any); ok {
		res := make([]map[string]any, len(subList))
		for i, sm := range subList {
			res[i] = slimOne(sm)
		}
		return res
	} else if subListRaw, ok := v.([]any); ok {
		res := make([]any, len(subListRaw))
		for i, item := range subListRaw {
			if sm, ok := item.(map[string]any); ok {
				res[i] = slimOne(sm)
			} else {
				res[i] = item
			}
		}
		return res
	}
	return v
}

func slimTurnForClient(t any) any {
	tm, ok := t.(map[string]any)
	if !ok {
		return t
	}
	copyTurn := make(map[string]any, len(tm))
	for k, v := range tm {
		if k == "snapshots" {
			if snaps, ok := v.([]tools.FileSnapshot); ok {
				copyTurn["snapshots_count"] = len(snaps)
			} else if rawSnaps, ok := v.([]any); ok {
				copyTurn["snapshots_count"] = len(rawSnaps)
			} else if v != nil {
				copyTurn["snapshots_count"] = 1
			} else {
				copyTurn["snapshots_count"] = 0
			}
			continue
		}
		if k == "subagents" {
			copyTurn["subagents"] = slimSubagentsForClient(v)
			continue
		}
		copyTurn[k] = v
	}
	return copyTurn
}

func slimConversationForClient(conv map[string]any) map[string]any {
	if conv == nil {
		return nil
	}
	copyConv := make(map[string]any, len(conv))
	for k, v := range conv {
		if k == "turns" {
			if turns, ok := v.([]any); ok {
				slimTurns := make([]any, len(turns))
				for i, t := range turns {
					slimTurns[i] = slimTurnForClient(t)
				}
				copyConv["turns"] = slimTurns
				continue
			}
		}
		copyConv[k] = v
	}
	return copyConv
}

func slimStateForClient(state map[string]any) map[string]any {
	if state == nil {
		return nil
	}
	copyState := make(map[string]any, len(state))
	for k, v := range state {
		if k == "conversations" {
			if convs, ok := v.([]any); ok {
				slimConvs := make([]any, len(convs))
				for i, c := range convs {
					if cm, ok := c.(map[string]any); ok {
						slimConvs[i] = slimConversationForClient(cm)
					} else {
						slimConvs[i] = c
					}
				}
				copyState["conversations"] = slimConvs
				continue
			}
		}
		copyState[k] = v
	}
	return copyState
}

// GetFullStatePayload returns the exact JSON payload for GET /api/harness/state.
func (hm *HarnessManager) GetFullStatePayload() map[string]any {
	hm.PruneMissingWorkspaces()

	hm.mu.RLock()
	activeWS, _ := hm.state["active_workspace"].(string)
	model := ""
	provider := ""
	if hm.settings != nil {
		model = hm.settings.Model
		provider = hm.settings.Provider
	}
	mode := hm.agentMode
	if mode == "" {
		if hm.settings != nil && hm.settings.ConfirmCommands {
			mode = "Supervised"
		} else {
			mode = "Autonomous"
		}
	}
	cavemanMode := hm.cavemanMode
	ponytailMode := hm.ponytailMode
	slimState := slimStateForClient(hm.state)
	hm.mu.RUnlock()

	if activeWS == "" {
		if def, err := workspace.DefaultQuickWorkspace(); err == nil {
			activeWS = def
		}
	}

	// Run disk/git/MCP discovery outside hm.mu.RLock so slow filesystem I/O never stalls concurrent writes
	skillsCount := len(skills.DiscoverSkills(activeWS))
	mcpCount := 0
	if mcpCfgs, err := mcp.LoadMCPConfig(); err == nil {
		for _, cfg := range mcpCfgs {
			if cfg.Enabled {
				mcpCount++
			}
		}
	}

	return map[string]any{
		"status":          "ok",
		"state":           slimState,
		"workspace_files": workspace.ListWorkspaceFiles(activeWS, 400),
		"git_info":        workspace.GetGitInfo(activeWS),
		"skills_count":    skillsCount,
		"mcp_count":       mcpCount,
		"default_model":   model,
		"provider":        provider,
		"subagent_runs":   hm.ListSubagentRuns(""),
		"agent_mode":      mode,
		"caveman_mode":    cavemanMode,
		"ponytail_mode":   ponytailMode,
	}
}

// GetStateSnapshot returns a snapshot of full harness state for clients.
func (hm *HarnessManager) GetStateSnapshot() map[string]any {
	return hm.GetFullStatePayload()
}
