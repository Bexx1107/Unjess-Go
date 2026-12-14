package agent

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unjess-daemon/internal/config"
	"unjess-daemon/internal/mcp"
	"unjess-daemon/internal/security"
	"unjess-daemon/internal/skills"
	"unjess-daemon/internal/tools"
	"unjess-daemon/internal/workspace"
)

var _ = security.RunSecurityDuel

var nonAlphaNumRegex = regexp.MustCompile(`[^a-zA-Z0-9_\-]+`)

func generateID(length int) string {
	b := make([]byte, length/2+1)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)[:length]
}

func toSlug(s string) string {
	slug := nonAlphaNumRegex.ReplaceAllString(strings.ToLower(s), "-")
	slug = strings.Trim(slug, "-")
	return slug
}

func truncateStr(s string, maxLen int) string {
	s = strings.TrimSpace(s)
	if len(s) > maxLen {
		return s[:maxLen] + "..."
	}
	return s
}

func isTextData(data []byte) bool {
	if len(data) == 0 {
		return true
	}
	checkLen := len(data)
	if checkLen > 512 {
		checkLen = 512
	}
	for i := 0; i < checkLen; i++ {
		if data[i] == 0 {
			return false
		}
	}
	return true
}

func defaultWorkflows() []any {
	return []any{
		map[string]any{
			"id":          "wf_1",
			"title":       "Codebase Architecture & Refactor Audit",
			"category":    "Architecture",
			"icon":        "layers",
			"description": "Inspect workspace structure, identify bottlenecks or dead code, and propose or apply modular improvements.",
			"tools":       []any{"list_dir", "find_by_name", "read_file", "grep_search", "edit_file"},
			"steps": []any{
				"Scan project root directory and inspect key configuration & entry-point files",
				"Map module dependencies and identify tightly coupled or duplicated logic",
				"Produce a structured architectural summary and refactor high-priority files",
			},
			"prompt": "Perform a thorough architecture audit of the current workspace:\n1. List the directory structure and read key configuration/entry-point files.\n2. Search for code duplication, oversized modules, or missing error handling.\n3. Provide a clear summary of findings with concrete file paths and apply any safe, immediate cleanups.",
		},
		map[string]any{
			"id":          "wf_2",
			"title":       "Automated Unit Test Generation & Verification",
			"category":    "Testing",
			"icon":        "check-square",
			"description": "Discover untested modules, write unit tests with edge cases, and run pytest/cargo test to verify.",
			"tools":       []any{"find_by_name", "read_file", "write_file", "run_command"},
			"steps": []any{
				"Locate source modules and existing test files in the workspace",
				"Read target source code to identify edge cases and public interfaces",
				"Write unit tests and execute the test runner to confirm all tests pass",
			},
			"prompt": "Analyze the workspace test coverage and strengthen our test suite:\n1. Inspect existing source files and test files in the workspace.\n2. Identify functions or classes lacking unit tests or edge-case coverage.\n3. Write or update unit tests and run the test suite via run_command to verify they pass.",
		},
		map[string]any{
			"id":          "wf_3",
			"title":       "Security, Secrets & Dependency Hardening",
			"category":    "Security",
			"icon":        "shield-check",
			"description": "Scan the workspace for hardcoded secrets, command injection risks, path traversal, and unsafe dependencies.",
			"tools":       []any{"grep_search", "read_file", "edit_file"},
			"steps": []any{
				"Search across all workspace files for hardcoded API keys, tokens, or credentials",
				"Audit file I/O, shell execution, and network endpoints for injection or path traversal",
				"Report findings by severity and patch any vulnerable code paths",
			},
			"prompt": "Run a comprehensive security audit on this workspace:\n1. Use grep_search to scan for any hardcoded secrets, API keys, or unsafe eval/shell patterns.\n2. Inspect file path handling and API/command handlers for boundary and validation issues.\n3. Summarize all security findings and fix any vulnerabilities found.",
		},
		map[string]any{
			"id":          "wf_4",
			"title":       "Deep Bug Hunt, Lint & Typecheck Fixer",
			"category":    "Quality",
			"icon":        "bug",
			"description": "Run compiler/linter checks, diagnose errors or failing tests, and autonomously patch the root causes.",
			"tools":       []any{"run_command", "read_file", "edit_file"},
			"steps": []any{
				"Run linter, typechecker, or test suite in the workspace to capture diagnostics",
				"Read the affected files around each reported error or warning",
				"Apply targeted edits to fix all issues and re-verify until clean",
			},
			"prompt": "Find and fix any bugs, lint warnings, or failing tests in the workspace:\n1. Run diagnostic/test commands to check the current health of the project.\n2. Read any files with errors, warnings, or bugs.\n3. Fix the issues using edit_file and re-verify until clean.",
		},
	}
}

func defaultAgents() []any {
	return []any{
		map[string]any{
			"id":            "agent_architect",
			"name":          "Code Architect",
			"role":          "Full-Stack Implementation & Refactoring Specialist",
			"icon":          "code-2",
			"color":         "emerald",
			"model":         "inherit",
			"status":        "idle",
			"current_task":  "Standing by for coding or refactoring tasks",
			"tools":         []any{"read_file", "write_file", "edit_file", "list_dir", "find_by_name", "grep_search", "run_command"},
			"system_prompt": "You are the Code Architect subagent in Unjess. You specialize in designing clean, modular software architectures, writing production-ready code, and refactoring existing files on disk. Always read existing files before modifying them and verify your changes.",
			"logs": []any{
				map[string]any{
					"time":  time.Now().Format("15:04:05"),
					"event": "Initialized Code Architect subagent with full workspace read/write/exec tools.",
				},
			},
		},
		map[string]any{
			"id":            "agent_coder",
			"name":          "Autonomous Coder",
			"role":          "Feature Development & Bug Fix Specialist",
			"icon":          "code",
			"color":         "cyan",
			"model":         "inherit",
			"status":        "idle",
			"current_task":  "Standing by for feature implementation",
			"tools":         []any{"read_file", "write_file", "edit_file", "list_dir", "find_by_name", "grep_search", "run_command"},
			"system_prompt": "You are the Autonomous Coder subagent in Unjess. You implement new features, fix bugs, and refactor code safely within the workspace. Always verify your changes before completing tasks.",
			"logs": []any{
				map[string]any{
					"time":  time.Now().Format("15:04:05"),
					"event": "Initialized Autonomous Coder subagent with full workspace tools.",
				},
			},
		},
		map[string]any{
			"id":            "agent_tester",
			"name":          "Test & Build Engineer",
			"role":          "Test Suite Runner, Compiler & CI Verification Agent",
			"icon":          "package-check",
			"color":         "zinc",
			"model":         "inherit",
			"status":        "idle",
			"current_task":  "Standing by for test execution and build verification",
			"tools":         []any{"read_file", "write_file", "edit_file", "find_by_name", "grep_search", "run_command"},
			"system_prompt": "You are the Test & Build Engineer subagent in Unjess. You write unit and integration tests, execute test runners and compilers via run_command, analyze failures, and fix broken builds.",
			"logs": []any{
				map[string]any{
					"time":  time.Now().Format("15:04:05"),
					"event": "Initialized Test & Build Engineer subagent.",
				},
			},
		},
		map[string]any{
			"id":            "agent_researcher",
			"name":          "Codebase & Web Researcher",
			"role":          "Deep Code Search, Indexing & Documentation Analyst",
			"icon":          "search",
			"color":         "cyan",
			"model":         "inherit",
			"status":        "idle",
			"current_task":  "Standing by for codebase exploration or web research",
			"tools":         []any{"read_file", "list_dir", "find_by_name", "grep_search"},
			"system_prompt": "You are the Codebase & Web Researcher subagent in Unjess. Your job is to rapidly explore the repository using grep_search, find_by_name, and read_file, to provide accurate technical answers.",
			"logs": []any{
				map[string]any{
					"time":  time.Now().Format("15:04:05"),
					"event": "Initialized Researcher subagent with read-only codebase search tools.",
				},
			},
		},
		map[string]any{
			"id":            "agent_security",
			"name":          "Security & Dependency Auditor",
			"role":          "Vulnerability Scanner & Sandbox Boundary Verifier",
			"icon":          "shield-alert",
			"color":         "zinc",
			"model":         "inherit",
			"status":        "idle",
			"current_task":  "Standing by for security & vulnerability audits",
			"tools":         []any{"read_file", "list_dir", "find_by_name", "grep_search", "run_command"},
			"system_prompt": "You are the Security & Dependency Auditor subagent in Unjess. You inspect codebases for security flaws, path traversal risks, unvalidated inputs, leaked credentials, and dependency issues.",
			"logs": []any{
				map[string]any{
					"time":  time.Now().Format("15:04:05"),
					"event": "Initialized Security Auditor subagent.",
				},
			},
		},
	}
}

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

// GetLiveTurnState returns the streaming state for GET /api/harness/live.
func (hm *HarnessManager) GetLiveTurnState() map[string]any {
	hm.liveMu.RLock()
	defer hm.liveMu.RUnlock()

	lt := hm.liveTurn
	if lt == nil {
		hm.mu.RLock()
		mode := hm.agentMode
		if mode == "" {
			if hm.settings != nil && hm.settings.ConfirmCommands {
				mode = "Supervised"
			} else {
				mode = "Autonomous"
			}
		}
		cMode := hm.cavemanMode
		pMode := hm.ponytailMode
		hm.mu.RUnlock()
		return map[string]any{
			"status":        "ok",
			"running":       false,
			"agent_mode":    mode,
			"caveman_mode":  cMode,
			"ponytail_mode": pMode,
		}
	}

	var toolCalls []tools.ToolCallRecord
	var filesTouched []tools.FileTouch
	var diffs []tools.FileDiff
	if lt.Executor != nil {
		toolCalls, filesTouched, diffs = lt.Executor.Snapshot()
	} else {
		toolCalls = lt.ToolCalls
		filesTouched = lt.FilesTouched
		diffs = lt.Diffs
	}
	if toolCalls == nil {
		toolCalls = make([]tools.ToolCallRecord, 0)
	}
	now := time.Now()
	slimToolCalls := make([]tools.ToolCallRecord, len(toolCalls))
	for i := range toolCalls {
		tc := toolCalls[i]
		if tc.Status == "running" && tc.StartedAt > 0 && tc.DurationSec == 0 {
			d := now.Sub(time.Unix(tc.StartedAt, 0)).Seconds()
			if d < 0 {
				d = 0
			}
			tc.DurationSec = d
		}
		// Keep live polling payload lightweight (full tool results are preserved in the final turn)
		if len(tc.Result) > 2000 {
			tc.Result = tc.Result[:2000] + "\n... [live preview truncated]"
		}
		if len(tc.Arguments) > 0 {
			slimArgs := make(map[string]any, len(tc.Arguments))
			for k, v := range tc.Arguments {
				if sv, ok := v.(string); ok && len(sv) > 1000 {
					slimArgs[k] = sv[:1000] + "... [truncated]"
				} else {
					slimArgs[k] = v
				}
			}
			tc.Arguments = slimArgs
		}
		slimToolCalls[i] = tc
	}
	toolCalls = slimToolCalls
	if filesTouched == nil {
		filesTouched = make([]tools.FileTouch, 0)
	}
	if diffs == nil {
		diffs = make([]tools.FileDiff, 0)
	} else if len(diffs) > 0 {
		slimDiffs := make([]tools.FileDiff, len(diffs))
		for i, d := range diffs {
			if len(d.Diff) > 3000 {
				d.Diff = d.Diff[:3000] + "\n... [live diff truncated]"
			}
			slimDiffs[i] = d
		}
		diffs = slimDiffs
	}

	planningSteps := make([]map[string]any, 0, len(lt.PlanningSteps))
	stepCount := len(lt.PlanningSteps)
	for idx, st := range lt.PlanningSteps {
		cp := make(map[string]any, len(st)+1)
		for k, v := range st {
			if k == "detail" {
				// Keep detail only on the newest 2 steps during live polling and cap at 2KB
				if idx < stepCount-2 {
					continue
				}
				if sv, ok := v.(string); ok && len(sv) > 2000 {
					cp[k] = "... [earlier detail truncated]\n" + sv[len(sv)-2000:]
					continue
				}
			}
			cp[k] = v
		}
		if cp["status"] == "running" {
			if ms, ok := cp["started_ms"].(int64); ok && ms > 0 {
				d := float64(now.UnixMilli()-ms) / 1000.0
				if d < 0 {
					d = 0
				}
				cp["duration_s"] = d
			} else if sec, ok := cp["started_at"].(int64); ok && sec > 0 {
				d := now.Sub(time.Unix(sec, 0)).Seconds()
				if d < 0 {
					d = 0
				}
				cp["duration_s"] = d
			}
		}
		planningSteps = append(planningSteps, cp)
	}

	var serializedSubagents []map[string]any
	if lt.Subagents != nil {
		serializedSubagents = make([]map[string]any, 0, len(lt.Subagents))
		for _, sr := range lt.Subagents {
			serializedSubagents = append(serializedSubagents, serializeSubagentRun(sr))
		}
	} else {
		serializedSubagents = make([]map[string]any, 0)
	}

	var pendingAppr any
	if lt.PendingSubagentApproval != nil {
		pendingAppr = lt.PendingSubagentApproval
	}

	var pendingCmdAppr any
	if lt.PendingCommandApproval != nil {
		pendingCmdAppr = lt.PendingCommandApproval
	}

	var pendingQuestion any
	if lt.PendingQuestion != nil {
		pendingQuestion = lt.PendingQuestion
	}

	var pendingPlan any
	if lt.PendingPlan != nil {
		pendingPlan = lt.PendingPlan
	}

	elapsedS := now.Sub(lt.StartedAt).Seconds()
	agentMode := "Autonomous"
	if lt.AgentMode != "" {
		agentMode = lt.AgentMode
	} else {
		hm.mu.RLock()
		if hm.agentMode != "" {
			agentMode = hm.agentMode
		} else if hm.settings != nil && hm.settings.ConfirmCommands {
			agentMode = "Supervised"
		}
		hm.mu.RUnlock()
	}

	hm.mu.RLock()
	cavemanMode := hm.cavemanMode
	ponytailMode := hm.ponytailMode
	hm.mu.RUnlock()
	if lt.CavemanMode {
		cavemanMode = true
	}
	if lt.PonytailMode {
		ponytailMode = true
	}

	liveThinking := lt.Thinking
	if len(liveThinking) > 12000 {
		liveThinking = "... [earlier thinking preserved in final turn]\n" + liveThinking[len(liveThinking)-12000:]
	}

	return map[string]any{
		"status":                    "ok",
		"running":                   lt.Running,
		"conv_id":                   lt.ConvID,
		"agent_mode":                agentMode,
		"reasoning_effort":          lt.ReasoningEffort,
		"caveman_mode":              cavemanMode,
		"ponytail_mode":             ponytailMode,
		"started_at":                lt.StartedAt.Unix(),
		"elapsed_s":                 elapsedS,
		"thinking":                  liveThinking,
		"text":                      lt.Text,
		"planningSteps":             planningSteps,
		"planning_steps":            planningSteps,
		"toolCalls":                 toolCalls,
		"tool_calls":                toolCalls,
		"filesCreated":              filesTouched,
		"files_touched":             filesTouched,
		"diffs":                     diffs,
		"subagents":                 serializedSubagents,
		"pending_subagent_approval": pendingAppr,
		"pending_command_approval":  pendingCmdAppr,
		"pending_question":          pendingQuestion,
		"pending_plan":              pendingPlan,
		"plan_approved":             lt.PlanApproved,
		"aborted":                   lt.Aborted,
	}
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
		if normalized == "Supervised" {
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

// SetLiveTurnForTest sets liveTurn for testing purposes.
func (hm *HarnessManager) SetLiveTurnForTest(lt *LiveTurn) {
	hm.liveMu.Lock()
	defer hm.liveMu.Unlock()
	hm.liveTurn = lt
}
