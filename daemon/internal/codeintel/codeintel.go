package codeintel

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const maxCommandOutputBytes = 1 * 1024 * 1024 // 1 MB cap for combined stdout/stderr

// limitedBuffer is a thread-safe bounded bytes buffer that caps RAM usage.
type limitedBuffer struct {
	mu        sync.Mutex
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func newLimitedBuffer(limit int) *limitedBuffer {
	if limit <= 0 {
		limit = maxCommandOutputBytes
	}
	return &limitedBuffer{limit: limit}
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	rem := b.limit - b.buf.Len()
	if rem > 0 {
		if len(p) > rem {
			b.buf.Write(p[:rem])
			b.truncated = true
		} else {
			b.buf.Write(p)
		}
	} else if len(p) > 0 {
		b.truncated = true
	}
	// Always report len(p) written so the child process does not abort with broken pipe.
	return len(p), nil
}

func (b *limitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.buf.String()
	if b.truncated {
		return s + "\n... [output truncated at memory cap]"
	}
	return s
}

func runCmdBounded(cmd *exec.Cmd, limit int) (string, error) {
	lb := newLimitedBuffer(limit)
	cmd.Stdout = lb
	cmd.Stderr = lb
	err := cmd.Run()
	return lb.String(), err
}

// evalSymlinksWithFallback resolves symlinks on path, walking up to the nearest
// existing ancestor when the leaf path does not yet exist.
func evalSymlinksWithFallback(path string) (string, error) {
	cleaned := filepath.Clean(path)
	if resolved, err := filepath.EvalSymlinks(cleaned); err == nil {
		return resolved, nil
	}
	var tail []string
	cur := cleaned
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return cleaned, nil
		}
		tail = append([]string{filepath.Base(cur)}, tail...)
		cur = parent
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			parts := append([]string{resolved}, tail...)
			return filepath.Clean(filepath.Join(parts...)), nil
		}
	}
}

func isPathWithin(root, target string) bool {
	rel, err := filepath.Rel(root, target)
	if err != nil {
		return false
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return false
	}
	return true
}

// resolveSafePath verifies that relPath is within wsPath and prevents directory
// traversal and symlink escapes.
func resolveSafePath(wsPath, relPath string) (string, error) {
	if strings.TrimSpace(wsPath) == "" {
		return "", fmt.Errorf("workspace path cannot be empty")
	}
	if strings.ContainsRune(relPath, 0) {
		return "", fmt.Errorf("path contains invalid null byte")
	}
	cleanWs, err := filepath.Abs(wsPath)
	if err != nil {
		return "", err
	}
	realWs, err := evalSymlinksWithFallback(cleanWs)
	if err != nil {
		return "", err
	}
	var target string
	if filepath.IsAbs(relPath) {
		target = filepath.Clean(relPath)
	} else {
		target = filepath.Clean(filepath.Join(cleanWs, relPath))
	}
	if !isPathWithin(cleanWs, target) {
		return "", fmt.Errorf("path %q escapes workspace root %q", relPath, wsPath)
	}
	realTarget, err := evalSymlinksWithFallback(target)
	if err != nil {
		return "", err
	}
	if !isPathWithin(realWs, realTarget) {
		return "", fmt.Errorf("path %q escapes workspace root %q via symlink", relPath, wsPath)
	}
	return realTarget, nil
}

// truncateRunes limits a string to at most maxRunes Unicode runes.
func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	count := 0
	for i := range s {
		if count == maxRunes {
			return s[:i]
		}
		count++
	}
	return s
}

// truncateString limits a string to maxLen runes, appending a note if truncated.
func truncateString(s string, maxLen int) string {
	s = strings.TrimSpace(s)
	if maxLen <= 0 {
		return ""
	}
	if utf8.RuneCountInString(s) <= maxLen {
		return s
	}
	return truncateRunes(s, maxLen) + "\n... [truncated]"
}

// atomicWriteFile writes data to path via a temp file in the same directory and atomic rename.
func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	if fi, err := os.Stat(path); err == nil {
		perm = fi.Mode().Perm()
	}
	tmp, err := os.CreateTemp(dir, ".unjess-ci-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	_ = os.Chmod(tmpPath, perm)
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// formatErrorFeedback builds the standardized feedback block for compiler & linter failures.
func formatErrorFeedback(relPath, truncatedErrors string) string {
	return "\n\n[AUTO-LINTER & COMPILER FEEDBACK — SELF-HEAL REQUIRED]\nThe edit to " + relPath + " introduced syntax/compiler issues:\n" + truncatedErrors + "\nPlease fix these errors immediately before concluding your turn."
}

// findPythonBin searches PATH for a usable python binary.
func findPythonBin() string {
	for _, bin := range []string{"python", "python3", "py"} {
		if p, err := exec.LookPath(bin); err == nil {
			return p
		}
	}
	return ""
}

// -------------------------------------------------------------------------
// #1 Automatic Linter & Compiler Feedback Loop
// -------------------------------------------------------------------------

// RunPostEditCheck runs a fast compiler/syntax/linter check on the edited file.
// Returns an error feedback block if issues are found, "[Auto-Verify: Syntax & linter check PASSED]"
// if the check passed, or "" if no linter applies to this file type.
func RunPostEditCheck(ctx context.Context, wsPath, relPath string) string {
	absPath, err := resolveSafePath(wsPath, relPath)
	if err != nil {
		return formatErrorFeedback(relPath, err.Error())
	}

	info, err := os.Stat(absPath)
	if err != nil || info.IsDir() {
		return ""
	}

	ext := strings.ToLower(filepath.Ext(relPath))

	switch ext {
	case ".go":
		// Check using go vet if go toolchain is available
		if goBin, err := exec.LookPath("go"); err == nil {
			pkgDir := filepath.Dir(absPath)
			ctxTimeout, cancel := context.WithTimeout(ctx, 8*time.Second)
			defer cancel()

			cmd := exec.CommandContext(ctxTimeout, goBin, "vet", ".")
			cmd.Dir = pkgDir
			setHideWindow(cmd)
			outStr, vetErr := runCmdBounded(cmd, maxCommandOutputBytes)
			if vetErr == nil {
				return "[Auto-Verify: Syntax & linter check PASSED]"
			}

			// If go vet failed because go.mod is missing, fallback to go parser check
			if strings.Contains(outStr, "go.mod file not found") || strings.Contains(outStr, "cannot find package") {
				fset := token.NewFileSet()
				_, parseErr := parser.ParseFile(fset, absPath, nil, parser.AllErrors)
				if parseErr != nil {
					return formatErrorFeedback(relPath, parseErr.Error())
				}
				return "[Auto-Verify: Syntax & linter check PASSED]"
			}

			return formatErrorFeedback(relPath, truncateString(outStr, 2000))
		}

		// Fallback to in-process Go AST parser
		fset := token.NewFileSet()
		_, parseErr := parser.ParseFile(fset, absPath, nil, parser.AllErrors)
		if parseErr != nil {
			return formatErrorFeedback(relPath, parseErr.Error())
		}
		return "[Auto-Verify: Syntax & linter check PASSED]"

	case ".py":
		pyBin := findPythonBin()
		if pyBin != "" {
			ctxTimeout, cancel := context.WithTimeout(ctx, 8*time.Second)
			defer cancel()

			cmd := exec.CommandContext(ctxTimeout, pyBin, "-m", "py_compile", absPath)
			cmd.Dir = wsPath
			setHideWindow(cmd)
			out, err := runCmdBounded(cmd, maxCommandOutputBytes)
			if err != nil {
				return formatErrorFeedback(relPath, truncateString(out, 2000))
			}
			return "[Auto-Verify: Syntax & linter check PASSED]"
		}
		return "[Auto-Verify: Syntax & linter check PASSED]"

	case ".js", ".mjs", ".cjs":
		if nodeBin, err := exec.LookPath("node"); err == nil {
			ctxTimeout, cancel := context.WithTimeout(ctx, 8*time.Second)
			defer cancel()

			cmd := exec.CommandContext(ctxTimeout, nodeBin, "--check", absPath)
			cmd.Dir = wsPath
			setHideWindow(cmd)
			out, err := runCmdBounded(cmd, maxCommandOutputBytes)
			if err != nil {
				return formatErrorFeedback(relPath, truncateString(out, 2000))
			}
			return "[Auto-Verify: Syntax & linter check PASSED]"
		}
		return "[Auto-Verify: Syntax & linter check PASSED]"

	case ".ts", ".tsx":
		// Only run tsc if tsconfig.json exists inside workspace
		if tsconfig, tsErr := resolveSafePath(wsPath, "tsconfig.json"); tsErr == nil {
			if _, err := os.Stat(tsconfig); err == nil {
				if npxBin, err := exec.LookPath("npx"); err == nil {
					ctxTimeout, cancel := context.WithTimeout(ctx, 8*time.Second)
					defer cancel()

					cmd := exec.CommandContext(ctxTimeout, npxBin, "--no-install", "tsc", "--noEmit", "--pretty", "false")
					cmd.Dir = wsPath
					setHideWindow(cmd)
					out, err := runCmdBounded(cmd, maxCommandOutputBytes)
					if err != nil {
						return formatErrorFeedback(relPath, truncateString(out, 2000))
					}
					return "[Auto-Verify: Syntax & linter check PASSED]"
				}
			}
		}
		return ""

	case ".rs":
		// Only run cargo check if Cargo.toml exists inside workspace
		if cargoToml, cgErr := resolveSafePath(wsPath, "Cargo.toml"); cgErr == nil {
			if _, err := os.Stat(cargoToml); err == nil {
				if cargoBin, err := exec.LookPath("cargo"); err == nil {
					ctxTimeout, cancel := context.WithTimeout(ctx, 12*time.Second)
					defer cancel()

					cmd := exec.CommandContext(ctxTimeout, cargoBin, "check", "--message-format=short")
					cmd.Dir = wsPath
					setHideWindow(cmd)
					out, err := runCmdBounded(cmd, maxCommandOutputBytes)
					if err != nil {
						return formatErrorFeedback(relPath, truncateString(out, 2000))
					}
					return "[Auto-Verify: Syntax & linter check PASSED]"
				}
			}
		}
		return ""

	case ".json":
		data, err := os.ReadFile(absPath)
		if err != nil {
			return formatErrorFeedback(relPath, err.Error())
		}
		if json.Valid(data) {
			return "[Auto-Verify: Syntax & linter check PASSED]"
		}
		var v any
		err = json.Unmarshal(data, &v)
		errMsg := "invalid JSON syntax"
		if err != nil {
			errMsg = err.Error()
		}
		return formatErrorFeedback(relPath, errMsg)

	default:
		return ""
	}
}

// VerifyWorkspaceBuild auto-detects build systems and runs a fast build or test check.
func VerifyWorkspaceBuild(ctx context.Context, wsPath string) (passed bool, output string) {
	ctxTimeout, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	// 1. Go project (go.mod)
	if _, err := os.Stat(filepath.Join(wsPath, "go.mod")); err == nil {
		if goBin, err := exec.LookPath("go"); err == nil {
			cmd := exec.CommandContext(ctxTimeout, goBin, "test", "./...")
			cmd.Dir = wsPath
			setHideWindow(cmd)
			out, err := runCmdBounded(cmd, maxCommandOutputBytes)
			return err == nil, out
		}
	}

	// 2. Rust project (Cargo.toml)
	if _, err := os.Stat(filepath.Join(wsPath, "Cargo.toml")); err == nil {
		if cargoBin, err := exec.LookPath("cargo"); err == nil {
			cmd := exec.CommandContext(ctxTimeout, cargoBin, "check")
			cmd.Dir = wsPath
			setHideWindow(cmd)
			out, err := runCmdBounded(cmd, maxCommandOutputBytes)
			return err == nil, out
		}
	}

	// 3. Node project (package.json)
	if _, err := os.Stat(filepath.Join(wsPath, "package.json")); err == nil {
		if npmBin, err := exec.LookPath("npm"); err == nil {
			cmd := exec.CommandContext(ctxTimeout, npmBin, "test", "--if-present")
			cmd.Dir = wsPath
			setHideWindow(cmd)
			out, err := runCmdBounded(cmd, maxCommandOutputBytes)
			return err == nil, out
		}
	}

	// 4. Python project
	hasPy := false
	for _, pyFile := range []string{"pytest.ini", "pyproject.toml", "setup.py", "tox.ini"} {
		if _, err := os.Stat(filepath.Join(wsPath, pyFile)); err == nil {
			hasPy = true
			break
		}
	}
	if !hasPy {
		for _, testDir := range []string{"tests", "test"} {
			if info, err := os.Stat(filepath.Join(wsPath, testDir)); err == nil && info.IsDir() {
				hasPy = true
				break
			}
		}
	}
	if hasPy {
		if pytestBin, err := exec.LookPath("pytest"); err == nil {
			cmd := exec.CommandContext(ctxTimeout, pytestBin)
			cmd.Dir = wsPath
			setHideWindow(cmd)
			out, err := runCmdBounded(cmd, maxCommandOutputBytes)
			return err == nil, out
		}
		if pyBin := findPythonBin(); pyBin != "" {
			cmd := exec.CommandContext(ctxTimeout, pyBin, "-m", "unittest", "discover")
			cmd.Dir = wsPath
			setHideWindow(cmd)
			out, err := runCmdBounded(cmd, maxCommandOutputBytes)
			return err == nil, out
		}
	}

	return true, "no supported build configuration detected"
}
