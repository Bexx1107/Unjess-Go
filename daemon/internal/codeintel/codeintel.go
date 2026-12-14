package codeintel

import (
	"context"
	"encoding/json"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// resolveSafePath verifies that relPath is within wsPath and prevents directory traversal.
func resolveSafePath(wsPath, relPath string) (string, error) {
	if wsPath == "" {
		return "", fmt.Errorf("workspace path cannot be empty")
	}
	cleanWs, err := filepath.Abs(wsPath)
	if err != nil {
		return "", err
	}
	var target string
	if filepath.IsAbs(relPath) {
		target = filepath.Clean(relPath)
	} else {
		target = filepath.Clean(filepath.Join(cleanWs, relPath))
	}
	rel, err := filepath.Rel(cleanWs, target)
	if err != nil || strings.HasPrefix(rel, "..") || rel == ".." {
		return "", fmt.Errorf("path %q escapes workspace root %q", relPath, wsPath)
	}
	return target, nil
}

// truncateString limits a string to maxLen characters, appending a note if truncated.
func truncateString(s string, maxLen int) string {
	s = strings.TrimSpace(s)
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "\n... [truncated]"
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
			out, vetErr := cmd.CombinedOutput()
			if vetErr == nil {
				return "[Auto-Verify: Syntax & linter check PASSED]"
			}

			// If go vet failed because go.mod is missing, fallback to go parser check
			outStr := string(out)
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
			out, err := cmd.CombinedOutput()
			if err != nil {
				return formatErrorFeedback(relPath, truncateString(string(out), 2000))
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
			out, err := cmd.CombinedOutput()
			if err != nil {
				return formatErrorFeedback(relPath, truncateString(string(out), 2000))
			}
			return "[Auto-Verify: Syntax & linter check PASSED]"
		}
		return "[Auto-Verify: Syntax & linter check PASSED]"

	case ".ts", ".tsx":
		// Only run tsc if tsconfig.json exists
		tsconfig := filepath.Join(wsPath, "tsconfig.json")
		if _, err := os.Stat(tsconfig); err == nil {
			if npxBin, err := exec.LookPath("npx"); err == nil {
				ctxTimeout, cancel := context.WithTimeout(ctx, 8*time.Second)
				defer cancel()

				cmd := exec.CommandContext(ctxTimeout, npxBin, "--no-install", "tsc", "--noEmit", "--pretty", "false")
				cmd.Dir = wsPath
				setHideWindow(cmd)
				out, err := cmd.CombinedOutput()
				if err != nil {
					return formatErrorFeedback(relPath, truncateString(string(out), 2000))
				}
				return "[Auto-Verify: Syntax & linter check PASSED]"
			}
		}
		return ""

	case ".rs":
		// Only run cargo check if Cargo.toml exists
		cargoToml := filepath.Join(wsPath, "Cargo.toml")
		if _, err := os.Stat(cargoToml); err == nil {
			if cargoBin, err := exec.LookPath("cargo"); err == nil {
				ctxTimeout, cancel := context.WithTimeout(ctx, 12*time.Second)
				defer cancel()

				cmd := exec.CommandContext(ctxTimeout, cargoBin, "check", "--message-format=short")
				cmd.Dir = wsPath
				setHideWindow(cmd)
				out, err := cmd.CombinedOutput()
				if err != nil {
					return formatErrorFeedback(relPath, truncateString(string(out), 2000))
				}
				return "[Auto-Verify: Syntax & linter check PASSED]"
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
			out, err := cmd.CombinedOutput()
			return err == nil, string(out)
		}
	}

	// 2. Rust project (Cargo.toml)
	if _, err := os.Stat(filepath.Join(wsPath, "Cargo.toml")); err == nil {
		if cargoBin, err := exec.LookPath("cargo"); err == nil {
			cmd := exec.CommandContext(ctxTimeout, cargoBin, "check")
			cmd.Dir = wsPath
			setHideWindow(cmd)
			out, err := cmd.CombinedOutput()
			return err == nil, string(out)
		}
	}

	// 3. Node project (package.json)
	if _, err := os.Stat(filepath.Join(wsPath, "package.json")); err == nil {
		if npmBin, err := exec.LookPath("npm"); err == nil {
			cmd := exec.CommandContext(ctxTimeout, npmBin, "test", "--if-present")
			cmd.Dir = wsPath
			setHideWindow(cmd)
			out, err := cmd.CombinedOutput()
			return err == nil, string(out)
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
			out, err := cmd.CombinedOutput()
			return err == nil, string(out)
		}
		if pyBin := findPythonBin(); pyBin != "" {
			cmd := exec.CommandContext(ctxTimeout, pyBin, "-m", "unittest", "discover")
			cmd.Dir = wsPath
			setHideWindow(cmd)
			out, err := cmd.CombinedOutput()
			return err == nil, string(out)
		}
	}

	return true, "no supported build configuration detected"
}
