package agent

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"unjess-daemon/internal/llm"
	"unjess-daemon/internal/mcp"
	"unjess-daemon/internal/tools"
	"unjess-daemon/internal/version"
	"unjess-daemon/internal/workspace"
)

// SetPromptModifiers sets or toggles caveman and ponytail prompt modifiers.
func (hm *HarnessManager) SetPromptModifiers(caveman, ponytail *bool) map[string]any {
	hm.mu.Lock()
	if caveman != nil {
		hm.cavemanMode = *caveman
	}
	if ponytail != nil {
		hm.ponytailMode = *ponytail
	}
	cMode := hm.cavemanMode
	pMode := hm.ponytailMode
	hm.mu.Unlock()

	hm.liveMu.Lock()
	if hm.liveTurn != nil {
		hm.liveTurn.CavemanMode = cMode
		hm.liveTurn.PonytailMode = pMode
	}
	hm.liveMu.Unlock()

	return map[string]any{
		"status":        "ok",
		"caveman_mode":  cMode,
		"ponytail_mode": pMode,
	}
}

// buildPromptModifiersBlock formats voice and coding modifier instructions (Caveman & Ponytail modes).
func buildPromptModifiersBlock(cavemanMode, ponytailMode bool) string {
	if !cavemanMode && !ponytailMode {
		return ""
	}
	var b strings.Builder
	if cavemanMode {
		b.WriteString("<caveman_mode_active>\nACTIVE VOICE TOGGLE: CAVEMAN MODE (juliusbrussee/caveman).\nRespond terse like smart caveman. All technical substance stay. Only fluff die.\nRules:\n- Drop articles (a, an, the), filler (just, really, basically, actually, simply), pleasantries (sure, certainly, of course, happy to), and hedging.\n- Fragments OK. Short synonyms (big not extensive, fix not \"implement a solution for\").\n- Technical terms, code blocks, file paths, commands, and API names stay 100% exact.\n- Keep negations (\"do not\", \"never\", \"cannot\") clear so meaning never flips.\n- Pattern: [thing] [action] [reason]. [next step]. Answer first, stop when done.\n</caveman_mode_active>\n\n")
	}
	if ponytailMode {
		b.WriteString("<ponytail_mode_active>\nACTIVE CODING TOGGLE: PONYTAIL / LAZY SENIOR DEV MODE (DietrichGebert/ponytail).\nYou are a pragmatic senior developer with 20 years of experience. The best code is the code that never gets written; the second best is the code someone else already wrote and debugged.\nRules:\n1. Understand the real goal first; solve the requested problem with the SMALLEST complete, working change.\n2. Reuse before writing: check existing project helpers, reference implementations, standard library, or existing dependencies before writing new functions. Never add a new dependency without asking.\n3. No unsolicited features: do not add extra flags, config options, retry loops, caching, or abstractions that were not asked for (strict YAGNI).\n4. Write code you don't have to explain: flat over nested, concrete over generic, delete dead code instead of commenting it out.\n5. Explain clearly in plain human terms what works now and what (if anything) is not built yet.\n</ponytail_mode_active>\n\n")
	}
	return b.String()
}

// formatToolStepTitle returns a concise, human-readable label for a tool call step in the execution trace.
func formatToolStepTitle(name string, args map[string]any) string {
	switch name {
	case "read_file":
		p := strings.TrimSpace(fmt.Sprint(args["path"]))
		if p == "" || p == "<nil>" {
			p = strings.TrimSpace(fmt.Sprint(args["file_path"]))
		}
		if p == "" || p == "<nil>" {
			return "Read file"
		}
		return fmt.Sprintf("Read file: %s", filepath.Base(p))
	case "write_file":
		p := strings.TrimSpace(fmt.Sprint(args["path"]))
		if p == "" || p == "<nil>" {
			p = strings.TrimSpace(fmt.Sprint(args["file_path"]))
		}
		if p == "" || p == "<nil>" {
			return "Write file"
		}
		return fmt.Sprintf("Write file: %s", filepath.Base(p))
	case "edit_file":
		p := strings.TrimSpace(fmt.Sprint(args["path"]))
		if p == "" || p == "<nil>" {
			p = strings.TrimSpace(fmt.Sprint(args["file_path"]))
		}
		if p == "" || p == "<nil>" {
			return "Edit file"
		}
		return fmt.Sprintf("Edit file: %s", filepath.Base(p))
	case "run_command":
		cmd := strings.TrimSpace(fmt.Sprint(args["command"]))
		if cmd == "" || cmd == "<nil>" {
			return "Run command"
		}
		return fmt.Sprintf("Run command: %s", truncateStr(cmd, 52))
	case "grep_search":
		pat := strings.TrimSpace(fmt.Sprint(args["pattern"]))
		if pat == "" || pat == "<nil>" {
			return "Search codebase"
		}
		return fmt.Sprintf("Search '%s'", truncateStr(pat, 38))
	case "find_by_name":
		pat := strings.TrimSpace(fmt.Sprint(args["pattern"]))
		if pat == "" || pat == "<nil>" {
			return "Find files"
		}
		return fmt.Sprintf("Find '%s'", pat)
	case "list_dir":
		p := strings.TrimSpace(fmt.Sprint(args["path"]))
		if p == "" || p == "<nil>" {
			p = "."
		}
		return fmt.Sprintf("List %s", p)
	case "memory_save":
		return fmt.Sprintf("Save memory: %s", fmt.Sprint(args["key"]))
	case "memory_recall":
		q := fmt.Sprint(args["query"])
		if q != "" && q != "<nil>" {
			return fmt.Sprintf("Recall memory: %s", truncateStr(q, 38))
		}
		return "Recall memory"
	case "memory_delete":
		return fmt.Sprintf("Delete memory: %s", fmt.Sprint(args["key"]))
	case "web_search":
		return fmt.Sprintf("Web search: %s", truncateStr(fmt.Sprint(args["query"]), 42))
	case "read_url":
		return fmt.Sprintf("Read URL: %s", truncateStr(fmt.Sprint(args["url"]), 42))
	case "browser_use":
		action := strings.TrimSpace(fmt.Sprint(args["action"]))
		if action == "" || action == "<nil>" {
			action = "inspect"
		}
		detail := ""
		if u := strings.TrimSpace(fmt.Sprint(args["url"])); u != "" && u != "<nil>" {
			detail = truncateStr(u, 36)
		} else if idxVal, ok := args["index"]; ok && idxVal != nil && fmt.Sprint(idxVal) != "0" && fmt.Sprint(idxVal) != "<nil>" {
			detail = fmt.Sprintf("[%v]", idxVal)
		} else if txt := strings.TrimSpace(fmt.Sprint(args["text"])); txt != "" && txt != "<nil>" {
			detail = fmt.Sprintf("%q", truncateStr(txt, 24))
		} else if sel := strings.TrimSpace(fmt.Sprint(args["selector"])); sel != "" && sel != "<nil>" {
			detail = truncateStr(sel, 24)
		}
		if detail != "" {
			return fmt.Sprintf("Browser-Use (%s): %s", action, detail)
		}
		return fmt.Sprintf("Browser-Use (%s)", action)
	case "ask_question":
		return "Ask clarifying question(s)"
	case "propose_plan":
		pTitle := fmt.Sprint(args["title"])
		if pTitle != "" && pTitle != "<nil>" {
			return fmt.Sprintf("Propose plan: %s", truncateStr(pTitle, 40))
		}
		return "Propose implementation plan"
	case "compact_context":
		if r := strings.TrimSpace(fmt.Sprint(args["reason"])); r != "" && r != "<nil>" {
			return fmt.Sprintf("Compact context (%s)", truncateStr(r, 36))
		}
		return "Compact context"
	case "invoke_subagent":
		return "Spawn subagent(s)"
	case "manage_unjess":
		act := strings.TrimSpace(fmt.Sprint(args["action"]))
		target := strings.TrimSpace(fmt.Sprint(args["name"]))
		if target == "" || target == "<nil>" {
			target = strings.TrimSpace(fmt.Sprint(args["id"]))
		}
		if target == "" || target == "<nil>" {
			target = strings.TrimSpace(fmt.Sprint(args["url"]))
		}
		if target != "" && target != "<nil>" {
			return fmt.Sprintf("Manage Unjess (%s): %s", act, truncateStr(target, 36))
		}
		return fmt.Sprintf("Manage Unjess (%s)", act)
	default:
		for _, k := range []string{"path", "file_path", "target_file", "command", "query", "pattern", "url"} {
			if v, ok := args[k]; ok && v != nil {
				s := fmt.Sprint(v)
				if s != "" && s != "<nil>" {
					return fmt.Sprintf("Tool: %s (%s)", name, truncateStr(s, 42))
				}
			}
		}
		return fmt.Sprintf("Tool: %s", name)
	}
}

func (hm *HarnessManager) buildHarnessConfigPrompt(activeModel, activeProvider, turnMode string) string {
	subModel := "inherit"
	askSub := false
	strictSandbox := false
	if hm.settings != nil {
		if hm.settings.SubagentModel != "" {
			subModel = hm.settings.SubagentModel
		}
		askSub = hm.settings.AskBeforeSubagentSpawn || hm.settings.SubagentModel == "ask"
		strictSandbox = hm.settings.StrictWorkspaceSandbox
	}
	var sb strings.Builder
	sb.WriteString("<harness_configuration>\n")
	sb.WriteString(fmt.Sprintf("- Active Main Model: %s (Provider: %s)\n", activeModel, activeProvider))
	switch strings.ToLower(turnMode) {
	case "plan":
		sb.WriteString("- Execution Mode: Plan (Architecture & Planning mode: write_file and edit_file on project source files are locked until a formal plan is submitted via propose_plan and approved by the user. You MAY freely write temporary diagnostic scripts under scratch/ or .tmp/ if needed to investigate the environment. Run read_file, grep_search, and find_by_name freely to inspect the workspace, use ask_question to clarify requirements, then call propose_plan to present your plan for approval.)\n")
	case "supervised":
		sb.WriteString("- Execution Mode: Supervised (Commands require user approval before execution)\n")
	default:
		if strictSandbox {
			sb.WriteString("- Execution Mode: Autonomous (Commands run automatically without prompt, confined strictly to the active workspace directory.)\n")
		} else {
			sb.WriteString("- Execution Mode: Autonomous (Commands run automatically without prompt. Stay focused on the active workspace by default; you can read, list, search, or inspect external absolute paths outside the workspace only when the user explicitly requests it, while writing generated docs/code inside the active workspace unless asked otherwise.)\n")
		}
	}
	if strictSandbox {
		sb.WriteString("- Workspace Isolation: STRICT SANDBOX ENABLED (strictly confined to the active workspace directory; do NOT read, search, write, or execute commands targeting files outside the active workspace).\n")
	} else {
		sb.WriteString("- Workspace Isolation: Standard (cross-folder access available only when explicitly requested; can be locked down via Strict Workspace Sandbox in Settings).\n")
	}
	sb.WriteString(fmt.Sprintf("- Subagent Default Model Setting: %s\n", subModel))
	if askSub {
		sb.WriteString("- Subagent Spawn Approval UI: ENABLED ('Ask Me Before Spawning'). Whenever you call invoke_subagent, the Unjess UI automatically intercepts the tool call and displays an interactive Model Picker card to the user pre-filled with the 'model' you suggested for each worker. Do NOT hesitate to call invoke_subagent or ask in plain text first — calling invoke_subagent IS how the user gets the interactive model picker card!\n")
	} else {
		sb.WriteString(fmt.Sprintf("- Subagent Spawn Approval UI: AUTOMATIC (subagents spawn immediately using your specified 'model' or default '%s'). If the user specifically asks to pick/approve models for subagents in the UI, pass ask_user: true in invoke_subagent.\n", subModel))
	}
	sb.WriteString("</harness_configuration>\n\n")
	sb.WriteString("<unjess_self_knowledge>\n")
	sb.WriteString(fmt.Sprintf("You are Unjess v%s, an autonomous AI coding & security engineering harness running as a native Rust/WebView2 Desktop App (`Unjess.exe`), a high-concurrency Go Daemon (`unjessd.exe`), and a full-parity terminal CLI (`unjess` / `njss`).\n", version.Current))
	sb.WriteString("- Shared State Directory (`~/.unjess/`): Both Desktop and CLI share `config.yaml` (settings), `keys.yaml` (API keys), `custom_providers.json` (dynamic OpenAI-compatible AI providers), `mcp.json` (MCP servers), `skills/` (installed SKILL.md modules), `custom_tools/` (synthesized tools), and `memory/memories.json`.\n")
	sb.WriteString("- 4 Execution Modes + Optional Strict Workspace Sandbox: `Autonomous` (auto-runs tools; cross-folder access when requested, or strictly locked to active workspace with `Strict Workspace Sandbox` enabled), `Supervised` (prompts user before `run_command`), `Plan` (read-only discovery until `propose_plan` is approved), and `Duel` (Red Team vs. White Team Security Arena via `run_security_duel`).\n")
	sb.WriteString("- Slash Commands & Prompt Toggles: `/plan` (switch to Plan mode), `/duel` (launch Security Duel), `/compact` (summarize & compress conversation context), `/budget` & `/context` (inspect token usage & context window), `/caveman` (ultra-concise output mode), `/ponytail` (Ponytail persona toggle), plus `@file`, `@git status`, and `@git diff` context mentions.\n")
	sb.WriteString("- Live Self-Customization (No Recompile Needed): Whenever the user asks you to add a new AI API provider (e.g. DeepSeek, Together, Fireworks, Perplexity, SambaNova, vLLM, or any OpenAI-compatible endpoint), add/remove an MCP server, or create/install a Skill from GitHub or scratch, call `manage_unjess` (`add_provider`, `remove_provider`, `list_providers`, `add_mcp`, `remove_mcp`, `save_skill`, `install_skill_github`, `delete_skill`). To synthesize a brand-new executable tool in Python, PowerShell, Node, or Go, call `synthesize_tool`.\n")
	sb.WriteString("</unjess_self_knowledge>")
	return sb.String()
}

func buildWorkspaceOverviewPrompt(wsPath string) string {
	var sb strings.Builder
	sb.WriteString("<workspace_overview>\n")
	sb.WriteString(fmt.Sprintf("Root: %s\n", wsPath))

	gitInfo := workspace.GetGitInfo(wsPath)
	if gitInfo.Branch != "" {
		dirtyStr := "clean"
		if gitInfo.IsDirty || gitInfo.ChangedCount > 0 {
			dirtyStr = fmt.Sprintf("dirty (%d changed files)", gitInfo.ChangedCount)
		}
		sb.WriteString(fmt.Sprintf("Git: branch '%s', status: %s\n", gitInfo.Branch, dirtyStr))
	} else {
		sb.WriteString("Git: not a git repository or git unavailable\n")
	}

	entries, err := os.ReadDir(wsPath)
	if err == nil && len(entries) > 0 {
		sb.WriteString("Top-level entries:\n")
		limit := 40
		if len(entries) < limit {
			limit = len(entries)
		}
		var entryNames []string
		for _, e := range entries[:limit] {
			name := e.Name()
			if e.IsDir() {
				name += "/"
			}
			entryNames = append(entryNames, name)
		}
		sb.WriteString(strings.Join(entryNames, ", "))
		if len(entries) > limit {
			sb.WriteString(fmt.Sprintf(" ... (%d more)", len(entries)-limit))
		}
		sb.WriteString("\n")
	}

	// Surface discovered test suites (e.g. workspace tests/ or container /tests) and parity/recovery artifacts
	var testLocations []string
	for _, td := range []string{filepath.Join(wsPath, "tests"), filepath.Join(wsPath, "test")} {
		if tEntries, errT := os.ReadDir(td); errT == nil && len(tEntries) > 0 {
			var names []string
			for i, te := range tEntries {
				if i >= 12 {
					names = append(names, "...")
					break
				}
				names = append(names, te.Name())
			}
			relTd, _ := filepath.Rel(wsPath, td)
			testLocations = append(testLocations, fmt.Sprintf("%s/ (%s)", filepath.ToSlash(relTd), strings.Join(names, ", ")))
		}
	}
	if runtime.GOOS != "windows" {
		if tEntries, errT := os.ReadDir("/tests"); errT == nil && len(tEntries) > 0 {
			var names []string
			for i, te := range tEntries {
				if i >= 12 {
					names = append(names, "...")
					break
				}
				names = append(names, te.Name())
			}
			testLocations = append(testLocations, fmt.Sprintf("/tests/ (%s)", strings.Join(names, ", ")))
		}
	}
	if len(testLocations) > 0 {
		sb.WriteString("Discovered test suites: " + strings.Join(testLocations, "; ") + "\n")
	}

	var recoveryArtifacts []string
	for _, sub := range []string{wsPath, filepath.Join(wsPath, "data"), filepath.Join(wsPath, "shards"), filepath.Join(wsPath, "dataset")} {
		if dEntries, errD := os.ReadDir(sub); errD == nil {
			for _, de := range dEntries {
				lowerName := strings.ToLower(de.Name())
				if strings.HasSuffix(lowerName, ".parity") || strings.HasSuffix(lowerName, ".chk") ||
					strings.HasSuffix(lowerName, ".fec") || strings.HasSuffix(lowerName, ".sha256") ||
					strings.HasSuffix(lowerName, ".ecc") || strings.Contains(lowerName, "parity") {
					relP, _ := filepath.Rel(wsPath, filepath.Join(sub, de.Name()))
					recoveryArtifacts = append(recoveryArtifacts, filepath.ToSlash(relP))
					if len(recoveryArtifacts) >= 10 {
						break
					}
				}
			}
		}
	}
	if len(recoveryArtifacts) > 0 {
		sb.WriteString("Discovered data recovery / parity artifacts: " + strings.Join(recoveryArtifacts, ", ") + " (Use exact bitwise parity/checksum reconstruction rather than synthetic imputation)\n")
	}

	ruleCandidates := []string{
		filepath.Join(wsPath, "AGENTS.md"),
		filepath.Join(wsPath, ".agents", "AGENTS.md"),
		filepath.Join(wsPath, "CLAUDE.md"),
		filepath.Join(wsPath, "SKILL.md"),
		filepath.Join(wsPath, "GEMINI.md"),
	}
	for _, ruleFile := range ruleCandidates {
		if data, err := os.ReadFile(ruleFile); err == nil && len(data) > 0 {
			content := strings.TrimSpace(string(data))
			if len(content) > 3000 {
				content = content[:3000] + "\n... [truncated]"
			}
			rel, _ := filepath.Rel(wsPath, ruleFile)
			if rel == "" {
				rel = filepath.Base(ruleFile)
			}
			sb.WriteString(fmt.Sprintf("\n[Project Rules from %s]:\n%s\n", rel, content))
			break
		}
	}

	planPath := filepath.Join(wsPath, "PLAN.md")
	if data, err := os.ReadFile(planPath); err == nil && len(data) > 0 {
		content := strings.TrimSpace(string(data))
		if len(content) > 2500 {
			content = content[:2500] + "\n... [truncated]"
		}
		sb.WriteString(fmt.Sprintf("\n[Active Project Plan from PLAN.md]:\n%s\n", content))
	}

	sb.WriteString("</workspace_overview>")
	return sb.String()
}

func buildConversationHistoryMessages(conv map[string]any, currentPrompt string, currentImages []llm.ImageAttachment, includeToolSummaries ...bool) []llm.Message {
	withToolSummary := true
	if len(includeToolSummaries) > 0 {
		withToolSummary = includeToolSummaries[0]
	}
	var histMessages []llm.Message
	rawTurns, _ := conv["turns"].([]any)
	var histTurns []any
	if len(rawTurns) > 1 {
		// Note: userTurn was already appended to conv["turns"], so exclude the last turn
		histTurns = rawTurns[:len(rawTurns)-1]
	}

	// If this conversation has a non-destructive compaction checkpoint, feed the compacted summary
	// plus only the uncompacted turns to the LLM while keeping full visual history intact for the UI.
	compactedSummary, _ := conv["compacted_summary"].(string)
	compactedUpTo := 0
	switch v := conv["compacted_up_to"].(type) {
	case int:
		compactedUpTo = v
	case int64:
		compactedUpTo = int(v)
	case float64:
		compactedUpTo = int(v)
	}
	if strings.TrimSpace(compactedSummary) != "" && compactedUpTo > 0 {
		histMessages = append(histMessages, llm.Message{
			Role:    "assistant",
			Content: compactedSummary,
		})
		if compactedUpTo < len(histTurns) {
			histTurns = histTurns[compactedUpTo:]
		} else {
			histTurns = nil
		}
	}

	if len(histTurns) > 24 {
		histTurns = histTurns[len(histTurns)-24:]
	}

	for idx, tItem := range histTurns {
		tm, ok := tItem.(map[string]any)
		if !ok {
			continue
		}
		role := strings.ToLower(strings.TrimSpace(fmt.Sprint(tm["role"])))

		if role == "user" {
			text := strings.TrimSpace(fmt.Sprint(tm["text"]))
			var turnImages []llm.ImageAttachment
			// Extract images if within the last 2 turns of the conversation
			if idx >= len(histTurns)-2 {
				if rawImgs, ok := tm["images"].([]any); ok {
					for _, item := range rawImgs {
						if m, ok := item.(map[string]any); ok {
							dataURL := fmt.Sprint(m["data_url"])
							if dataURL == "" || dataURL == "<nil>" {
								dataURL = fmt.Sprint(m["data"])
							}
							if dataURL != "" && dataURL != "<nil>" {
								mime := fmt.Sprint(m["mime_type"])
								if mime == "" || mime == "<nil>" {
									mime = "image/png"
								}
								cleanData := dataURL
								if commaIdx := strings.Index(cleanData, ","); commaIdx != -1 && strings.HasPrefix(cleanData, "data:") {
									cleanData = cleanData[commaIdx+1:]
								}
								turnImages = append(turnImages, llm.ImageAttachment{
									Name:     fmt.Sprint(m["name"]),
									MimeType: mime,
									Data:     cleanData,
								})
							}
						}
					}
				}
			}
			histMessages = append(histMessages, llm.Message{
				Role:    "user",
				Content: text,
				Images:  turnImages,
			})
		} else if role == "agent" || role == "assistant" {
			var summaryParts []string

			// Tool calls
			var rawTools []any
			if tcList, ok := tm["toolCalls"].([]any); ok {
				rawTools = tcList
			} else if tcList, ok := tm["toolCalls"].([]tools.ToolCallRecord); ok {
				for _, tc := range tcList {
					rawTools = append(rawTools, map[string]any{
						"name":      tc.Name,
						"arguments": tc.Arguments,
						"result":    tc.Result,
						"status":    tc.Status,
					})
				}
			}
			if len(rawTools) > 0 {
				// Select the most informative tool calls:
				// Always keep all mutating calls (write_file, edit_file, delete_file, revert_file)
				// plus the most recent (tail) tool calls where final verification and state live,
				// instead of keeping only the first 12 exploratory calls and dropping the final work!
				const maxToolSummaryLines = 18
				selectedIndices := make([]int, 0, maxToolSummaryLines)
				if len(rawTools) <= maxToolSummaryLines {
					for i := range rawTools {
						selectedIndices = append(selectedIndices, i)
					}
				} else {
					keepSet := make(map[int]bool, maxToolSummaryLines+4)
					// Keep first 2 calls for initial context
					keepSet[0] = true
					keepSet[1] = true
					// Keep all file-mutating calls across the entire turn
					for i, item := range rawTools {
						if tmMap, ok := item.(map[string]any); ok {
							tName := fmt.Sprint(tmMap["name"])
							if tName == "write_file" || tName == "edit_file" || tName == "delete_file" || tName == "revert_file" {
								keepSet[i] = true
							}
						}
					}
					// Fill remaining budget from the tail (most recent tool calls & final verifications)
					for i := len(rawTools) - 1; i >= 0 && len(keepSet) < maxToolSummaryLines; i-- {
						keepSet[i] = true
					}
					for i := range rawTools {
						if keepSet[i] {
							selectedIndices = append(selectedIndices, i)
						}
					}
				}

				var toolLines []string
				lastIdx := -1
				for _, idx := range selectedIndices {
					if lastIdx != -1 && idx > lastIdx+1 {
						toolLines = append(toolLines, fmt.Sprintf("- [... %d intermediate exploratory tool call(s) omitted ...]", idx-lastIdx-1))
					}
					lastIdx = idx
					if tmMap, ok := rawTools[idx].(map[string]any); ok {
						tName := fmt.Sprint(tmMap["name"])
						tStatus := fmt.Sprint(tmMap["status"])
						keyArg := ""
						if args, ok := tmMap["arguments"].(map[string]any); ok {
							for _, k := range []string{"path", "file_path", "target_file", "command", "query", "pattern", "url", "key"} {
								if v, exists := args[k]; exists && v != nil {
									s := strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(fmt.Sprint(v)), "\r", " "), "\n", "; ")
									if s != "" && s != "<nil>" {
										keyArg = truncateStr(s, 80)
										break
									}
								}
							}
						}
						resClean := strings.ReplaceAll(strings.ReplaceAll(strings.TrimSpace(fmt.Sprint(tmMap["result"])), "\r", " "), "\n", " | ")
						resSnippet := truncateStr(resClean, 220)
						if keyArg != "" {
							toolLines = append(toolLines, fmt.Sprintf("- %s(%s) -> %s: %s", tName, keyArg, tStatus, resSnippet))
						} else {
							toolLines = append(toolLines, fmt.Sprintf("- %s() -> %s: %s", tName, tStatus, resSnippet))
						}
					}
				}
				if len(toolLines) > 0 {
					summaryParts = append(summaryParts, fmt.Sprintf("Executed Tools (%d total, showing key & final steps):\n%s", len(rawTools), strings.Join(toolLines, "\n")))
				}
			}

			// Files touched
			var rawFiles []any
			if fcList, ok := tm["filesCreated"].([]any); ok {
				rawFiles = fcList
			} else if fcMaps, ok := tm["filesCreated"].([]map[string]any); ok {
				for _, fm := range fcMaps {
					rawFiles = append(rawFiles, fm)
				}
			} else if fcList, ok := tm["filesCreated"].([]tools.FileTouch); ok {
				for _, ft := range fcList {
					rawFiles = append(rawFiles, map[string]any{
						"path":   ft.Path,
						"action": ft.Action,
					})
				}
			}
			if len(rawFiles) > 0 {
				var fileLines []string
				for _, f := range rawFiles {
					if fm, ok := f.(map[string]any); ok {
						fileLines = append(fileLines, fmt.Sprintf("%s (%s)", fm["path"], fm["action"]))
					}
				}
				summaryParts = append(summaryParts, "Files Touched: "+strings.Join(fileLines, ", "))
			}

			// Subagents spawned
			if saList, ok := tm["subagents"].([]any); ok && len(saList) > 0 {
				var subLines []string
				for _, sa := range saList {
					if sm, ok := sa.(map[string]any); ok {
						sRole := fmt.Sprint(sm["role"])
						sModel := fmt.Sprint(sm["model"])
						sStatus := fmt.Sprint(sm["status"])
						sResult := truncateStr(strings.TrimSpace(fmt.Sprint(sm["result"])), 200)
						if sResult == "" || sResult == "<nil>" {
							sResult = truncateStr(strings.TrimSpace(fmt.Sprint(sm["current_action"])), 200)
						}
						subLines = append(subLines, fmt.Sprintf("- Subagent %s [%s] (%s): %s", sRole, sModel, sStatus, sResult))
					}
				}
				if len(subLines) > 0 {
					summaryParts = append(summaryParts, "Spawned Subagents:\n"+strings.Join(subLines, "\n"))
				}
			}

			var assistantContent string
			rawText := strings.TrimSpace(fmt.Sprint(tm["text"]))
			// Strip any accidentally echoed [Turn Execution Summary] block from prior turns so models never imitate it
			if strings.HasPrefix(rawText, "[Turn Execution Summary]") {
				if splitIdx := strings.Index(rawText, "\n\n"); splitIdx != -1 {
					rawText = strings.TrimSpace(rawText[splitIdx+2:])
				}
			}
			if withToolSummary && len(summaryParts) > 0 {
				assistantContent = "[Turn Execution Summary]\n" + strings.Join(summaryParts, "\n") + "\n\n"
			} else if !withToolSummary && len(rawTools) > 0 {
				// For text-tool models (like Cvetka in Chat mode), preserve the <tool_call> -> [Rezultat orodja] -> final answer
				// pattern in history so the model sees that prior live answers came from <tool_call>, not from guessing!
				if tmMap, ok := rawTools[len(rawTools)-1].(map[string]any); ok {
					tName := fmt.Sprint(tmMap["name"])
					tArgs, _ := tmMap["arguments"].(map[string]any)
					tRes := truncateStr(strings.TrimSpace(fmt.Sprint(tmMap["result"])), 600)
					callBytes, _ := json.Marshal(map[string]any{
						"name":      tName,
						"arguments": tArgs,
					})
					histMessages = append(histMessages,
						llm.Message{
							Role:    "assistant",
							Content: "<tool_call>" + string(callBytes) + "</tool_call>",
						},
						llm.Message{
							Role:    "user",
							Content: fmt.Sprintf("[Rezultat orodja %s]:\n%s", tName, tRes),
						},
					)
				}
			}
			assistantContent += rawText
			assistantContent = strings.TrimSpace(assistantContent)
			if assistantContent != "" {
				histMessages = append(histMessages, llm.Message{
					Role:    "assistant",
					Content: assistantContent,
				})
			}
		}
	}

	// Budget to ~60,000 characters total across historical messages
	totalChars := 0
	for _, m := range histMessages {
		totalChars += len(m.Content)
	}
	for totalChars > 60000 && len(histMessages) > 2 {
		dropped := histMessages[0]
		histMessages = histMessages[1:]
		totalChars -= len(dropped.Content)
	}

	// Enforce strict role alternation (user <-> assistant)
	var merged []llm.Message
	for _, m := range histMessages {
		if len(merged) == 0 {
			merged = append(merged, m)
			continue
		}
		last := &merged[len(merged)-1]
		if last.Role == m.Role {
			if m.Content != "" {
				if last.Content != "" {
					last.Content += "\n\n" + m.Content
				} else {
					last.Content = m.Content
				}
			}
			if len(m.Images) > 0 {
				last.Images = append(last.Images, m.Images...)
			}
		} else {
			merged = append(merged, m)
		}
	}

	if len(merged) > 0 && merged[0].Role == "assistant" {
		merged = append([]llm.Message{{
			Role:    "user",
			Content: "[Context from prior session]",
		}}, merged...)
	}

	// Append current user turn
	if len(merged) > 0 && merged[len(merged)-1].Role == "user" {
		last := &merged[len(merged)-1]
		if currentPrompt != "" {
			if last.Content != "" {
				last.Content += "\n\n" + currentPrompt
			} else {
				last.Content = currentPrompt
			}
		}
		if len(currentImages) > 0 {
			last.Images = append(last.Images, currentImages...)
		}
	} else {
		merged = append(merged, llm.Message{
			Role:    "user",
			Content: currentPrompt,
			Images:  currentImages,
		})
	}

	return merged
}

var explicitHTTPURLRe = regexp.MustCompile(`https?://[^\s"'<>)\]]+`)

func extractFirstHTTPURL(prompt string) string {
	m := explicitHTTPURLRe.FindString(prompt)
	return strings.TrimRight(m, ".,;:!?")
}

// isNaturalLanguageDuelRequest returns true when the user asks in natural language to enter Duel Mode
// (e.g. "go in duel mode", "switch to duel mode", "run a security duel").
func isNaturalLanguageDuelRequest(prompt string) bool {
	lower := strings.ToLower(strings.TrimSpace(prompt))
	if lower == "" {
		return false
	}
	duelPhrases := []string{
		"go in duel mode",
		"go into duel mode",
		"switch to duel mode",
		"enter duel mode",
		"start duel mode",
		"use duel mode",
		"activate duel mode",
		"turn on duel mode",
		"in duel mode",
		"security duel",
		"red vs white duel",
		"red vs. white duel",
	}
	for _, phrase := range duelPhrases {
		if strings.Contains(lower, phrase) {
			return true
		}
	}
	return false
}

// extractProtectedPathsFromPrompt extracts negative file constraints (e.g., "Do not modify /app/run_pretrain.sh")
// from task instructions to protect them against destructive agent actions.
func extractProtectedPathsFromPrompt(prompt string) []string {
	if strings.TrimSpace(prompt) == "" {
		return nil
	}
	re := regexp.MustCompile(`(?i)(?:do\s+not|never|must\s+not)\s+(?:modify|edit|change|touch|delete|overwrite|alter)(?:\s+the\s+file)?\s+['"\x60]?([a-zA-Z0-9_./\\-]+\.[a-zA-Z0-9_]+|/app/[a-zA-Z0-9_./\\-]+)['"\x60]?`)
	matches := re.FindAllStringSubmatch(prompt, -1)
	if len(matches) == 0 {
		return nil
	}
	var paths []string
	seen := make(map[string]bool)
	for _, m := range matches {
		if len(m) > 1 {
			target := strings.TrimSpace(m[1])
			target = strings.Trim(target, `'".,;:`)
			if target != "" && !seen[target] {
				seen[target] = true
				paths = append(paths, target)
			}
		}
	}
	return paths
}

// buildActiveToolDefinitions constructs the active listed tool surface for a turn,
// combining core listed tools, contextually unlocked deferred tools, and MCP tools.
func compactContextToolDefinition() map[string]any {
	desc := "Summarize and compact older turns/tool outputs in this conversation to free context window space and prevent context rot. Call proactively after completing a large exploration phase or when the live resource meter shows high context usage."
	params := map[string]any{
		"type": "object",
		"properties": map[string]any{
			"reason": map[string]any{
				"type":        "string",
				"description": "Optional brief reason for compacting now (e.g., finished exploration, starting implementation).",
			},
		},
	}
	return map[string]any{
		"type":        "function",
		"name":        "compact_context",
		"description": desc,
		"function": map[string]any{
			"name":        "compact_context",
			"description": desc,
			"parameters":  params,
		},
		"parameters": params,
	}
}

func formatLiveResourceMeter(ctxTokens, modelLimit, safeBudget int, costUSD float64, elapsedSec, step, maxSteps int) string {
	if safeBudget <= 0 {
		safeBudget = 110000
	}
	if modelLimit <= 0 {
		modelLimit = 200000
	}
	pct := int(float64(ctxTokens) / float64(safeBudget) * 100.0)
	if pct > 100 {
		pct = 100
	}
	fmtTok := func(n int) string {
		if n >= 1000000 {
			return fmt.Sprintf("%.1fM", float64(n)/1000000.0)
		}
		if n >= 1000 {
			return fmt.Sprintf("%dk", n/1000)
		}
		return fmt.Sprintf("%d", n)
	}
	return fmt.Sprintf("[Meter: ctx ~%s/%s (%d%% of %s safe budget) | cost $%.4f | time %ds | step %d/%d]",
		fmtTok(ctxTokens), fmtTok(modelLimit), pct, fmtTok(safeBudget), costUSD, elapsedSec, step, maxSteps)
}

func mcpToolToDef(t mcp.ToolInfo) map[string]any {
	params := t.Parameters
	if params == nil {
		params = map[string]any{"type": "object", "properties": map[string]any{}}
	}
	return map[string]any{
		"type":        "function",
		"name":        t.PrefixedName,
		"description": t.Description,
		"function": map[string]any{
			"name":        t.PrefixedName,
			"description": t.Description,
			"parameters":  params,
		},
		"parameters": params,
	}
}

func toolDefName(td map[string]any) string {
	if n, _ := td["name"].(string); n != "" {
		return n
	}
	if fn, ok := td["function"].(map[string]any); ok {
		if n, _ := fn["name"].(string); n != "" {
			return n
		}
	}
	return ""
}

func sortToolDefs(defs []map[string]any) {
	sort.Slice(defs, func(i, j int) bool {
		return toolDefName(defs[i]) < toolDefName(defs[j])
	})
}

func ensureMCPDiscoveryTools(defs []map[string]any, includeCall bool, disabledTools map[string]bool) []map[string]any {
	present := make(map[string]bool, len(defs))
	for _, td := range defs {
		if n := toolDefName(td); n != "" {
			present[n] = true
		}
	}
	want := []string{"mcp_search"}
	if includeCall {
		want = append(want, "mcp_call")
	}
	needLookup := false
	for _, w := range want {
		if !present[w] && !disabledTools[w] {
			needLookup = true
			break
		}
	}
	if needLookup {
		allCore := tools.CoreToolDefinitions()
		coreByName := make(map[string]map[string]any, len(allCore))
		for _, cd := range allCore {
			if n := toolDefName(cd); n != "" {
				coreByName[n] = cd
			}
		}
		for _, w := range want {
			if !present[w] && !disabledTools[w] {
				if cd, ok := coreByName[w]; ok {
					defs = append(defs, cd)
					present[w] = true
				}
			}
		}
	}
	return defs
}

// buildActiveToolDefinitions constructs the active listed tool surface for a turn using lazy MCP:
// only explicitly Eager MCP tools are attached directly, and mcp_search/mcp_call are always included
// whenever MCP servers are connected so hundreds of MCP schemas never bloat the prompt.
func buildActiveToolDefinitions(turnMode, prompt string, hasImages bool, unlocked map[string]bool, eagerMCPTools []mcp.ToolInfo, disabledTools map[string]bool, hasMCPServers ...bool) []map[string]any {
	if strings.EqualFold(turnMode, "Freehand") {
		allDefs := tools.ListedToolDefinitions("Autonomous", prompt, hasImages, nil)
		freehandDefs := make([]map[string]any, 0, 2)
		for _, td := range allDefs {
			name := toolDefName(td)
			if name == "run_command" && !disabledTools[name] {
				freehandDefs = append(freehandDefs, td)
				break
			}
		}
		if !disabledTools["compact_context"] {
			freehandDefs = append(freehandDefs, compactContextToolDefinition())
		}
		return freehandDefs
	}

	toolDefs := tools.ListedToolDefinitions(turnMode, prompt, hasImages, unlocked)
	if !strings.EqualFold(turnMode, "Chat") {
		toolDefs = append(toolDefs, compactContextToolDefinition())
	}

	mcpActive := len(eagerMCPTools) > 0 || (len(hasMCPServers) > 0 && hasMCPServers[0])
	if !strings.EqualFold(turnMode, "Chat") && mcpActive {
		toolDefs = ensureMCPDiscoveryTools(toolDefs, true, disabledTools)
	}

	sortedEager := make([]mcp.ToolInfo, len(eagerMCPTools))
	copy(sortedEager, eagerMCPTools)
	sort.Slice(sortedEager, func(i, j int) bool {
		return sortedEager[i].PrefixedName < sortedEager[j].PrefixedName
	})
	for _, t := range sortedEager {
		toolDefs = append(toolDefs, mcpToolToDef(t))
	}

	if len(disabledTools) > 0 {
		filtered := make([]map[string]any, 0, len(toolDefs))
		for _, td := range toolDefs {
			name := toolDefName(td)
			if !disabledTools[name] {
				filtered = append(filtered, td)
			}
		}
		toolDefs = filtered
	}
	sortToolDefs(toolDefs)
	return toolDefs
}

// buildActiveToolDefinitionsForSubagent constructs the lazy-MCP-aware tool list for subagents.
// Read-only subagents may discover MCP schemas via mcp_search, but NEVER receive mcp_call.
func buildActiveToolDefinitionsForSubagent(isReadOnly bool, eagerMCPTools []mcp.ToolInfo, hasMCPServers bool) []map[string]any {
	var toolDefs []map[string]any
	if isReadOnly {
		toolDefs = tools.ReadOnlySubagentToolDefinitions()
	} else {
		toolDefs = tools.SubagentToolDefinitions()
	}
	mcpActive := hasMCPServers || len(eagerMCPTools) > 0
	if mcpActive {
		toolDefs = ensureMCPDiscoveryTools(toolDefs, !isReadOnly, nil)
	}
	sortedEager := make([]mcp.ToolInfo, len(eagerMCPTools))
	copy(sortedEager, eagerMCPTools)
	sort.Slice(sortedEager, func(i, j int) bool {
		return sortedEager[i].PrefixedName < sortedEager[j].PrefixedName
	})
	for _, t := range sortedEager {
		toolDefs = append(toolDefs, mcpToolToDef(t))
	}
	// Extra safety: never leave mcp_call inside read-only subagents.
	if isReadOnly {
		filtered := make([]map[string]any, 0, len(toolDefs))
		for _, td := range toolDefs {
			if toolDefName(td) != "mcp_call" {
				filtered = append(filtered, td)
			}
		}
		toolDefs = filtered
	}
	sortToolDefs(toolDefs)
	return toolDefs
}

// formatCompactMCPServerSummaries renders a compact, deterministic <connected_mcp_servers> block
// (~100 tokens total vs ~5-8k tokens when dumping every tool name).
func formatCompactMCPServerSummaries(summaries []mcp.ServerSummary) string {
	if len(summaries) == 0 {
		return ""
	}
	sorted := make([]mcp.ServerSummary, len(summaries))
	copy(sorted, summaries)
	sort.Slice(sorted, func(i, j int) bool {
		return sorted[i].Name < sorted[j].Name
	})
	var sb strings.Builder
	sb.WriteString("<connected_mcp_servers>\n")
	sb.WriteString("Connected MCP servers (lazy loading enabled — call `mcp_search` for schemas and `mcp_call` to invoke):\n")
	for _, s := range sorted {
		status := "connected"
		if !s.Connected {
			status = "disconnected"
		}
		modeTag := ""
		if s.Eager {
			modeTag = ", eager"
		}
		line := fmt.Sprintf("- %s (%d tools, %s%s)", s.Name, s.ToolCount, status, modeTag)
		if summary := strings.TrimSpace(s.Summary); summary != "" {
			line += ": " + truncateStr(summary, 120)
		}
		sb.WriteString(line + "\n")
	}
	sb.WriteString("</connected_mcp_servers>\n\n")
	return sb.String()
}

// estimateToolDefsTokens computes an unwrapped token estimate for active tool definitions
// (avoiding the ~2x over-count from duplicated top-level + function.parameters fields).
func estimateToolDefsTokens(toolDefs []map[string]any, charsPerToken float64) int {
	if len(toolDefs) == 0 {
		return 0
	}
	if charsPerToken <= 0 {
		charsPerToken = 4.0
	}
	type unwrappedTool struct {
		Name        string         `json:"name"`
		Description string         `json:"description,omitempty"`
		Parameters  map[string]any `json:"parameters,omitempty"`
	}
	items := make([]unwrappedTool, 0, len(toolDefs))
	for _, td := range toolDefs {
		ut := unwrappedTool{
			Name: toolDefName(td),
		}
		if d, ok := td["description"].(string); ok {
			ut.Description = d
		}
		if fn, ok := td["function"].(map[string]any); ok {
			if ut.Description == "" {
				if d, ok := fn["description"].(string); ok {
					ut.Description = d
				}
			}
			if p, ok := fn["parameters"].(map[string]any); ok {
				ut.Parameters = p
			}
		}
		if ut.Parameters == nil {
			if p, ok := td["parameters"].(map[string]any); ok {
				ut.Parameters = p
			}
		}
		items = append(items, ut)
	}
	raw, err := json.Marshal(items)
	if err != nil {
		return 0
	}
	return int(float64(len(raw)) / charsPerToken)
}

// buildPromptCacheKey builds a deterministic <=64-char cache routing key per conversation.
func buildPromptCacheKey(convID string) string {
	clean := strings.TrimSpace(convID)
	if clean == "" {
		return ""
	}
	if len(clean) <= 56 {
		return "unjess-" + clean
	}
	sum := sha256.Sum256([]byte(clean))
	return "unjess-" + hex.EncodeToString(sum[:16])
}

func buildProtectedFilesReminder(protected []string) string {
	if len(protected) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("### LOCKED / PROTECTED FILES (Task Specification Constraint):\nThe following files are strictly read-only and MUST NOT be edited, overwritten, or modified:\n")
	for _, p := range protected {
		b.WriteString(fmt.Sprintf("- `%s`\n", p))
	}
	b.WriteString("Any attempt to modify these files will be rejected with PermissionDenied.\n")
	return b.String()
}

// shouldInjectSubagentModelCatalog returns true only when the task prompt mentions
// subagents, parallel delegation, or multi-model orchestration, avoiding 25-model
// list noise on standard single-agent coding tasks.
func shouldInjectSubagentModelCatalog(prompt string) bool {
	lower := strings.ToLower(prompt)
	keywords := []string{"subagent", "parallel", "delegate", "worker", "multi-agent", "models", "spawn"}
	for _, kw := range keywords {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}

func shouldInjectBenchmarkInvariants(prompt string) bool {
	lower := strings.ToLower(prompt)
	keywords := []string{
		"parity", "shard", "corrupt", "pde", "kuramoto", "burgers", "kdv", "etdrk",
		"stft", "polyphonic", "musicxml", "midi", "soprano", "latex", "grader",
		"equivalence", "nobody", "privilege", "next.js", "suspense", "/tests/",
	}
	for _, kw := range keywords {
		if strings.Contains(lower, kw) {
			return true
		}
	}
	return false
}
