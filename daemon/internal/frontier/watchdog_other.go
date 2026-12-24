//go:build !windows

package frontier

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// prepareProcessGroup places the child command into its own POSIX process group
// so signals sent to -pid reach the command and its descendants.
func prepareProcessGroup(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Setpgid = true
}

// killProcessTree terminates cmd's process group with SIGTERM, waits briefly,
// escalates to SIGKILL if still running, and falls back to Process.Kill.
func killProcessTree(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	pid := cmd.Process.Pid
	if pid <= 0 {
		err := cmd.Process.Kill()
		if errors.Is(err, os.ErrProcessDone) || errors.Is(err, syscall.ESRCH) {
			return nil
		}
		return err
	}

	if err := syscall.Kill(-pid, syscall.SIGTERM); err == nil {
		deadline := time.Now().Add(200 * time.Millisecond)
		for time.Now().Before(deadline) {
			if probeErr := syscall.Kill(-pid, 0); probeErr != nil {
				return nil
			}
			time.Sleep(20 * time.Millisecond)
		}
		if killErr := syscall.Kill(-pid, syscall.SIGKILL); killErr != nil && !errors.Is(killErr, syscall.ESRCH) {
			pErr := cmd.Process.Kill()
			if pErr != nil && !errors.Is(pErr, os.ErrProcessDone) && !errors.Is(pErr, syscall.ESRCH) {
				return pErr
			}
		}
		return nil
	}

	killErr := cmd.Process.Kill()
	if killErr != nil && !errors.Is(killErr, os.ErrProcessDone) && !errors.Is(killErr, syscall.ESRCH) {
		return killErr
	}
	return nil
}
