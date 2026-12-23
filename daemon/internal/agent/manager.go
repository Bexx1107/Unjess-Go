package agent

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unjess-daemon/internal/config"
	"unjess-daemon/internal/security"
	"unjess-daemon/internal/workspace"
)

var _ = security.RunSecurityDuel

// NewHarnessManager initializes a HarnessManager instance, loading or seeding state.
func NewHarnessManager(settings *config.Settings) *HarnessManager {
	if settings == nil {
		settings = config.NewDefaultSettings()
	}

	statePath := os.Getenv("UNJESS_STATE_PATH")
	if statePath == "" {
		exeName := strings.ToLower(filepath.Base(os.Args[0]))
		if strings.HasSuffix(exeName, ".test.exe") || strings.HasSuffix(exeName, ".test") || strings.Contains(exeName, "_test") {
			tmpDir, _ := os.MkdirTemp("", "unjess_test_state_*")
			statePath = filepath.Join(tmpDir, "harness_state.json")
		} else {
			stateDir := config.DefaultConfigDir
			if stateDir == "" {
				home, err := os.UserHomeDir()
				if err != nil {
					home = "."
				}
				stateDir = filepath.Join(home, ".unjess")
			}
			_ = os.MkdirAll(stateDir, 0755)
			statePath = filepath.Join(stateDir, "harness_state.json")
		}
	}

	hm := &HarnessManager{
		settings:     settings,
		statePath:    statePath,
		state:        make(map[string]any),
		subagentRuns: make([]*SubagentRun, 0),
	}

	hm.loadOrCreateState()
	return hm
}

func (hm *HarnessManager) loadOrCreateState() {
	hm.mu.Lock()
	defer hm.mu.Unlock()

	defaultWS, _ := workspace.DefaultQuickWorkspace()
	if defaultWS == "" {
		home, _ := os.UserHomeDir()
		defaultWS = filepath.Join(home, ".unjess", "workspaces", "quick-chat")
	}
	defaultWSEntry := map[string]any{
		"id":   "ws_quick_default",
		"name": "quick-chat",
		"path": defaultWS,
	}

	loaded := false
	for _, candidatePath := range []string{hm.statePath, hm.statePath + ".bak"} {
		if data, err := os.ReadFile(candidatePath); err == nil && len(data) > 0 {
			data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
			var s map[string]any
			if err := json.Unmarshal(data, &s); err == nil && s != nil {
				hm.state = s
				loaded = true
				break
			}
		}
	}

	if !loaded {
		if existingData, err := os.ReadFile(hm.statePath); err == nil && len(existingData) > 512 {
			_ = os.WriteFile(hm.statePath+".corrupt", existingData, 0644)
		}
		convID := "conv_" + generateID(8)
		conv := map[string]any{
			"id":         convID,
			"title":      "Quick Chat",
			"workspace":  defaultWS,
			"mode":       "quick",
			"model":      hm.settings.Model,
			"created_at": time.Now().Unix(),
			"updated_at": time.Now().Unix(),
			"turns":      make([]any, 0),
			"messages":   make([]any, 0),
		}

		wf := defaultWorkflows()
		ag := defaultAgents()

		hm.state = map[string]any{
			"active_workspace":       defaultWS,
			"active_conversation_id": convID,
			"workspaces":             []any{defaultWSEntry},
			"conversations":          []any{conv},
			"workflows":              wf,
			"custom_agents":          ag,
			"agents":                 ag,
			"total_tokens":           0,
			"total_cost":             0.0,
		}
		_ = hm.saveStateLocked()
		return
	}

	// 1. Filter out internal unjess directories and auto-generated quick chat workspaces
	rawWorkspaces, _ := hm.state["workspaces"].([]any)
	filteredWS := make([]any, 0, len(rawWorkspaces))
	for _, w := range rawWorkspaces {
		if wm, ok := w.(map[string]any); ok {
			p := fmt.Sprint(wm["path"])
			name := fmt.Sprint(wm["name"])
			nameLower := strings.ToLower(strings.TrimSpace(name))
			isQuickOrTest := strings.HasPrefix(nameLower, "quick-20") || nameLower == "test-quick-chat"
			if p != "" && !workspace.IsInternalUnjessDir(p) && !strings.Contains(nameLower, "unjess_api_test") && !isQuickOrTest {
				filteredWS = append(filteredWS, wm)
			}
		}
	}
	// Keep the first existing workspace if everything was filtered out, unless none exists
	if len(filteredWS) == 0 {
		for _, w := range rawWorkspaces {
			if wm, ok := w.(map[string]any); ok {
				p := fmt.Sprint(wm["path"])
				if p != "" && !workspace.IsInternalUnjessDir(p) {
					filteredWS = append(filteredWS, wm)
					break
				}
			}
		}
	}
	if len(filteredWS) == 0 {
		filteredWS = []any{defaultWSEntry}
	}
	hm.state["workspaces"] = filteredWS

	// 2. Ensure active_workspace is valid
	activeWS := fmt.Sprint(hm.state["active_workspace"])
	if activeWS == "" || activeWS == "<nil>" || workspace.IsInternalUnjessDir(activeWS) || strings.Contains(strings.ToLower(activeWS), "unjess_api_test") {
		firstWS, _ := filteredWS[0].(map[string]any)
		hm.state["active_workspace"] = firstWS["path"]
	}

	// 3. Workflows
	if wfs, ok := hm.state["workflows"].([]any); !ok || len(wfs) == 0 {
		hm.state["workflows"] = defaultWorkflows()
	}

	// 4. Custom Agents
	agents, ok1 := hm.state["custom_agents"].([]any)
	legacyAgents, ok2 := hm.state["agents"].([]any)
	if (!ok1 || len(agents) == 0) && (ok2 && len(legacyAgents) > 0) {
		agents = legacyAgents
	} else if (!ok2 || len(legacyAgents) == 0) && (ok1 && len(agents) > 0) {
		legacyAgents = agents
	} else if len(agents) == 0 {
		agents = defaultAgents()
		legacyAgents = agents
	}
	hm.state["custom_agents"] = agents
	hm.state["agents"] = legacyAgents

	// 5. Conversations
	convs, _ := hm.state["conversations"].([]any)
	if len(convs) == 0 {
		convID := "conv_" + generateID(8)
		conv := map[string]any{
			"id":         convID,
			"title":      "New Coding Session",
			"workspace":  hm.state["active_workspace"],
			"mode":       "workspace",
			"model":      hm.settings.Model,
			"created_at": time.Now().Unix(),
			"updated_at": time.Now().Unix(),
			"turns":      make([]any, 0),
			"messages":   make([]any, 0),
		}
		convs = []any{conv}
		hm.state["conversations"] = convs
		hm.state["active_conversation_id"] = convID
	} else {
		isQuickPath := func(pathStr string) bool {
			norm := strings.ToLower(filepath.ToSlash(strings.TrimSpace(pathStr)))
			if norm == "" || norm == "<nil>" {
				return true
			}
			base := strings.ToLower(filepath.Base(pathStr))
			if strings.HasPrefix(base, "quick-20") || base == "quick-chat" || base == "test-quick-chat" {
				return true
			}
			return strings.Contains(norm, "/.unjess/workspaces/quick")
		}

		knownProjectWS := make(map[string]bool)
		for _, w := range filteredWS {
			if wm, ok := w.(map[string]any); ok {
				p := fmt.Sprint(wm["path"])
				if p != "" && p != "<nil>" && !isQuickPath(p) {
					knownProjectWS[strings.ToLower(filepath.Clean(p))] = true
				}
			}
		}

		for _, c := range convs {
			if cm, ok := c.(map[string]any); ok {
				p := fmt.Sprint(cm["workspace"])
				if workspace.IsInternalUnjessDir(p) || strings.Contains(strings.ToLower(p), "unjess_api_test") {
					cm["workspace"] = hm.state["active_workspace"]
					p = fmt.Sprint(cm["workspace"])
				}
				existingMode, _ := cm["mode"].(string)
				if isQuickPath(p) {
					cm["mode"] = "quick"
				} else if p != "" && p != "<nil>" && knownProjectWS[strings.ToLower(filepath.Clean(p))] {
					cm["mode"] = "workspace"
				} else if existingMode == "quick" {
					cm["mode"] = "quick"
				}
			}
		}
		activeConvID := fmt.Sprint(hm.state["active_conversation_id"])
		hasActive := false
		for _, c := range convs {
			if cm, ok := c.(map[string]any); ok && cm["id"] == activeConvID {
				hasActive = true
				break
			}
		}
		if !hasActive {
			firstConv, _ := convs[0].(map[string]any)
			hm.state["active_conversation_id"] = firstConv["id"]
		}
	}

	if _, ok := hm.state["total_tokens"]; !ok {
		hm.state["total_tokens"] = 0
	}
	if _, ok := hm.state["total_cost"]; !ok {
		hm.state["total_cost"] = 0.0
	}

	// 6. Rehydrate subagentRuns from conversations' turns
	hm.subagentsMu.Lock()
	seenSubIDs := make(map[string]bool)
	for _, sr := range hm.subagentRuns {
		if sr != nil && sr.ID != "" {
			seenSubIDs[sr.ID] = true
		}
	}
	for _, c := range convs {
		if cm, ok := c.(map[string]any); ok {
			cID := fmt.Sprint(cm["id"])
			if turns, ok := cm["turns"].([]any); ok {
				for _, t := range turns {
					if tm, ok := t.(map[string]any); ok {
						compactTurnInPlace(tm)
						if subList, ok := tm["subagents"].([]any); ok {
							for _, sItem := range subList {
								if sm, ok := sItem.(map[string]any); ok {
									st := fmt.Sprint(sm["status"])
									if st == "running" || st == "" || st == "<nil>" {
										sm["status"] = "completed"
										sm["current_action"] = "Completed"
									}
									if steps, ok := sm["steps"].([]any); ok {
										for _, stepItem := range steps {
											if stepMap, ok := stepItem.(map[string]any); ok {
												if fmt.Sprint(stepMap["status"]) == "running" {
													stepMap["status"] = "completed"
												}
											}
										}
									}
									sID := fmt.Sprint(sm["id"])
									if sID != "" && !seenSubIDs[sID] {
										seenSubIDs[sID] = true
										sr := subagentRunFromMap(sm, cID)
										if sr != nil {
											hm.subagentRuns = append(hm.subagentRuns, sr)
										}
									}
								}
							}
						}
					}
				}
			}
		}
	}
	hm.subagentsMu.Unlock()

	_ = hm.saveStateLocked()
}

func (hm *HarnessManager) saveStateLocked() error {
	if hm.statePath == "" {
		return nil
	}
	_ = os.MkdirAll(filepath.Dir(hm.statePath), 0755)
	// Compact JSON marshaling is ~3x faster and ~40% smaller than MarshalIndent on large session histories
	data, err := json.Marshal(hm.state)
	if err != nil {
		return err
	}
	// Keep a backup of non-trivial state, throttled to at most once per 60s to avoid double-writing large files on rapid UI actions
	if convs, ok := hm.state["conversations"].([]any); ok && len(convs) > 1 {
		if hm.lastBackupAt.IsZero() || time.Since(hm.lastBackupAt) >= 60*time.Second {
			_ = os.WriteFile(hm.statePath+".bak", data, 0644)
			hm.lastBackupAt = time.Now()
		}
	}
	tmpPath := hm.statePath + ".tmp"
	if err := os.WriteFile(tmpPath, data, 0644); err == nil {
		if err := os.Rename(tmpPath, hm.statePath); err == nil {
			return nil
		}
	}
	return os.WriteFile(hm.statePath, data, 0644)
}

// UpdateSettings updates the runtime configuration thread-safely.
func (hm *HarnessManager) UpdateSettings(settings *config.Settings) {
	if settings == nil {
		return
	}
	hm.mu.Lock()
	defer hm.mu.Unlock()
	hm.settings = settings
	if strings.TrimSpace(settings.Model) != "" {
		activeID, _ := hm.state["active_conversation_id"].(string)
		if convs, ok := hm.state["conversations"].([]any); ok {
			for _, c := range convs {
				if cm, ok := c.(map[string]any); ok && cm["id"] == activeID {
					cm["model"] = strings.TrimSpace(settings.Model)
					_ = hm.saveStateLocked()
					break
				}
			}
		}
	}
}

// GetSettings returns current runtime settings thread-safely.
func (hm *HarnessManager) GetSettings() *config.Settings {
	hm.mu.RLock()
	defer hm.mu.RUnlock()
	return hm.settings
}

// getAPIKeysSnapshot returns a thread-safe copy of configured API keys, refreshing from disk if any key is missing.
func (hm *HarnessManager) getAPIKeysSnapshot() map[string]string {
	hm.mu.Lock()
	defer hm.mu.Unlock()
	out := make(map[string]string)
	if hm.settings != nil && hm.settings.APIKeys != nil {
		for k, v := range hm.settings.APIKeys {
			if strings.TrimSpace(v) != "" {
				out[k] = strings.TrimSpace(v)
			}
		}
	}
	if len(out) == 0 {
		loaded := config.LoadConfig()
		if loaded != nil && loaded.APIKeys != nil {
			if hm.settings != nil {
				if hm.settings.APIKeys == nil {
					hm.settings.APIKeys = make(map[string]string)
				}
				for k, v := range loaded.APIKeys {
					hm.settings.APIKeys[k] = v
					out[k] = v
				}
			} else {
				for k, v := range loaded.APIKeys {
					out[k] = v
				}
			}
		}
	}
	return out
}

// ActiveWorkspace returns the currently selected active workspace directory.
func (hm *HarnessManager) ActiveWorkspace() string {
	hm.mu.RLock()
	defer hm.mu.RUnlock()
	ws, _ := hm.state["active_workspace"].(string)
	if ws == "" {
		if def, err := workspace.DefaultQuickWorkspace(); err == nil {
			return def
		}
	}
	return ws
}

// ActiveConversationID returns the active conversation ID.
func (hm *HarnessManager) ActiveConversationID() string {
	hm.mu.RLock()
	defer hm.mu.RUnlock()
	cid, _ := hm.state["active_conversation_id"].(string)
	return cid
}

// SetAgentMode switches the live and persistent agent mode between "Coding", "Chat", "Autonomous", "Supervised", "Plan", and "Duel".
// When switching to Coding, Autonomous, or Duel, any pending command approval or plan approval in the live turn is immediately approved and unblocked.
func (hm *HarnessManager) SetAgentMode(mode string) map[string]any {
	var normalized string
	m := strings.TrimSpace(mode)
	if strings.EqualFold(m, "chat") {
		normalized = "Chat"
	} else if strings.EqualFold(m, "coding") {
		normalized = "Coding"
	} else if strings.EqualFold(m, "supervised") {
		normalized = "Supervised"
	} else if strings.EqualFold(m, "review") {
		normalized = "Review"
	} else if strings.EqualFold(m, "plan") {
		normalized = "Plan"
	} else if strings.EqualFold(m, "duel") {
		normalized = "Duel"
	} else {
		normalized = "Autonomous"
	}

	hm.mu.Lock()
	hm.agentMode = normalized
	if hm.settings != nil {
		if normalized == "Supervised" || normalized == "Review" {
			hm.settings.ConfirmCommands = true
			_ = config.SaveConfig(hm.settings)
		} else if normalized == "Autonomous" {
			hm.settings.ConfirmCommands = false
			_ = config.SaveConfig(hm.settings)
		}
	}
	confirmCmds := hm.settings != nil && hm.settings.ConfirmCommands
	hm.mu.Unlock()

	hm.liveMu.Lock()
	if hm.liveTurn != nil {
		hm.liveTurn.AgentMode = normalized
		if (normalized == "Autonomous" || normalized == "Coding" || normalized == "Duel") && hm.liveTurn.PendingCommandApproval != nil && hm.liveTurn.CommandApprovalCh != nil {
			select {
			case hm.liveTurn.CommandApprovalCh <- true:
			default:
			}
			hm.liveTurn.PendingCommandApproval = nil
		}
		if (normalized == "Autonomous" || normalized == "Coding" || normalized == "Duel") && hm.liveTurn.PendingPlan != nil && hm.liveTurn.PlanApprovalCh != nil {
			select {
			case hm.liveTurn.PlanApprovalCh <- map[string]any{"approved": true, "feedback": "Switched to " + normalized + " mode"}:
			default:
			}
			hm.liveTurn.PendingPlan = nil
			hm.liveTurn.PlanApproved = true
		}
	}
	hm.liveMu.Unlock()

	return map[string]any{
		"status":           "ok",
		"agent_mode":       normalized,
		"confirm_commands": confirmCmds,
	}
}

// AbortTurn cancels and flags any in-progress agent turn.
func (hm *HarnessManager) AbortTurn() map[string]any {
	hm.liveMu.Lock()
	defer hm.liveMu.Unlock()

	lt := hm.liveTurn
	if lt != nil && lt.Running {
		lt.Running = false
		lt.Aborted = true
		if lt.CancelFunc != nil {
			lt.CancelFunc()
		}
		if lt.SubagentApprovalCh != nil {
			select {
			case lt.SubagentApprovalCh <- nil:
			default:
			}
			lt.SubagentApprovalCh = nil
			lt.PendingSubagentApproval = nil
		}
		if lt.CommandApprovalCh != nil {
			select {
			case lt.CommandApprovalCh <- false:
			default:
			}
			lt.CommandApprovalCh = nil
			lt.PendingCommandApproval = nil
		}
		if lt.QuestionAnswerCh != nil {
			select {
			case lt.QuestionAnswerCh <- "":
			default:
			}
			lt.QuestionAnswerCh = nil
			lt.PendingQuestion = nil
		}
		if lt.PlanApprovalCh != nil {
			select {
			case lt.PlanApprovalCh <- nil:
			default:
			}
			lt.PlanApprovalCh = nil
			lt.PendingPlan = nil
		}
		for _, sr := range lt.Subagents {
			sr.mu.Lock()
			if sr.CancelFunc != nil {
				sr.CancelFunc()
			}
			if sr.Status == "running" {
				sr.Status = "aborted"
				sr.CurrentAction = "Aborted"
				if !sr.startedTime.IsZero() {
					sr.ElapsedSec = time.Since(sr.startedTime).Seconds()
				}
			}
			sr.mu.Unlock()
		}

		hm.subagentsMu.RLock()
		for _, sr := range hm.subagentRuns {
			if sr != nil {
				sr.mu.Lock()
				if sr.Status == "running" {
					if sr.CancelFunc != nil {
						sr.CancelFunc()
					}
					sr.Status = "aborted"
					sr.CurrentAction = "Aborted"
					if !sr.startedTime.IsZero() {
						sr.ElapsedSec = time.Since(sr.startedTime).Seconds()
					}
				}
				sr.mu.Unlock()
			}
		}
		hm.subagentsMu.RUnlock()

		return map[string]any{
			"status":  "ok",
			"aborted": true,
		}
	}

	return map[string]any{
		"status":  "ok",
		"aborted": false,
	}
}
