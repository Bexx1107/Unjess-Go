package agent

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"unjess-daemon/internal/config"
	"unjess-daemon/internal/mcp"
	"unjess-daemon/internal/memory"
	"unjess-daemon/internal/modelreg"
	"unjess-daemon/internal/skills"
	"unjess-daemon/internal/version"
	"unjess-daemon/internal/workspace"
)

func resolveTurnWorkspace(hm *HarnessManager, req ChatTurnRequest) (wsPath string, reqIsQuick bool, err error) {
	wsPath = strings.TrimSpace(req.Workspace)
	reqIsQuick = wsPath == "__quick__"
	if reqIsQuick {
		wsPath = ""
	}
	if wsPath == "" {
		if reqIsQuick {
			if def, defErr := workspace.DefaultQuickWorkspace(); defErr == nil {
				wsPath = def
			}
		} else {
			wsPath = hm.ActiveWorkspace()
		}
	}
	if wsPath == "" {
		def, defErr := workspace.DefaultQuickWorkspace()
		if defErr != nil {
			return "", reqIsQuick, defErr
		}
		wsPath = def
	}
	absWS, absErr := filepath.Abs(wsPath)
	if absErr != nil {
		return "", reqIsQuick, fmt.Errorf("invalid workspace path: %w", absErr)
	}
	_ = os.MkdirAll(absWS, 0755)
	return absWS, reqIsQuick, nil
}

// handleImmediateSlashCommand handles /compact, /budget, /price, and /context shortcuts.
// Must be called with hm.mu held; if handled == true, it saves state and releases hm.mu before returning.
func handleImmediateSlashCommand(hm *HarnessManager, convID, wsPath, cleanPrompt string, conv map[string]any) (map[string]any, bool, error) {
	lower := strings.ToLower(cleanPrompt)
	if lower == "/autocompact" || strings.HasPrefix(lower, "/autocompact ") {
		rawArgs := strings.TrimSpace(cleanPrompt[len("/autocompact"):])
		applyAll := false
		filtered := make([]string, 0, 2)
		for _, f := range strings.Fields(rawArgs) {
			fl := strings.ToLower(f)
			if fl == "--all" || fl == "all" || fl == "-a" {
				applyAll = true
				continue
			}
			filtered = append(filtered, f)
		}

		activeModel := ""
		activeProvider := ""
		if conv != nil {
			if m, ok := conv["model"].(string); ok {
				activeModel = strings.TrimSpace(m)
			}
			if p, ok := conv["provider"].(string); ok {
				activeProvider = strings.TrimSpace(p)
			}
		}
		ctxOv := 0
		if hm.settings != nil {
			if activeModel == "" {
				activeModel = hm.settings.Model
			}
			if activeProvider == "" {
				activeProvider = hm.settings.Provider
			}
			ctxOv = hm.settings.ContextWindowOverride
		}
		resolvedProv := modelreg.DetectProvider(activeModel, activeProvider)
		defaultSpec := modelreg.LookupWithOverrides(resolvedProv, activeModel, modelreg.Overrides{ContextWindowOverride: ctxOv})

		var reply string
		if len(filtered) == 0 || strings.EqualFold(filtered[0], "status") {
			curOv := 0
			globalOv := 0
			var perModelCount int
			if hm.settings != nil {
				curOv = hm.settings.EffectiveAutoCompactOverride(activeModel)
				globalOv = hm.settings.AutoCompactTokens
				perModelCount = len(hm.settings.AutoCompactOverrides)
			}
			effSpec := modelreg.LookupWithOverrides(resolvedProv, activeModel, modelreg.Overrides{
				ContextWindowOverride: ctxOv,
				AutoCompactOverride:   curOv,
			})
			_ = hm.saveStateLocked()
			hm.mu.Unlock()
			reply = fmt.Sprintf(
				"### Auto-Compact Threshold\n\n"+
					"- **Active Model**: `%s` (window `%dk`)\n"+
					"- **Effective Threshold**: **`%dk`** tokens (model default: `%dk`)\n"+
					"- **Global Override**: `%s` | **Per-model overrides**: `%d`\n\n"+
					"**Usage:**\n"+
					"- `/autocompact 400k` — set for `%s`\n"+
					"- `/autocompact 400k --all` — set globally for all models\n"+
					"- `/autocompact 1m` or `/autocompact max` — raise near full window (clamped to 95%%)\n"+
					"- `/autocompact default` or `/autocompact default --all` — reset to model default",
				activeModel, defaultSpec.ContextWindow/1000,
				effSpec.AutoCompactTokens/1000, defaultSpec.AutoCompactTokens/1000,
				func() string {
					if globalOv > 0 {
						return fmt.Sprintf("%dk", globalOv/1000)
					}
					return "default"
				}(),
				perModelCount, activeModel,
			)
		} else {
			parsed, parseErr := modelreg.ParseTokenBudget(filtered[0], defaultSpec.ContextWindow)
			if parseErr != nil {
				_ = hm.saveStateLocked()
				hm.mu.Unlock()
				return nil, true, parseErr
			}
			if hm.settings == nil {
				hm.settings = config.LoadConfig()
			}
			if hm.settings.AutoCompactOverrides == nil {
				hm.settings.AutoCompactOverrides = make(map[string]int)
			}
			if applyAll {
				hm.settings.AutoCompactTokens = parsed
			} else {
				mKey := strings.ToLower(strings.TrimSpace(activeModel))
				if parsed <= 0 {
					delete(hm.settings.AutoCompactOverrides, mKey)
				} else {
					hm.settings.AutoCompactOverrides[mKey] = parsed
				}
			}
			if saveErr := config.SaveConfig(hm.settings); saveErr != nil {
				_ = hm.saveStateLocked()
				hm.mu.Unlock()
				return nil, true, saveErr
			}
			effSpec := modelreg.LookupWithOverrides(resolvedProv, activeModel, modelreg.Overrides{
				ContextWindowOverride: ctxOv,
				AutoCompactOverride:   hm.settings.EffectiveAutoCompactOverride(activeModel),
			})
			_ = hm.saveStateLocked()
			hm.mu.Unlock()
			if parsed <= 0 {
				if applyAll {
					reply = fmt.Sprintf("Reset **global** auto-compact threshold to model defaults (`%s` now compacts at **`%dk`**).", activeModel, effSpec.AutoCompactTokens/1000)
				} else {
					reply = fmt.Sprintf("Reset auto-compact threshold for `%s` to default (**`%dk`** tokens).", activeModel, effSpec.AutoCompactTokens/1000)
				}
			} else if applyAll {
				reply = fmt.Sprintf("Set **global** auto-compact threshold to **`%dk`** tokens (`%s` effective: **`%dk`**).", parsed/1000, activeModel, effSpec.AutoCompactTokens/1000)
			} else {
				reply = fmt.Sprintf("Set auto-compact threshold for `%s` to **`%dk`** tokens.", activeModel, effSpec.AutoCompactTokens/1000)
			}
		}

		hm.mu.Lock()
		turn := map[string]any{
			"id":        "turn_" + generateID(8),
			"role":      "agent",
			"text":      reply,
			"timestamp": time.Now().Format("15:04"),
		}
		if refreshed := hm.findConversationLocked(convID); refreshed != nil {
			turns, _ := refreshed["turns"].([]any)
			refreshed["turns"] = append(turns, turn)
			refreshed["updated_at"] = time.Now().Unix()
			conv = refreshed
			_ = hm.saveStateLocked()
		}
		hm.mu.Unlock()

		return map[string]any{
			"status":          "ok",
			"turn":            turn,
			"settings":        config.SerializeSettingsDict(hm.settings),
			"conversation":    slimConversationForClient(conv),
			"workspace_files": workspace.ListWorkspaceFiles(wsPath, 400),
			"git_info":        workspace.GetGitInfo(wsPath),
		}, true, nil
	}

	if strings.HasPrefix(lower, "/compact") {
		_ = hm.saveStateLocked()
		hm.mu.Unlock()
		compactedConv, err := hm.CompactConversation(convID)
		if err != nil {
			return nil, true, err
		}
		beforeTok, _ := compactedConv["before_tokens"].(int)
		afterTok, _ := compactedConv["after_tokens"].(int)
		mode, _ := compactedConv["compaction_mode"].(string)
		msg := "Conversation context compacted successfully. Previous turns have been summarized."
		if beforeTok > 0 || afterTok > 0 {
			msg = fmt.Sprintf("Conversation context compacted (~%dk -> ~%dk tokens, mode: %s). Previous turns have been summarized.", beforeTok/1000, afterTok/1000, mode)
		}
		return map[string]any{
			"status": "ok",
			"turn": map[string]any{
				"id":        "turn_" + generateID(8),
				"role":      "agent",
				"text":      msg,
				"timestamp": time.Now().Format("15:04"),
			},
			"compaction": map[string]any{
				"before_tokens":   beforeTok,
				"after_tokens":    afterTok,
				"compaction_mode": mode,
				"summary_len":     compactedConv["summary_len"],
			},
			"conversation":    slimConversationForClient(compactedConv),
			"workspace_files": workspace.ListWorkspaceFiles(wsPath, 400),
			"git_info":        workspace.GetGitInfo(wsPath),
		}, true, nil
	}

	if strings.HasPrefix(lower, "/budget") || strings.HasPrefix(lower, "/price") {
		_ = hm.saveStateLocked()
		hm.mu.Unlock()
		summary := hm.GetUsageSummary(convID)
		mdReport, _ := summary["markdown_report"].(string)
		if mdReport == "" {
			mdReport = "No usage records available yet."
		}
		return map[string]any{
			"status": "ok",
			"turn": map[string]any{
				"id":        "turn_" + generateID(8),
				"role":      "agent",
				"text":      mdReport,
				"timestamp": time.Now().Format("15:04"),
			},
			"usage_summary":   summary,
			"conversation":    slimConversationForClient(conv),
			"workspace_files": workspace.ListWorkspaceFiles(wsPath, 400),
			"git_info":        workspace.GetGitInfo(wsPath),
		}, true, nil
	}

	if strings.HasPrefix(lower, "/context") {
		_ = hm.saveStateLocked()
		hm.mu.Unlock()
		ctxUsage := hm.GetContextUsage(convID)
		mdReport, _ := ctxUsage["markdown_report"].(string)
		if mdReport == "" {
			mdReport = "No context data available."
		}
		return map[string]any{
			"status": "ok",
			"turn": map[string]any{
				"id":        "turn_" + generateID(8),
				"role":      "agent",
				"text":      mdReport,
				"timestamp": time.Now().Format("15:04"),
			},
			"context_usage":   ctxUsage,
			"conversation":    slimConversationForClient(conv),
			"workspace_files": workspace.ListWorkspaceFiles(wsPath, 400),
			"git_info":        workspace.GetGitInfo(wsPath),
		}, true, nil
	}

	return nil, false, nil
}

func parsePromptSlashModifiers(req *ChatTurnRequest, cleanPrompt string) (isDuel, isFreehand, isPlan, isCaveman, isPonytail bool) {
	lower := strings.ToLower(cleanPrompt)
	isDuel = strings.HasPrefix(lower, "/duel")
	isFreehand = strings.HasPrefix(lower, "/freehand")
	if isFreehand {
		trimmed := strings.TrimSpace(cleanPrompt[len("/freehand"):])
		if trimmed != "" {
			req.Prompt = trimmed
			cleanPrompt = trimmed
			lower = strings.ToLower(cleanPrompt)
		}
	}
	if isDuel {
		subPrompt := strings.TrimSpace(cleanPrompt[len("/duel"):])
		if subPrompt == "" {
			req.Prompt = "Execute Red vs. White Security Duel: map attack surface, taint flows, supply-chain risks, verify PoC exploits, and generate patches with regression tests."
		} else {
			req.Prompt = subPrompt
		}
	}

	isPlan = strings.HasPrefix(lower, "/plan")
	if isPlan {
		subPrompt := strings.TrimSpace(cleanPrompt[len("/plan"):])
		if subPrompt == "" {
			req.Prompt = "Please inspect the workspace, analyze requirements, clarify any ambiguities, and propose a detailed implementation plan."
		} else {
			req.Prompt = subPrompt
		}
	}

	isCaveman = strings.HasPrefix(lower, "/caveman")
	if isCaveman {
		subPrompt := strings.TrimSpace(cleanPrompt[len("/caveman"):])
		if subPrompt == "" {
			req.Prompt = "Caveman mode activated. Respond tersely and execute instruction."
		} else {
			req.Prompt = subPrompt
		}
		req.CavemanMode = true
	}

	isPonytail = strings.HasPrefix(lower, "/ponytail")
	if isPonytail {
		subPrompt := strings.TrimSpace(cleanPrompt[len("/ponytail"):])
		if subPrompt == "" {
			req.Prompt = "Ponytail lazy senior dev mode activated. Execute with minimal necessary changes."
		} else {
			req.Prompt = subPrompt
		}
		req.PonytailMode = true
	}
	return isDuel, isFreehand, isPlan, isCaveman, isPonytail
}

func resolveTurnMode(hm *HarnessManager, req ChatTurnRequest, cleanPrompt string, isPlanSlash, isFreehandSlash, isDuelSlash bool) (turnMode string, isChatMode, isFreehandMode, isSupervised bool) {
	isNaturalDuel := isNaturalLanguageDuelRequest(cleanPrompt)
	if isPlanSlash {
		turnMode = "Plan"
	} else if isFreehandSlash {
		turnMode = "Freehand"
		hm.mu.Lock()
		hm.agentMode = turnMode
		hm.mu.Unlock()
	} else if isDuelSlash || isNaturalDuel || strings.EqualFold(req.AgentMode, "duel") {
		turnMode = "Duel"
		hm.mu.Lock()
		hm.agentMode = turnMode
		hm.mu.Unlock()
	} else if strings.TrimSpace(req.AgentMode) != "" {
		m := strings.TrimSpace(req.AgentMode)
		if strings.EqualFold(m, "chat") {
			turnMode = "Chat"
		} else if strings.EqualFold(m, "freehand") {
			turnMode = "Freehand"
		} else if strings.EqualFold(m, "coding") {
			turnMode = "Coding"
		} else if strings.EqualFold(m, "plan") {
			turnMode = "Plan"
		} else if strings.EqualFold(m, "supervised") {
			turnMode = "Supervised"
		} else if strings.EqualFold(m, "review") {
			turnMode = "Review"
		} else if strings.EqualFold(m, "duel") {
			turnMode = "Duel"
		} else {
			turnMode = "Autonomous"
		}
		hm.mu.Lock()
		hm.agentMode = turnMode
		if hm.settings != nil {
			if turnMode == "Supervised" || turnMode == "Review" {
				hm.settings.ConfirmCommands = true
			} else if turnMode == "Autonomous" {
				hm.settings.ConfirmCommands = false
			}
		}
		hm.mu.Unlock()
	} else {
		hm.mu.RLock()
		if hm.agentMode != "" {
			turnMode = hm.agentMode
		} else if hm.settings != nil && hm.settings.ConfirmCommands {
			turnMode = "Supervised"
		} else {
			turnMode = "Coding"
		}
		hm.mu.RUnlock()
	}

	hm.mu.RLock()
	confirmCmds := hm.settings != nil && hm.settings.ConfirmCommands
	hm.mu.RUnlock()
	isChatMode = strings.EqualFold(turnMode, "Chat")
	isFreehandMode = strings.EqualFold(turnMode, "Freehand")
	isSupervised = strings.EqualFold(turnMode, "Supervised") || strings.EqualFold(turnMode, "Review") || (!isChatMode && confirmCmds)
	return turnMode, isChatMode, isFreehandMode, isSupervised
}

func buildDisabledToolsMap(req ChatTurnRequest, isSupervised bool) map[string]bool {
	disabledTools := make(map[string]bool)
	if req.Tools == nil {
		return disabledTools
	}
	if enabled, exists := req.Tools["filesystem"]; exists && !enabled {
		disabledTools["write_file"] = true
		disabledTools["edit_file"] = true
	}
	if enabled, exists := req.Tools["terminal"]; exists && !enabled {
		if !isSupervised {
			disabledTools["run_command"] = true
		}
	}
	if enabled, exists := req.Tools["browser"]; exists && !enabled {
		disabledTools["web_search"] = true
		disabledTools["read_url"] = true
		disabledTools["browser_use"] = true
	}
	if enabled, exists := req.Tools["git"]; exists && !enabled {
		disabledTools["git_status"] = true
		disabledTools["git_diff"] = true
	}
	return disabledTools
}

type turnPromptParams struct {
	wsPath               string
	convID               string
	model                string
	provider             string
	turnMode             string
	effectivePrompt      string
	isChatMode           bool
	isFreehandMode       bool
	isCvetkaModel        bool
	nativeThinkingActive bool
	activeEffort         string
	activeCaveman        bool
	activePonytail       bool
	mcpSummaries         []mcp.ServerSummary
	serverToolsMap       map[string][]string
	protectedPaths       []string
	workflowID           string
	agentID              string
	matchedSkills        []skills.SkillInfo
	allSkills            []skills.SkillInfo
}

// buildTurnSystemPrompt emits ONLY the static / daily-cacheable prefix:
// role, tool policy, local file/video reference rule, daily date, skills catalog, and compact MCP server summaries.
// All dynamic per-turn context (git dirty count, matchedSkills, relevant memory, benchmark invariants, Caveman/Ponytail)
// is emitted separately in buildTurnDynamicReminder as a tail <system-reminder> so prompt caches stay hot.
func buildTurnSystemPrompt(hm *HarnessManager, p turnPromptParams) string {
	// Date-only (YYYY-MM-DD) keeps the system prompt 100% cache-stable all day while grounding the model in the real current year.
	today := time.Now().Format("2006-01-02")

	if p.isChatMode {
		if (p.provider == "llamacpp" || p.isCvetkaModel) && p.isCvetkaModel {
			return fmt.Sprintf("Si Cvetka v Unjess agentu. Današnji datum je %s. Pogovarjaj se z uporabnikom.\nImaš dostop do interneta in osnovnih orodij. Če uporabnik vpraša po trenutnih informacijah, vremenu, novicah, spletnih straneh ali dejstvih na spletu, pokliči orodje tako, da izpišeš SAMO:\n<tool_call>{\"name\": \"web_search\", \"arguments\": {\"query\": \"iskalni niz\"}}</tool_call>\nRazpoložljiva orodja: web_search (argument: query), read_url (argument: url), browser_use (argumenti: action, url), memory_save (argumenti: key, content), memory_recall (argument: query). Ko prejmeš rezultat orodja, uporabniku prijazno in naravno odgovori v slovenščini.", today)
		}
		return fmt.Sprintf("You are Unjess, a helpful assistant. Current date: %s. Answer the user's questions and talk to them naturally. You have access to basic tools including live internet search (web_search), reading web pages (read_url), interactive web browsing (browser_use), viewing images (view_image), and saving/recalling memories (memory_save, memory_recall). Use web_search or read_url whenever the user asks about current events, latest releases, weather, live facts, or URLs — always use the current year (%s) when searching for current/latest information, and if web_search snippets only show links or brief previews without the actual facts, call read_url on 1-2 of the most relevant result URLs before answering.", today, today[:4])
	}

	var sysBuilder strings.Builder
	if p.isFreehandMode {
		shellHint := "bash / sh"
		if runtime.GOOS == "windows" {
			shellHint = "Windows PowerShell (powershell.exe)"
		}
		sysBuilder.WriteString(fmt.Sprintf(
			"You are an autonomous software engineering agent running inside Unjess v%s (Freehand Mode).\n"+
				"Current date: %s\n"+
				"Workspace: %s\n"+
				"Shell: %s\n\n"+
				"Tools:\n"+
				"- `run_command`: Execute any shell command to inspect files, search, edit code, run tests, build, or use git. You have full freedom over how you approach and verify the task.\n"+
				"- `compact_context`: Summarize and compress older turns/tool outputs in your own context whenever you finish a major phase or want to stay sharp.\n\n"+
				"A live `[Meter: ctx ... | cost ... | time ... | step ...]` line is appended to tool outputs so you can track your own context budget, spend, and pacing.\n"+
				"Verify your work before finishing, keep changes clean, and report concisely.",
			version.Current, today, p.wsPath, shellHint,
		))
		return sysBuilder.String()
	}

	sysBuilder.WriteString(fmt.Sprintf("You are Unjess v%s (Native Go Daemon + Rust Desktop Harness), an autonomous expert coding agent with direct access to local development tools.\n", version.Current))
	sysBuilder.WriteString(fmt.Sprintf("Current date: %s\n", today))
	sysBuilder.WriteString(fmt.Sprintf("Workspace root: %s\n", p.wsPath))
	if runtime.GOOS == "windows" {
		sysBuilder.WriteString("Tool execution environment: Windows PowerShell (powershell.exe). Use PowerShell syntax for commands (prefer `@'...'@` single-quoted here-strings for multiline literals, pass `-Depth` to `ConvertTo-Json`, and do not pipe slow commands into `Select-Object -First` when full output is needed).\n")
	} else {
		sysBuilder.WriteString("Tool execution environment: bash / sh shell.\n")
	}
	sysBuilder.WriteString("Always inspect existing code before making edits. Keep edits minimal, precise, and verified.\n\n")

	sysBuilder.WriteString("### Mandatory Tool Usage, Efficiency & File Editing Policy:\n")
	sysBuilder.WriteString("1. Dedicated File Tools: Always use `read_file` to inspect code and `edit_file` to modify existing code. Strictly avoid shell commands (`cat`, `head`, `tail`, `grep`, `sed`, `awk`, `echo >`) for reading or editing source files.\n")
	sysBuilder.WriteString("2. Surgical File Edits: Always use `edit_file` (exact string replacement) rather than overwriting entire files with `write_file`. Keep `old_string` minimal (1-4 lines, just enough to be unique). Only use `write_file` when creating brand new files or when completely rewriting very short files (<50 lines).\n")
	sysBuilder.WriteString("3. Exact Matching & No Line-Number Prefixes: When calling `edit_file`, ensure `old_string` matches exact lines from `read_file`, including exact indentation, whitespace, and newlines. NEVER include the `123: ` line-number prefix from `read_file` in `old_string` or `new_string`. Do NOT re-read a file immediately after `edit_file` just to verify — `edit_file` errors if the replacement failed.\n")
	sysBuilder.WriteString("4. Work Efficiently & Batch Operations (No 50-Step Wild Goose Chases): Batch independent reads, searches, and checks into as few turns as possible. In the shell, combine related inspection checks into a single command rather than running 15 separate one-line commands. When a working reference implementation or config already exists in the workspace or sibling folders, inspect and follow its proven pattern instead of reverse-engineering packed binaries or guessing formats.\n")
	sysBuilder.WriteString("5. Respect the User's Live Desktop (No Unsolicited GUI / Input Hijacking): NEVER kill the user's running desktop apps (e.g., Workbench, editors, browsers, games), launch full-screen games, or run `SetForegroundWindow` / `SendKeys` / `mouse_event` input-injection scripts that hijack the user's physical mouse and keyboard unless the user explicitly asks you to control their desktop GUI. When the user asks a question (e.g. 'how do I test this?', 'can't I test in Workbench?', 'what works right now?'), do at most 1-2 quick read-only checks on disk and answer directly.\n")
	sysBuilder.WriteString("6. Pre-Exit Syntax & Build Verification: Before completing a coding task where you modified source code, verify that edited code files compile/parse cleanly without syntax errors. Clean up any temporary scratch files you created.\n")
	sysBuilder.WriteString("7. Autonomous Action & Task Continuity Invariant: When the user asks you to build or fix something, do not output transitional narration without invoking the tool in the same turn. If the user's project has a `PLAN.md`, check what `PLAN.md` specifies versus what is actually implemented on disk so you never confuse partial progress (e.g. static props) with the full planned feature set (e.g. interactive scripts/UI).\n")
	sysBuilder.WriteString("8. Task Specification & Protected Files: If the task prompt explicitly instructs not to modify certain files (e.g. 'Do not modify /app/run_pretrain.sh'), respect this negative constraint strictly.\n\n")

	sysBuilder.WriteString("### Communication Style & Response Clarity (Antigravity / OpenCode Standard):\n")
	sysBuilder.WriteString("- Lead With the Direct Answer: Answer the user's exact question or confirm the outcome in the very first 1-2 sentences. Do NOT dump 10 tangential topics with the real answer buried in the middle.\n")
	sysBuilder.WriteString("- Logical, Human-Friendly Structure: When explaining project status or how to test/use something, structure your reply clearly:\n")
	sysBuilder.WriteString("  1. **Direct Answer / Immediate Action**: The exact 1-3 steps, buttons, or keys the user needs right now (e.g., `Option 1: In Workbench (Fastest)` vs `Option 2: In-Game`).\n")
	sysBuilder.WriteString("  2. **What Works Now vs. What Is Not Built Yet**: Explicitly and honestly separate **what works right now** from **what is not implemented yet** (especially compared to `PLAN.md`), in plain human language rather than cryptic engine jargon.\n")
	sysBuilder.WriteString("  3. **Next Step**: One concise sentence offering the concrete next action.\n")
	sysBuilder.WriteString("- Ground-Truth Consistency (No Self-Contradiction): Before claiming a file, component, or script is 'missing', check `[Turn Execution Summary]` from prior turns and current disk files. Never tell the user a component or file is missing if you already created or verified it earlier in the session.\n")
	sysBuilder.WriteString("- Zero Internal Harness Leakage: NEVER mention internal harness mechanics, pre-exit checks, sanity checks, sandbox filters, command-line escaping retries, or scratch-file cleanup in your user-facing reply (never start a reply with 'Sanity check je vztrajal...' or 'Verifikacija zdaj teče čisto, vzrok napake ni bil test sam...'). Keep internal verification and self-healing 100% invisible to the user.\n")
	sysBuilder.WriteString("- Match the user's language naturally and keep formatting clean (use numbered steps, concise bullet points, and inline `code` spans; avoid raw ASCII box diagrams when a clean numbered list is clearer).\n\n")

	sysBuilder.WriteString("### Local Files, Images & Videos Reference Policy:\n")
	sysBuilder.WriteString("- Link local files and videos with clean absolute paths (in backticks) or Markdown `[label](file:///C:/path/to/file.ext)` links (forward slashes, `%20` for spaces). NEVER fabricate `http://127.0.0.1:PORT/...` URLs for local files on disk.\n")
	sysBuilder.WriteString("- Local file links open in Unjess's built-in **Files viewer** with Copy Path, Reveal in Explorer, and Open Externally.\n")
	sysBuilder.WriteString("- Local images: use `![alt](file:///...)` to reference images inline/in the viewer (inspect with `view_image` first if needed).\n")
	sysBuilder.WriteString("- Videos & binary/project files (`.mov` / ProRes, `.mp4`, `.webm`, `.flotion`, `.blend`, etc.): link directly with a short format/size note (e.g., `[Intro](file:///F:/path/intro.mov)` — *ProRes .mov, opens externally*); never frame them as browser URLs.\n\n")

	sysBuilder.WriteString("### Core Invariant — Epistemic Discipline:\n")
	sysBuilder.WriteString("- Distinguish strictly between what you have verified via tool outputs and what you have inferred. Never guess function signatures, CLI flags, config keys, or file paths when a quick `read_file` or `grep_search` can confirm them.\n")
	sysBuilder.WriteString("- Act Don't Rederive: Once a file range is already in your context from `read_file`, do not re-read the exact same lines repeatedly.\n")
	sysBuilder.WriteString("- Checklist & Deferred Tools: For complex multi-step implementation tasks (3+ steps), use `todo_write` to track progress. If you need specialized AST, security, browser, or memory tools, call `tool_search` to unlock them. For connected MCP servers, call `mcp_search` to inspect schemas on demand and `mcp_call` to execute them.\n\n")
	if (p.provider == "ollama" || p.provider == "ollama-api" || p.provider == "lmstudio" || p.provider == "llamacpp") && !p.nativeThinkingActive && p.activeEffort != "none" {
		sysBuilder.WriteString("Before invoking any tool (such as write_file, edit_file, or run_command), emit a concise <think>...</think> reasoning block explaining what you are analyzing and what action you are about to take next so the user sees your live thought process.\n")
	}
	sysBuilder.WriteString("When building multi-file applications (such as a CMS, dashboard, or full-stack app), write modular files one by one (keeping each write_file call focused and under ~400 lines) rather than generating one massive monolithic file in a single tool call.\n\n")

	if p.turnMode == "Duel" {
		sysBuilder.WriteString("<red_white_duel_playbook>\n")
		sysBuilder.WriteString("ACTIVE MODE: RED vs. WHITE SECURITY DUEL (PentAGI & OWASP Red-Teaming Architecture).\n")
		sysBuilder.WriteString("You are acting as an autonomous dual-role security harness combining the Red Team Pentester, White Team Developer, Recon Enricher, and Security Memorist.\n\n")
		sysBuilder.WriteString("### PentAGI 4-Phase Autonomous Pentesting Flow:\n")
		sysBuilder.WriteString("1. Phase 1 — Recon & Enricher: Map all external attack surfaces, routes, headers, taint sinks, and supply-chain dependencies using `sec_attack_surface`, `sec_taint_scan`, and `sec_supply_chain_audit`.\n")
		sysBuilder.WriteString("2. Phase 2 — Red Team Pentester (Exploit & PoC): Verify exploitable paths (Auth bypass, IDOR/BOLA, SSRF, SQLi/NoSQLi, Command Injection, Path Traversal, Prototype Pollution, missing OWASP Secure Headers) with concrete PoC tests and run `run_security_duel`.\n")
		sysBuilder.WriteString("3. Phase 3 — White Team Developer (Surgical Patch & Regression Test): Apply minimal, robust patches at the root cause (parameterized queries, filepath.Clean + prefix bounds check, constant-time compare, strict OWASP headers) and add permanent automated regression tests.\n")
		sysBuilder.WriteString("4. Phase 4 — Memorist (Episodic Security Memory): Save discovered vulnerability signatures, bypass techniques, and architectural hardening lessons to cross-session memory (`memory_save`) so future sessions retain them.\n\n")
		sysBuilder.WriteString("### Red Team Offensive Playbook (mantvydasb/RedTeaming-Tactics-and-Techniques & Web Pentesting):\n")
		sysBuilder.WriteString("- Recon & Attack Surface: unauthenticated mutating routes (POST/PUT/DELETE lacking auth), shadow/debug endpoints (`/debug`, `/pprof`, `/metrics`, `/env`), IDOR / BOLA object ID manipulation.\n")
		sysBuilder.WriteString("- Injection & Execution: Command Injection (`exec`, `powershell -enc`, shell metacharacters), SQLi / NoSQLi, SSRF (cloud metadata `169.254.169.254`, localhost port scanning), Path Traversal (`../`, symlink/junction escape), Prototype Pollution / Deserialization, XSS & DOM clobbering.\n")
		sysBuilder.WriteString("- Auth, Session & Crypto: JWT `alg:none` or weak HMAC secret, timing attacks on token comparison, privilege escalation, race conditions (TOCTOU).\n\n")
		sysBuilder.WriteString("### White Team Defensive & OWASP Hardening Playbook (OWASP/secure-headers-project):\n")
		sysBuilder.WriteString("- Enforce parameterized queries, strict path sandboxing (`filepath.Clean` + prefix verification), `crypto/subtle.ConstantTimeCompare`, context timeouts, and input allowlists.\n")
		sysBuilder.WriteString("- Audit and enforce OWASP Secure Headers: `Strict-Transport-Security: max-age=31536000; includeSubDomains`, `X-Content-Type-Options: nosniff`, `X-Frame-Options: DENY`, `Content-Security-Policy`, `Referrer-Policy: no-referrer`, `Permissions-Policy`, `Cross-Origin-Opener-Policy: same-origin`.\n")
		sysBuilder.WriteString("- Strip or disable information-leaking headers (`X-Powered-By`, `Server`, `X-AspNet-Version`).\n")
		sysBuilder.WriteString("</red_white_duel_playbook>\n\n")
	}
	sysBuilder.WriteString(hm.buildHarnessConfigPrompt(p.model, p.provider, p.turnMode) + "\n\n")
	sysBuilder.WriteString("Capabilities: You have full workspace file/shell/git tools, live internet access via web_search and read_url, interactive browser automation & Set-of-Mark visual browsing via browser_use, visual UI inspection via visual_qa_screenshot and view_image, native multimodal Vision inspection of local image files (.jpg, .png, .webp, .gif) via view_image and read_file, parallel subagent delegation via invoke_subagent, rich inline HTML/CSS/SVG/JS UI widgets via `render_ui_widget` (or ```widget fenced blocks), and persistent workspace-scoped memory across sessions (defaults to active workspace; use scope='global' only for user-wide preferences) via memory_save and memory_recall.\n\n")
	sysBuilder.WriteString("Vision & Image Inspection: You CAN directly view and inspect local image files (.jpg, .jpeg, .png, .webp, .gif, .bmp) on disk at any time by calling the `view_image` tool (pass `path` for one image or `paths` array for up to 6 images) or `read_file`, and you can render and screenshot HTML files or live URLs using `visual_qa_screenshot`. Never claim you cannot see local image files on disk — call `view_image` to inspect them directly.\n\n")
	sysBuilder.WriteString("Built-in Sidebar Browser (`browser_use`): Unjess has an embedded interactive Chromium/WebView2 browser pane right beside the chat that the user can watch live. You can call `browser_use` (navigate, click, type, scroll, screenshot) whenever visually inspecting a running localhost/web app, verifying UI layout, or showing the user a live preview is genuinely helpful — do NOT open it unnecessarily on routine backend or non-visual edits.\n\n")
	sysBuilder.WriteString("Subagent Delegation: You can call the invoke_subagent tool with an array of subagents to delegate tasks in parallel (e.g. researching, building multiple packages/files concurrently, or running tests). Each subagent runs in its own parallel worker and returns its result to you.\n\n")

	var planProto strings.Builder
	planProto.WriteString("<planning_and_clarification_protocol>\n")
	planProto.WriteString("Interactive Clarifications (`ask_question`):\n")
	planProto.WriteString("- When requirements are ambiguous, have multiple architectural paths, or need user decision, call the `ask_question` tool.\n")
	planProto.WriteString("- Provide 2-5 clear, distinct options per question. The Unjess UI will present an interactive question card to the user and pause execution until they select choices or type custom input.\n")
	planProto.WriteString("- Do not ask open-ended questions in plain text if you can present concrete choices via `ask_question`.\n\n")

	if p.turnMode == "Plan" {
		planProto.WriteString("Plan Mode Active (`propose_plan`):\n")
		planProto.WriteString("- You are currently in PLAN MODE. Workspace file modifications (`write_file`, `edit_file`) are STRICTLY LOCKED until you propose a plan and the user approves it.\n")
		planProto.WriteString("- Distinguish between a QUICK QUESTION vs. a FEATURE PLANNING REQUEST:\n")
		planProto.WriteString("  * If the user is asking a conversational or feasibility question (e.g. 'Is it possible to make X?', 'How does Y work?', 'Can we do Z?'), do at most 1-3 quick read-only checks and answer directly in plain text (explaining how it works and asking if they want you to generate a full implementation plan). Do NOT spend 20+ commands reverse-engineering binary databases or packed archives for a simple feasibility question.\n")
		planProto.WriteString("  * If the user asks you to plan or build a feature, explore the codebase using read_file, list_dir, grep_search, and find_by_name (call `ask_question` if requirements are ambiguous), and then call `propose_plan` with a title, summary, numbered action steps, and open questions/risks.\n")
		planProto.WriteString("- Calling `propose_plan` automatically writes PLAN.md to the workspace root and displays an interactive Plan Approval review card with 'Approve Plan' and 'Provide Feedback' buttons.\n")
		planProto.WriteString("- Once the user clicks 'Approve Plan', file modifications will unlock and you may begin implementing.\n")
	} else {
		planProto.WriteString("Hybrid Coding Mode (Plan-First -> Autonomous Execution):\n")
		planProto.WriteString("- In Coding Mode, you operate as a smart hybrid between Plan Mode and Autonomous Mode:\n")
		planProto.WriteString("  1. **Initial Messages / Discussion & Planning Phase**: On the first 1-2 messages of a new idea or feature discussion (before implementation begins), behave like Plan Mode — inspect the workspace with read-only tools (`read_file`, `list_dir`, `grep_search`), answer questions directly without running 20+ unnecessary commands, clarify ambiguities with `ask_question`, or call `propose_plan` to present a structured plan (`PLAN.md`).\n")
		planProto.WriteString("  2. **Autonomous Execution Phase**: Once the plan/approach is agreed upon — or whenever the user directly asks you to build, implement, fix, edit, or run code — automatically operate in full Autonomous Mode (`edit_file`, `write_file`, `run_command`) and complete the work end-to-end.\n")
		planProto.WriteString("  3. **Natural-Language Duel Mode**: If the user asks you to enter Duel Mode (e.g. 'go in duel mode'), immediately execute the Red vs. White Security Duel (`run_security_duel`).\n")
	}
	planProto.WriteString("</planning_and_clarification_protocol>\n\n")
	sysBuilder.WriteString(planProto.String())

	// Static/daily cacheable catalog & compact MCP summaries belong INSIDE the static prefix.
	catalog := skills.CatalogForPrompt(p.allSkills)
	if catalog != "" {
		sysBuilder.WriteString(catalog + "\n\n")
	}
	if len(p.mcpSummaries) > 0 {
		sysBuilder.WriteString(formatCompactMCPServerSummaries(p.mcpSummaries))
	} else if len(p.serverToolsMap) > 0 {
		var mcpPromptBlock strings.Builder
		mcpPromptBlock.WriteString("<connected_mcp_servers>\n")
		mcpPromptBlock.WriteString("Connected MCP servers (lazy loading enabled — call `mcp_search` for schemas and `mcp_call` to invoke):\n")
		var sNames []string
		for sn := range p.serverToolsMap {
			sNames = append(sNames, sn)
		}
		sort.Strings(sNames)
		for _, sn := range sNames {
			toolNames := make([]string, len(p.serverToolsMap[sn]))
			copy(toolNames, p.serverToolsMap[sn])
			sort.Strings(toolNames)
			summary := ""
			if len(toolNames) <= 4 {
				summary = strings.Join(toolNames, ", ")
			} else {
				summary = fmt.Sprintf("%s, ... (+%d more)", strings.Join(toolNames[:4], ", "), len(toolNames)-4)
			}
			mcpPromptBlock.WriteString(fmt.Sprintf("- %s (%d tools): %s\n", sn, len(toolNames), summary))
		}
		mcpPromptBlock.WriteString("</connected_mcp_servers>\n\n")
		sysBuilder.WriteString(mcpPromptBlock.String())
	}

	return sysBuilder.String()
}

// buildTurnDynamicReminder builds the per-turn dynamic <system-reminder> tail block containing
// live git dirty count, benchmark/cwd notes, relevant BM25 memory, matched skills (max 2),
// active workflow/subagent role, protected files, and the single Caveman/Ponytail override.
func buildTurnDynamicReminder(hm *HarnessManager, p turnPromptParams) string {
	var dyn strings.Builder

	if p.isChatMode || p.isFreehandMode {
		if len(p.matchedSkills) > 0 {
			dyn.WriteString("Matched Skill Instructions:\n")
			for _, sk := range p.matchedSkills {
				dyn.WriteString(fmt.Sprintf("### Skill: %s\n%s\n\n", sk.Name, sk.Instructions))
			}
		}
		if mem := strings.TrimSpace(memory.FormatRelevantForSystemPrompt(p.wsPath, p.effectivePrompt, 6)); mem != "" {
			dyn.WriteString(mem + "\n\n")
		}
		if modBlock := buildPromptModifiersBlock(p.activeCaveman, p.activePonytail); modBlock != "" {
			dyn.WriteString(modBlock)
		}
		out := strings.TrimSpace(dyn.String())
		if out == "" {
			return ""
		}
		return "<system-reminder>\n" + out + "\n</system-reminder>"
	}

	dyn.WriteString(buildWorkspaceOverviewPrompt(p.wsPath) + "\n\n")

	if protBlock := buildProtectedFilesReminder(p.protectedPaths); protBlock != "" {
		dyn.WriteString(protBlock + "\n")
	}

	if shouldInjectBenchmarkInvariants(p.effectivePrompt) {
		dyn.WriteString("### Benchmark & Execution-Surface Verification Notes:\n")
		dyn.WriteString("- Execution-Surface Verification Doctrine: Pick the smallest path that makes your changed code actually execute. Before declaring a benchmark task done, run an independent verification command testing boundary conditions, expected exit codes, and output schema constraints.\n")
		dyn.WriteString("- High-Precision Engineering Invariants (Benchmark Verifier Edge Cases):\n")
		dyn.WriteString("  * Symbolic / Mathematical Graders: Handle set unions (\\cup), indefinite integration constants (+ C), piecewise expressions, units stripping, boxed LaTeX extraction, and tuple/vector structures.\n")
		dyn.WriteString("  * Domain Rules & Classification: Double-check rule ordering, exclusion semantics, strict vs non-strict inequalities (> vs >=), and OCR reconciliation.\n")
		dyn.WriteString("  * Data Corruption & Shard Repair: Inspect for `.parity`, `.chk`, `.fec`, XOR parity stripes, Reed-Solomon ECC, WAL logs, or backup mirrors to reconstruct exact bitstreams rather than synthetic samples.\n")
		dyn.WriteString("  * Stiff / Chaotic PDEs: Use Fourier pseudo-spectral spatial discretization (`FFTW` / 3/2 Orszag de-aliasing) and `ETDRK4` / `IF-RK4` for tight tolerances (Rel-MSE <= 1e-7).\n")
		dyn.WriteString("  * Polyphonic Audio & DSP: Combine high frequency-resolution (4096) and high time-resolution (512) windows with spectral flux / dip detection.\n")
		dyn.WriteString("  * Privilege-Dropped Workers & `/tmp`: Use `0777`/`0666` permissions in `/tmp` so unprivileged workers (`nobody`/`worker`) never fail with `EACCES`.\n")
		dyn.WriteString("  * Next.js App Router: Wrap slow fetches in `<Suspense>`, lazy-load interaction-only client modules with `next/dynamic(..., { ssr: false })`, and defer non-blocking side effects with `after()`.\n\n")
	}

	if shouldInjectSubagentModelCatalog(p.effectivePrompt) {
		var availModelsBlock strings.Builder
		availModelsBlock.WriteString("<available_subagent_models>\n")
		settingsSnap := hm.GetSettings()
		disc := config.DiscoverModels(settingsSnap, "", "")
		if mList, ok := disc["models"].([]map[string]any); ok && len(mList) > 0 {
			limit := 25
			if len(mList) < limit {
				limit = len(mList)
			}
			byProv := make(map[string][]string)
			var provOrder []string
			for _, m := range mList[:limit] {
				mID := strings.TrimSpace(fmt.Sprint(m["id"]))
				prov := strings.TrimSpace(fmt.Sprint(m["provider"]))
				if mID != "" && mID != "<nil>" {
					if prov == "" || prov == "<nil>" {
						prov = "Ollama"
					}
					if _, exists := byProv[prov]; !exists {
						provOrder = append(provOrder, prov)
					}
					byProv[prov] = append(byProv[prov], mID)
				}
			}
			for _, prov := range provOrder {
				availModelsBlock.WriteString(fmt.Sprintf("- %s: %s\n", prov, strings.Join(byProv[prov], ", ")))
			}
		}
		availModelsBlock.WriteString("When calling invoke_subagent, each subagent item in 'subagents' accepts a 'model' parameter. You can pass 'inherit' to use the default subagent model, OR pass any specific model ID from <available_subagent_models>.\n")
		availModelsBlock.WriteString("</available_subagent_models>\n\n")
		dyn.WriteString(availModelsBlock.String())
	}

	if memBlock := strings.TrimSpace(memory.FormatRelevantForSystemPrompt(p.wsPath, p.effectivePrompt, 6)); memBlock != "" {
		dyn.WriteString(memBlock + "\n\n")
	}
	if recSummary := hm.buildRecentSessionsSummary(p.convID, p.wsPath, 5); recSummary != "" {
		dyn.WriteString(recSummary)
	}

	if p.workflowID != "" {
		for _, wf := range hm.ListWorkflows() {
			if wf["id"] == p.workflowID {
				dyn.WriteString(fmt.Sprintf("Active Workflow: %s\n%s\n\n", wf["title"], wf["prompt"]))
				break
			}
		}
	}

	if p.agentID != "" {
		for _, ag := range hm.ListAgents() {
			if ag["id"] == p.agentID {
				dyn.WriteString(fmt.Sprintf("Subagent Role Instructions (%s):\n%s\n\n", ag["name"], ag["system_prompt"]))
				break
			}
		}
	}

	if len(p.matchedSkills) > 0 {
		dyn.WriteString("Matched Skill Instructions:\n")
		for _, sk := range p.matchedSkills {
			dyn.WriteString(fmt.Sprintf("### Skill: %s\n%s\n\n", sk.Name, sk.Instructions))
		}
	}

	// Single authoritative injection of Caveman / Ponytail modifiers (never duplicated in systemPrompt or user prompt).
	if modBlock := buildPromptModifiersBlock(p.activeCaveman, p.activePonytail); modBlock != "" {
		dyn.WriteString(modBlock)
	}

	out := strings.TrimSpace(dyn.String())
	if out == "" {
		return ""
	}
	return "<system-reminder>\n" + out + "\n</system-reminder>"
}

func appendProtectedFilesPrompt(systemPrompt string, protected []string) string {
	if len(protected) == 0 {
		return systemPrompt
	}
	var b strings.Builder
	b.WriteString(systemPrompt)
	b.WriteString("\n### LOCKED / PROTECTED FILES (Task Specification Constraint):\nThe following files are strictly read-only and MUST NOT be edited, overwritten, or modified:\n")
	for _, p := range protected {
		b.WriteString(fmt.Sprintf("- `%s`\n", p))
	}
	b.WriteString("Any attempt to modify these files will be rejected with PermissionDenied.\n\n")
	return b.String()
}
