//go:build windows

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

// FindDesktopExecutable locates the running or installed Unjess.exe desktop application.
func FindDesktopExecutable() string {
	updaterMu.RLock()
	parent := parentDesktopExe
	updaterMu.RUnlock()

	if parent != "" && fileExists(parent) {
		return parent
	}

	// 1. Check if Unjess is running via PowerShell query
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-Command",
		"(Get-Process -Name Unjess, unjess-desktop -ErrorAction SilentlyContinue | Select-Object -ExpandProperty Path -First 1)")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if out, err := cmd.Output(); err == nil {
		p := strings.TrimSpace(string(out))
		if p != "" && fileExists(p) {
			return p
		}
	}

	// 2. Check standard install location: %LOCALAPPDATA%\Programs\Unjess\Unjess.exe
	if localAppData := os.Getenv("LOCALAPPDATA"); localAppData != "" {
		installed := filepath.Join(localAppData, "Programs", "Unjess", "Unjess.exe")
		if fileExists(installed) {
			return installed
		}
	}

	// 3. Check adjacent to current daemon executable
	if daemonExe, err := os.Executable(); err == nil {
		dir := filepath.Dir(daemonExe)
		candidates := []string{
			filepath.Join(dir, "Unjess.exe"),
			filepath.Join(dir, "unjess-desktop.exe"),
			filepath.Join(dir, "..", "Unjess.exe"),
			filepath.Join(dir, "..", "dist", "Unjess.exe"),
		}
		for _, c := range candidates {
			if fileExists(c) {
				return c
			}
		}
	}

	return ""
}

const (
	winCreateNoWindow     = 0x08000000
	winCreateBreakawayJob = 0x01000000
)

// RestartProcess initiates a clean, detached restart of Unjess on Windows.
// Uses -EncodedCommand (UTF-16LE base64) so install paths containing spaces, apostrophes,
// dollar signs, or Unicode characters are always handled safely, and breaks away from
// any parent Job Object so killing Unjess.exe does not terminate the restart helper.
func RestartProcess(targetExe string) error {
	if strings.TrimSpace(targetExe) == "" {
		return fmt.Errorf("targetExe is empty")
	}

	cleanTarget := filepath.Clean(targetExe)
	currentPID := os.Getpid()
	psScript := BuildWindowsRestartScript(currentPID, cleanTarget)
	encoded := EncodePowerShellCommand(psScript)

	startWithFlags := func(flags uint32) error {
		cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-WindowStyle", "Hidden", "-EncodedCommand", encoded)
		cmd.SysProcAttr = &syscall.SysProcAttr{
			HideWindow:    true,
			CreationFlags: flags,
		}
		return cmd.Start()
	}

	if err := startWithFlags(winCreateNoWindow | winCreateBreakawayJob); err != nil {
		// Fallback if running inside an external parent Job Object that disallows breakaway.
		if err2 := startWithFlags(winCreateNoWindow); err2 != nil {
			return fmt.Errorf("failed starting restart helper: %w", err2)
		}
	}

	go func() {
		time.Sleep(400 * time.Millisecond)
		os.Exit(0)
	}()

	return nil
}
