//go:build !windows

package mcp

import (
	"os/exec"
	"syscall"
	"time"
)

// sysProcAttr places the MCP subprocess in its own process group on non-Windows platforms.
func sysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true}
}

// terminateProcessTree waits briefly for graceful exit after stdin closes,
// then sends SIGTERM and finally SIGKILL to the subprocess group.
func terminateProcessTree(cmd *exec.Cmd, exited <-chan struct{}) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	wait := func(d time.Duration) bool {
		if exited == nil {
			return false
		}
		timer := time.NewTimer(d)
		defer timer.Stop()
		select {
		case <-exited:
			return true
		case <-timer.C:
			return false
		}
	}

	if wait(200 * time.Millisecond) {
		return
	}

	pid := cmd.Process.Pid
	if err := syscall.Kill(-pid, syscall.SIGTERM); err != nil {
		_ = cmd.Process.Signal(syscall.SIGTERM)
	}
	if wait(150 * time.Millisecond) {
		return
	}

	if err := syscall.Kill(-pid, syscall.SIGKILL); err != nil {
		_ = cmd.Process.Kill()
	}
}
