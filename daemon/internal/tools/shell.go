package tools

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf16"
	"unjess-daemon/internal/frontier"
)

// findGitBash looks for a usable Git Bash binary on Windows.
func findGitBash() string {
	if p, err := exec.LookPath("bash.exe"); err == nil {
		return p
	}
	if p, err := exec.LookPath("bash"); err == nil {
		return p
	}
	candidates := []string{
		`C:\Program Files\Git\bin\bash.exe`,
		`C:\Program Files\Git\usr\bin\bash.exe`,
		`C:\Program Files (x86)\Git\bin\bash.exe`,
		`C:\Program Files (x86)\Git\usr\bin\bash.exe`,
	}
	if localAppData := os.Getenv("LOCALAPPDATA"); localAppData != "" {
		candidates = append(candidates, filepath.Join(localAppData, "Programs", "Git", "bin", "bash.exe"))
	}
	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			return c
		}
	}
	return ""
}

// encodePowerShell encodes a PowerShell scriptblock as Base64 UTF-16LE for -EncodedCommand.
func encodePowerShell(script string) string {
	utf16Runes := utf16.Encode([]rune(script))
	buf := make([]byte, len(utf16Runes)*2)
	for i, r := range utf16Runes {
		buf[i*2] = byte(r)
		buf[i*2+1] = byte(r >> 8)
	}
	return base64.StdEncoding.EncodeToString(buf)
}

// wrapPosixCommandWithStateSentinel wraps a POSIX sh/bash command with an EXIT trap
// that emits the post-command working directory and exported environment while preserving exit status.
func wrapPosixCommandWithStateSentinel(subCmd string) string {
	trapPrefix := `__unjess_exit() { __ec=$?; printf '\n__UNJESS_STATE_PWD__:%s:__END__\n__UNJESS_STATE_ENV_BEGIN__\n' "$(pwd -P 2>/dev/null || pwd)"; export -p 2>/dev/null || true; printf '\n__UNJESS_STATE_ENV_END__\n'; exit $__ec; }; trap __unjess_exit EXIT; `
	return trapPrefix + "\n" + subCmd
}

// buildWindowsCommand returns an exec.Cmd configured for Windows execution.
// It auto-detects Git Bash for POSIX shell scripts, and uses PowerShell with
// -EncodedCommand to prevent Windows CLI quote stripping/mangling.
func buildWindowsCommand(ctx context.Context, command string) *exec.Cmd {
	cmdStr := strings.TrimSpace(command)
	if strings.EqualFold(cmdStr, "cd") || strings.EqualFold(cmdStr, "cd.") || strings.EqualFold(cmdStr, "cd .") {
		cmdStr = "Get-Location"
	}

	lower := strings.ToLower(cmdStr)
	gitBash := findGitBash()

	// If Git Bash is available and the command explicitly invokes bash/sh
	if gitBash != "" {
		if strings.HasPrefix(lower, "bash ") || strings.HasPrefix(lower, "sh ") {
			verbLen := 4
			if strings.HasPrefix(lower, "sh ") {
				verbLen = 2
			}
			rest := strings.TrimSpace(cmdStr[verbLen:])
			// Check for combined short flags containing -c (e.g. -c, -lc, -cl, -ec, -ce)
			isLogin := false
			hasCmdFlag := false
			subCmd := ""
			if strings.HasPrefix(rest, "-") {
				spIdx := strings.IndexAny(rest, " \t")
				if spIdx > 1 {
					flagTok := rest[:spIdx]
					if isSimpleShellFlagCluster(flagTok) {
						isLogin = strings.ContainsRune(flagTok, 'l')
						if strings.ContainsRune(flagTok, 'c') {
							hasCmdFlag = true
							subCmd = strings.TrimSpace(rest[spIdx+1:])
						}
					}
				}
			}
			if hasCmdFlag && subCmd != "" {
				subCmd = stripOuterMatchingQuotes(subCmd)
				wrapped := wrapPosixCommandWithStateSentinel(subCmd)
				if isLogin {
					return exec.CommandContext(ctx, gitBash, "-lc", wrapped)
				}
				return exec.CommandContext(ctx, gitBash, "-c", wrapped)
			}
			// Non -c invocation (e.g. `bash script.sh arg1` or `bash -e script.sh`): run verbatim under sentinel trap.
			return exec.CommandContext(ctx, gitBash, "-c", wrapPosixCommandWithStateSentinel(cmdStr))
		}
	}

	// PowerShell execution: Use -EncodedCommand so that internal quotes (single, double, escaped)
	// arrive 100% intact without PowerShell 5.1 / Windows CommandLineToArgvW stripping them.
	// Also snapshot initial env and emit post-command PWD + env delta sentinel while preserving exit code.
	utf8Prefix := "$ProgressPreference = 'SilentlyContinue'; [Console]::InputEncoding = [Console]::OutputEncoding = $OutputEncoding = [System.Text.UTF8Encoding]::new($false); $PSDefaultParameterValues['*:Encoding'] = 'utf8'; " +
		"$__u_env0 = @{}; foreach ($__e in (Get-ChildItem env:)) { $__u_env0[$__e.Name] = $__e.Value }; $global:LASTEXITCODE = $null;\n"
	stateSuffix := "\n$__u_ok = $?; $__u_ec = $LASTEXITCODE; " +
		"[Console]::Out.WriteLine(\"\"); " +
		"[Console]::Out.WriteLine(\"__UNJESS_STATE_PWD__:\" + (Get-Location).Path + \":__END__\"); " +
		"[Console]::Out.WriteLine(\"__UNJESS_STATE_ENV_BEGIN__\"); " +
		"foreach ($__e in (Get-ChildItem env:)) { if (-not $__u_env0.ContainsKey($__e.Name) -or $__u_env0[$__e.Name] -ne $__e.Value) { [Console]::Out.WriteLine($__e.Name + \"=\" + $__e.Value) } }; " +
		"foreach ($__k in $__u_env0.Keys) { if (-not (Test-Path (\"env:\" + $__k))) { [Console]::Out.WriteLine(\"__UNJESS_UNSET__=\" + $__k) } }; " +
		"[Console]::Out.WriteLine(\"__UNJESS_STATE_ENV_END__\"); " +
		"if (-not $__u_ok) { if ($null -ne $__u_ec -and $__u_ec -ne 0) { exit $__u_ec } else { exit 1 } } elseif ($null -ne $__u_ec -and $__u_ec -ne 0) { exit $__u_ec }"
	fullScript := utf8Prefix + cmdStr + stateSuffix
	encoded := encodePowerShell(fullScript)

	psExe := "powershell.exe"
	if p, err := exec.LookPath("pwsh.exe"); err == nil {
		psExe = p
	} else if p, err := exec.LookPath("pwsh"); err == nil {
		psExe = p
	}

	return exec.CommandContext(ctx, psExe, "-NoProfile", "-NonInteractive", "-EncodedCommand", encoded)
}

var ignoredShellEnvVars = map[string]bool{
	"_":                           true,
	"PWD":                         true,
	"OLDPWD":                      true,
	"SHLVL":                       true,
	"RANDOM":                      true,
	"SECONDS":                     true,
	"LINENO":                      true,
	"EPOCHSECONDS":                true,
	"EPOCHREALTIME":               true,
	"BASH_EXECUTION_STRING":       true,
	"PSExecutionPolicyPreference": true,
	"LASTEXITCODE":                true,
}

func (t *ToolExecutor) buildCommandEnv() ([]string, map[string]string) {
	baseSlice := os.Environ()
	baseline := make(map[string]string, len(baseSlice)+4)
	merged := make(map[string]string, len(baseSlice)+8)
	keyCase := make(map[string]string, len(baseSlice)+8)

	normKey := func(k string) string {
		if runtime.GOOS == "windows" {
			return strings.ToUpper(k)
		}
		return k
	}

	for _, kv := range baseSlice {
		idx := strings.IndexByte(kv, '=')
		if idx <= 0 {
			continue
		}
		k := kv[:idx]
		v := kv[idx+1:]
		nk := normKey(k)
		baseline[nk] = v
		merged[nk] = v
		keyCase[nk] = k
	}

	for _, defKV := range [][2]string{{"CI", "true"}, {"FORCE_COLOR", "0"}} {
		nk := normKey(defKV[0])
		baseline[nk] = defKV[1]
		merged[nk] = defKV[1]
		if _, ok := keyCase[nk]; !ok {
			keyCase[nk] = defKV[0]
		}
	}

	if t != nil {
		t.mu.Lock()
		for k, v := range t.SessionEnv {
			nk := normKey(k)
			merged[nk] = v
			keyCase[nk] = k
		}
		t.mu.Unlock()
	}

	envOut := make([]string, 0, len(merged))
	for nk, v := range merged {
		origK := keyCase[nk]
		if origK == "" {
			origK = nk
		}
		envOut = append(envOut, origK+"="+v)
	}
	return envOut, baseline
}

func parsePosixExportOrEnvLine(line string) (string, string, bool) {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return "", "", false
	}
	if strings.HasPrefix(trimmed, "declare -x ") {
		trimmed = strings.TrimSpace(strings.TrimPrefix(trimmed, "declare -x "))
	} else if strings.HasPrefix(trimmed, "export ") {
		trimmed = strings.TrimSpace(strings.TrimPrefix(trimmed, "export "))
	}
	eqIdx := strings.IndexByte(trimmed, '=')
	if eqIdx <= 0 {
		return "", "", false
	}
	key := strings.TrimSpace(trimmed[:eqIdx])
	val := trimmed[eqIdx+1:]
	if len(val) >= 2 {
		if (val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'') {
			q := val[0]
			val = val[1 : len(val)-1]
			if q == '"' {
				val = strings.ReplaceAll(val, `\"`, `"`)
				val = strings.ReplaceAll(val, `\\`, `\`)
				val = strings.ReplaceAll(val, `\$`, `$`)
			}
		}
	}
	return key, val, true
}

func normalizeMsysPathOnWindows(p string) string {
	if runtime.GOOS != "windows" {
		return p
	}
	// Convert Git Bash /c/Users/... to C:\Users\...
	if len(p) >= 3 && p[0] == '/' && ((p[1] >= 'a' && p[1] <= 'z') || (p[1] >= 'A' && p[1] <= 'Z')) && p[2] == '/' {
		drive := strings.ToUpper(string(p[1]))
		return filepath.Clean(drive + `:\` + filepath.FromSlash(p[3:]))
	}
	return filepath.Clean(p)
}

func (t *ToolExecutor) extractAndStripShellState(rawOutput string, baselineEnv map[string]string, explicitCwd bool, initialWorkDir string) string {
	const pwdStartTag = "__UNJESS_STATE_PWD__:"
	const pwdEndTag = ":__END__"
	const envBeginTag = "__UNJESS_STATE_ENV_BEGIN__"
	const envEndTag = "__UNJESS_STATE_ENV_END__"

	pwdIdx := strings.LastIndex(rawOutput, pwdStartTag)
	if pwdIdx == -1 {
		return rawOutput
	}

	rem := rawOutput[pwdIdx+len(pwdStartTag):]
	pwdEndIdx := strings.Index(rem, pwdEndTag)
	if pwdEndIdx == -1 {
		return rawOutput
	}
	capturedPwd := strings.TrimSpace(rem[:pwdEndIdx])

	afterPwd := rem[pwdEndIdx+len(pwdEndTag):]
	envBeginIdx := strings.Index(afterPwd, envBeginTag)
	envEndIdx := strings.Index(afterPwd, envEndTag)

	var envLines []string
	var suffixAfterSentinel string
	if envBeginIdx != -1 && envEndIdx != -1 && envEndIdx > envBeginIdx {
		envBlock := afterPwd[envBeginIdx+len(envBeginTag) : envEndIdx]
		envLines = strings.Split(strings.ReplaceAll(envBlock, "\r\n", "\n"), "\n")
		suffixAfterSentinel = afterPwd[envEndIdx+len(envEndTag):]
		suffixAfterSentinel = strings.TrimPrefix(suffixAfterSentinel, "\r\n")
		suffixAfterSentinel = strings.TrimPrefix(suffixAfterSentinel, "\n")
	} else {
		suffixAfterSentinel = strings.TrimPrefix(afterPwd, "\r\n")
		suffixAfterSentinel = strings.TrimPrefix(suffixAfterSentinel, "\n")
	}

	// Strip the leading newline right before __UNJESS_STATE_PWD__ that our sentinel emitter wrote
	cleanPrefix := rawOutput[:pwdIdx]
	if strings.HasSuffix(cleanPrefix, "\r\n") {
		cleanPrefix = cleanPrefix[:len(cleanPrefix)-2]
	} else if strings.HasSuffix(cleanPrefix, "\n") {
		cleanPrefix = cleanPrefix[:len(cleanPrefix)-1]
	}
	cleanedOutput := cleanPrefix + suffixAfterSentinel

	if t == nil {
		return cleanedOutput
	}

	// 1. Update SessionCwd if valid and within sandbox
	if capturedPwd != "" {
		normPwd := normalizeMsysPathOnWindows(capturedPwd)
		if info, err := os.Stat(normPwd); err == nil && info.IsDir() {
			allowedCwd := checkCommandSandbox(normPwd, t.WorkspacePath) == nil
			if allowedCwd && t.StrictWorkspaceSandbox {
				_, wsErr := ResolveSafePath(t.WorkspacePath, normPwd)
				allowedCwd = wsErr == nil
			}
			if allowedCwd {
				if !explicitCwd || !strings.EqualFold(filepath.Clean(normPwd), filepath.Clean(initialWorkDir)) {
					t.mu.Lock()
					t.SessionCwd = filepath.Clean(normPwd)
					t.mu.Unlock()
				}
			}
		}
	}

	// 2. Update SessionEnv delta
	if len(envLines) > 0 {
		normKey := func(k string) string {
			if runtime.GOOS == "windows" {
				return strings.ToUpper(k)
			}
			return k
		}
		t.mu.Lock()
		if t.SessionEnv == nil {
			t.SessionEnv = make(map[string]string)
		}
		for _, line := range envLines {
			k, v, ok := parsePosixExportOrEnvLine(line)
			if !ok || k == "" {
				continue
			}
			if k == "__UNJESS_UNSET__" {
				unsetKey := strings.TrimSpace(v)
				delete(t.SessionEnv, unsetKey)
				if runtime.GOOS == "windows" {
					for existingK := range t.SessionEnv {
						if strings.EqualFold(existingK, unsetKey) {
							delete(t.SessionEnv, existingK)
						}
					}
				}
				continue
			}
			if ignoredShellEnvVars[k] {
				continue
			}
			nk := normKey(k)
			if baseVal, exists := baselineEnv[nk]; exists && baseVal == v {
				continue
			}
			if runtime.GOOS == "windows" {
				for existingK := range t.SessionEnv {
					if strings.EqualFold(existingK, k) && existingK != k {
						delete(t.SessionEnv, existingK)
					}
				}
			}
			t.SessionEnv[k] = v
		}
		t.mu.Unlock()
	}

	return cleanedOutput
}

func isSimpleShellFlagCluster(tok string) bool {
	if len(tok) < 2 || tok[0] != '-' || strings.HasPrefix(tok, "--") {
		return false
	}
	for _, r := range tok[1:] {
		if r < 'a' || r > 'z' {
			return false
		}
	}
	return true
}

func stripOuterMatchingQuotes(s string) string {
	if len(s) < 2 {
		return s
	}
	q := s[0]
	if (q != '"' && q != '\'') || s[len(s)-1] != q {
		return s
	}
	// Ensure the opening quote matches the very last character (not e.g. "a" && "b").
	escaped := false
	for i := 1; i < len(s)-1; i++ {
		ch := s[i]
		if q == '"' && ch == '\\' && !escaped {
			escaped = true
			continue
		}
		if ch == q && !escaped {
			return s
		}
		escaped = false
	}
	return s[1 : len(s)-1]
}

// boundedStreamBuffer caps in-memory command output (head + rolling tail) and spills
// overflow straight to a mode-0600 log file in logsDir so huge outputs cannot OOM unjessd.
type boundedStreamBuffer struct {
	mu           sync.Mutex
	head         []byte
	tail         []byte
	maxHead      int
	maxTail      int
	totalBytes   int64
	command      string
	logsDir      string
	spillFile    *os.File
	spillPath    string
	spillFailed  bool
	truncatedMem bool
}

func newBoundedStreamBuffer(command, logsDir string, maxHead, maxTail int) *boundedStreamBuffer {
	if maxHead <= 0 {
		maxHead = 512 * 1024
	}
	if maxTail <= 0 {
		maxTail = 512 * 1024
	}
	return &boundedStreamBuffer{
		head:    make([]byte, 0, min(maxHead, 8192)),
		maxHead: maxHead,
		maxTail: maxTail,
		command: command,
		logsDir: logsDir,
	}
}

func (b *boundedStreamBuffer) ensureSpillLocked() {
	if b.spillFile != nil || b.spillFailed || b.logsDir == "" {
		return
	}
	if err := os.MkdirAll(b.logsDir, 0700); err != nil {
		b.spillFailed = true
		return
	}
	counter := atomic.AddUint64(&cmdLogCounter, 1)
	logFileName := fmt.Sprintf("cmd_%s_%d.log", time.Now().Format("20060102_150405"), counter)
	fullPath := filepath.Join(b.logsDir, logFileName)
	f, err := os.OpenFile(fullPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		b.spillFailed = true
		return
	}
	header := fmt.Sprintf("# Command: %s\n# Executed at: %s\n# (Streaming overflow log)\n\n",
		b.command, time.Now().Format(time.RFC3339))
	_, _ = f.WriteString(header)
	_, _ = f.Write(b.head)
	_, _ = f.Write(b.tail)
	b.spillFile = f
	b.spillPath = fullPath
}

func (b *boundedStreamBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	origLen := len(p)
	if origLen == 0 {
		return 0, nil
	}
	b.totalBytes += int64(origLen)

	// If already spilling to disk, write the full incoming chunk to disk.
	if b.spillFile != nil {
		_, _ = b.spillFile.Write(p)
	}

	rem := p
	if len(b.head) < b.maxHead {
		take := b.maxHead - len(b.head)
		if take > len(rem) {
			take = len(rem)
		}
		b.head = append(b.head, rem[:take]...)
		rem = rem[take:]
	}
	if len(rem) > 0 {
		if len(b.tail)+len(rem) > b.maxTail {
			b.truncatedMem = true
			if b.spillFile == nil {
				b.ensureSpillLocked()
				if b.spillFile != nil {
					_, _ = b.spillFile.Write(rem)
				}
			}
		}
		if len(rem) >= b.maxTail {
			b.tail = append(b.tail[:0], rem[len(rem)-b.maxTail:]...)
		} else if len(b.tail)+len(rem) > b.maxTail {
			drop := len(b.tail) + len(rem) - b.maxTail
			copy(b.tail, b.tail[drop:])
			b.tail = append(b.tail[:len(b.tail)-drop], rem...)
		} else {
			b.tail = append(b.tail, rem...)
		}
	}
	return origLen, nil
}

func (b *boundedStreamBuffer) Finish() (output string, spillPath string, totalBytes int64, overflowed bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.spillFile != nil {
		_ = b.spillFile.Close()
		b.spillFile = nil
	}
	if !b.truncatedMem {
		combined := make([]byte, 0, len(b.head)+len(b.tail))
		combined = append(combined, b.head...)
		combined = append(combined, b.tail...)
		return string(combined), b.spillPath, b.totalBytes, false
	}
	headStr := strings.ToValidUTF8(string(b.head), "")
	tailStr := strings.ToValidUTF8(string(b.tail), "")
	if b.spillPath != "" {
		return headStr + fmt.Sprintf("\n... [Truncated streaming output (%d bytes total). Full output saved to %s. Use grep or read_file to inspect] ...\n", b.totalBytes, b.spillPath) + tailStr, b.spillPath, b.totalBytes, true
	}
	return headStr + fmt.Sprintf("\n... [Truncated streaming output (%d bytes total)] ...\n", b.totalBytes) + tailStr, "", b.totalBytes, true
}

func (t *ToolExecutor) resolveCommandLogsDir() string {
	if !t.StrictWorkspaceSandbox {
		cand := frontier.GetGlobalLogsDir()
		if err := os.MkdirAll(cand, 0700); err == nil {
			return cand
		}
	}
	logsDir := filepath.Join(t.WorkspacePath, ".unjess", "logs")
	_ = os.MkdirAll(logsDir, 0700)
	return logsDir
}

func (t *ToolExecutor) executeRunCommand(ctx context.Context, args map[string]any) (string, bool) {
	command := getString(args, "command", "cmd")
	if strings.TrimSpace(command) == "" {
		return "Error: command is required", false
	}

	if err := checkCommandSandbox(command, t.WorkspacePath); err != nil {
		return err.Error(), false
	}

	for _, p := range t.ProtectedPaths {
		baseP := filepath.Base(p)
		if strings.Contains(command, p) || (len(baseP) > 3 && strings.Contains(command, baseP)) {
			isMutating := strings.Contains(command, ">") ||
				strings.Contains(command, "rm ") ||
				strings.Contains(command, "sed -i") ||
				strings.Contains(command, "mv ") ||
				strings.Contains(command, "truncate ") ||
				strings.Contains(command, "tee ")
			if isMutating {
				return fmt.Sprintf("PermissionDenied: Command attempts to modify or delete protected file '%s'. Modifying this file is strictly forbidden by task specification.", p), false
			}
		}
	}

	workDir := t.WorkspacePath
	t.mu.Lock()
	if t.SessionCwd != "" {
		if info, errS := os.Stat(t.SessionCwd); errS == nil && info.IsDir() {
			workDir = t.SessionCwd
		}
	}
	t.mu.Unlock()

	explicitCwd := false
	if cwdArg := getString(args, "cwd", "workdir"); strings.TrimSpace(cwdArg) != "" {
		resolved, err := t.resolveReadPath(cwdArg)
		if err != nil {
			return fmt.Sprintf("Error resolving cwd: %v", err), false
		}
		workDir = resolved
		explicitCwd = true
	}
	if t.StrictWorkspaceSandbox {
		if _, wsErr := ResolveSafePath(t.WorkspacePath, workDir); wsErr != nil {
			return fmt.Sprintf("access denied (Strict Workspace Sandbox is enabled): working directory '%s' is outside active workspace '%s'", workDir, t.WorkspacePath), false
		}
		if err := checkStrictCommandSandbox(command, t.WorkspacePath, workDir); err != nil {
			return err.Error(), false
		}
	}

	timeoutSec := t.CommandTimeoutSec
	if argTimeout := getInt(args, "timeout"); argTimeout > 0 {
		timeoutSec = argTimeout
	} else if argTimeoutSec := getInt(args, "timeout_seconds"); argTimeoutSec > 0 {
		timeoutSec = argTimeoutSec
	} else if argTimeoutSec := getInt(args, "timeout_sec"); argTimeoutSec > 0 {
		timeoutSec = argTimeoutSec
	}
	if timeoutSec <= 0 {
		timeoutSec = 120
	} else if timeoutSec > 1800 {
		timeoutSec = 1800
	}

	// Dynamic Asynchronous Background Execution
	if getBool(args, "is_background", "background") {
		return t.executeStartTask(ctx, args)
	}

	cmdEnv, baselineEnv := t.buildCommandEnv()

	cmdCtx, cancel := context.WithTimeout(ctx, time.Duration(timeoutSec)*time.Second)
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = buildWindowsCommand(cmdCtx, command)
	} else {
		shell := "bash"
		if _, err := exec.LookPath("bash"); err != nil {
			shell = "sh"
		}
		effectiveCmd := command
		if os.Geteuid() == 0 {
			_ = os.Chmod("/tmp", 0777|os.ModeSticky)
			// Ensure files/dirs created in /tmp by root are accessible to privilege-dropped workers (nobody/worker)
			effectiveCmd = "umask 0000; " + effectiveCmd
			if getBool(args, "as_worker", "drop_privileges") {
				effectiveCmd = fmt.Sprintf(`if id -u worker >/dev/null 2>&1; then su -s /bin/sh worker -c %s; elif id -u nobody >/dev/null 2>&1; then su -s /bin/sh nobody -c %s; else %s; fi`,
					shellQuoteSingle(command), shellQuoteSingle(command), command)
			}
		}
		cmd = exec.CommandContext(cmdCtx, shell, "-c", wrapPosixCommandWithStateSentinel(effectiveCmd))
	}

	cmd.Dir = workDir
	setHideWindow(cmd)
	cmd.WaitDelay = 1500 * time.Millisecond
	cmd.Cancel = func() error {
		if cmd.Process == nil {
			return nil
		}
		if runtime.GOOS == "windows" {
			_ = exec.Command("taskkill", "/F", "/T", "/PID", strconv.Itoa(cmd.Process.Pid)).Run()
		}
		return cmd.Process.Kill()
	}
	cmd.Env = cmdEnv

	// Bounded streaming output buffer prevents OOM on massive stdout/stderr (no unsafe auto-retry!).
	streamBuf := newBoundedStreamBuffer(command, t.resolveCommandLogsDir(), 512*1024, 512*1024)
	cmd.Stdout = streamBuf
	cmd.Stderr = streamBuf

	err := cmd.Run()
	timedOut := cmdCtx.Err() == context.DeadlineExceeded
	cancel()

	rawOut, spillPath, _, overflowed := streamBuf.Finish()
	output := t.extractAndStripShellState(rawOut, baselineEnv, explicitCwd, workDir)

	if timedOut {
		t.ResetShellSession()
	}

	// Context Truncation & Disk Log Caching (reuses overflow spill log when output exceeded RAM cap)
	output = t.truncateAndCacheOutputWithLog(command, output, spillPath, overflowed)

	if timedOut {
		return fmt.Sprintf("Error: command timed out after %d seconds (shell session state reset to workspace root).\nOutput:\n%s", timeoutSec, output), false
	}

	if err != nil {
		hint := analyzeSyntaxErrorAndLearn(command, output)
		if hint != "" {
			if len(output) > 0 {
				output += "\n\n" + hint
			} else {
				output = hint
			}
		}
		if len(strings.TrimSpace(output)) > 0 {
			return output, false
		}
		return fmt.Sprintf("Error executing command: %v", err), false
	}

	if strings.TrimSpace(output) == "" {
		return "(Command finished with zero output)", true
	}

	return output, true
}

var cmdLogCounter uint64

func shellQuoteSingle(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// errorLineMarkers defines tokens indicative of critical errors, panics, or stack traces in terminal logs.
var errorLineMarkers = []string{
	"FAILED",
	"FAIL:",
	"[FAIL]",
	"Error:",
	"ERROR:",
	"AssertionError",
	"Traceback (most recent call last):",
	"panic:",
	"fatal error:",
	"SyntaxError",
	"TypeError",
	"ValueError",
	"NameError",
	"AttributeError",
	"NullPointerException",
	"undefined reference",
	"Segmentation fault",
	"BUILD FAILED",
	"Compilation error",
	"error[E",
	"Exception in thread",
	"ModuleNotFoundError",
	"ImportError",
	"undefined symbol",
	"privilege-dropped",
	"Relative MSE",
	"Expected:",
	"Received:",
}

func (t *ToolExecutor) truncateAndCacheOutput(command, output string) string {
	return t.truncateAndCacheOutputWithLog(command, output, "", false)
}

func (t *ToolExecutor) truncateAndCacheOutputWithLog(command, output, existingLogPath string, alreadyOverflowed bool) string {
	if output == "" {
		return output
	}

	lines := strings.Split(output, "\n")
	const maxLinesThreshold = 300
	const maxBytesThreshold = 30000

	// If within budget and did not already spill to disk, return raw output directly (300 lines / 30 KB)
	if !alreadyOverflowed && len(lines) <= maxLinesThreshold && len(output) <= maxBytesThreshold {
		return output
	}

	relLogPath := existingLogPath
	if relLogPath == "" {
		logsDir := t.resolveCommandLogsDir()
		counter := atomic.AddUint64(&cmdLogCounter, 1)
		timestamp := time.Now().Format("20060102_150405")
		logFileName := fmt.Sprintf("cmd_%s_%d.log", timestamp, counter)
		fullLogPath := filepath.Join(logsDir, logFileName)

		header := fmt.Sprintf("# Command: %s\n# Executed at: %s\n# Output lines: %d, bytes: %d\n\n",
			command, time.Now().Format(time.RFC3339), len(lines), len(output))
		_ = os.WriteFile(fullLogPath, []byte(header+output), 0600)
		// Always emit the exact absolute path so models never join a relative log path onto a skill directory.
		relLogPath = fullLogPath
	}

	// Line-based head (80 lines) + pointer banner + tail (100 lines)
	if len(lines) > 180 {
		headCount := 80
		tailCount := 100
		if len(lines) < headCount+tailCount {
			headCount = len(lines) / 2
			tailCount = len(lines) - headCount
		}

		headLines := lines[:headCount]
		tailLines := lines[len(lines)-tailCount:]

		// Error-Aware Truncation (Claude Code Parity Standard):
		// Inspect omitted middle lines to detect if test failures, panics, or tracebacks are hidden.
		middleStart := headCount
		middleEnd := len(lines) - tailCount
		firstErrIdx := -1

		for idx := middleStart; idx < middleEnd; idx++ {
			lineUpper := strings.ToUpper(lines[idx])
			for _, m := range errorLineMarkers {
				if strings.Contains(lines[idx], m) || strings.Contains(lineUpper, strings.ToUpper(m)) {
					firstErrIdx = idx
					break
				}
			}
			if firstErrIdx != -1 {
				break
			}
		}

		// If an error is detected in the middle slice, extract an error context block
		if firstErrIdx != -1 {
			errContextStart := firstErrIdx - 5
			if errContextStart < middleStart {
				errContextStart = middleStart
			}
			errContextEnd := firstErrIdx + 40
			if errContextEnd > middleEnd {
				errContextEnd = middleEnd
			}

			omittedBefore := errContextStart - middleStart
			omittedAfter := middleEnd - errContextEnd

			var b strings.Builder
			b.WriteString(strings.Join(headLines, "\n"))
			if omittedBefore > 0 {
				b.WriteString(fmt.Sprintf("\n\n... [Truncated %d lines before error] ...\n", omittedBefore))
			} else {
				b.WriteString("\n")
			}
			b.WriteString(fmt.Sprintf("--- [Error Context Detected: Lines %d-%d] ---\n", errContextStart+1, errContextEnd))
			b.WriteString(strings.Join(lines[errContextStart:errContextEnd], "\n"))
			if omittedAfter > 0 {
				b.WriteString(fmt.Sprintf("\n... [Truncated %d lines after error. Full output saved to %s. Use grep or read_file to inspect] ...\n\n", omittedAfter, relLogPath))
			} else {
				b.WriteString("\n")
			}
			b.WriteString(strings.Join(tailLines, "\n"))
			res := b.String()
			if len(res) <= maxBytesThreshold {
				return res
			}
			// Fall through to byte-based cap if individual lines were huge (e.g. minified/base64)
			output = res
		} else {
			omittedCount := len(lines) - (headCount + tailCount)
			banner := fmt.Sprintf("\n... [Truncated %d lines. Full output saved to %s. Use grep or read_file to inspect] ...\n",
				omittedCount, relLogPath)
			res := strings.Join(headLines, "\n") + banner + strings.Join(tailLines, "\n")
			if len(res) <= maxBytesThreshold {
				return res
			}
			// Fall through to byte-based cap if individual lines were huge
			output = res
		}
	}

	// Byte-based / rune-safe fallback for few massive lines
	const headRunes = 10000
	const tailRunes = 15000
	allRunes := []rune(output)
	if len(allRunes) > headRunes+tailRunes {
		headPart := string(allRunes[:headRunes])
		tailPart := string(allRunes[len(allRunes)-tailRunes:])
		omittedRunes := len(allRunes) - (headRunes + tailRunes)
		banner := fmt.Sprintf("\n... [Truncated %d characters. Full output saved to %s. Use grep or read_file to inspect] ...\n",
			omittedRunes, relLogPath)
		return headPart + banner + tailPart
	}

	return output
}

func (t *ToolExecutor) executeStartTask(ctx context.Context, args map[string]any) (string, bool) {
	command := getString(args, "command", "cmd")
	if strings.TrimSpace(command) == "" {
		return "Error: command is required", false
	}
	cwd := getString(args, "cwd", "workdir")
	task, err := GetGlobalTaskManager().StartBackgroundTaskWithOptions(ctx, t.WorkspacePath, command, cwd, t.StrictWorkspaceSandbox)
	if err != nil {
		return fmt.Sprintf("Error starting background task: %v", err), false
	}
	relLog := task.LogPath
	if rel, errR := filepath.Rel(t.WorkspacePath, task.LogPath); errR == nil && !strings.HasPrefix(rel, "..") {
		relLog = filepath.ToSlash(rel)
	}
	return fmt.Sprintf("Started background task '%s' (PID %d).\nCommand: %s\nStreaming output to: %s\nUse poll_task with task_id '%s' to check status and logs.",
		task.ID, task.PID, task.Command, relLog, task.ID), true
}

func (t *ToolExecutor) executePollTask(args map[string]any) (string, bool) {
	taskID := getString(args, "task_id", "id")
	if strings.TrimSpace(taskID) == "" {
		return "Error: task_id is required", false
	}
	res, err := GetGlobalTaskManager().PollTask(taskID)
	if err != nil {
		return err.Error(), false
	}
	data, _ := json.MarshalIndent(res, "", "  ")
	return string(data), true
}

func (t *ToolExecutor) executeCancelTask(args map[string]any) (string, bool) {
	taskID := getString(args, "task_id", "id")
	if strings.TrimSpace(taskID) == "" {
		return "Error: task_id is required", false
	}
	res, err := GetGlobalTaskManager().CancelTask(taskID)
	if err != nil {
		return err.Error(), false
	}
	return res, true
}
