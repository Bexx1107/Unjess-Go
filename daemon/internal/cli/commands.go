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
	Verbose            bool
	Catalog            *ModelCatalog
	Editor             *LineEditor
}

// NewCommandSession initializes a new CommandSession with defaults aligned
// with config.NewDefaultSettings(), resolving workspace, conversation, model, and effort.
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

	defaults := config.NewDefaultSettings()
	model := ""
	effort := ""
	if settings != nil {
		model = strings.TrimSpace(settings.Model)
		effort = strings.TrimSpace(settings.ReasoningEffort)
	}
	if model == "" {
		model = defaults.Model
	}
	if effort == "" {
		effort = defaults.ReasoningEffort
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

	sess := &CommandSession{
		HM:                 hm,
		Settings:           settings,
		ConvID:             convID,
		Workspace:          resolvedWS,
		Model:              model,
		AgentMode:          agentMode,
		ReasoningEffort:    effort,
		CavemanMode:        false,
		PonytailMode:       false,
		WorkflowID:         "",
		AgentID:            "",
		PendingImages:      make([]map[string]any, 0),
		PendingAttachments: make([]map[string]any, 0),
		Reader:             bufio.NewReader(os.Stdin),
	}

	sess.Catalog = NewModelCatalog(func() {
		if sess.Editor != nil {
			sess.Editor.RefreshPopup()
		}
	})
	sess.Catalog.SeedFromConfig(settings)

	return sess
}

func (sess *CommandSession) ensureCatalog() *ModelCatalog {
	if sess.Catalog == nil {
		sess.Catalog = NewModelCatalog(func() {
			if sess.Editor != nil {
				sess.Editor.RefreshPopup()
			}
		})
		sess.Catalog.SeedFromConfig(sess.Settings)
	}
	return sess.Catalog
}

// LaunchDesktopGUI locates and launches the detached Unjess Desktop application.
func LaunchDesktopGUI(ws string) error {
	var candidates []string
	selfExe, _ := os.Executable()
	if absSelf, err := filepath.Abs(selfExe); err == nil {
		selfExe = absSelf
	}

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

	if localAppData := os.Getenv("LOCALAPPDATA"); localAppData != "" {
		candidates = append(candidates,
			filepath.Join(localAppData, "Programs", "Unjess", "Unjess.exe"),
			filepath.Join(localAppData, "Programs", "Unjess", "unjess-desktop.exe"),
		)
	}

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

// DispatchSlashCommand parses and dispatches slash commands via the unified commandSpecs registry.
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

	spec, ok := LookupCommandSpec(cmdName)
	if !ok {
		suggestions := SuggestSlashCommands(cmdName, 3)
		if len(suggestions) > 0 {
			PrintWarn(fmt.Sprintf("Unknown command: /%s. Did you mean: %s? (Type /help for all commands)", cmdName, strings.Join(suggestions, ", ")))
		} else {
			PrintWarn(fmt.Sprintf("Unknown command: /%s. Type /help for available commands.", cmdName))
		}
		return true, false, ""
	}

	exit, prompt := spec.Handler(ctx, sess, args)
	return true, exit, prompt
}
