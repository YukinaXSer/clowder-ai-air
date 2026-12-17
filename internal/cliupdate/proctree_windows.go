//go:build windows

package cliupdate

import (
	"os/exec"
	"strconv"

	"github.com/meow-club/clowder-ai-air/internal/procutil"
)

func configureInstallProcTree(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	procutil.HideWindow(cmd)
}

func killInstallProcTree(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	pid := cmd.Process.Pid
	if pid <= 0 {
		return
	}
	tk := procutil.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(pid))
	_ = tk.Run()
	_ = cmd.Process.Kill()
}
