//go:build windows

package runtime

import (
	"os/exec"
	"strconv"
	"syscall"
	"time"

	"github.com/liu-zhengdong/clowder-ai/internal/procutil"
)

func configureProcessGroup(cmd *exec.Cmd) {
	procutil.HideWindow(cmd)
	cmd.SysProcAttr.CreationFlags |= syscall.CREATE_NEW_PROCESS_GROUP
}

func runHiddenTaskkill(args ...string) error {
	tk := exec.Command("taskkill", args...)
	procutil.HideWindow(tk)
	return tk.Run()
}

func terminateProcessTree(cmd *exec.Cmd, grace time.Duration, done <-chan struct{}) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	pid := strconv.Itoa(cmd.Process.Pid)
	// Try graceful tree termination first; for console-less child trees Windows
	// taskkill without /F exits immediately with an error, so escalate promptly.
	if err := runHiddenTaskkill("/T", "/PID", pid); err == nil && grace > 0 {
		timer := time.NewTimer(grace)
		defer timer.Stop()
		select {
		case <-done:
			return
		case <-timer.C:
		}
	}
	killProcessTreeNow(cmd)
}

func killProcessTreeNow(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	pid := strconv.Itoa(cmd.Process.Pid)
	_ = runHiddenTaskkill("/F", "/T", "/PID", pid)
	_ = cmd.Process.Kill()
}
