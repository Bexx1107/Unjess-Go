//go:build windows

package mcp

import (
	"context"
	"os/exec"
	"strconv"
	"syscall"
	"time"
)

// sysProcAttr returns OS-specific process attributes to hide the console window
// and isolate the MCP subprocess in its own process group on Windows.
func sysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{
		HideWindow:    true,
		CreationFlags: syscall.CREATE_NEW_PROCESS_GROUP,
	}
}

// terminateProcessTree waits briefly for a graceful exit after stdin closes,
// then forcefully terminates the subprocess and any children via taskkill.
func terminateProcessTree(cmd *exec.Cmd, exited <-chan struct{}) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	if exited != nil {
		timer := time.NewTimer(200 * time.Millisecond)
		select {
		case <-exited:
			timer.Stop()
			return
		case <-timer.C:
		}
	}

	pid := cmd.Process.Pid
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	tk := exec.CommandContext(ctx, "taskkill", "/T", "/F", "/PID", strconv.Itoa(pid))
	tk.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err := tk.Run(); err != nil {
		_ = cmd.Process.Kill()
	}
}
