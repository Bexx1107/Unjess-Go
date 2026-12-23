//go:build !windows

package updater

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// FindDesktopExecutable locates the Unjess desktop GUI executable on non-Windows platforms.
// It deliberately never falls back to the standalone CLI binary ("unjess").
func FindDesktopExecutable() string {
	updaterMu.RLock()
	parent := parentDesktopExe
	updaterMu.RUnlock()
	if parent != "" && fileExists(parent) {
		return parent
	}

	if home, err := os.UserHomeDir(); err == nil && home != "" {
		candidates := []string{
			filepath.Join(home, ".unjess", "bin", "unjess-gui"),
			filepath.Join(home, ".local", "bin", "unjess-gui"),
		}
		for _, c := range candidates {
			if fileExists(c) {
				return c
			}
		}
	}

	if daemonExe, err := os.Executable(); err == nil {
		dir := filepath.Dir(daemonExe)
		for _, name := range []string{"unjess-gui", "unjess-linux-desktop-amd64"} {
			c := filepath.Join(dir, name)
			if fileExists(c) {
				return c
			}
		}
	}

	if p, err := exec.LookPath("unjess-gui"); err == nil && fileExists(p) {
		return p
	}
	return ""
}

// RestartProcess launches targetExe detached in a new session on non-Windows platforms.
// Daemon command-line flags are only forwarded when re-executing the same binary name
// so daemon flags like --port or --parent-exe are never passed to the GUI executable.
func RestartProcess(targetExe string) error {
	if strings.TrimSpace(targetExe) == "" {
		return fmt.Errorf("targetExe is empty")
	}
	cleanTarget := filepath.Clean(targetExe)

	var args []string
	if currentExe, err := os.Executable(); err == nil {
		if filepath.Base(cleanTarget) == filepath.Base(currentExe) {
			args = os.Args[1:]
		}
	}

	cmd := exec.Command(cleanTarget, args...)
	cmd.Dir = filepath.Dir(cleanTarget)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if devNull, err := os.OpenFile(os.DevNull, os.O_RDWR, 0); err == nil {
		cmd.Stdin = devNull
		cmd.Stdout = devNull
		cmd.Stderr = devNull
		defer devNull.Close()
	}

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("failed restarting %s: %w", cleanTarget, err)
	}

	go func() {
		time.Sleep(200 * time.Millisecond)
		os.Exit(0)
	}()
	return nil
}
