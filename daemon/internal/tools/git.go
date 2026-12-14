package tools

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"unjess-daemon/internal/codeintel"
)

func (t *ToolExecutor) executeGitStatus() (string, bool) {
	cmd := exec.Command("git", "status", "--porcelain=v1", "--branch")
	cmd.Dir = t.WorkspacePath
	setHideWindow(cmd)
	out, err := cmd.CombinedOutput()
	outStr := string(out)
	if err != nil {
		if strings.Contains(strings.ToLower(outStr), "not a git repository") {
			return "Workspace is not a Git repository yet (no .git directory). You can initialize one with 'git init' if needed.", true
		}
		return fmt.Sprintf("Error getting git status: %v\n%s", err, outStr), false
	}
	res := outStr
	if strings.TrimSpace(res) == "" {
		return "On branch main — working tree clean", true
	}
	return res, true
}

func (t *ToolExecutor) executeGitDiff(args map[string]any) (string, bool) {
	cmdArgs := []string{"diff", "HEAD"}
	if p := getString(args, "path"); p != "" {
		cmdArgs = append(cmdArgs, "--", p)
	}
	cmd := exec.Command("git", cmdArgs...)
	cmd.Dir = t.WorkspacePath
	setHideWindow(cmd)
	out, err := cmd.CombinedOutput()
	outStr := string(out)
	if err != nil {
		if strings.Contains(strings.ToLower(outStr), "not a git repository") {
			return "Workspace is not a Git repository yet (no .git directory). You can initialize one with 'git init' if needed.", true
		}
		return fmt.Sprintf("Error getting git diff: %v\n%s", err, outStr), false
	}
	res := outStr
	if strings.TrimSpace(res) == "" {
		return "(No uncommitted git changes)", true
	}
	return res, true
}

func (t *ToolExecutor) executeGitArcheology(ctx context.Context, args map[string]any) (string, bool) {
	relPath := getString(args, "path", "file_path", "file")
	query := getString(args, "query", "symbol", "search")
	startLine := getInt(args, "start_line")
	endLine := getInt(args, "end_line")
	res, err := codeintel.GitArcheology(ctx, t.WorkspacePath, relPath, query, startLine, endLine)
	if err != nil {
		return fmt.Sprintf("Error in git_archeology: %v", err), false
	}
	return res, true
}
