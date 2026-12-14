package cli

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unjess-daemon/internal/agent"
	"unjess-daemon/internal/config"
)

// CommandSession maintains the active CLI interactive state across turns.
type CommandSession struct {
	HM                 *agent.HarnessManager
	Settings           *config.Settings
	ConvID             string
	Workspace          string
	Model              string
	AgentMode          string
	ReasoningEffort    string
	CavemanMode        bool
	PonytailMode       bool
	WorkflowID         string
	AgentID            string
	PendingImages      []map[string]any
	PendingAttachments []map[string]any
	Reader             *bufio.Reader
	LastTurn           map[string]any
	CompactTrace       bool
}

// NewCommandSession initializes a new CommandSession with sensible defaults,
// resolving workspace directory, active conversation, model, and mode.
func NewCommandSession(hm *agent.HarnessManager, settings *config.Settings, ws string) *CommandSession {
	resolvedWS := strings.TrimSpace(ws)
	if resolvedWS == "" {
		if wd, err := os.Getwd(); err == nil {
			resolvedWS = wd
		}
	}
	if resolvedWS != "" {
		resolvedWS = filepath.Clean(resolvedWS)
	}

	if hm != nil && resolvedWS != "" {
		_, _ = hm.SelectWorkspace(resolvedWS)
	}

	model := ""
	if settings != nil {
		model = strings.TrimSpace(settings.Model)
	}
	if model == "" {
		model = "gemini-2.5-flash"
	}

	agentMode := "Autonomous"
	if settings != nil && settings.ConfirmCommands {
		agentMode = "Supervised"
	}

	convID := ""
	if hm != nil {
		// Always create a fresh, dedicated conversation for CLI sessions to prevent
		// context bleed-over from the Desktop GUI or previous runs. If the user explicitly
		// requested a specific session with --conv / -c, it overrides this in main.go.
		newConv := hm.CreateConversation("CLI Session", resolvedWS, agentMode)
		if newConv != nil {
			if id, ok := newConv["id"].(string); ok && id != "" {
				convID = id
			}
		}
	}

	return &CommandSession{
		HM:                 hm,
		Settings:           settings,
		ConvID:             convID,
		Workspace:          resolvedWS,
		Model:              model,
		AgentMode:          agentMode,
		ReasoningEffort:    "medium",
		CavemanMode:        false,
		PonytailMode:       false,
		WorkflowID:         "",
		AgentID:            "",
		PendingImages:      make([]map[string]any, 0),
		PendingAttachments: make([]map[string]any, 0),
		Reader:             bufio.NewReader(os.Stdin),
	}
}

// LaunchDesktopGUI locates and launches the detached Unjess Desktop application.
func LaunchDesktopGUI(ws string) error {
	var candidates []string
	selfExe, _ := os.Executable()
	if absSelf, err := filepath.Abs(selfExe); err == nil {
		selfExe = absSelf
	}

	// Check adjacent/parent to current CLI executable
	if selfExe != "" {
		dir := filepath.Dir(selfExe)
		candidates = append(candidates,
			filepath.Join(dir, "unjess-desktop.exe"),
			filepath.Join(dir, "..", "Unjess.exe"),
			filepath.Join(dir, "..", "unjess-desktop.exe"),
			filepath.Join(dir, "..", "dist", "Unjess.exe"),
			filepath.Join(dir, "dist", "Unjess.exe"),
		)
	}

	// Check standard local app data install directory
	if localAppData := os.Getenv("LOCALAPPDATA"); localAppData != "" {
		candidates = append(candidates,
			filepath.Join(localAppData, "Programs", "Unjess", "Unjess.exe"),
			filepath.Join(localAppData, "Programs", "Unjess", "unjess-desktop.exe"),
		)
	}

	// Check current directory and workspace
	if cwd, err := os.Getwd(); err == nil {
		candidates = append(candidates,
			filepath.Join(cwd, "unjess-desktop.exe"),
			filepath.Join(cwd, "dist", "Unjess.exe"),
			filepath.Join(cwd, "Unjess.exe"),
		)
	}
	if ws != "" {
		candidates = append(candidates,
			filepath.Join(ws, "unjess-desktop.exe"),
			filepath.Join(ws, "dist", "Unjess.exe"),
		)
	}

	var targetExe string
	for _, c := range candidates {
		if c == "" {
			continue
		}
		absC, err := filepath.Abs(c)
		if err != nil {
			absC = filepath.Clean(c)
		}
		// Never launch ourselves (the CLI binary in bin\unjess.exe)
		if selfExe != "" && strings.EqualFold(absC, selfExe) {
			continue
		}
		if strings.HasSuffix(strings.ToLower(absC), `\bin\unjess.exe`) {
			continue
		}
		if fi, err := os.Stat(absC); err == nil && !fi.IsDir() {
			targetExe = absC
			break
		}
	}

	if targetExe == "" {
		return fmt.Errorf("could not find Unjess.exe or unjess-desktop.exe (checked installer, local app data, and repo root)")
	}

	var cmd *exec.Cmd
	if ws != "" {
		cmd = exec.Command(targetExe, "--workspace", ws)
	} else {
		cmd = exec.Command(targetExe)
	}
	cmd.Dir = filepath.Dir(targetExe)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("failed to start desktop GUI (%s): %w", targetExe, err)
	}
	return nil
}

// DispatchSlashCommand parses and dispatches slash commands starting with "/",
// providing 100% feature parity with the GUI interface.
func DispatchSlashCommand(ctx context.Context, sess *CommandSession, line string) (handled bool, shouldExit bool, promptToRun string) {
	trimmed := strings.TrimSpace(line)
	if !strings.HasPrefix(trimmed, "/") {
		return false, false, ""
	}

	cmdLine := strings.TrimPrefix(trimmed, "/")
	var cmdName string
	var args string
	if idx := strings.IndexAny(cmdLine, " \t"); idx != -1 {
		cmdName = strings.ToLower(strings.TrimSpace(cmdLine[:idx]))
		args = strings.TrimSpace(cmdLine[idx+1:])
	} else {
		cmdName = strings.ToLower(strings.TrimSpace(cmdLine))
		args = ""
	}

	switch cmdName {
	case "help", "?":
		printHelp()
		return true, false, ""

	case "status":
		handleStatus(sess)
		return true, false, ""

	case "model":
		handleModels(sess, args)
		return true, false, ""

	case "models":
		handleModels(sess, "")
		return true, false, ""

	case "effort":
		handleEffort(sess, args)
		return true, false, ""

	case "mode":
		handleMode(sess, args)
		return true, false, ""

	case "caveman":
		handleCaveman(sess, args)
		return true, false, ""

	case "ponytail":
		handlePonytail(sess, args)
		return true, false, ""

	case "sandbox":
		handleSandbox(sess, args)
		return true, false, ""

	case "new":
		handleNewConv(sess, args)
		return true, false, ""

	case "conversations", "convs":
		handleConversations(sess)
		return true, false, ""

	case "switch":
		handleSwitchConv(sess, args)
		return true, false, ""

	case "clear":
		handleClearConv(sess)
		return true, false, ""

	case "delete":
		handleDeleteConv(sess, args)
		return true, false, ""

	case "compact":
		handleCompact(sess)
		return true, false, ""

	case "undo":
		handleUndo(sess, args)
		return true, false, ""

	case "revert":
		handleRevert(sess, args)
		return true, false, ""

	case "workspace", "ws":
		handleWorkspace(sess, args)
		return true, false, ""

	case "files":
		handleFiles(sess, args)
		return true, false, ""

	case "git":
		handleGit(sess)
		return true, false, ""

	case "workflows":
		handled, prompt := handleWorkflows(sess, "")
		return handled, false, prompt

	case "workflow":
		handled, prompt := handleWorkflows(sess, args)
		return handled, false, prompt

	case "agents":
		handleAgents(ctx, sess, "")
		return true, false, ""

	case "agent":
		handleAgents(ctx, sess, args)
		return true, false, ""

	case "subagents":
		handleSubagents(ctx, sess, "subagents", "")
		return true, false, ""

	case "spawn":
		handleSubagents(ctx, sess, "spawn", args)
		return true, false, ""

	case "subagent":
		handleSubagents(ctx, sess, "subagent", args)
		return true, false, ""

	case "mcp":
		handleMCP(sess, args)
		return true, false, ""

	case "skills":
		handleSkills(sess, args)
		return true, false, ""

	case "memory", "memories":
		handleMemory(sess, args)
		return true, false, ""

	case "security", "duel":
		handleSecurity(ctx, sess, args)
		return true, false, ""

	case "watchdog":
		handleWatchdog(ctx, sess)
		return true, false, ""

	case "tools":
		handleTools(sess, args)
		return true, false, ""

	case "browser":
		handleBrowser(ctx, sess, args)
		return true, false, ""

	case "usage":
		handleUsage(sess)
		return true, false, ""

	case "context":
		handleContext(sess)
		return true, false, ""

	case "settings":
		handleSettings(sess, "settings", "")
		return true, false, ""

	case "set":
		handleSettings(sess, "set", args)
		return true, false, ""

	case "update":
		handleUpdate(sess, args)
		return true, false, ""

	case "attach":
		handleAttach(sess, false, args)
		return true, false, ""

	case "image":
		handleAttach(sess, true, args)
		return true, false, ""

	case "exec":
		handleExec(ctx, sess, args)
		return true, false, ""

	case "schedule", "schedules":
		handleSchedule(ctx, sess, args)
		return true, false, ""

	case "trace":
		handleTrace(sess, args)
		return true, false, ""

	case "gui", "desktop":
		handleGUI(sess)
		return true, false, ""

	case "exit", "quit", "q":
		return true, true, ""

	default:
		PrintWarn(fmt.Sprintf("Unknown command: /%s. Type /help for available commands.", cmdName))
		return true, false, ""
	}
}

// ---------------------------------------------------------------------------
// Command Handlers
// ---------------------------------------------------------------------------

func printHelp() {
	fmt.Println()
	fmt.Printf("%s%sUnjess Go CLI - Slash Commands & Shortcuts%s\n", ColorBold, ColorAccent, ColorReset)

	printCat := func(title string) {
		fmt.Printf("\n%s%s%s%s\n", ColorBold, ColorWhite, title, ColorReset)
	}
	printCmd := func(cmd, desc string) {
		fmt.Printf("  %s%s%-30s%s %s\n", ColorBold, ColorCyanBright, cmd, ColorReset, desc)
	}

	printCat("Core & Session Management:")
	printCmd("/help, /?", "Show this categorized help guide")
	printCmd("/status", "Show active workspace, git branch, model, and context status")
	printCmd("/new [title]", "Create a new conversation session")
	printCmd("/conversations, /convs", "List all conversation sessions with turn counts")
	printCmd("/switch <conv_id>", "Switch to conversation by ID (or prefix)")
	printCmd("/clear", "Clear turns in current conversation")
	printCmd("/delete <conv_id>", "Delete a conversation session")
	printCmd("/compact", "Compact conversation context using rolling memory")
	printCmd("/undo [turn_index]", "Undo last turn (or turn index) and restore files")
	printCmd("/revert <file> [hunk]", "Revert a git diff hunk in file")
	printCmd("/exit, /quit, /q", "Exit the interactive CLI")

	printCat("Model & Execution Controls:")
	printCmd("/model [name]", "Display or switch active LLM model")
	printCmd("/models", "Discover all available cloud & local models")
	printCmd("/effort [low|med|high]", "Set reasoning effort level")
	printCmd("/mode [auto|super|plan]", "Set execution mode (Autonomous, Supervised, Plan)")
	printCmd("/caveman [on|off]", "Toggle ultra-terse caveman prompt modifier")
	printCmd("/sandbox [on|off]", "Toggle Strict Workspace Sandbox isolation (default: off)")
	printCmd("/ponytail [on|off]", "Toggle playful ponytail prompt modifier")

	printCat("Workspace & Environment:")
	printCmd("/workspace, /ws [path]", "Show or switch active workspace directory")
	printCmd("/files [filter]", "List files in workspace (with optional filter)")
	printCmd("/git", "Show detailed git status, branch, and porcelain diff")
	printCmd("/exec <command>", "Execute shell command in workspace (or use !<cmd>)")
	printCmd("/gui, /desktop", "Launch Unjess Desktop GUI application detached")

	printCat("Workflows & Automation:")
	printCmd("/workflows", "List saved automation workflows")
	printCmd("/workflow run <id>", "Execute a workflow prompt")
	printCmd("/workflow delete <id>", "Delete a saved workflow")
	printCmd("/schedule [list]", "List persistent scheduled tasks")
	printCmd("/schedule add <cron> <p>", "Add background scheduled task (cron/interval/time)")
	printCmd("/schedule toggle <id>", "Enable or disable a scheduled task")
	printCmd("/schedule run <id>", "Execute a scheduled task immediately")
	printCmd("/schedule delete <id>", "Delete a scheduled task")
	printCmd("/agents", "List custom autonomous agents")
	printCmd("/agent run <id> <task>", "Run custom autonomous agent on a task")
	printCmd("/agent delete <id>", "Delete a custom autonomous agent")
	printCmd("/subagents", "List parallel subagent runs for active conversation")
	printCmd("/spawn <role>: <prompt>", "Spawn a concurrent parallel subagent")
	printCmd("/subagent msg <id> <msg>", "Send a follow-up instruction to a subagent")
	printCmd("/subagent abort <id>", "Abort a running subagent worker")

	printCat("Integrations, Memory & Security:")
	printCmd("/mcp", "List configured MCP servers")
	printCmd("/mcp presets", "List built-in MCP server presets (rea, github, etc.)")
	printCmd("/mcp add <name> <cmd>", "Add a new Model Context Protocol server")
	printCmd("/mcp remove <name>", "Remove an MCP server")
	printCmd("/mcp refresh", "Refresh and reconnect all MCP tools")
	printCmd("/skills", "List preinstalled and workspace skills")
	printCmd("/skills install <url>", "Install skill package from GitHub")
	printCmd("/skills delete <name>", "Delete an installed skill")
	printCmd("/memory [query]", "Search persistent cross-session memories")
	printCmd("/memory save <key> <val>", "Save a cross-session persistent memory")
	printCmd("/memory delete <key>", "Delete a persistent memory by key")
	printCmd("/security [target_url]", "Run Red-Team vs White-Team Security Duel")
	printCmd("/watchdog", "Run workspace health checks and syntax diagnostics")
	printCmd("/tools [delete <name>]", "List or delete synthesized custom tools")
	printCmd("/browser <url>", "Navigate URL using headless Chrome & SOM vision")

	printCat("Diagnostics & System:")
	printCmd("/usage", "Display token ledger and estimated costs")
	printCmd("/context", "Display context window usage progress bar")
	printCmd("/trace [expand|toggle]", "Expand or toggle compact tool execution trace")
	printCmd("/settings", "Display all runtime configuration settings")
	printCmd("/set <key> <value>", "Update a runtime setting value")
	printCmd("/update [apply]", "Check for or apply daemon application updates")
	printCmd("/attach <filepath>", "Attach file to next agent turn")
	printCmd("/image <filepath>", "Attach image to next agent turn")

	printCat("Keyboard Shortcuts:")
	fmt.Printf("  %sEnter%s                        Send prompt turn to agent\n", ColorCyanBright, ColorReset)
	fmt.Printf("  %s\\ at line end%s                Continue typing multiline prompt\n", ColorCyanBright, ColorReset)
	fmt.Printf("  %s!<command>%s                   Fast shell command escape (e.g. !git diff)\n", ColorCyanBright, ColorReset)
	fmt.Printf("  %sCtrl+O%s                       Expand or toggle compact execution trace\n", ColorCyanBright, ColorReset)
	fmt.Printf("  %sCtrl+C%s                       Abort active turn / press twice to quit\n", ColorCyanBright, ColorReset)
	fmt.Println()
}
