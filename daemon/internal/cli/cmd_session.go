package cli

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"unjess-daemon/internal/config"
	"unjess-daemon/internal/updater"
	"unjess-daemon/internal/workspace"
)

func handleStatus(sess *CommandSession) {
	fmt.Println()
	fmt.Printf("%s%s=== Unjess Session Status ===%s\n", ColorBold, ColorAccent, ColorReset)
	fmt.Printf("  %sWorkspace:%s        %s\n", ColorBold, ColorReset, sess.Workspace)

	gitInfo := workspace.GetGitInfo(sess.Workspace)
	dirtyStr := "clean"
	if gitInfo.IsDirty {
		dirtyStr = fmt.Sprintf("%d modified files", gitInfo.ChangedCount)
	}
	branch := gitInfo.Branch
	if branch == "" {
		branch = "(none)"
	}
	fmt.Printf("  %sGit Branch:%s       %s (%s)\n", ColorBold, ColorReset, branch, dirtyStr)

	provider := ""
	if sess.Settings != nil {
		provider = sess.Settings.Provider
	}
	if provider == "" {
		provider = "auto"
	}
	fmt.Printf("  %sActive Model:%s     %s%s%s (provider: %s)\n", ColorBold, ColorReset, ColorCyanBright, sess.Model, ColorReset, provider)
	fmt.Printf("  %sAgent Mode:%s       %s%s%s\n", ColorBold, ColorReset, ColorGreenBright, sess.AgentMode, ColorReset)
	fmt.Printf("  %sReasoning Effort:%s %s\n", ColorBold, ColorReset, sess.ReasoningEffort)
	fmt.Printf("  %sModifiers:%s        caveman=%t, ponytail=%t\n", ColorBold, ColorReset, sess.CavemanMode, sess.PonytailMode)
	fmt.Printf("  %sActive Conv ID:%s   %s\n", ColorBold, ColorReset, sess.ConvID)

	attachCount := len(sess.PendingAttachments) + len(sess.PendingImages)
	if attachCount > 0 {
		fmt.Printf("  %sPending Attach:%s   %d file(s)\n", ColorBold, ColorReset, attachCount)
	}

	if sess.HM != nil && sess.ConvID != "" {
		usage := sess.HM.GetContextUsageWithModel(sess.ConvID, sess.Model)
		fmt.Printf("  %sContext Window:%s   %s\n", ColorBold, ColorReset, RenderContextUsage(usage))
	}
	fmt.Println()
}

func handleModels(sess *CommandSession, args string) {
	modelArg := strings.TrimSpace(args)
	if modelArg != "" {
		sess.Model = modelArg
		if sess.Settings != nil {
			_ = config.ApplySettingsUpdate(sess.Settings, map[string]any{"model": modelArg})
			_ = config.SaveConfig(sess.Settings)
			if sess.HM != nil {
				sess.HM.UpdateSettings(sess.Settings)
			}
		}
		PrintSuccess(fmt.Sprintf("Active model switched to: %s", modelArg))
		return
	}

	PrintInfo("Discovering available models across cloud providers & local backends...")
	disc := config.DiscoverModels(sess.Settings, "", "")
	rawModels, _ := disc["models"].([]map[string]any)
	if len(rawModels) == 0 {
		if slice, ok := disc["models"].([]any); ok {
			for _, item := range slice {
				if m, ok := item.(map[string]any); ok {
					rawModels = append(rawModels, m)
				}
			}
		}
	}

	if len(rawModels) == 0 {
		PrintWarn("No models discovered or provider unreachable. Active model: " + sess.Model)
		return
	}

	fmt.Println()
	fmt.Printf("%s%sAvailable Models (%d discovered):%s\n", ColorBold, ColorAccent, len(rawModels), ColorReset)
	for _, m := range rawModels {
		id := fmt.Sprint(m["id"])
		name := fmt.Sprint(m["name"])
		prov := fmt.Sprint(m["provider"])
		desc := fmt.Sprint(m["desc"])

		var tags []string
		if t, _ := m["has_tools"].(bool); t {
			tags = append(tags, fmt.Sprintf("%s[tools]%s", ColorGreen, ColorReset))
		}
		if th, _ := m["has_thinking"].(bool); th {
			tags = append(tags, fmt.Sprintf("%s[thinking]%s", ColorMagenta, ColorReset))
		}
		if ef, _ := m["supports_effort"].(bool); ef {
			tags = append(tags, fmt.Sprintf("%s[effort]%s", ColorCyan, ColorReset))
		}

		activeMarker := "  "
		idColor := ColorCyanBright
		if id == sess.Model {
			activeMarker = "* "
			idColor = ColorGreenBright
		}

		tagStr := ""
		if len(tags) > 0 {
			tagStr = " " + strings.Join(tags, " ")
		}

		activeBadge := ""
		if id == sess.Model {
			activeBadge = fmt.Sprintf(" %s%s[ACTIVE]%s", ColorBold, ColorGreenBright, ColorReset)
		}

		fmt.Printf("%s%s%-32s%s %-12s %s%s%s\n", activeMarker, idColor, id, ColorReset, prov, name, tagStr, activeBadge)
		if desc != "" && desc != "<nil>" {
			fmt.Printf("     %s%s%s\n", ColorDim, desc, ColorReset)
		}
	}
	fmt.Println()
	PrintInfo("Use /model <model_id> to switch active model.")
}

func handleEffort(sess *CommandSession, args string) {
	val := strings.ToLower(strings.TrimSpace(args))
	if val == "" {
		PrintInfo(fmt.Sprintf("Current reasoning effort: %s", sess.ReasoningEffort))
		return
	}
	if val == "low" || val == "medium" || val == "med" || val == "high" {
		if val == "med" {
			val = "medium"
		}
		sess.ReasoningEffort = val
		PrintSuccess(fmt.Sprintf("Reasoning effort set to: %s", sess.ReasoningEffort))
	} else {
		PrintWarn("Usage: /effort [low|medium|high]")
	}
}

func handleMode(sess *CommandSession, args string) {
	val := strings.ToLower(strings.TrimSpace(args))
	if val == "" {
		PrintInfo(fmt.Sprintf("Current agent mode: %s", sess.AgentMode))
		return
	}

	var mode string
	switch val {
	case "autonomous", "auto":
		mode = "Autonomous"
	case "supervised", "super":
		mode = "Supervised"
	case "plan":
		mode = "Plan"
	default:
		PrintWarn("Usage: /mode [autonomous|supervised|plan]")
		return
	}

	if sess.HM != nil {
		sess.HM.SetAgentMode(mode)
	}
	sess.AgentMode = mode
	PrintSuccess(fmt.Sprintf("Agent mode set to: %s", mode))
}

func handleCaveman(sess *CommandSession, args string) {
	lower := strings.ToLower(strings.TrimSpace(args))
	if lower == "on" || lower == "true" || lower == "1" {
		sess.CavemanMode = true
	} else if lower == "off" || lower == "false" || lower == "0" {
		sess.CavemanMode = false
	} else if lower == "" {
		sess.CavemanMode = !sess.CavemanMode
	} else {
		PrintWarn("Usage: /caveman [on|off]")
		return
	}

	if sess.HM != nil {
		sess.HM.SetPromptModifiers(&sess.CavemanMode, nil)
	}
	if sess.CavemanMode {
		PrintSuccess("Caveman mode enabled (terse, direct output).")
	} else {
		PrintInfo("Caveman mode disabled.")
	}
}

func handlePonytail(sess *CommandSession, args string) {
	lower := strings.ToLower(strings.TrimSpace(args))
	if lower == "on" || lower == "true" || lower == "1" {
		sess.PonytailMode = true
	} else if lower == "off" || lower == "false" || lower == "0" {
		sess.PonytailMode = false
	} else if lower == "" {
		sess.PonytailMode = !sess.PonytailMode
	} else {
		PrintWarn("Usage: /ponytail [on|off]")
		return
	}

	if sess.HM != nil {
		sess.HM.SetPromptModifiers(nil, &sess.PonytailMode)
	}
	if sess.PonytailMode {
		PrintSuccess("Ponytail mode enabled.")
	} else {
		PrintInfo("Ponytail mode disabled.")
	}
}

func handleSandbox(sess *CommandSession, args string) {
	if sess.Settings == nil {
		sess.Settings = config.LoadConfig()
	}
	lower := strings.ToLower(strings.TrimSpace(args))
	var next bool
	switch lower {
	case "on", "true", "1", "strict":
		next = true
	case "off", "false", "0", "standard":
		next = false
	case "":
		next = !sess.Settings.StrictWorkspaceSandbox
	default:
		PrintWarn("Usage: /sandbox [on|off]")
		return
	}

	sess.Settings.StrictWorkspaceSandbox = next
	if err := config.SaveConfig(sess.Settings); err != nil {
		PrintWarn(fmt.Sprintf("Updated sandbox in memory, failed saving config: %v", err))
	}
	if sess.HM != nil {
		sess.HM.UpdateSettings(sess.Settings)
	}
	if next {
		PrintSuccess("Strict Workspace Sandbox ENABLED (file tools and shell paths confined strictly to active workspace).")
	} else {
		PrintInfo("Strict Workspace Sandbox DISABLED (standard cross-folder access allowed when requested).")
	}
}

func handleUsage(sess *CommandSession) {
	if sess.HM == nil {
		PrintWarn("HarnessManager is not initialized.")
		return
	}
	summary := sess.HM.GetUsageSummary(sess.ConvID)
	fmt.Println(RenderUsageSummary(summary))
}

func handleContext(sess *CommandSession) {
	if sess.HM == nil {
		PrintWarn("HarnessManager is not initialized.")
		return
	}
	usage := sess.HM.GetContextUsageWithModel(sess.ConvID, sess.Model)
	fmt.Println(RenderContextUsage(usage))
}

func handleSettings(sess *CommandSession, cmdName, args string) {
	if cmdName == "set" {
		parts := strings.Fields(args)
		if len(parts) < 2 {
			PrintWarn("Usage: /set <key> <value> (e.g. /set model gpt-5, /set temperature 0.2)")
			return
		}
		key := parts[0]
		valStr := strings.TrimSpace(strings.Join(parts[1:], " "))

		var val any = valStr
		if lower := strings.ToLower(valStr); lower == "true" {
			val = true
		} else if lower == "false" {
			val = false
		} else if i, err := strconv.Atoi(valStr); err == nil {
			val = i
		} else if f, err := strconv.ParseFloat(valStr, 64); err == nil && strings.Contains(valStr, ".") {
			val = f
		}

		if sess.Settings == nil {
			sess.Settings = config.NewDefaultSettings()
		}

		if err := config.ApplySettingsUpdate(sess.Settings, map[string]any{key: val}); err != nil {
			PrintError(fmt.Sprintf("Failed to update setting '%s': %v", key, err))
			return
		}

		_ = config.SaveConfig(sess.Settings)
		if sess.HM != nil {
			sess.HM.UpdateSettings(sess.Settings)
		}
		if key == "model" {
			sess.Model = valStr
		}
		PrintSuccess(fmt.Sprintf("Setting '%s' updated to: %v", key, val))
		return
	}

	if sess.Settings == nil {
		sess.Settings = config.NewDefaultSettings()
	}

	dict := config.SerializeSettingsDict(sess.Settings)
	keys := make([]string, 0, len(dict))
	for k := range dict {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	fmt.Println()
	fmt.Printf("%s%sCurrent Settings Configuration:%s\n", ColorBold, ColorAccent, ColorReset)
	for _, k := range keys {
		v := dict[k]
		vStr := fmt.Sprintf("%v", v)
		if strings.Contains(k, "key") || strings.Contains(k, "pin") || strings.Contains(k, "token") {
			if vStr != "" && vStr != "<nil>" && vStr != "[]" && vStr != "map[]" {
				vStr = "********"
			}
		}
		fmt.Printf("  %s%-28s%s = %v\n", ColorCyanBright, k, ColorReset, vStr)
	}
	fmt.Println()
	PrintInfo("Update a setting: /set <key> <value>")
}

func handleUpdate(sess *CommandSession, args string) {
	sub := strings.ToLower(strings.TrimSpace(args))
	url := ""
	autoEnabled := false
	if sess.Settings != nil {
		url = sess.Settings.UpdateServerURL
		autoEnabled = sess.Settings.AutoUpdateEnabled
	}

	if sub == "apply" {
		PrintInfo("Downloading and applying update...")
		res, err := updater.ApplyUpdate(url)
		if err != nil {
			PrintError(fmt.Sprintf("Update failed: %v", err))
			return
		}
		PrintSuccess(fmt.Sprintf("Update applied successfully! Result: %v", res["status"]))
		PrintInfo("Please restart Unjess to complete the update.")
		return
	}

	PrintInfo("Checking for application updates...")
	info := updater.CheckForUpdates(url, autoEnabled)
	curr := fmt.Sprint(info["current_version"])
	latest := fmt.Sprint(info["latest_version"])
	avail, _ := info["update_available"].(bool)

	fmt.Println()
	fmt.Printf("%s%sVersion & Update Status:%s\n", ColorBold, ColorAccent, ColorReset)
	fmt.Printf("  Current Version:  %s\n", curr)
	fmt.Printf("  Latest Version:   %s\n", latest)
	if avail {
		fmt.Printf("  Status:           %s%sUPDATE AVAILABLE%s\n", ColorBold, ColorGreenBright, ColorReset)
		if msg := fmt.Sprint(info["message"]); msg != "" && msg != "<nil>" {
			fmt.Printf("  Changelog:        %s\n", msg)
		}
		fmt.Println()
		PrintInfo("Apply update now: /update apply")
	} else {
		fmt.Printf("  Status:           %sUnjess is up to date.%s\n", ColorGreen, ColorReset)
		fmt.Println()
	}
}

func handleGUI(sess *CommandSession) {
	PrintInfo("Launching Unjess Desktop GUI...")
	if err := LaunchDesktopGUI(sess.Workspace); err != nil {
		PrintError(fmt.Sprintf("Failed to launch desktop GUI: %v", err))
	} else {
		PrintSuccess("Unjess Desktop GUI launched detached.")
	}
}

func handleTrace(sess *CommandSession, args string) {
	sub := strings.ToLower(strings.TrimSpace(args))
	if sub == "toggle" {
		sess.CompactTrace = !sess.CompactTrace
		state := "expanded (verbose)"
		if sess.CompactTrace {
			state = "compact (single-line summary)"
		}
		PrintSuccess(fmt.Sprintf("CLI execution trace mode set to: %s", state))
		return
	}

	if sess.LastTurn == nil {
		PrintInfo("No previous turn execution trace recorded.")
		return
	}

	fmt.Println()
	fmt.Printf("%s%sLast Turn Execution Trace Details:%s\n", ColorBold, ColorAccent, ColorReset)

	toolCalls := extractToolCalls(sess.LastTurn["toolCalls"])
	if len(toolCalls) == 0 {
		toolCalls = extractToolCalls(sess.LastTurn["tool_calls"])
	}
	if len(toolCalls) > 0 {
		fmt.Printf("\n%sTool Invocations (%d):%s\n", ColorBold, len(toolCalls), ColorReset)
		for _, tc := range toolCalls {
			if out := RenderToolCall(tc); out != "" {
				printLine("  " + out)
			}
		}
	} else {
		PrintInfo("No tool calls recorded in last turn.")
	}

	diffs := extractDiffs(sess.LastTurn["diffs"])
	if len(diffs) > 0 {
		fmt.Printf("\n%sFile Modifications (%d):%s\n", ColorBold, len(diffs), ColorReset)
		for _, diff := range diffs {
			if dOut := RenderDiff(diff); dOut != "" {
				printLine(dOut)
			}
		}
	}

	thinking, _ := sess.LastTurn["thinking"].(string)
	if strings.TrimSpace(thinking) != "" {
		fmt.Printf("\n%sThinking / Reasoning Trace:%s\n", ColorBold, ColorReset)
		fmt.Println(ColorDim + ColorItalic + strings.TrimSpace(thinking) + ColorReset)
	}
	fmt.Println()
}
