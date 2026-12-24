//go:build windows

package frontier

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strconv"
	"syscall"
	"time"
)

// prepareProcessGroup places the child command into its own Windows process group
// so tree termination targets the command and its descendants cleanly.
func prepareProcessGroup(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= syscall.CREATE_NEW_PROCESS_GROUP
}

// killProcessTree terminates cmd and its descendant processes on Windows using a
// bounded taskkill invocation with no visible console window, falling back to Process.Kill.
func killProcessTree(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil || cmd.ProcessState != nil {
		return nil
	}
	pid := cmd.Process.Pid
	if pid <= 0 {
		err := cmd.Process.Kill()
		if errors.Is(err, os.ErrProcessDone) || errors.Is(err, syscall.EINVAL) {
			return nil
		}
		return err
	}

	ctx, cancel := context.WithTimeout(context.Background(), processTreeKillTimeout)
	defer cancel()

	killCmd := exec.CommandContext(ctx, "taskkill", "/F", "/T", "/PID", strconv.Itoa(pid))
	killCmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	killCmd.WaitDelay = 500 * time.Millisecond

	if err := killCmd.Run(); err != nil {
		killErr := cmd.Process.Kill()
		if killErr != nil && !errors.Is(killErr, os.ErrProcessDone) && !errors.Is(killErr, syscall.EINVAL) {
			return killErr
		}
		return nil
	}
	return nil
}
