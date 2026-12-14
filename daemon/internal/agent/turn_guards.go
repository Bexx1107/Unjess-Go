package agent

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"unjess-daemon/internal/codeintel"
	"unjess-daemon/internal/llm"
	"unjess-daemon/internal/tools"
)

func stripLeakedToolCallTags(live *LiveTurn, liveMu *sync.RWMutex, res *llm.ChatResult, commentary *string) {
	if !strings.Contains(live.Text, "<|tool_call") &&
		!strings.Contains(live.Text, "<tool_call>") &&
		!strings.Contains(res.Content, "<|tool_call") &&
		!strings.Contains(res.Content, "<tool_call>") {
		return
	}
	liveMu.Lock()
	if idx := strings.Index(live.Text, "<|tool_call"); idx != -1 {
		live.Text = strings.TrimSpace(live.Text[:idx])
	}
	if idx := strings.Index(live.Text, "<tool_call>"); idx != -1 {
		live.Text = strings.TrimSpace(live.Text[:idx])
	}
	liveMu.Unlock()
	if idx := strings.Index(res.Content, "<|tool_call"); idx != -1 {
		res.Content = strings.TrimSpace(res.Content[:idx])
	}
	if idx := strings.Index(res.Content, "<tool_call>"); idx != -1 {
		res.Content = strings.TrimSpace(res.Content[:idx])
	}
	if commentary != nil {
		*commentary = strings.TrimSpace(res.Content)
	}
}

func checkPreExitSyntaxErrors(ctx context.Context, wsPath string, filesTouched []tools.FileTouch) []string {
	var syntaxErrors []string
	for _, ft := range filesTouched {
		if ft.Action == "modified" || ft.Action == "created" {
			feedback := codeintel.RunPostEditCheck(ctx, wsPath, ft.Path)
			if strings.Contains(feedback, "SELF-HEAL REQUIRED") || strings.Contains(feedback, "SyntaxError") {
				syntaxErrors = append(syntaxErrors, fmt.Sprintf("- `%s`: %s", ft.Path, feedback))
			}
		}
	}
	return syntaxErrors
}

func analyzePreExitTestState(wsPath string, toolCalls []tools.ToolCallRecord, disabledTools map[string]bool) (hasFailedTest bool, lastFailedTestOutput string, hasUnverifiedCodeEdit bool) {
	lastCodeEditIdx := -1
	lastRunCmdIdx := -1
	for i, tc := range toolCalls {
		if tc.Name == "edit_file" || tc.Name == "write_file" {
			p := strings.ToLower(strings.TrimSpace(fmt.Sprint(tc.Arguments["path"])))
			if p == "" || p == "<nil>" {
				p = strings.ToLower(strings.TrimSpace(fmt.Sprint(tc.Arguments["file_path"])))
			}
			if isVerifiableSourceCodeFile(p) {
				lastCodeEditIdx = i
			}
		} else if tc.Name == "run_command" {
			lastRunCmdIdx = i
		}
	}
	for i := len(toolCalls) - 1; i >= 0; i-- {
		tc := toolCalls[i]
		if tc.Name == "run_command" {
			cmd := fmt.Sprintf("%v", tc.Arguments["command"])
			lowerCmd := strings.ToLower(cmd)
			if strings.Contains(lowerCmd, "test") || strings.Contains(lowerCmd, "pytest") || strings.Contains(lowerCmd, "check") || strings.Contains(lowerCmd, "verify") {
				if tc.Status == "error" || strings.Contains(tc.Result, "FAILED") || strings.Contains(tc.Result, "AssertionError") ||
					strings.Contains(tc.Result, "FAIL:") || strings.Contains(tc.Result, "[FAIL]") ||
					strings.Contains(tc.Result, "privilege-dropped worker did not report success") {
					hasFailedTest = true
					lastFailedTestOutput = tc.Result
					break
				}
				break
			}
		}
	}
	if !hasFailedTest && lastCodeEditIdx > lastRunCmdIdx && !disabledTools["run_command"] && workspaceHasTestSuite(wsPath) {
		hasUnverifiedCodeEdit = true
	}
	return hasFailedTest, lastFailedTestOutput, hasUnverifiedCodeEdit
}

func cleanupLeftoverScratchFiles(wsPath string, filesTouched []tools.FileTouch) {
	for _, rel := range detectLeftoverScratchFiles(wsPath, filesTouched) {
		fullPath := rel
		if !filepath.IsAbs(fullPath) {
			fullPath = filepath.Join(wsPath, rel)
		}
		_ = os.Remove(fullPath)
	}
}

func isScratchWritePath(args map[string]any) bool {
	p := ""
	if ps, ok := args["path"].(string); ok {
		p = ps
	} else if ps, ok := args["file_path"].(string); ok {
		p = ps
	}
	pClean := filepath.ToSlash(strings.ToLower(strings.TrimSpace(p)))
	return strings.HasPrefix(pClean, "scratch/") ||
		strings.HasPrefix(pClean, ".scratch/") ||
		strings.HasPrefix(pClean, "tmp/") ||
		strings.HasPrefix(pClean, ".tmp/") ||
		strings.HasPrefix(pClean, "tools/") ||
		strings.HasPrefix(pClean, ".unjess/tmp/") ||
		strings.Contains(pClean, "/scratch/") ||
		strings.Contains(pClean, "/tmp/")
}
