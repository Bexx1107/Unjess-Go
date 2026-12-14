package codeintel

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
)

// -------------------------------------------------------------------------
// #15 GraphRAG & Git Archeology
// -------------------------------------------------------------------------

// GitArcheology runs git commands in wsPath to uncover the historical context behind lines or symbols.
func GitArcheology(ctx context.Context, wsPath, relPath, queryOrSymbol string, startLine, endLine int) (string, error) {
	cleanWs, err := filepath.Abs(wsPath)
	if err != nil {
		return "", err
	}

	gitBin, err := exec.LookPath("git")
	if err != nil {
		return "<git_archeology_report>\nGit is not installed or not in PATH.\n</git_archeology_report>", nil
	}

	// Verify wsPath is a git worktree
	checkCmd := exec.CommandContext(ctx, gitBin, "rev-parse", "--is-inside-work-tree")
	checkCmd.Dir = cleanWs
	setHideWindow(checkCmd)
	if err := checkCmd.Run(); err != nil {
		return "<git_archeology_report>\nWorkspace is not a git repository.\n</git_archeology_report>", nil
	}

	var sb strings.Builder
	sb.WriteString("<git_archeology_report>\n")

	// 1. Line range history
	if relPath != "" && startLine > 0 && endLine >= startLine {
		slashPath := filepath.ToSlash(relPath)
		sb.WriteString(fmt.Sprintf("[Line Range Archeology: %s:%d-%d]\n", slashPath, startLine, endLine))

		// Try git log -L
		logLCmd := exec.CommandContext(ctx, gitBin, "log", "-n", "5", fmt.Sprintf("-L%d,%d:%s", startLine, endLine, slashPath))
		logLCmd.Dir = cleanWs
		setHideWindow(logLCmd)
		outL, logLErr := logLCmd.CombinedOutput()

		if logLErr == nil && len(outL) > 0 {
			sb.WriteString(string(outL))
		} else {
			// Fallback: git blame -L + git log -n 5 --oneline
			blameCmd := exec.CommandContext(ctx, gitBin, "blame", fmt.Sprintf("-L%d,%d", startLine, endLine), "--", slashPath)
			blameCmd.Dir = cleanWs
			setHideWindow(blameCmd)
			outBlame, _ := blameCmd.CombinedOutput()

			sb.WriteString("Line Blame:\n")
			sb.WriteString(string(outBlame))

			histCmd := exec.CommandContext(ctx, gitBin, "log", "-n", "5", "--oneline", "--", slashPath)
			histCmd.Dir = cleanWs
			setHideWindow(histCmd)
			outHist, _ := histCmd.CombinedOutput()

			sb.WriteString("\nRecent Commits for File:\n")
			sb.WriteString(string(outHist))
		}
		sb.WriteString("\n")
	}

	// 2. Symbol / Query Pickaxe search
	if queryOrSymbol != "" {
		sb.WriteString(fmt.Sprintf("[Symbol / Query Pickaxe Search: '%s']\n", queryOrSymbol))

		pickaxeCmd := exec.CommandContext(ctx, gitBin, "log", "-n", "8", "--oneline", "-S", queryOrSymbol)
		pickaxeCmd.Dir = cleanWs
		setHideWindow(pickaxeCmd)
		outPickaxe, _ := pickaxeCmd.CombinedOutput()

		if len(strings.TrimSpace(string(outPickaxe))) > 0 {
			sb.WriteString("Commits modifying this symbol/query:\n")
			sb.WriteString(string(outPickaxe))

			// Detailed patch diff for up to 3 commits
			diffCmd := exec.CommandContext(ctx, gitBin, "log", "-n", "3", "--stat", "-p", "-S", queryOrSymbol)
			diffCmd.Dir = cleanWs
			setHideWindow(diffCmd)
			outDiff, _ := diffCmd.CombinedOutput()
			sb.WriteString("\nRecent Diff History:\n")
			sb.WriteString(truncateString(string(outDiff), 3000))
		} else {
			sb.WriteString("No commits found matching query in git pickaxe log.\n")
		}
		sb.WriteString("\n")
	}

	sb.WriteString("</git_archeology_report>")
	return sb.String(), nil
}

// -------------------------------------------------------------------------
// #7 Time-Travel / Post-Mortem Crash & Variable Inspector
// -------------------------------------------------------------------------

// DebugTraceCommand runs a command, captures crash traces, and extracts source context around stack frames.
func DebugTraceCommand(ctx context.Context, wsPath, command string) (string, error) {
	cleanWs, err := filepath.Abs(wsPath)
	if err != nil {
		return "", err
	}

	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.CommandContext(ctx, "cmd", "/c", command)
	} else {
		cmd = exec.CommandContext(ctx, "sh", "-c", command)
	}

	cmd.Dir = cleanWs
	cmd.Env = append(os.Environ(),
		"GOTRACEBACK=all",
		"PYTHONUNBUFFERED=1",
		"PYTHONFAULTHANDLER=1",
	)
	setHideWindow(cmd)

	outBytes, cmdErr := cmd.CombinedOutput()
	rawOutput := string(outBytes)

	var sb strings.Builder
	sb.WriteString("=== POST-MORTEM CRASH TRACE & VARIABLE INSPECTOR ===\n")
	sb.WriteString(fmt.Sprintf("Command: %s\n", command))
	sb.WriteString(fmt.Sprintf("Working Directory: %s\n", cleanWs))

	if cmdErr != nil {
		sb.WriteString(fmt.Sprintf("Execution Status: FAILED (%v)\n\n", cmdErr))
	} else {
		sb.WriteString("Execution Status: SUCCESS (exit code 0)\n\n")
	}

	sb.WriteString("--- PROCESS OUTPUT ---\n")
	sb.WriteString(truncateString(rawOutput, 4000))
	sb.WriteString("\n\n")

	// Parse stack frames from stdout/stderr
	frames := parseCrashFrames(cleanWs, rawOutput)
	if len(frames) > 0 {
		sb.WriteString(fmt.Sprintf("--- STACK FRAME INSPECTION (%d frame(s) identified in workspace) ---\n", len(frames)))
		for idx, f := range frames {
			sb.WriteString(fmt.Sprintf("\n[Frame %d: %s:%d", idx+1, f.relPath, f.line))
			if f.function != "" {
				sb.WriteString(fmt.Sprintf(" in %s()", f.function))
			}
			sb.WriteString("]\n")

			// Source window around crash line (up to 15 lines)
			sb.WriteString("Source Context:\n")
			sb.WriteString(f.sourceSnippet)
			sb.WriteString("\n")

			// Variable inspection
			if len(f.variables) > 0 {
				sb.WriteString("Local Variables / Assignments in Scope:\n")
				for _, v := range f.variables {
					sb.WriteString(fmt.Sprintf("    %s\n", v))
				}
				sb.WriteString("\n")
			}
		}
	} else {
		sb.WriteString("--- STACK FRAME INSPECTION ---\nNo in-workspace source crash frames identified.\n")
	}

	return sb.String(), nil
}

type crashFrame struct {
	relPath       string
	line          int
	function      string
	sourceSnippet string
	variables     []string
}

var (
	pyFrameRegex = regexp.MustCompile(`File "([^"]+)", line (\d+)(?:, in (\w+))?`)
	goFrameRegex = regexp.MustCompile(`([a-zA-Z0-9_\-\./\\]+\.go):(\d+)`)
	jsFrameRegex = regexp.MustCompile(`(?:at\s+(?:([a-zA-Z0-9_$.]+)\s+\()?)?([a-zA-Z0-9_\-\./\\]+\.(?:js|ts|mjs|cjs)):(\d+)(?::\d+)?\)?`)
	rsFrameRegex = regexp.MustCompile(`at\s+([a-zA-Z0-9_\-\./\\]+\.rs):(\d+)`)
)

func parseCrashFrames(wsPath, output string) []crashFrame {
	var frames []crashFrame
	seen := make(map[string]bool)

	parseMatch := func(filePath string, lineNumStr string, fnName string) {
		lineNum, err := strconv.Atoi(lineNumStr)
		if err != nil || lineNum < 1 {
			return
		}

		// Check if file is in workspace
		absFile := filePath
		if !filepath.IsAbs(absFile) {
			absFile = filepath.Join(wsPath, filePath)
		}

		info, err := os.Stat(absFile)
		if err != nil || info.IsDir() {
			// Try finding file under wsPath by relative search
			base := filepath.Base(filePath)
			found := ""
			_ = filepath.Walk(wsPath, func(p string, fi os.FileInfo, _ error) error {
				if fi != nil && !fi.IsDir() && fi.Name() == base {
					found = p
					return filepath.SkipAll
				}
				return nil
			})
			if found == "" {
				return
			}
			absFile = found
		}

		rel, err := filepath.Rel(wsPath, absFile)
		if err != nil {
			rel = absFile
		}
		rel = filepath.ToSlash(rel)

		key := fmt.Sprintf("%s:%d", rel, lineNum)
		if seen[key] {
			return
		}
		seen[key] = true

		data, err := os.ReadFile(absFile)
		if err != nil {
			return
		}

		lines := strings.Split(string(data), "\n")
		totalLines := len(lines)
		if lineNum > totalLines {
			lineNum = totalLines
		}

		// 15-line window centered on lineNum (e.g. -7 to +7)
		start := lineNum - 7
		if start < 1 {
			start = 1
		}
		end := lineNum + 7
		if end > totalLines {
			end = totalLines
		}

		var snipSb strings.Builder
		for l := start; l <= end; l++ {
			prefix := "    "
			if l == lineNum {
				prefix = ">>> "
			}
			content := strings.TrimRight(lines[l-1], "\r\n")
			snipSb.WriteString(fmt.Sprintf("%s%4d | %s\n", prefix, l, content))
		}

		// Extract local variable assignments before lineNum
		var vars []string
		varAssRegex := regexp.MustCompile(`^[ \t]*([a-zA-Z_][a-zA-Z0-9_]*)\s*[:=]+\s*(.*)`)
		vStart := lineNum - 10
		if vStart < 1 {
			vStart = 1
		}
		for l := vStart; l <= lineNum; l++ {
			raw := lines[l-1]
			if m := varAssRegex.FindStringSubmatch(raw); len(m) > 2 {
				val := strings.TrimSpace(m[2])
				if len(val) > 40 {
					val = val[:40] + "..."
				}
				vars = append(vars, fmt.Sprintf("%s = %s (line %d)", m[1], val, l))
			}
		}

		frames = append(frames, crashFrame{
			relPath:       rel,
			line:          lineNum,
			function:      fnName,
			sourceSnippet: snipSb.String(),
			variables:     vars,
		})
	}

	// 1. Python frames
	for _, m := range pyFrameRegex.FindAllStringSubmatch(output, -1) {
		fn := ""
		if len(m) > 3 {
			fn = m[3]
		}
		parseMatch(m[1], m[2], fn)
	}

	// 2. Go frames
	for _, m := range goFrameRegex.FindAllStringSubmatch(output, -1) {
		parseMatch(m[1], m[2], "")
	}

	// 3. Node/JS frames
	for _, m := range jsFrameRegex.FindAllStringSubmatch(output, -1) {
		parseMatch(m[2], m[3], m[1])
	}

	// 4. Rust frames
	for _, m := range rsFrameRegex.FindAllStringSubmatch(output, -1) {
		parseMatch(m[1], m[2], "")
	}

	return frames
}
