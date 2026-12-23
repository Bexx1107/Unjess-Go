package codeintel

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	defaultDebugTraceTimeout = 30 * time.Second
	maxCrashFrames           = 20
	maxCrashFrameFileBytes   = 2 * 1024 * 1024 // 2 MB cap per source frame file
)

// allowedDebugTraceBins lists recognized dev/test runtimes that DebugTraceCommand may invoke directly (no shell).
var allowedDebugTraceBins = map[string]bool{
	"python": true, "python3": true, "py": true, "pytest": true,
	"node": true, "npm": true, "npx": true, "pnpm": true, "yarn": true,
	"deno": true, "bun": true, "tsx": true,
	"go": true, "cargo": true, "rustc": true,
	"java": true, "javac": true, "dotnet": true,
	"ruby": true, "php": true, "perl": true, "lua": true,
	"elixir": true, "mix": true, "swift": true, "zig": true,
	"gcc": true, "g++": true, "clang": true, "clang++": true,
	"make": true, "cmake": true, "ctest": true, "ninja": true,
	"jest": true, "vitest": true, "mocha": true,
	"ruff": true, "mypy": true, "flake8": true, "eslint": true, "tsc": true,
}

// inlineEvalFlags are disallowed on scripting runtimes to prevent bypassing path-arg checks.
var inlineEvalBins = map[string]map[string]bool{
	"python":  {"-c": true},
	"python3": {"-c": true},
	"py":      {"-c": true},
	"node":    {"-e": true, "--eval": true, "-p": true, "--print": true, "-r": true, "--require": true},
	"deno":    {"eval": true},
	"bun":     {"-e": true, "--eval": true, "-p": true, "--print": true, "-r": true, "--preload": true},
	"ruby":    {"-e": true, "-r": true},
	"php":     {"-r": true},
	"perl":    {"-e": true, "-E": true},
	"lua":     {"-e": true},
}

// -------------------------------------------------------------------------
// #15 GraphRAG & Git Archeology
// -------------------------------------------------------------------------

// GitArcheology runs git commands in wsPath to uncover the historical context behind lines or symbols.
func GitArcheology(ctx context.Context, wsPath, relPath, queryOrSymbol string, startLine, endLine int) (string, error) {
	cleanWs, err := filepath.Abs(wsPath)
	if err != nil {
		return "", err
	}
	realWs, err := evalSymlinksWithFallback(cleanWs)
	if err != nil {
		return "", err
	}

	gitBin, err := exec.LookPath("git")
	if err != nil {
		return "<git_archeology_report>\nGit is not installed or not in PATH.\n</git_archeology_report>", nil
	}

	ctxTimeout, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	// Verify wsPath is a git worktree
	checkCmd := exec.CommandContext(ctxTimeout, gitBin, "rev-parse", "--is-inside-work-tree")
	checkCmd.Dir = realWs
	setHideWindow(checkCmd)
	if _, err := runCmdBounded(checkCmd, maxCommandOutputBytes); err != nil {
		return "<git_archeology_report>\nWorkspace is not a git repository.\n</git_archeology_report>", nil
	}

	var sb strings.Builder
	sb.WriteString("<git_archeology_report>\n")

	// 1. Line range history
	if relPath != "" && startLine > 0 && endLine >= startLine {
		absTarget, pathErr := resolveSafePath(realWs, relPath)
		if pathErr != nil {
			return "", pathErr
		}
		safeRel, relErr := filepath.Rel(realWs, absTarget)
		if relErr != nil || !isPathWithin(realWs, absTarget) {
			return "", fmt.Errorf("path %q escapes workspace root", relPath)
		}
		slashPath := filepath.ToSlash(safeRel)
		if strings.HasPrefix(slashPath, "-") {
			slashPath = "./" + slashPath
		}
		sb.WriteString(fmt.Sprintf("[Line Range Archeology: %s:%d-%d]\n", slashPath, startLine, endLine))

		// Try git log -L
		logLCmd := exec.CommandContext(ctxTimeout, gitBin, "log", "-n", "5", fmt.Sprintf("-L%d,%d:%s", startLine, endLine, slashPath))
		logLCmd.Dir = realWs
		setHideWindow(logLCmd)
		outL, logLErr := runCmdBounded(logLCmd, maxCommandOutputBytes)

		if logLErr == nil && len(outL) > 0 {
			sb.WriteString(outL)
		} else {
			// Fallback: git blame -L + git log -n 5 --oneline
			blameCmd := exec.CommandContext(ctxTimeout, gitBin, "blame", fmt.Sprintf("-L%d,%d", startLine, endLine), "--", slashPath)
			blameCmd.Dir = realWs
			setHideWindow(blameCmd)
			outBlame, _ := runCmdBounded(blameCmd, maxCommandOutputBytes)

			sb.WriteString("Line Blame:\n")
			sb.WriteString(outBlame)

			histCmd := exec.CommandContext(ctxTimeout, gitBin, "log", "-n", "5", "--oneline", "--", slashPath)
			histCmd.Dir = realWs
			setHideWindow(histCmd)
			outHist, _ := runCmdBounded(histCmd, maxCommandOutputBytes)

			sb.WriteString("\nRecent Commits for File:\n")
			sb.WriteString(outHist)
		}
		sb.WriteString("\n")
	}

	// 2. Symbol / Query Pickaxe search
	if queryOrSymbol != "" {
		sb.WriteString(fmt.Sprintf("[Symbol / Query Pickaxe Search: '%s']\n", queryOrSymbol))

		pickaxeArg := "-S" + queryOrSymbol
		pickaxeCmd := exec.CommandContext(ctxTimeout, gitBin, "log", "-n", "8", "--oneline", pickaxeArg)
		pickaxeCmd.Dir = realWs
		setHideWindow(pickaxeCmd)
		outPickaxe, _ := runCmdBounded(pickaxeCmd, maxCommandOutputBytes)

		if len(strings.TrimSpace(outPickaxe)) > 0 {
			sb.WriteString("Commits modifying this symbol/query:\n")
			sb.WriteString(outPickaxe)

			// Detailed patch diff for up to 3 commits
			diffCmd := exec.CommandContext(ctxTimeout, gitBin, "log", "-n", "3", "--stat", "-p", pickaxeArg)
			diffCmd.Dir = realWs
			setHideWindow(diffCmd)
			outDiff, _ := runCmdBounded(diffCmd, maxCommandOutputBytes)
			sb.WriteString("\nRecent Diff History:\n")
			sb.WriteString(truncateString(outDiff, 3000))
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

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// parseDebugTraceArgv splits command into argv without invoking a shell and rejects
// unsafe shell metacharacters outside quotes.
func parseDebugTraceArgv(command string) ([]string, error) {
	if strings.ContainsRune(command, 0) {
		return nil, fmt.Errorf("sandbox denied: command contains null byte")
	}
	if strings.ContainsAny(command, "\r\n") {
		return nil, fmt.Errorf("sandbox denied: multiline commands are not allowed in debug_trace")
	}

	var args []string
	var cur strings.Builder
	inSingle := false
	inDouble := false
	tokenStarted := false

	flush := func() {
		if tokenStarted {
			args = append(args, cur.String())
			cur.Reset()
			tokenStarted = false
		}
	}

	for i := 0; i < len(command); i++ {
		ch := command[i]
		if ch == '\'' && !inDouble {
			inSingle = !inSingle
			tokenStarted = true
			continue
		}
		if ch == '"' && !inSingle {
			inDouble = !inDouble
			tokenStarted = true
			continue
		}
		if !inSingle && !inDouble {
			switch ch {
			case ' ', '\t':
				flush()
				continue
			case ';', '|', '&', '<', '>', '`':
				return nil, fmt.Errorf("sandbox denied: shell metacharacter %q is not allowed in debug_trace", ch)
			case '$':
				if i+1 < len(command) && command[i+1] == '(' {
					return nil, fmt.Errorf("sandbox denied: shell command substitution '$(' is not allowed in debug_trace")
				}
			}
		}
		tokenStarted = true
		cur.WriteByte(ch)
	}
	if inSingle || inDouble {
		return nil, fmt.Errorf("sandbox denied: unterminated quote in command")
	}
	flush()
	if len(args) == 0 {
		return nil, fmt.Errorf("command cannot be empty")
	}
	return args, nil
}

func normalizeBinBase(binPath string) string {
	base := strings.ToLower(filepath.Base(binPath))
	for _, ext := range []string{".exe", ".cmd", ".bat"} {
		base = strings.TrimSuffix(base, ext)
	}
	return base
}

// resolveDebugTraceExecutable validates argv[0] against the allowed dev-runtime list
// or verifies that the binary resides strictly inside realWs (no symlinks escaping realWs).
// It also handles unquoted Windows paths containing spaces (e.g. C:\Program Files\Python\python.exe).
func resolveDebugTraceExecutable(realWs string, argv []string) (resolvedBin string, binBase string, restArgs []string, err error) {
	// Try joining progressive prefixes only when argv[0] looks like an absolute path with spaces.
	maxJoin := 1
	if filepath.IsAbs(argv[0]) && len(argv) > 1 {
		if _, statErr := os.Stat(argv[0]); statErr != nil {
			maxJoin = len(argv)
		}
	}

	var rawBin string
	var matched bool
	for n := 1; n <= maxJoin; n++ {
		cand := strings.Join(argv[:n], " ")
		if n > 1 {
			if fi, statErr := os.Stat(cand); statErr == nil && !fi.IsDir() {
				rawBin = cand
				restArgs = argv[n:]
				matched = true
				break
			}
		} else {
			rawBin = cand
			restArgs = argv[1:]
			matched = true
		}
	}
	if !matched {
		rawBin = argv[0]
		restArgs = argv[1:]
	}

	base := normalizeBinBase(rawBin)
	inWorkspace := false

	if strings.ContainsAny(rawBin, `/\`) || filepath.IsAbs(rawBin) {
		candPath := rawBin
		if !filepath.IsAbs(candPath) {
			candPath = filepath.Join(realWs, candPath)
		}
		absCand, absErr := filepath.Abs(candPath)
		if absErr != nil {
			return "", "", nil, fmt.Errorf("sandbox denied: invalid executable %q", rawBin)
		}
		realCand, evalErr := evalSymlinksWithFallback(absCand)
		if evalErr != nil {
			return "", "", nil, fmt.Errorf("sandbox denied: cannot resolve executable %q", rawBin)
		}
		if isPathWithin(realWs, realCand) {
			inWorkspace = true
			resolvedBin = realCand
		} else if allowedDebugTraceBins[base] {
			fi, statErr := os.Stat(realCand)
			if statErr != nil || fi.IsDir() {
				return "", "", nil, fmt.Errorf("executable %q not found", rawBin)
			}
			resolvedBin = realCand
		} else {
			return "", "", nil, fmt.Errorf("sandbox denied: executable %q is outside workspace and not an allowed dev runtime", rawBin)
		}
	} else {
		if !allowedDebugTraceBins[base] {
			return "", "", nil, fmt.Errorf("sandbox denied: executable %q is not permitted in debug_trace", rawBin)
		}
		lookedUp, lookErr := exec.LookPath(rawBin)
		if lookErr != nil {
			return "", "", nil, fmt.Errorf("executable %q not found in PATH: %w", rawBin, lookErr)
		}
		realLook, _ := evalSymlinksWithFallback(lookedUp)
		resolvedBin = realLook
	}

	_ = inWorkspace
	// Ensure a .cmd/.bat wrapper cannot trigger cmd.exe metacharacter parsing.
	lowerExt := strings.ToLower(filepath.Ext(resolvedBin))
	if lowerExt == ".cmd" || lowerExt == ".bat" {
		for _, a := range restArgs {
			if strings.ContainsAny(a, "%^!&|;<>()\r\n") {
				return "", "", nil, fmt.Errorf("sandbox denied: unsafe metacharacter in argument %q for batch wrapper", a)
			}
		}
	}

	return resolvedBin, base, restArgs, nil
}

func validateDebugTraceArgs(realWs, binBase string, args []string) error {
	// Block protected Unjess files and inline eval flags.
	evalFlags := inlineEvalBins[binBase]
	for _, rawArg := range args {
		argLower := strings.ToLower(strings.TrimSpace(rawArg))
		if evalFlags != nil {
			if evalFlags[argLower] {
				return fmt.Errorf("sandbox denied: inline evaluation flag %q is not allowed for %s in debug_trace", rawArg, binBase)
			}
			for flag := range evalFlags {
				if strings.HasPrefix(flag, "--") && strings.HasPrefix(argLower, flag+"=") {
					return fmt.Errorf("sandbox denied: inline evaluation flag %q is not allowed for %s in debug_trace", rawArg, binBase)
				}
				if len(flag) == 2 && flag[0] == '-' && strings.HasPrefix(argLower, flag) && len(argLower) > 2 && argLower[2] != '-' {
					return fmt.Errorf("sandbox denied: inline evaluation flag %q is not allowed for %s in debug_trace", rawArg, binBase)
				}
			}
		}
		for _, sensitive := range []string{".session_secret", "keys.yaml", "harness_state.json", "unjess.log", "mcp.json", "config.yaml", ".unjess"} {
			if strings.Contains(argLower, sensitive) {
				return fmt.Errorf("sandbox denied: argument references protected Unjess path (%s)", sensitive)
			}
		}

		// Handle flag=value forms by inspecting the value portion too.
		candidates := []string{strings.TrimSpace(rawArg)}
		if eqIdx := strings.IndexByte(rawArg, '='); eqIdx >= 0 && eqIdx+1 < len(rawArg) {
			candidates = append(candidates, strings.TrimSpace(rawArg[eqIdx+1:]))
		}

		for _, tok := range candidates {
			if tok == "" {
				continue
			}
			lower := strings.ToLower(tok)
			if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
				continue
			}
			if strings.HasPrefix(lower, "file://") {
				pathPart := tok[len("file://"):]
				if len(pathPart) >= 3 && pathPart[0] == '/' && pathPart[2] == ':' {
					pathPart = pathPart[1:]
				}
				if _, err := resolveSafePath(realWs, pathPart); err != nil {
					return fmt.Errorf("sandbox denied: file URL %q escapes workspace", tok)
				}
				continue
			}
			// Home directory references
			if tok == "~" || strings.HasPrefix(tok, "~/") || strings.HasPrefix(tok, `~\`) {
				return fmt.Errorf("sandbox denied: home directory path %q is not allowed in debug_trace", tok)
			}
			// Windows drive-letter or UNC paths
			if (len(tok) >= 2 && isASCIIAlpha(tok[0]) && tok[1] == ':') || strings.HasPrefix(tok, `\\`) {
				if _, err := resolveSafePath(realWs, tok); err != nil {
					return fmt.Errorf("sandbox denied: path %q escapes workspace", tok)
				}
				continue
			}
			// POSIX absolute paths (allow short 2-char Windows flags like /c only if they don't exist on disk)
			if strings.HasPrefix(tok, "/") && len(tok) >= 2 {
				if len(tok) == 2 && isASCIIAlpha(tok[1]) {
					if _, statErr := os.Stat(tok); statErr != nil {
						continue
					}
				}
				if _, err := resolveSafePath(realWs, tok); err != nil {
					return fmt.Errorf("sandbox denied: path %q escapes workspace", tok)
				}
				continue
			}
			// Leading backslash root path on Windows (\Windows\...)
			if strings.HasPrefix(tok, `\`) && len(tok) >= 2 {
				if _, err := resolveSafePath(realWs, tok); err != nil {
					return fmt.Errorf("sandbox denied: path %q escapes workspace", tok)
				}
				continue
			}
			// Relative parent traversal
			if tok == ".." || strings.Contains(tok, "../") || strings.Contains(tok, `..\`) || strings.HasSuffix(tok, "/..") || strings.HasSuffix(tok, `\..`) {
				if _, err := resolveSafePath(realWs, tok); err != nil {
					return fmt.Errorf("sandbox denied: traversal path %q escapes workspace", tok)
				}
			}
		}
	}
	return nil
}

// buildScrubbedDebugEnv strips likely host secrets/API keys while preserving runtime env vars.
func buildScrubbedDebugEnv() []string {
	secretSubstrings := []string{
		"API_KEY", "SECRET", "TOKEN", "PASSWORD", "PASSWD",
		"CREDENTIAL", "PRIVATE_KEY", "ACCESS_KEY", "AUTH_KEY",
		"BEARER", "COOKIE", "OPENAI_", "ANTHROPIC_", "GEMINI_",
		"DEEPSEEK_", "OPENROUTER_", "UNJESS_", "AWS_SECRET",
	}
	var env []string
	for _, kv := range os.Environ() {
		eq := strings.IndexByte(kv, '=')
		if eq <= 0 {
			continue
		}
		keyUpper := strings.ToUpper(kv[:eq])
		isSecret := false
		for _, pat := range secretSubstrings {
			if strings.Contains(keyUpper, pat) {
				isSecret = true
				break
			}
		}
		if isSecret {
			continue
		}
		env = append(env, kv)
	}
	return append(env,
		"GOTRACEBACK=all",
		"PYTHONUNBUFFERED=1",
		"PYTHONFAULTHANDLER=1",
	)
}

// DebugTraceCommand runs an allowed, workspace-contained command directly (no shell),
// captures bounded crash traces within a timeout, and extracts source context around in-workspace stack frames.
func DebugTraceCommand(ctx context.Context, wsPath, command string) (string, error) {
	if strings.TrimSpace(wsPath) == "" {
		return "", fmt.Errorf("workspace path cannot be empty")
	}
	cleanWs, err := filepath.Abs(wsPath)
	if err != nil {
		return "", err
	}
	realWs, err := evalSymlinksWithFallback(cleanWs)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(realWs)
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("workspace path is not an accessible directory: %s", wsPath)
	}

	argv, err := parseDebugTraceArgv(command)
	if err != nil {
		return "", err
	}
	resolvedBin, binBase, restArgs, err := resolveDebugTraceExecutable(realWs, argv)
	if err != nil {
		return "", err
	}
	if err := validateDebugTraceArgs(realWs, binBase, restArgs); err != nil {
		return "", err
	}

	execCtx := ctx
	var cancel context.CancelFunc
	if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > defaultDebugTraceTimeout {
		execCtx, cancel = context.WithTimeout(ctx, defaultDebugTraceTimeout)
		defer cancel()
	}

	cmd := exec.CommandContext(execCtx, resolvedBin, restArgs...)
	cmd.Dir = realWs
	cmd.Env = buildScrubbedDebugEnv()
	setHideWindow(cmd)

	rawOutput, cmdErr := runCmdBounded(cmd, maxCommandOutputBytes)

	var sb strings.Builder
	sb.WriteString("=== POST-MORTEM CRASH TRACE & VARIABLE INSPECTOR ===\n")
	sb.WriteString(fmt.Sprintf("Command: %s\n", command))
	sb.WriteString(fmt.Sprintf("Working Directory: %s\n", realWs))

	if execCtx.Err() == context.DeadlineExceeded {
		sb.WriteString(fmt.Sprintf("Execution Status: TIMED OUT (%v)\n\n", cmdErr))
	} else if cmdErr != nil {
		sb.WriteString(fmt.Sprintf("Execution Status: FAILED (%v)\n\n", cmdErr))
	} else {
		sb.WriteString("Execution Status: SUCCESS (exit code 0)\n\n")
	}

	sb.WriteString("--- PROCESS OUTPUT ---\n")
	sb.WriteString(truncateString(rawOutput, 4000))
	sb.WriteString("\n\n")

	// Parse stack frames from stdout/stderr (strictly confined to workspace)
	frames := parseCrashFrames(realWs, rawOutput)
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
	realWs, err := evalSymlinksWithFallback(wsPath)
	if err != nil {
		return nil
	}
	var frames []crashFrame
	seen := make(map[string]bool)
	varAssRegex := regexp.MustCompile(`^[ \t]*([a-zA-Z_][a-zA-Z0-9_]*)\s*[:=]+\s*(.*)`)

	parseMatch := func(filePath string, lineNumStr string, fnName string) {
		if len(frames) >= maxCrashFrames {
			return
		}
		lineNum, err := strconv.Atoi(lineNumStr)
		if err != nil || lineNum < 1 {
			return
		}

		// Strictly confine crash frame file reads to inside realWs (no outside abs paths or symlink escapes).
		absFile, err := resolveSafePath(realWs, filePath)
		if err != nil {
			// If an absolute path pointed outside the workspace, never fall back to basename guessing on it.
			if filepath.IsAbs(filePath) || strings.HasPrefix(filePath, "/") || strings.HasPrefix(filePath, `\`) {
				return
			}
			absFile = ""
		}

		var info os.FileInfo
		if absFile != "" {
			if fi, statErr := os.Stat(absFile); statErr == nil && !fi.IsDir() {
				info = fi
			} else {
				absFile = ""
			}
		}

		if absFile == "" {
			// Try finding file under realWs by relative search (skipping ignored dirs & symlinks).
			base := filepath.Base(filePath)
			found := ""
			_ = filepath.Walk(realWs, func(p string, fi os.FileInfo, walkErr error) error {
				if walkErr != nil || fi == nil {
					return nil
				}
				if fi.IsDir() {
					if isIgnoredDir(fi.Name()) {
						return filepath.SkipDir
					}
					return nil
				}
				if fi.Mode()&os.ModeSymlink != 0 {
					return nil
				}
				if fi.Name() == base {
					if safeP, safeErr := resolveSafePath(realWs, p); safeErr == nil {
						found = safeP
						info = fi
						return filepath.SkipAll
					}
				}
				return nil
			})
			if found == "" {
				return
			}
			absFile = found
		}

		// Final containment & size guard before reading.
		safeFile, err := resolveSafePath(realWs, absFile)
		if err != nil {
			return
		}
		if info == nil {
			info, err = os.Stat(safeFile)
			if err != nil || info.IsDir() {
				return
			}
		}

		rel, err := filepath.Rel(realWs, safeFile)
		if err != nil || !isPathWithin(realWs, safeFile) {
			return
		}
		rel = filepath.ToSlash(rel)

		key := fmt.Sprintf("%s:%d", rel, lineNum)
		if seen[key] {
			return
		}
		seen[key] = true

		f, err := os.Open(safeFile)
		if err != nil {
			return
		}
		data, err := io.ReadAll(io.LimitReader(f, maxCrashFrameFileBytes))
		_ = f.Close()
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
		vStart := lineNum - 10
		if vStart < 1 {
			vStart = 1
		}
		for l := vStart; l <= lineNum; l++ {
			raw := lines[l-1]
			if m := varAssRegex.FindStringSubmatch(raw); len(m) > 2 {
				val := strings.TrimSpace(m[2])
				if len([]rune(val)) > 40 {
					val = truncateRunes(val, 40) + "..."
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
