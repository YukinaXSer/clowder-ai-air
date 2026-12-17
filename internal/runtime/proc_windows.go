//go:build windows

package runtime

import (
	"os/exec"
	"strconv"
	"sync"
	"syscall"
	"time"
	"unsafe"

	"github.com/meow-club/clowder-ai-air/internal/procutil"
	"golang.org/x/sys/windows"
)

func configureProcessGroup(cmd *exec.Cmd) {
	procutil.HideWindow(cmd)
	cmd.SysProcAttr.CreationFlags |= syscall.CREATE_NEW_PROCESS_GROUP
}

type trackedProc struct {
	pid        uint32
	createTime windows.Filetime
}

// processGuard binds a child process tree to a Windows Job Object configured with
// JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE and also snapshots live descendant PIDs (with
// kernel creation timestamps to prevent PID-reuse mistakes). Combining both ensures:
//   - Job Object catches orphaned children whose intermediate parent already exited
//     (e.g. CodeAgent's .bat -> bash -> ping or detached node hooks).
//   - Pre-kill PID snapshots catch Store/MSIX App Execution Aliases (e.g. Relay's
//     WindowsApps\pwsh.EXE -> PING.EXE) that Windows activates outside caller Jobs.
type processGuard struct {
	mu       sync.Mutex
	job      windows.Handle
	recorded map[uint32]windows.Filetime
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

// SnapshotTree records all current descendants of cmd (with creation timestamps)
// before protocol-level cancellation (e.g. ACP session/cancel) can kill an
// intermediate shell and break the ParentProcessId chain of MSIX grandchildren.
func (g *processGuard) SnapshotTree(cmd *exec.Cmd) {
	if g == nil || cmd == nil || cmd.Process == nil {
		return
	}
	desc := snapshotDescendants(uint32(cmd.Process.Pid))
	if len(desc) == 0 {
		return
	}
	g.mu.Lock()
	if g.recorded == nil {
		g.recorded = make(map[uint32]windows.Filetime, len(desc))
	}
	for _, p := range desc {
		g.recorded[p.pid] = p.createTime
	}
	g.mu.Unlock()
}

func (g *processGuard) Terminate(cmd *exec.Cmd, grace time.Duration, done <-chan struct{}) {
	if cmd == nil || cmd.Process == nil {
		g.Close()
		return
	}
	g.SnapshotTree(cmd)
	pid := strconv.Itoa(cmd.Process.Pid)
	// Try graceful tree termination first; for console-less child trees Windows
	// taskkill without /F exits immediately with an error, so escalate promptly.
	if err := runHiddenTaskkill("/T", "/PID", pid); err == nil && grace > 0 {
		timer := time.NewTimer(grace)
		defer timer.Stop()
		select {
		case <-done:
			g.KillNow(cmd)
			return
		case <-timer.C:
		}
	}
	g.KillNow(cmd)
}

func (g *processGuard) KillNow(cmd *exec.Cmd) {
	// Capture any newly spawned descendants while the parent tree is still intact.
	g.SnapshotTree(cmd)

	var job windows.Handle
	var extras []trackedProc
	if g != nil {
		g.mu.Lock()
		job = g.job
		g.job = 0
		if len(g.recorded) > 0 {
			extras = make([]trackedProc, 0, len(g.recorded))
			for pid, ct := range g.recorded {
				extras = append(extras, trackedProc{pid: pid, createTime: ct})
			}
			g.recorded = nil
		}
		g.mu.Unlock()
	}

	if job != 0 {
		_ = windows.TerminateJobObject(job, 1)
		_ = windows.CloseHandle(job)
		if cmd != nil && cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
	} else {
		killProcessTreeNow(cmd)
	}

	// Terminate any snapshotted descendants that escaped the Job Object
	// (e.g. WindowsApps MSIX pwsh.exe and its PING.EXE child), verifying kernel
	// creation time so a recycled PID can never be harmed.
	for _, p := range extras {
		terminateIfSameProcess(p.pid, p.createTime)
	}
}

func (g *processGuard) Close() {
	if g == nil {
		return
	}
	g.mu.Lock()
	job := g.job
	g.job = 0
	g.recorded = nil
	g.mu.Unlock()
	if job != 0 {
		_ = windows.CloseHandle(job)
	}
}

func snapshotDescendants(rootPID uint32) []trackedProc {
	if rootPID == 0 {
		return nil
	}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer func() { _ = windows.CloseHandle(snap) }()

	children := make(map[uint32][]uint32)
	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err := windows.Process32First(snap, &entry); err != nil {
		return nil
	}
	for {
		if entry.ProcessID != 0 && entry.ParentProcessID != entry.ProcessID {
			children[entry.ParentProcessID] = append(children[entry.ParentProcessID], entry.ProcessID)
		}
		if err := windows.Process32Next(snap, &entry); err != nil {
			break
		}
	}

	// BFS from rootPID to gather all descendants (excluding rootPID itself).
	visited := map[uint32]bool{rootPID: true}
	queue := append([]uint32(nil), children[rootPID]...)
	var out []trackedProc
	for len(queue) > 0 {
		pid := queue[0]
		queue = queue[1:]
		if visited[pid] {
			continue
		}
		visited[pid] = true
		if ct, ok := readProcessCreateTime(pid); ok {
			out = append(out, trackedProc{pid: pid, createTime: ct})
		}
		queue = append(queue, children[pid]...)
	}
	// Reverse order so leaves are terminated before shells.
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

func readProcessCreateTime(pid uint32) (windows.Filetime, bool) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return windows.Filetime{}, false
	}
	defer func() { _ = windows.CloseHandle(h) }()
	var creation, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &creation, &exit, &kernel, &user); err != nil {
		return windows.Filetime{}, false
	}
	return creation, true
}

func terminateIfSameProcess(pid uint32, wantCreate windows.Filetime) {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION|windows.PROCESS_TERMINATE, false, pid)
	if err != nil {
		return
	}
	defer func() { _ = windows.CloseHandle(h) }()
	var creation, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &creation, &exit, &kernel, &user); err != nil {
		return
	}
	if creation != wantCreate {
		return
	}
	_ = windows.TerminateProcess(h, 1)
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
