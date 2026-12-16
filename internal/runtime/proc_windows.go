//go:build windows

package runtime

import (
	"os/exec"
	"strconv"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/liu-zhengdong/clowder-ai/internal/procutil"
	"golang.org/x/sys/windows"
)

func configureProcessGroup(cmd *exec.Cmd) {
	procutil.HideWindow(cmd)
	cmd.SysProcAttr.CreationFlags |= syscall.CREATE_NEW_PROCESS_GROUP
}

// processGuard binds a child process tree to a Windows Job Object configured with
// JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE so every descendant (even across .bat wrappers,
// nested bash/node subshells, or broken parent-PID chains) is terminated atomically.
type processGuard struct {
	mu  sync.Mutex
	job windows.Handle
}

func attachProcessGuard(cmd *exec.Cmd) *processGuard {
	if cmd == nil || cmd.Process == nil {
		return &processGuard{}
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return &processGuard{}
	}
	var info windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	if _, err := windows.SetInformationJobObject(
		job,
		windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)),
		uint32(unsafe.Sizeof(info)),
	); err != nil {
		_ = windows.CloseHandle(job)
		return &processGuard{}
	}
	proc, err := windows.OpenProcess(
		windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE,
		false,
		uint32(cmd.Process.Pid),
	)
	if err != nil {
		_ = windows.CloseHandle(job)
		return &processGuard{}
	}
	assignErr := windows.AssignProcessToJobObject(job, proc)
	_ = windows.CloseHandle(proc)
	if assignErr != nil {
		_ = windows.CloseHandle(job)
		return &processGuard{}
	}
	return &processGuard{job: job}
}

func (g *processGuard) Terminate(cmd *exec.Cmd, grace time.Duration, done <-chan struct{}) {
	if cmd == nil || cmd.Process == nil {
		g.Close()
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
			g.Close()
			return
		case <-timer.C:
		}
	}
	g.KillNow(cmd)
}

func (g *processGuard) KillNow(cmd *exec.Cmd) {
	if g != nil {
		g.mu.Lock()
		job := g.job
		g.job = 0
		g.mu.Unlock()
		if job != 0 {
			_ = windows.TerminateJobObject(job, 1)
			_ = windows.CloseHandle(job)
			if cmd != nil && cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			return
		}
	}
	killProcessTreeNow(cmd)
}

func (g *processGuard) Close() {
	if g == nil {
		return
	}
	g.mu.Lock()
	job := g.job
	g.job = 0
	g.mu.Unlock()
	if job != 0 {
		_ = windows.CloseHandle(job)
	}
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
