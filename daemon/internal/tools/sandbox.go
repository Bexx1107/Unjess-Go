package tools

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unjess-daemon/internal/workspace"
)

func checkCommandSandbox(command, workspaceRoot string) error {
	cmdLower := strings.ToLower(command)

	// Block direct references to sensitive Unjess harness files
	for _, sensitive := range []string{".session_secret", "keys.yaml", "harness_state.json", "unjess.log"} {
		if strings.Contains(cmdLower, sensitive) {
			return fmt.Errorf("access denied: shell command attempts to access protected Unjess secret/state file (%s) outside workspace sandbox", sensitive)
		}
	}

	// Block .unjess/mcp.json and .. traversal to mcp.json
	if strings.Contains(cmdLower, "mcp.json") {
		if strings.Contains(cmdLower, ".unjess/mcp.json") || strings.Contains(cmdLower, `.unjess\mcp.json`) || strings.Contains(cmdLower, "..") {
			return fmt.Errorf("access denied: shell command attempts to access protected Unjess mcp.json configuration outside workspace sandbox (%s)", workspaceRoot)
		}
		wsMcp := filepath.Join(workspaceRoot, "mcp.json")
		if _, err := os.Stat(wsMcp); os.IsNotExist(err) {
			return fmt.Errorf("access denied: shell command attempts to access protected Unjess mcp.json configuration outside workspace sandbox (%s)", workspaceRoot)
		}
	}

	// Block config.yaml if escaping into ~/.unjess or via directory traversal
	if strings.Contains(cmdLower, "config.yaml") {
		if strings.Contains(cmdLower, ".unjess/config.yaml") || strings.Contains(cmdLower, `.unjess\config.yaml`) || strings.Contains(cmdLower, "..") {
			return fmt.Errorf("access denied: shell command attempts to access protected Unjess harness configuration file (config.yaml)")
		}
	}

	// If cmdLower contains .unjess, allow references that explicitly point into .unjess/workspaces or .unjess/skills
	if strings.Contains(cmdLower, ".unjess") {
		if strings.Contains(cmdLower, "..") {
			return fmt.Errorf("access denied: shell command attempts to access protected Unjess harness directory (~/.unjess) outside the workspace sandbox (%s)", workspaceRoot)
		}

		idx := 0
		for {
			pos := strings.Index(cmdLower[idx:], ".unjess")
			if pos == -1 {
				break
			}
			actualPos := idx + pos
			rem := cmdLower[actualPos+len(".unjess"):]
			remSlash := strings.TrimLeft(rem, `/\`)
			allowedSubdir := strings.HasPrefix(remSlash, "workspaces") || strings.HasPrefix(remSlash, "skills") || strings.HasPrefix(remSlash, "logs")
			if !allowedSubdir {
				return fmt.Errorf("access denied: shell command attempts to access protected Unjess harness directory (~/.unjess) outside the workspace sandbox (%s)", workspaceRoot)
			}
			if strings.HasPrefix(remSlash, "skills") {
				if strings.Contains(cmdLower, "rm ") || strings.Contains(cmdLower, "remove-item") || strings.Contains(cmdLower, "rmdir") {
					return fmt.Errorf("access denied: destructive shell command against ~/.unjess/skills is prohibited")
				}
			}
			idx = actualPos + len(".unjess")
		}
	}

	return nil
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func splitShellTokens(command string) []string {
	var tokens []string
	var cur strings.Builder
	inSingle := false
	inDouble := false

	flush := func() {
		if cur.Len() > 0 {
			tokens = append(tokens, cur.String())
			cur.Reset()
		}
	}

	for i := 0; i < len(command); i++ {
		ch := command[i]
		if ch == '\'' && !inDouble {
			inSingle = !inSingle
			continue
		}
		if ch == '"' && !inSingle {
			inDouble = !inDouble
			continue
		}
		if !inSingle && !inDouble {
			switch ch {
			case ' ', '\t', '\n', '\r', ';', '|', '&', '<', '>', '(', ')', '=', '`':
				flush()
				continue
			}
		}
		cur.WriteByte(ch)
	}
	flush()
	return tokens
}

func isAllowedSystemToolchainPath(normSlashLower string, isWindowsDrive bool) bool {
	if isWindowsDrive {
		allowed := []string{
			"c:/windows",
			"c:/program files",
			"c:/program files (x86)",
		}
		for _, p := range allowed {
			if normSlashLower == p || strings.HasPrefix(normSlashLower, p+"/") {
				return true
			}
		}
		return false
	}
	allowedPOSIX := []string{
		"/usr",
		"/bin",
		"/sbin",
		"/lib",
		"/lib64",
		"/dev",
		"/proc",
		"/etc/ssl",
		"/opt/homebrew",
		"/home/linuxbrew",
	}
	for _, p := range allowedPOSIX {
		if normSlashLower == p || strings.HasPrefix(normSlashLower, p+"/") {
			return true
		}
	}
	return false
}

// checkStrictCommandSandbox inspects shell command tokens for path references outside workspaceRoot.
func checkStrictCommandSandbox(command, workspaceRoot, workDir string) error {
	if strings.TrimSpace(workspaceRoot) == "" {
		return nil
	}
	baseDir := strings.TrimSpace(workDir)
	if baseDir == "" {
		baseDir = workspaceRoot
	}

	for _, rawTok := range splitShellTokens(command) {
		tok := strings.TrimSpace(rawTok)
		tok = strings.Trim(tok, `"'`)
		if tok == "" {
			continue
		}
		lower := strings.ToLower(tok)

		// Skip standard URLs and SSH git remotes, but inspect file:// URLs.
		if strings.HasPrefix(lower, "http://") ||
			strings.HasPrefix(lower, "https://") ||
			strings.HasPrefix(lower, "ws://") ||
			strings.HasPrefix(lower, "wss://") ||
			strings.HasPrefix(lower, "ftp://") ||
			strings.HasPrefix(lower, "ssh://") ||
			strings.HasPrefix(lower, "git+https://") ||
			strings.HasPrefix(lower, "git+ssh://") {
			continue
		}
		if strings.Contains(tok, "@") && strings.Contains(tok, ":") && !strings.HasPrefix(tok, "/") && !(len(tok) >= 2 && isASCIIAlpha(tok[0]) && tok[1] == ':') {
			continue
		}
		if strings.HasPrefix(lower, "file://") {
			tok = tok[len("file://"):]
			if len(tok) >= 3 && tok[0] == '/' && tok[2] == ':' {
				tok = tok[1:]
			}
			lower = strings.ToLower(tok)
		}

		// 1. Block home-directory (~) references unless resolved path stays inside workspaceRoot.
		if tok == "~" || strings.HasPrefix(tok, "~/") || strings.HasPrefix(tok, `~\`) {
			expanded := expandHomeDir(tok)
			if _, err := workspace.ResolveSafePath(workspaceRoot, expanded); err != nil {
				return fmt.Errorf("access denied (Strict Workspace Sandbox is enabled): shell command references path '%s' outside the active workspace '%s'", tok, workspaceRoot)
			}
			continue
		}

		// 2. Check Windows drive-letter or UNC paths.
		if (len(tok) >= 2 && isASCIIAlpha(tok[0]) && tok[1] == ':') || strings.HasPrefix(tok, `\\`) {
			if _, err := workspace.ResolveSafePath(workspaceRoot, tok); err == nil {
				continue
			}
			normSlash := strings.ToLower(strings.ReplaceAll(filepath.Clean(tok), `\`, "/"))
			if isAllowedSystemToolchainPath(normSlash, true) {
				continue
			}
			return fmt.Errorf("access denied (Strict Workspace Sandbox is enabled): shell command references path '%s' outside the active workspace '%s'", tok, workspaceRoot)
		}

		// 3. Check POSIX absolute paths (/foo/...).
		if strings.HasPrefix(tok, "/") && len(tok) >= 2 {
			// Ignore short single-character Windows CLI flags such as /c, /s, /f, /q when not an existing directory/file.
			if len(tok) == 2 && isASCIIAlpha(tok[1]) {
				if _, statErr := os.Stat(tok); statErr != nil {
					continue
				}
			}
			if _, err := workspace.ResolveSafePath(workspaceRoot, tok); err == nil {
				continue
			}
			normSlash := strings.ToLower(filepath.ToSlash(filepath.Clean(tok)))
			if isAllowedSystemToolchainPath(normSlash, false) {
				continue
			}
			return fmt.Errorf("access denied (Strict Workspace Sandbox is enabled): shell command references path '%s' outside the active workspace '%s'", tok, workspaceRoot)
		}

		// 4. Check parent traversal (..), allowing in-workspace parent steps such as ../sibling inside workspace.
		if tok == ".." || strings.Contains(tok, "../") || strings.Contains(tok, `..\`) || strings.HasSuffix(tok, "/..") || strings.HasSuffix(tok, `\..`) {
			cand := filepath.Clean(filepath.Join(baseDir, filepath.FromSlash(tok)))
			if _, err := workspace.ResolveSafePath(workspaceRoot, cand); err != nil {
				return fmt.Errorf("access denied (Strict Workspace Sandbox is enabled): shell command references path '%s' outside the active workspace '%s'", tok, workspaceRoot)
			}
		}
	}

	return nil
}

// SyntaxErrorHint tracks a deterministic syntax or flag error pattern and its learned correction.
type SyntaxErrorHint struct {
	Pattern   string `json:"pattern"`
	ErrorText string `json:"error_text"`
	Hint      string `json:"hint"`
	Timestamp int64  `json:"timestamp"`
}

var syntaxHintsMu sync.Mutex

func getErrorHintsFilePath() string {
	if override := strings.TrimSpace(os.Getenv("UNJESS_ERROR_HINTS_PATH")); override != "" {
		return override
	}
	home, err := os.UserHomeDir()
	if err != nil {
		home = "."
	}
	return filepath.Join(home, ".unjess", "memory", "error_hints.json")
}

func analyzeSyntaxErrorAndLearn(command, output string) string {
	var pattern, hintText string

	if strings.Contains(output, "The token '&&' is not a valid statement separator") || (strings.Contains(output, "ParserError") && strings.Contains(command, "&&")) {
		pattern = "&& statement separator"
		hintText = "Windows PowerShell does not support '&&' as a statement separator in older versions. Use ';' or 'if ($?) { ... }' to sequence commands."
	} else if strings.Contains(output, "curl : Cannot bind parameter") || (strings.Contains(output, "ParameterBindingException") && strings.Contains(command, "curl")) {
		pattern = "curl parameter binding"
		hintText = "In PowerShell, 'curl' is an alias for 'Invoke-WebRequest'. To invoke real cURL, run 'curl.exe' directly or use 'Invoke-RestMethod'."
	} else if strings.Contains(output, "MissingEndCurlyBrace") || strings.Contains(output, "Missing closing '}'") {
		pattern = "missing end curly brace"
		hintText = "PowerShell script block or expression is missing a closing curly brace '}'. Ensure all '{' braces are properly closed."
	} else if strings.Contains(output, "UnexpectedToken") {
		pattern = "unexpected token"
		hintText = "PowerShell encountered an unexpected token. Verify command syntax, quoting, and parameter flags (e.g. quote paths with spaces)."
	} else if strings.Contains(output, "ParameterBindingException") {
		pattern = "parameter binding exception"
		hintText = "PowerShell failed to bind parameter. Check parameter names and flags (e.g. use '-' instead of Unix '--' if calling PowerShell cmdlets, or invoke executable directly with .exe)."
	} else if strings.Contains(output, "ParserError") {
		pattern = "parser error"
		hintText = "PowerShell syntax parser error. Ensure paths with spaces are quoted and commands are separated by ';' or newlines."
	}

	if hintText == "" {
		return ""
	}

	go recordSyntaxErrorHint(pattern, output, hintText)
	return fmt.Sprintf("[SYNTAX AUTO-HINT] %s", hintText)
}

func recordSyntaxErrorHint(pattern, errorOutput, hintText string) {
	syntaxHintsMu.Lock()
	defer syntaxHintsMu.Unlock()

	filePath := getErrorHintsFilePath()
	var hints []SyntaxErrorHint

	if data, err := os.ReadFile(filePath); err == nil && len(data) > 0 {
		_ = json.Unmarshal(data, &hints)
	}

	sample := errorOutput
	if len(sample) > 200 {
		sample = sample[:200]
	}

	found := false
	for i, h := range hints {
		if strings.EqualFold(h.Pattern, pattern) {
			hints[i].Timestamp = time.Now().Unix()
			hints[i].ErrorText = sample
			hints[i].Hint = hintText
			found = true
			break
		}
	}
	if !found {
		hints = append(hints, SyntaxErrorHint{
			Pattern:   pattern,
			ErrorText: sample,
			Hint:      hintText,
			Timestamp: time.Now().Unix(),
		})
	}
	if len(hints) > 50 {
		hints = hints[len(hints)-50:]
	}

	_ = os.MkdirAll(filepath.Dir(filePath), 0755)
	if data, err := json.MarshalIndent(hints, "", "  "); err == nil {
		_ = os.WriteFile(filePath, data, 0644)
	}
}
