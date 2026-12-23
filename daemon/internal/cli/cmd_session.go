package cli

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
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
	trimmed := strings.TrimSpace(args)
	if trimmed == "" {
		handleModelsList(sess, false)
		return
	}

	fields := strings.Fields(trimmed)
	sub := strings.ToLower(fields[0])
	if sub == "star" || sub == "unstar" {
		target := sess.Model
		if len(fields) > 1 {
			target = strings.Join(fields[1:], " ")
		}
		if sess.Settings == nil {
			sess.Settings = config.NewDefaultSettings()
		}
		star := sub == "star"
		changed := toggleStarredModel(sess.Settings, target, star)
		_ = config.SaveConfig(sess.Settings)
		if sess.HM != nil {
			sess.HM.UpdateSettings(sess.Settings)
		}
		if star {
			if changed {
				PrintSuccess(fmt.Sprintf("Starred model: %s", target))
			} else {
				PrintInfo(fmt.Sprintf("Model already starred: %s", target))
			}
		} else {
			if changed {
				PrintSuccess(fmt.Sprintf("Unstarred model: %s", target))
			} else {
				PrintInfo(fmt.Sprintf("Model was not starred: %s", target))
			}
		}
		return
	}
	if sub == "--refresh" {
		handleModelsList(sess, true)
		return
	}

	modelArg, force := ParseModelCommandArgs(trimmed)
	if modelArg == "" {
		PrintWarn("Usage: /model <model_id> [--force]  |  /model star [id]  |  /model unstar [id]")
		return
	}

	applyValidatedModelSwitch(sess, modelArg, force)
}

// applyValidatedModelSwitch validates modelArg against the known catalog before
// updating sess.Model, sess.Settings.Provider, or writing config.yaml.
func applyValidatedModelSwitch(sess *CommandSession, rawArg string, force bool) bool {
	if sess == nil {
		return false
	}
	activeProvider := ""
	if sess.Settings != nil {
		activeProvider = sess.Settings.Provider
	}
	cat := sess.ensureCatalog()
	var entries []ModelEntry
	if !force {
		entries = cat.EnsureForValidation(sess.Settings, 4*time.Second)
	}
	match := ResolveAndValidateModel(entries, activeProvider, rawArg, force)
	if !match.Matched {
		PrintError(fmt.Sprintf("Unknown model %q — refusing to save invalid model to config.yaml.", rawArg))
		if len(match.Suggestions) > 0 {
			fmt.Printf("  %sDid you mean:%s\n", ColorBold, ColorReset)
			for i, s := range match.Suggestions {
				ctxHint := FormatContextHint(s.Entry.ContextWindow)
				if ctxHint != "" {
					ctxHint = " [" + ctxHint + "]"
				}
				fmt.Printf("    %s[%d]%s %s%s%s  (%s)%s\n", ColorCyanBright, i+1, ColorReset, ColorBold, s.Entry.ID, ColorReset, s.Entry.Provider, ctxHint)
			}
			if IsInteractiveTerminal() && sess.Reader != nil {
				fmt.Printf("  %sSelect [1-%d] to switch, or press Enter to cancel: %s", ColorDim, len(match.Suggestions), ColorReset)
				choice := strings.TrimSpace(readLine(sess.Reader))
				if idx, err := strconv.Atoi(choice); err == nil && idx >= 1 && idx <= len(match.Suggestions) {
					picked := match.Suggestions[idx-1].Entry
					persistModelSelection(sess, picked.ID, picked.ProviderID)
					PrintSuccess(fmt.Sprintf("Active model switched to: %s (provider: %s)", picked.ID, picked.ProviderID))
					return true
				}
			}
		}
		PrintInfo(fmt.Sprintf("Pass /model --force %s if this is a brand-new or unlisted model.", rawArg))
		return false
	}

	if match.Forced {
		PrintWarn(fmt.Sprintf("Forcing unvalidated model %q (provider: %s).", match.TargetModel, match.ProviderID))
	} else if match.OfflinePass {
		PrintWarn(fmt.Sprintf("Model catalog empty/offline; allowing %q without validation.", match.TargetModel))
	} else if match.Ambiguous && len(match.Alternates) > 1 {
		var provs []string
		for _, alt := range match.Alternates {
			provs = append(provs, alt.ProviderID+"::"+alt.ID)
		}
		PrintInfo(fmt.Sprintf("Multiple providers offer %q (%s). Selected %s; use provider::id to override.", match.TargetModel, strings.Join(provs, ", "), match.ProviderID))
	}

	persistModelSelection(sess, match.TargetModel, match.ProviderID)
	PrintSuccess(fmt.Sprintf("Active model switched to: %s (provider: %s)", match.TargetModel, match.ProviderID))
	return true
}

func persistModelSelection(sess *CommandSession, modelID, providerID string) {
	sess.Model = modelID
	if sess.Settings != nil {
		update := map[string]any{"model": modelID}
		if providerID != "" {
			update["provider"] = providerID
		}
		_ = config.ApplySettingsUpdate(sess.Settings, update)
		_ = config.SaveConfig(sess.Settings)
		if sess.HM != nil {
			sess.HM.UpdateSettings(sess.Settings)
		}
	}
}

func handleModelsList(sess *CommandSession, forceRefresh bool) {
	cat := sess.ensureCatalog()
	var entries []ModelEntry
	if forceRefresh {
		PrintInfo("Refreshing models across daemon, local backends & cloud providers...")
		entries, _ = cat.RefreshSync(sess.Settings)
	} else {
		PrintInfo("Discovering available models across cloud providers & local backends...")
		entries, _ = cat.RefreshSync(sess.Settings)
	}

	if len(entries) == 0 {
		PrintWarn("No models discovered or provider unreachable. Active model: " + sess.Model)
		return
	}

	// Group starred first, then active/others cleanly.
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].Starred != entries[j].Starred {
			return entries[i].Starred
		}
		return false
	})

	fmt.Println()
	fmt.Printf("%s%sAvailable Models (%d discovered):%s\n", ColorBold, ColorAccent, len(entries), ColorReset)
	for _, m := range entries {
		var tags []string
		if ctxHint := FormatContextHint(m.ContextWindow); ctxHint != "" {
			tags = append(tags, fmt.Sprintf("%s[%s]%s", ColorDim, ctxHint, ColorReset))
		}
		if m.HasTools {
			tags = append(tags, fmt.Sprintf("%s[tools]%s", ColorGreen, ColorReset))
		}
		if m.HasThinking {
			tags = append(tags, fmt.Sprintf("%s[thinking]%s", ColorMagenta, ColorReset))
		}
		if m.SupportsEffort {
			tags = append(tags, fmt.Sprintf("%s[effort]%s", ColorCyan, ColorReset))
		}

		activeMarker := "  "
		if m.Starred {
			activeMarker = ColorYellow + "★ " + ColorReset
		}
		idColor := ColorCyanBright
		if strings.EqualFold(m.ID, sess.Model) {
			if m.Starred {
				activeMarker = ColorGreenBright + "★ " + ColorReset
			} else {
				activeMarker = ColorGreenBright + "* " + ColorReset
			}
			idColor = ColorGreenBright
		}

		tagStr := ""
		if len(tags) > 0 {
			tagStr = " " + strings.Join(tags, " ")
		}

		activeBadge := ""
		if strings.EqualFold(m.ID, sess.Model) {
			activeBadge = fmt.Sprintf(" %s%s[ACTIVE]%s", ColorBold, ColorGreenBright, ColorReset)
		}

		fmt.Printf("%s%s%-32s%s %-12s %s%s%s\n", activeMarker, idColor, m.ID, ColorReset, m.Provider, m.Name, tagStr, activeBadge)
		if m.Desc != "" {
			fmt.Printf("     %s%s%s\n", ColorDim, TruncateRunes(m.Desc, 110), ColorReset)
		}
	}
	fmt.Println()
	PrintInfo("Use /model <model_id> (or /model <provider_id>::<model_id>) to switch active model.")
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
			PrintWarn("Usage: /set <key> <value> (e.g. /set model gpt-6.3-astra, /set temperature 0.2)")
			return
		}
		key := strings.ToLower(parts[0])
		valStr := strings.TrimSpace(strings.Join(parts[1:], " "))

		// Route model updates through validation & provider synchronization so typos never corrupt config.yaml.
		if key == "model" || key == "default_model" {
			modelArg, force := ParseModelCommandArgs(valStr)
			applyValidatedModelSwitch(sess, modelArg, force)
			return
		}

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
	fields := strings.Fields(strings.TrimSpace(args))
	sub := ""
	rest := ""
	if len(fields) > 0 {
		sub = strings.ToLower(fields[0])
		rest = strings.TrimSpace(strings.Join(fields[1:], " "))
	}

	switch sub {
	case "list", "releases":
		handleUpdateReleases(sess)
		return
	case "rollback", "revert":
		handleRollback(sess, rest)
		return
	case "unpin":
		handleUpdateUnpin(sess)
		return
	}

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
		PrintInfo("Apply update now: /update apply  |  Browse older releases: /rollback list")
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
