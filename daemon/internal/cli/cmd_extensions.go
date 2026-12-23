package cli

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"unjess-daemon/internal/agent"
	"unjess-daemon/internal/frontier"
	"unjess-daemon/internal/mcp"
	"unjess-daemon/internal/memory"
	"unjess-daemon/internal/scheduler"
	"unjess-daemon/internal/security"
	"unjess-daemon/internal/skills"
)

func handleWorkflows(sess *CommandSession, args string) (handled bool, prompt string) {
	if sess.HM == nil {
		PrintWarn("HarnessManager is not initialized.")
		return true, ""
	}

	parts := strings.Fields(args)
	sub := ""
	if len(parts) > 0 {
		sub = strings.ToLower(parts[0])
	}

	if sub == "" || sub == "list" {
		wfs := sess.HM.ListWorkflows()
		if len(wfs) == 0 {
			PrintInfo("No saved workflows found.")
			return true, ""
		}
		fmt.Println()
		fmt.Printf("%s%sSaved Workflows (%d):%s\n", ColorBold, ColorAccent, len(wfs), ColorReset)
		for _, wf := range wfs {
			id := fmt.Sprint(wf["id"])
			title := fmt.Sprint(wf["title"])
			if title == "" || title == "<nil>" {
				title = fmt.Sprint(wf["name"])
			}
			cat := fmt.Sprint(wf["category"])
			desc := fmt.Sprint(wf["description"])
			promptText := fmt.Sprint(wf["prompt"])

			fmt.Printf("  %s%s[%s]%s %s %s(%s)%s\n", ColorBold, ColorCyanBright, id, ColorReset, title, ColorDim, cat, ColorReset)
			if desc != "" && desc != "<nil>" {
				fmt.Printf("     %s\n", desc)
			}
			if promptText != "" && promptText != "<nil>" {
				preview := TruncateRunes(promptText, 100)
				fmt.Printf("     %sPrompt: %s%s\n", ColorDim, preview, ColorReset)
			}
		}
		fmt.Println()
		PrintInfo("Run with: /workflow run <id>")
		return true, ""
	}

	if sub == "run" {
		if len(parts) < 2 {
			PrintWarn("Usage: /workflow run <id>")
			return true, ""
		}
		targetID := parts[1]
		wfs := sess.HM.ListWorkflows()
		for _, wf := range wfs {
			id := fmt.Sprint(wf["id"])
			if id == targetID || strings.HasPrefix(id, targetID) {
				promptText := fmt.Sprint(wf["prompt"])
				sess.WorkflowID = id
				title := fmt.Sprint(wf["title"])
				if title == "" || title == "<nil>" {
					title = fmt.Sprint(wf["name"])
				}
				PrintSuccess(fmt.Sprintf("Loaded workflow: %s (%s)", title, id))
				return true, promptText
			}
		}
		PrintError(fmt.Sprintf("Workflow '%s' not found.", targetID))
		return true, ""
	}

	if sub == "delete" || sub == "remove" {
		if len(parts) < 2 {
			PrintWarn("Usage: /workflow delete <id>")
			return true, ""
		}
		targetID := parts[1]
		sess.HM.DeleteWorkflow(targetID)
		PrintSuccess(fmt.Sprintf("Workflow '%s' deleted.", targetID))
		return true, ""
	}

	PrintWarn("Usage: /workflow [run <id>|delete <id>] or /workflows")
	return true, ""
}

func handleAgents(ctx context.Context, sess *CommandSession, args string) {
	if sess.HM == nil {
		PrintWarn("HarnessManager is not initialized.")
		return
	}

	parts := strings.Fields(args)
	sub := ""
	if len(parts) > 0 {
		sub = strings.ToLower(parts[0])
	}

	if sub == "" || sub == "list" {
		agents := sess.HM.ListAgents()
		if len(agents) == 0 {
			PrintInfo("No custom agents configured.")
			return
		}
		fmt.Println()
		fmt.Printf("%s%sCustom Autonomous Agents (%d):%s\n", ColorBold, ColorAccent, len(agents), ColorReset)
		for _, ag := range agents {
			id := fmt.Sprint(ag["id"])
			name := fmt.Sprint(ag["name"])
			role := fmt.Sprint(ag["role"])
			desc := fmt.Sprint(ag["description"])
			model := fmt.Sprint(ag["model"])
			toolsCount := 0
			if tls, ok := ag["tools"].([]any); ok {
				toolsCount = len(tls)
			}

			fmt.Printf("  %s%s[%s]%s %s %s(%s, tools: %d, model: %s)%s\n",
				ColorBold, ColorCyanBright, id, ColorReset, name, ColorDim, role, toolsCount, model, ColorReset)
			if desc != "" && desc != "<nil>" {
				fmt.Printf("     %s\n", desc)
			}
		}
		fmt.Println()
		PrintInfo("Run an agent: /agent run <id> <task prompt>")
		return
	}

	if sub == "run" {
		if len(parts) < 3 {
			PrintWarn("Usage: /agent run <id> <task prompt>")
			return
		}
		targetID := parts[1]
		taskPrompt := strings.TrimSpace(strings.Join(parts[2:], " "))
		PrintInfo(fmt.Sprintf("Executing custom agent '%s' on task...", targetID))

		res, err := sess.HM.RunSubagentTask(ctx, targetID, taskPrompt, sess.Model, sess.Workspace)
		if err != nil {
			PrintError(fmt.Sprintf("Agent execution failed: %v", err))
			return
		}
		PrintSuccess(fmt.Sprintf("Agent '%s' task completed successfully.", targetID))
		if text, ok := res["result"].(string); ok && text != "" {
			fmt.Println(RenderMarkdown(text))
		} else if out, ok := res["output"].(string); ok && out != "" {
			fmt.Println(RenderMarkdown(out))
		} else {
			fmt.Printf("%+v\n", res)
		}
		return
	}

	if sub == "delete" || sub == "remove" {
		if len(parts) < 2 {
			PrintWarn("Usage: /agent delete <id>")
			return
		}
		targetID := parts[1]
		sess.HM.DeleteAgent(targetID)
		PrintSuccess(fmt.Sprintf("Custom agent '%s' deleted.", targetID))
		return
	}

	PrintWarn("Usage: /agent [run <id> <task>|delete <id>] or /agents")
}

func handleSubagents(ctx context.Context, sess *CommandSession, cmdName, args string) {
	if sess.HM == nil {
		PrintWarn("HarnessManager is not initialized.")
		return
	}

	if cmdName == "spawn" {
		if strings.TrimSpace(args) == "" {
			PrintWarn("Usage: /spawn <role>: <prompt> (e.g. /spawn Architect: Review database schema)")
			return
		}
		role := "Generalist"
		promptText := args
		if idx := strings.IndexByte(args, ':'); idx != -1 {
			role = strings.TrimSpace(args[:idx])
			promptText = strings.TrimSpace(args[idx+1:])
		}
		specs := []map[string]any{
			{
				"role":   role,
				"prompt": promptText,
			},
		}
		runs := sess.HM.SpawnSubagents(ctx, sess.ConvID, sess.Workspace, specs, false)
		if len(runs) == 0 {
			PrintError("Failed to spawn subagent.")
			return
		}
		for _, r := range runs {
			PrintSuccess(fmt.Sprintf("Spawned parallel subagent [%s] (role: %s)", r.ID, r.Role))
		}
		return
	}

	parts := strings.Fields(args)
	sub := ""
	if len(parts) > 0 {
		sub = strings.ToLower(parts[0])
	}

	if sub == "" || sub == "list" {
		runs := sess.HM.ListSubagentRuns(sess.ConvID)
		if len(runs) == 0 {
			PrintInfo("No subagents running or recorded for this session.")
			return
		}
		fmt.Println()
		fmt.Printf("%s%sParallel Subagents (%d):%s\n", ColorBold, ColorAccent, len(runs), ColorReset)
		for _, r := range runs {
			id := fmt.Sprint(r["id"])
			role := fmt.Sprint(r["role"])
			status := fmt.Sprint(r["status"])
			turns := 0
			if t, ok := r["turns"].([]any); ok {
				turns = len(t)
			}
			task := TruncateRunes(fmt.Sprint(r["task"]), 60)

			statusColor := ColorCyan
			switch status {
			case "completed":
				statusColor = ColorGreenBright
			case "aborted":
				statusColor = ColorYellow
			case "error":
				statusColor = ColorRedBright
			case "running":
				statusColor = ColorAccent
			}

			fmt.Printf("  %s%s[%s]%s %s%-14s%s %s%s%-10s%s (%d turns) %s\n",
				ColorBold, ColorCyanBright, id, ColorReset,
				ColorBold, role, ColorReset,
				statusColor, ColorBold, status, ColorReset,
				turns, task,
			)
		}
		fmt.Println()
		PrintInfo("Subagent commands: /subagent msg <id> <msg>, /subagent abort <id>")
		return
	}

	if sub == "msg" || sub == "message" {
		if len(parts) < 3 {
			PrintWarn("Usage: /subagent msg <id> <message>")
			return
		}
		targetID := parts[1]
		msgText := strings.TrimSpace(strings.Join(parts[2:], " "))
		PrintInfo(fmt.Sprintf("Sending message to subagent '%s'...", targetID))
		res, err := sess.HM.SendSubagentMessage(ctx, targetID, msgText, sess.Model)
		if err != nil {
			PrintError(fmt.Sprintf("Message delivery failed: %v", err))
			return
		}
		PrintSuccess(fmt.Sprintf("Subagent responded: %v", res["status"]))
		if out, ok := res["output"].(string); ok && out != "" {
			fmt.Println(RenderMarkdown(out))
		}
		return
	}

	if sub == "abort" || sub == "stop" {
		if len(parts) < 2 {
			PrintWarn("Usage: /subagent abort <id>")
			return
		}
		targetID := parts[1]
		res := sess.HM.AbortSubagentRun(targetID)
		PrintSuccess(fmt.Sprintf("Subagent '%s' abort status: %v", targetID, res["status"]))
		return
	}

	PrintWarn("Usage: /subagents, /spawn <role>: <prompt>, /subagent msg <id> <msg>, or /subagent abort <id>")
}

func handleMCP(sess *CommandSession, args string) {
	parts := strings.Fields(args)
	sub := ""
	if len(parts) > 0 {
		sub = strings.ToLower(parts[0])
	}

	if sub == "" || sub == "list" {
		servers, err := mcp.ListMCPServers()
		if err != nil {
			PrintError(fmt.Sprintf("Failed to list MCP servers: %v", err))
			return
		}
		if len(servers) == 0 {
			PrintInfo("No MCP servers configured.")
			return
		}
		fmt.Println()
		fmt.Printf("%s%sConfigured MCP Servers (%d):%s\n", ColorBold, ColorAccent, len(servers), ColorReset)
		for _, s := range servers {
			statusStr := fmt.Sprintf("%s[disabled]%s", ColorDim, ColorReset)
			if s.Enabled {
				statusStr = fmt.Sprintf("%s[enabled]%s", ColorGreenBright, ColorReset)
			}
			cmdLine := s.Command + " " + strings.Join(s.Args, " ")
			fmt.Printf("  %s%s%-16s%s %s %s\n", ColorBold, ColorCyanBright, s.Name, ColorReset, statusStr, cmdLine)
			if s.Description != "" {
				fmt.Printf("     %s%s%s\n", ColorDim, s.Description, ColorReset)
			}
		}
		fmt.Println()
		PrintInfo("Commands: /mcp add <name> <cmd> [args...], /mcp remove <name>, /mcp refresh")
		return
	}

	if sub == "presets" {
		PrintInfo("Unjess does not hardcode MCP presets. Configure any server directly with /mcp add <name> <command> [args...].")
		return
	}

	if sub == "add" {
		if len(parts) < 3 {
			PrintWarn("Usage: /mcp add <name> <command> [args...]")
			return
		}
		name := parts[1]
		command := parts[2]
		cmdArgs := parts[3:]
		cfg := mcp.ServerConfig{
			Name:    name,
			Command: command,
			Args:    cmdArgs,
			Enabled: true,
			Env:     make(map[string]string),
		}
		if err := mcp.SaveMCPServer(cfg); err != nil {
			PrintError(fmt.Sprintf("Failed to save MCP server: %v", err))
		} else {
			PrintSuccess(fmt.Sprintf("MCP server '%s' added.", name))
		}
		return
	}

	if sub == "remove" || sub == "delete" {
		if len(parts) < 2 {
			PrintWarn("Usage: /mcp remove <name>")
			return
		}
		name := parts[1]
		if err := mcp.DeleteMCPServer(name); err != nil {
			PrintError(fmt.Sprintf("Failed to delete MCP server: %v", err))
		} else {
			PrintSuccess(fmt.Sprintf("MCP server '%s' removed.", name))
		}
		return
	}

	if sub == "refresh" {
		PrintInfo("Refreshing connected MCP servers and tools...")
		res := mcp.RefreshMCPTools()
		PrintSuccess(fmt.Sprintf("MCP refresh complete: %v", res["status"]))
		if toolsList, ok := res["tools"].([]any); ok {
			fmt.Printf("  Discovered %d tools from connected MCP servers.\n", len(toolsList))
		}
		return
	}

	PrintWarn("Usage: /mcp [list|add <name> <command> [args...]|remove <name>|refresh]")
}

func handleSkills(sess *CommandSession, args string) {
	parts := strings.Fields(args)
	sub := ""
	if len(parts) > 0 {
		sub = strings.ToLower(parts[0])
	}

	if sub == "" || sub == "list" {
		sks := skills.DiscoverSkills(sess.Workspace)
		if len(sks) == 0 {
			PrintInfo("No skills found.")
			return
		}
		fmt.Println()
		fmt.Printf("%s%sDiscovered Skills (%d):%s\n", ColorBold, ColorAccent, len(sks), ColorReset)
		for _, s := range sks {
			triggers := strings.Join(s.Triggers, ", ")
			if triggers != "" {
				triggers = fmt.Sprintf(" [triggers: %s]", triggers)
			}
			fmt.Printf("  %s%s%-20s%s %s(%s)%s%s\n", ColorBold, ColorCyanBright, s.Name, ColorReset, ColorDim, s.Scope, ColorReset, triggers)
			if s.Description != "" {
				fmt.Printf("     %s%s%s\n", ColorDim, s.Description, ColorReset)
			}
		}
		fmt.Println()
		PrintInfo("Commands: /skills install <github_url>, /skills delete <name>")
		return
	}

	if sub == "install" {
		if len(parts) < 2 {
			PrintWarn("Usage: /skills install <github_url>")
			return
		}
		url := parts[1]
		PrintInfo(fmt.Sprintf("Installing skill from %s...", url))
		res, err := skills.InstallFromGitHub(url)
		if err != nil {
			PrintError(fmt.Sprintf("Skill installation failed: %v", err))
		} else {
			PrintSuccess(fmt.Sprintf("Skill installed successfully: %s", formatInstalledSkillsResponse(res)))
		}
		return
	}

	if sub == "delete" || sub == "remove" {
		if len(parts) < 2 {
			PrintWarn("Usage: /skills delete <name>")
			return
		}
		name := parts[1]
		paths, err := skills.DeleteSkill(name, "", sess.Workspace)
		if err != nil {
			PrintError(fmt.Sprintf("Failed to delete skill '%s': %v", name, err))
		} else {
			PrintSuccess(fmt.Sprintf("Skill '%s' deleted (%d path(s) removed).", name, len(paths)))
		}
		return
	}

	PrintWarn("Usage: /skills [list|install <github_url>|delete <name>]")
}

// handleSkillsOrActivate handles /skill and /skills: subcommands (list/install/delete)
// execute directly, while `/skill <name>` activates an installed skill as a prompt.
func handleSkillsOrActivate(sess *CommandSession, args string) string {
	parts := strings.Fields(strings.TrimSpace(args))
	if len(parts) == 0 {
		handleSkills(sess, "")
		return ""
	}
	sub := strings.ToLower(parts[0])
	switch sub {
	case "list", "install", "delete", "remove":
		handleSkills(sess, args)
		return ""
	default:
		skillName := strings.TrimSpace(args)
		PrintInfo(fmt.Sprintf("Activating skill: %s", skillName))
		return fmt.Sprintf("Activate and execute skill: %s", skillName)
	}
}

// formatInstalledSkillsResponse extracts the installed skill name(s) from the map
// returned by skills.InstallFromGitHub (keys: "installed", "skill", "skills").
func formatInstalledSkillsResponse(res map[string]any) string {
	if res == nil {
		return "unknown"
	}
	if installed, ok := res["installed"].([]string); ok && len(installed) > 0 {
		return strings.Join(installed, ", ")
	}
	if installedAny, ok := res["installed"].([]any); ok && len(installedAny) > 0 {
		names := make([]string, 0, len(installedAny))
		for _, item := range installedAny {
			if s := strings.TrimSpace(fmt.Sprint(item)); s != "" && s != "<nil>" {
				names = append(names, s)
			}
		}
		if len(names) > 0 {
			return strings.Join(names, ", ")
		}
	}
	if primary, ok := res["skill"].(map[string]any); ok {
		if n := strings.TrimSpace(fmt.Sprint(primary["name"])); n != "" && n != "<nil>" {
			return n
		}
	}
	if list, ok := res["skills"].([]map[string]any); ok && len(list) > 0 {
		names := make([]string, 0, len(list))
		for _, sk := range list {
			if n := strings.TrimSpace(fmt.Sprint(sk["name"])); n != "" && n != "<nil>" {
				names = append(names, n)
			}
		}
		if len(names) > 0 {
			return strings.Join(names, ", ")
		}
	}
	if listAny, ok := res["skills"].([]any); ok && len(listAny) > 0 {
		names := make([]string, 0, len(listAny))
		for _, item := range listAny {
			if sk, ok := item.(map[string]any); ok {
				if n := strings.TrimSpace(fmt.Sprint(sk["name"])); n != "" && n != "<nil>" {
					names = append(names, n)
				}
			}
		}
		if len(names) > 0 {
			return strings.Join(names, ", ")
		}
	}
	if n, ok := res["name"].(string); ok && strings.TrimSpace(n) != "" {
		return strings.TrimSpace(n)
	}
	return "installed"
}

func handleMemory(sess *CommandSession, args string) {
	trimmed := strings.TrimSpace(args)
	parts := strings.Fields(trimmed)
	sub := ""
	if len(parts) > 0 {
		sub = strings.ToLower(parts[0])
	}

	if sub == "save" {
		if len(parts) < 3 {
			PrintWarn("Usage: /memory save <key> <content>")
			return
		}
		key := parts[1]
		content := strings.TrimSpace(strings.Join(parts[2:], " "))
		entry, err := memory.SaveMemory(key, "general", content, sess.Workspace, nil)
		if err != nil {
			PrintError(fmt.Sprintf("Failed to save memory: %v", err))
		} else {
			PrintSuccess(fmt.Sprintf("Memory saved: [%s] (%s)", entry.Key, entry.ID))
		}
		return
	}

	if sub == "delete" || sub == "remove" {
		if len(parts) < 2 {
			PrintWarn("Usage: /memory delete <key>")
			return
		}
		key := parts[1]
		deleted, err := memory.DeleteMemory(key)
		if err != nil {
			PrintError(fmt.Sprintf("Failed to delete memory: %v", err))
		} else if deleted {
			PrintSuccess(fmt.Sprintf("Memory '%s' deleted.", key))
		} else {
			PrintWarn(fmt.Sprintf("Memory '%s' not found.", key))
		}
		return
	}

	var entries []memory.MemoryEntry
	if trimmed == "" || sub == "list" {
		all, err := memory.LoadMemories()
		if err != nil {
			PrintError(fmt.Sprintf("Failed to load memories: %v", err))
			return
		}
		entries = all
	} else {
		entries = memory.SearchMemories(trimmed, "", sess.Workspace)
	}

	if len(entries) == 0 {
		PrintInfo("No memories found matching criteria.")
		return
	}

	fmt.Println()
	fmt.Printf("%s%sPersistent Cross-Session Memories (%d):%s\n", ColorBold, ColorAccent, len(entries), ColorReset)
	for _, m := range entries {
		wsTag := ""
		if m.Workspace != "" {
			wsTag = fmt.Sprintf(" %s[ws: %s]%s", ColorDim, filepath.Base(m.Workspace), ColorReset)
		}
		fmt.Printf("  %s%s[%s]%s %s(%s)%s%s\n", ColorBold, ColorCyanBright, m.Key, ColorReset, ColorDim, m.Category, ColorReset, wsTag)
		preview := TruncateRunes(m.Content, 120)
		fmt.Printf("     %s\n", preview)
	}
	fmt.Println()
	PrintInfo("Commands: /memory save <key> <content>, /memory delete <key>, /memory <query>")
}

func handleSecurity(ctx context.Context, sess *CommandSession, args string) {
	targetURL := strings.TrimSpace(args)
	PrintInfo("Initiating The Duel: Red-Team vs White-Team Security Arena...")
	if targetURL != "" {
		fmt.Printf("  Target URL: %s%s%s\n", ColorCyanBright, targetURL, ColorReset)
	}
	fmt.Printf("  Workspace:  %s%s%s\n\n", ColorCyanBright, sess.Workspace, ColorReset)

	report, err := security.RunSecurityDuel(ctx, sess.Workspace, targetURL)
	if err != nil {
		PrintError(fmt.Sprintf("Security Duel failed: %v", err))
		return
	}

	fmt.Println()
	fmt.Printf("%s%sSecurity Duel Results:%s\n", ColorBold, ColorAccent, ColorReset)
	fmt.Printf("  Attack Surfaces Found: %d\n", report.AttackSurfaceCount)
	fmt.Printf("  Taint Findings:        %d\n", len(report.TaintFindings))
	fmt.Printf("  Supply Chain Findings: %d\n", len(report.SupplyChainFindings))
	fmt.Printf("  Red Team PoC Exploits: %d\n", len(report.RedTeamExploits))
	fmt.Printf("  White Team Patches:    %d\n", len(report.WhiteTeamPatches))
	fmt.Printf("  Regression Tests:      %d\n", report.RegressionTestsAdded)
	fmt.Printf("  Verified Fixed:        %s%d%s\n\n", ColorGreenBright, report.VerifiedFixed, ColorReset)

	if report.SummaryMarkdown != "" {
		fmt.Println(RenderMarkdown(report.SummaryMarkdown))
	}
}

func handleWatchdog(ctx context.Context, sess *CommandSession) {
	PrintInfo(fmt.Sprintf("Running workspace health watchdog check on %s...", sess.Workspace))
	status := frontier.CheckWorkspaceHealth(ctx, sess.Workspace)

	fmt.Println()
	if status.Healthy {
		PrintSuccess(fmt.Sprintf("Workspace is HEALTHY (%s)", status.Workspace))
	} else {
		PrintWarn(fmt.Sprintf("Workspace health check detected %d issue(s)!", len(status.Issues)))
	}

	if status.Summary != "" {
		fmt.Printf("  %sSummary:%s %s\n", ColorBold, ColorReset, status.Summary)
	}

	if len(status.Issues) > 0 {
		fmt.Printf("\n%sDetected Issues:%s\n", ColorYellow, ColorReset)
		for _, issue := range status.Issues {
			sevColor := ColorYellow
			if strings.ToLower(issue.Severity) == "error" {
				sevColor = ColorRedBright
			}
			fmt.Printf("  [%s%s%s] %s: %s\n", sevColor, issue.Severity, ColorReset, issue.File, issue.Message)
		}
	}

	if status.SuggestedPrompt != "" {
		fmt.Printf("\n%sSuggested Fix Prompt:%s\n%s\n", ColorCyanBright, ColorReset, status.SuggestedPrompt)
	}
	fmt.Println()
}

func handleTools(sess *CommandSession, args string) {
	parts := strings.Fields(args)
	sub := ""
	if len(parts) > 0 {
		sub = strings.ToLower(parts[0])
	}

	if sub == "delete" || sub == "remove" {
		if len(parts) < 2 {
			PrintWarn("Usage: /tools delete <name>")
			return
		}
		name := parts[1]
		if err := frontier.DeleteCustomTool(name); err != nil {
			PrintError(fmt.Sprintf("Failed to delete custom tool '%s': %v", name, err))
		} else {
			PrintSuccess(fmt.Sprintf("Custom tool '%s' deleted.", name))
		}
		return
	}

	toolsList, err := frontier.LoadCustomTools()
	if err != nil {
		PrintError(fmt.Sprintf("Failed to load custom tools: %v", err))
		return
	}
	if len(toolsList) == 0 {
		PrintInfo("No synthesized custom tools found.")
		return
	}

	fmt.Println()
	fmt.Printf("%s%sSynthesized Custom Tools (%d):%s\n", ColorBold, ColorAccent, len(toolsList), ColorReset)
	for _, t := range toolsList {
		fmt.Printf("  %s%s%-20s%s %s(%s)%s\n", ColorBold, ColorCyanBright, t.Name, ColorReset, ColorDim, t.Language, ColorReset)
		if t.Description != "" {
			fmt.Printf("     %s%s%s\n", ColorDim, t.Description, ColorReset)
		}
		if t.ScriptPath != "" {
			fmt.Printf("     %sScript: %s%s\n", ColorDim, t.ScriptPath, ColorReset)
		}
	}
	fmt.Println()
	PrintInfo("Delete a tool: /tools delete <name>")
}

func handleBrowser(ctx context.Context, sess *CommandSession, args string) {
	targetURL := strings.TrimSpace(args)
	if targetURL == "" {
		PrintWarn("Usage: /browser <url>")
		return
	}

	PrintInfo(fmt.Sprintf("Launching headless CDP browser navigation to: %s...", targetURL))
	opts := frontier.BrowserUseOptions{
		Action: "navigate",
		URL:    targetURL,
	}

	res, err := frontier.ExecuteBrowserUse(ctx, sess.Workspace, opts)
	if err != nil {
		PrintError(fmt.Sprintf("Browser action failed: %v", err))
		return
	}

	PrintSuccess(fmt.Sprintf("Navigation succeeded: %s", res.Title))
	fmt.Printf("  URL:                 %s\n", res.URL)
	fmt.Printf("  Interactive Elements:%d\n", len(res.Elements))
	if res.ActionSummary != "" {
		fmt.Printf("  Action Summary:      %s\n", res.ActionSummary)
	}
	if res.ScreenshotPath != "" {
		fmt.Printf("  Screenshot:          %s\n", res.ScreenshotPath)
	}

	if len(res.Elements) > 0 {
		fmt.Printf("\n%sInteractive Elements (sample):%s\n", ColorBold, ColorReset)
		maxElem := 10
		if len(res.Elements) < maxElem {
			maxElem = len(res.Elements)
		}
		for i := 0; i < maxElem; i++ {
			el := res.Elements[i]
			textPreview := TruncateRunes(el.Text, 40)
			fmt.Printf("  [%d] <%s> %s\n", el.Index, el.Tag, textPreview)
		}
	}

	if res.PageText != "" {
		snippet := TruncateRunes(res.PageText, 300)
		fmt.Printf("\n%sPage Text Preview:%s\n%s\n", ColorDim, ColorReset, snippet)
	}
	fmt.Println()
}

func handleSchedule(ctx context.Context, sess *CommandSession, args string) {
	parts := strings.Fields(args)
	sub := ""
	if len(parts) > 0 {
		sub = strings.ToLower(parts[0])
	}

	sch := scheduler.NewScheduler("", nil)

	switch sub {
	case "", "list":
		tasks := sch.ListTasks()
		if len(tasks) == 0 {
			PrintInfo("No scheduled tasks found in ~/.unjess/schedules.json")
			fmt.Printf("Create one with: /schedule add \"<cron/interval/time>\" <prompt>\nExample: /schedule add \"0 22 * * *\" Verify build and test suite\n")
			return
		}
		fmt.Println()
		fmt.Printf("%s%sPersistent Scheduled Tasks (%d):%s\n", ColorBold, ColorAccent, len(tasks), ColorReset)
		for _, t := range tasks {
			statusStr := fmt.Sprintf("%s[disabled]%s", ColorDim, ColorReset)
			if t.Enabled {
				statusStr = fmt.Sprintf("%s[enabled]%s", ColorGreenBright, ColorReset)
			}
			lastRun := "never"
			if t.LastRunAt != nil {
				lastRun = t.LastRunAt.Format("2006-01-02 15:04")
			}
			nextRun := "disabled"
			if t.NextRunAt != nil && t.Enabled {
				nextRun = t.NextRunAt.Format("2006-01-02 15:04")
			}
			fmt.Printf("  %s%s%-12s%s %s %s%-18s%s %s\n", ColorBold, ColorCyanBright, t.ID, ColorReset, statusStr, ColorYellow, t.CronExpression, ColorReset, t.Title)
			fmt.Printf("     %sAction: %s | Next: %s | Last: %s (%s)%s\n", ColorDim, t.Action, nextRun, lastRun, t.LastStatus, ColorReset)
			if t.Prompt != "" {
				promptPrev := TruncateRunes(t.Prompt, 80)
				fmt.Printf("     %sPrompt: %s%s\n", ColorDim, promptPrev, ColorReset)
			}
		}
		fmt.Println()
		PrintInfo("Commands: /schedule add <cron> <prompt>, /schedule toggle <id>, /schedule run <id>, /schedule delete <id>")

	case "add":
		rest := strings.TrimSpace(strings.TrimPrefix(args, parts[0]))
		if rest == "" {
			PrintError("Usage: /schedule add \"<cron/interval/time>\" <prompt>")
			return
		}
		var cronSpec string
		var prompt string
		if strings.HasPrefix(rest, "\"") {
			endQuote := strings.Index(rest[1:], "\"")
			if endQuote != -1 {
				cronSpec = rest[1 : endQuote+1]
				prompt = strings.TrimSpace(rest[endQuote+2:])
			}
		}
		if cronSpec == "" {
			tokens := strings.Fields(rest)
			if len(tokens) >= 2 && strings.ToLower(tokens[0]) == "every" {
				cronSpec = tokens[0] + " " + tokens[1]
				prompt = strings.TrimSpace(strings.TrimPrefix(rest, cronSpec))
			} else if len(tokens) >= 1 {
				cronSpec = tokens[0]
				prompt = strings.TrimSpace(strings.TrimPrefix(rest, cronSpec))
			}
		}
		if cronSpec == "" || prompt == "" {
			PrintError("Usage: /schedule add \"<cron/interval/time>\" <prompt>\nExample: /schedule add \"0 22 * * *\" Clean logs and verify build")
			return
		}

		newTask := scheduler.ScheduledTask{
			Title:          prompt,
			CronExpression: cronSpec,
			Action:         "prompt",
			Prompt:         prompt,
			Workspace:      sess.Workspace,
			Model:          sess.Model,
			Enabled:        true,
			NotifyOn:       "on_error",
		}
		added, err := sch.AddTask(newTask)
		if err != nil {
			PrintError(fmt.Sprintf("Failed to add scheduled task: %v", err))
			return
		}
		nextStr := "pending"
		if added.NextRunAt != nil {
			nextStr = added.NextRunAt.Format("2006-01-02 15:04:05")
		}
		PrintSuccess(fmt.Sprintf("Scheduled task '%s' added (ID: %s, Next run: %s)", added.Title, added.ID, nextStr))

	case "toggle":
		if len(parts) < 2 {
			PrintError("Usage: /schedule toggle <id>")
			return
		}
		id := parts[1]
		task, err := sch.ToggleTask(id)
		if err != nil {
			PrintError(fmt.Sprintf("Failed to toggle schedule: %v", err))
			return
		}
		stateStr := "disabled"
		if task.Enabled {
			stateStr = "enabled"
		}
		PrintSuccess(fmt.Sprintf("Schedule '%s' (%s) is now %s.", task.Title, task.ID, stateStr))

	case "delete", "remove", "rm":
		if len(parts) < 2 {
			PrintError("Usage: /schedule delete <id>")
			return
		}
		id := parts[1]
		if sch.DeleteTask(id) {
			PrintSuccess(fmt.Sprintf("Schedule '%s' deleted.", id))
		} else {
			PrintError(fmt.Sprintf("Schedule '%s' not found.", id))
		}

	case "run":
		if len(parts) < 2 {
			PrintError("Usage: /schedule run <id>")
			return
		}
		id := parts[1]
		task, exists := sch.GetTask(id)
		if !exists {
			PrintError(fmt.Sprintf("Schedule '%s' not found.", id))
			return
		}
		PrintInfo(fmt.Sprintf("Executing scheduled task '%s' now...", task.Title))
		execSch := scheduler.NewScheduler("", scheduler.TaskExecutorFunc(func(execCtx context.Context, t *scheduler.ScheduledTask) (string, error) {
			req := agent.ChatTurnRequest{
				Prompt:          t.Prompt,
				Workspace:       sess.Workspace,
				Model:           t.Model,
				ReasoningEffort: t.Effort,
			}
			res, err := sess.HM.RunAgentTurn(execCtx, req)
			if err != nil {
				return "", err
			}
			if turn, ok := res["turn"].(map[string]any); ok {
				if txt, ok := turn["text"].(string); ok {
					return txt, nil
				}
			}
			return "Success", nil
		}))
		resTask, err := execSch.RunTaskNow(ctx, id)
		if err != nil {
			PrintError(fmt.Sprintf("Task execution failed: %v", err))
		} else {
			PrintSuccess(fmt.Sprintf("Task '%s' completed successfully.", resTask.Title))
			if resTask.LastOutput != "" {
				fmt.Println(RenderMarkdown(resTask.LastOutput))
			}
		}

	default:
		PrintError(fmt.Sprintf("Unknown /schedule subcommand: %s. Use list, add, toggle, run, or delete.", sub))
	}
}
