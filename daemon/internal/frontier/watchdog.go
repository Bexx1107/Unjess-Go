package frontier

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"
)

func setupProcessTreeKill(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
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
}

// WatchdogIssue represents a compiler or syntax issue identified in the workspace.
type WatchdogIssue struct {
	File     string `json:"file"`
	Severity string `json:"severity"` // "error", "warning"
	Message  string `json:"message"`
}

// WatchdogStatus represents the aggregate health check status of the workspace.
type WatchdogStatus struct {
	Workspace        string          `json:"workspace"`
	Healthy          bool            `json:"healthy"`
	Issues           []WatchdogIssue `json:"issues"`
	Summary          string          `json:"summary"`
	SuggestedPrompt  string          `json:"suggested_prompt"`
	CheckedAt        string          `json:"checked_at"`
	LastModifiedFile string          `json:"last_modified_file,omitempty"`
}

type touchedFile struct {
	path    string
	ext     string
	modTime time.Time
}

// CheckWorkspaceHealth analyzes recent source code changes and executes non-destructive syntax checks.
func CheckWorkspaceHealth(ctx context.Context, wsPath string) WatchdogStatus {
	status := WatchdogStatus{
		Workspace: wsPath,
		Healthy:   true,
		Issues:    []WatchdogIssue{},
		CheckedAt: time.Now().UTC().Format(time.RFC3339),
	}

	if wsPath == "" {
		status.Summary = "No workspace path specified"
		return status
	}

	// Scan workspace for recent source files
	var files []touchedFile
	ignoreDirs := map[string]bool{
		".git":         true,
		"node_modules": true,
		"vendor":       true,
		".unjess":      true,
		"bin":          true,
		"dist":         true,
		"build":        true,
		".idea":        true,
		".vscode":      true,
		"target":       true,
	}

	supportedExts := map[string]bool{
		".go": true,
		".py": true,
		".js": true,
		".ts": true,
		".rs": true,
	}

	_ = filepath.WalkDir(wsPath, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if ignoreDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}

		ext := strings.ToLower(filepath.Ext(path))
		if supportedExts[ext] {
			if fi, err := d.Info(); err == nil {
				files = append(files, touchedFile{
					path:    path,
					ext:     ext,
					modTime: fi.ModTime(),
				})
			}
		}
		return nil
	})

	if len(files) == 0 {
		status.Summary = "No source files found in workspace."
		return status
	}

	// Sort most recently modified first
	sort.Slice(files, func(i, j int) bool {
		return files[i].modTime.After(files[j].modTime)
	})

	if rel, err := filepath.Rel(wsPath, files[0].path); err == nil {
		status.LastModifiedFile = rel
	} else {
		status.LastModifiedFile = files[0].path
	}

	// Run checks on up to top 3 recently touched files
	limit := 3
	if len(files) < limit {
		limit = len(files)
	}

	checkedLangs := make(map[string]bool)
	for i := 0; i < limit; i++ {
		file := files[i]
		relPath, _ := filepath.Rel(wsPath, file.path)
		if relPath == "" {
			relPath = file.path
		}

		checkCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()

		switch file.ext {
		case ".go":
			if !checkedLangs["go"] {
				checkedLangs["go"] = true
				// Check directory of file or module
				dir := filepath.Dir(file.path)
				cmd := exec.CommandContext(checkCtx, "go", "vet", ".")
				cmd.Dir = dir
				setupProcessTreeKill(cmd)
				out, err := cmd.CombinedOutput()
				if err != nil {
					status.Issues = append(status.Issues, WatchdogIssue{
						File:     relPath,
						Severity: "error",
						Message:  strings.TrimSpace(string(out)),
					})
				}
			}
		case ".py":
			pyExec := "python"
			if runtime.GOOS != "windows" {
				if _, err := exec.LookPath("python3"); err == nil {
					pyExec = "python3"
				}
			}
			cmd := exec.CommandContext(checkCtx, pyExec, "-m", "py_compile", file.path)
			setupProcessTreeKill(cmd)
			out, err := cmd.CombinedOutput()
			if err != nil {
				status.Issues = append(status.Issues, WatchdogIssue{
					File:     relPath,
					Severity: "error",
					Message:  strings.TrimSpace(string(out)),
				})
			}
		case ".js":
			if _, err := exec.LookPath("node"); err == nil {
				cmd := exec.CommandContext(checkCtx, "node", "--check", file.path)
				setupProcessTreeKill(cmd)
				out, err := cmd.CombinedOutput()
				if err != nil {
					status.Issues = append(status.Issues, WatchdogIssue{
						File:     relPath,
						Severity: "error",
						Message:  strings.TrimSpace(string(out)),
					})
				}
			}
		case ".ts":
			if _, err := exec.LookPath("tsc"); err == nil {
				cmd := exec.CommandContext(checkCtx, "tsc", "--noEmit", file.path)
				setupProcessTreeKill(cmd)
				out, err := cmd.CombinedOutput()
				if err != nil {
					status.Issues = append(status.Issues, WatchdogIssue{
						File:     relPath,
						Severity: "error",
						Message:  strings.TrimSpace(string(out)),
					})
				}
			}
		case ".rs":
			if !checkedLangs["rs"] {
				if _, err := exec.LookPath("cargo"); err == nil {
					cargoToml := filepath.Join(wsPath, "Cargo.toml")
					if _, err := os.Stat(cargoToml); err == nil {
						checkedLangs["rs"] = true
						cmd := exec.CommandContext(checkCtx, "cargo", "check")
						cmd.Dir = wsPath
						setupProcessTreeKill(cmd)
						out, err := cmd.CombinedOutput()
						if err != nil {
							status.Issues = append(status.Issues, WatchdogIssue{
								File:     relPath,
								Severity: "error",
								Message:  strings.TrimSpace(string(out)),
							})
						}
					}
				}
			}
		}
	}

	if len(status.Issues) > 0 {
		status.Healthy = false
		status.Summary = fmt.Sprintf("Detected %d issue(s) during workspace health check", len(status.Issues))
		status.SuggestedPrompt = fmt.Sprintf("Fix the compiler/linter error detected by Watchdog in %s:\n%s",
			status.Issues[0].File, status.Issues[0].Message)
	} else {
		status.Healthy = true
		status.Summary = "All workspace compiler and syntax checks passed."
	}

	return status
}
