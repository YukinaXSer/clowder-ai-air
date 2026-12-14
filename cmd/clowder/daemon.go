package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const defaultListenAddr = "127.0.0.1:3030"

type serverState struct {
	PID       int    `json:"pid"`
	Addr      string `json:"addr"`
	DataPath  string `json:"dataPath"`
	Version   string `json:"version"`
	StartedAt string `json:"startedAt"`
	LogPath   string `json:"logPath"`
}

func serverStatePath(dataPath string) string {
	abs, err := filepath.Abs(dataPath)
	if err != nil {
		abs = dataPath
	}
	return filepath.Join(filepath.Dir(abs), "server.json")
}

func serverLogPath(dataPath string) string {
	abs, err := filepath.Abs(dataPath)
	if err != nil {
		abs = dataPath
	}
	return filepath.Join(filepath.Dir(abs), "server.log")
}

func readServerState(dataPath string) (*serverState, error) {
	b, err := os.ReadFile(serverStatePath(dataPath))
	if err != nil {
		return nil, err
	}
	var st serverState
	if err := json.Unmarshal(b, &st); err != nil {
		return nil, err
	}
	return &st, nil
}

func writeServerState(dataPath string, st serverState) error {
	p := serverStatePath(dataPath)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func removeServerStateIfOwner(dataPath string, pid int) {
	st, err := readServerState(dataPath)
	if err != nil {
		return
	}
	if st.PID == pid {
		_ = os.Remove(serverStatePath(dataPath))
	}
}

func isProcessAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

type healthSnapshot struct {
	Status  string `json:"status"`
	Version string `json:"version"`
}

func queryServerHealth(addr string) (healthSnapshot, bool) {
	if strings.TrimSpace(addr) == "" {
		return healthSnapshot{}, false
	}
	client := &http.Client{Timeout: 1500 * time.Millisecond}
	resp, err := client.Get(normalizeLoopbackURL(addr) + "/api/v1/health")
	if err != nil {
		return healthSnapshot{}, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return healthSnapshot{}, false
	}
	var h healthSnapshot
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64*1024)).Decode(&h); err != nil {
		return healthSnapshot{}, false
	}
	return h, h.Status == "ok"
}

func queryWorkingTopics(addr string) ([]string, error) {
	if strings.TrimSpace(addr) == "" {
		return nil, nil
	}
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(normalizeLoopbackURL(addr) + "/api/v1/topics")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("topics HTTP %d", resp.StatusCode)
	}
	var body struct {
		Topics []struct {
			Title  string `json:"title"`
			Status string `json:"status"`
		} `json:"topics"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&body); err != nil {
		return nil, err
	}
	var working []string
	for _, t := range body.Topics {
		if t.Status == "working" {
			title := strings.TrimSpace(t.Title)
			if title == "" {
				title = "未命名话题"
			}
			working = append(working, title)
		}
	}
	return working, nil
}

func checkWorkingGuard(addr string, force bool) error {
	if force {
		return nil
	}
	working, err := queryWorkingTopics(addr)
	if err != nil || len(working) == 0 {
		return nil
	}
	return fmt.Errorf(
		"当前有 %d 个话题正在干活中（%s），为避免中断 Agent 暂未停止；请等空闲后重试，或加 --force 强制执行",
		len(working),
		strings.Join(working, "、"),
	)
}

func resolveExecutablePath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil && resolved != "" {
		return resolved, nil
	}
	return exe, nil
}

func waitForHealthy(addr string, timeout time.Duration) (healthSnapshot, bool) {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if h, ok := queryServerHealth(addr); ok {
			return h, true
		}
		time.Sleep(120 * time.Millisecond)
	}
	return healthSnapshot{}, false
}

func waitForProcessExit(pid int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if !isProcessAlive(pid) {
			return true
		}
		time.Sleep(100 * time.Millisecond)
	}
	return !isProcessAlive(pid)
}

func startDetachedServer(exePath, addr, dataPath string, out io.Writer) error {
	absData, err := filepath.Abs(dataPath)
	if err != nil {
		return err
	}
	logPath := serverLogPath(absData)
	if err := os.MkdirAll(filepath.Dir(logPath), 0o755); err != nil {
		return fmt.Errorf("create data dir: %w", err)
	}
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return fmt.Errorf("open log file: %w", err)
	}
	defer logFile.Close()

	cmd := exec.Command(exePath, "serve", "--addr", addr, "--data", absData)
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.Stdin = nil
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start server process: %w", err)
	}
	pid := cmd.Process.Pid
	_ = cmd.Process.Release()

	if _, ok := waitForHealthy(addr, 8*time.Second); !ok {
		return fmt.Errorf("服务启动超时（pid=%d），请查看日志：%s", pid, logPath)
	}
	fmt.Fprintf(out, "Clowder AI 已在后台启动 (pid=%d, %s)\n", pid, normalizeLoopbackURL(addr))
	fmt.Fprintf(out, "日志：%s\n", logPath)
	return nil
}

func stopRunningServer(dataPath string, force bool, out io.Writer) (prevAddr string, wasRunning bool, err error) {
	st, readErr := readServerState(dataPath)
	if readErr != nil {
		return "", false, nil
	}
	prevAddr = st.Addr
	if !isProcessAlive(st.PID) {
		_ = os.Remove(serverStatePath(dataPath))
		return prevAddr, false, nil
	}
	if err := checkWorkingGuard(st.Addr, force); err != nil {
		return prevAddr, true, err
	}

	if err := syscall.Kill(st.PID, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
		return prevAddr, true, fmt.Errorf("send SIGTERM to pid %d: %w", st.PID, err)
	}
	if !waitForProcessExit(st.PID, 8*time.Second) {
		if force {
			_ = syscall.Kill(st.PID, syscall.SIGKILL)
			_ = waitForProcessExit(st.PID, 2*time.Second)
		} else {
			return prevAddr, true, fmt.Errorf("等待进程 pid=%d 退出超时，可加 --force 强制结束", st.PID)
		}
	}
	_ = os.Remove(serverStatePath(dataPath))
	if out != nil {
		fmt.Fprintf(out, "已停止 Clowder AI (pid=%d)\n", st.PID)
	}
	return prevAddr, true, nil
}

func runStartCLI(args []string, defaultDB string, out io.Writer) error {
	fs := flag.NewFlagSet("start", flag.ContinueOnError)
	fs.SetOutput(out)
	addr := fs.String("addr", defaultListenAddr, "HTTP listen address")
	dataPath := fs.String("data", defaultDB, "SQLite database path")
	autostart := fs.Bool("autostart", false, "Install and start OS autostart service (launchd / systemd)")
	if err := fs.Parse(args); err != nil {
		return err
	}

	absData, err := filepath.Abs(*dataPath)
	if err != nil {
		return err
	}

	if *autostart {
		return installOSService(*addr, absData, out)
	}

	// If OS autostart service is already configured for default/matching data dir, start via OS manager.
	if svc, ok := detectInstalledOSService(); ok && sameCleanPath(svc.DataPath, absData) {
		if st, err := readServerState(absData); err == nil && isProcessAlive(st.PID) {
			if _, healthy := queryServerHealth(st.Addr); healthy {
				fmt.Fprintf(out, "Clowder AI 已在运行中 (pid=%d, %s，开机自启托管)\n", st.PID, normalizeLoopbackURL(st.Addr))
				return nil
			}
		}
		return startOSService(svc, out)
	}

	if st, err := readServerState(absData); err == nil && isProcessAlive(st.PID) {
		if _, healthy := queryServerHealth(st.Addr); healthy {
			fmt.Fprintf(out, "Clowder AI 已在运行中 (pid=%d, %s)\n", st.PID, normalizeLoopbackURL(st.Addr))
			return nil
		}
	}

	exe, err := resolveExecutablePath()
	if err != nil {
		return err
	}
	return startDetachedServer(exe, *addr, absData, out)
}

func runStopCLI(args []string, defaultDB string, out io.Writer) error {
	fs := flag.NewFlagSet("stop", flag.ContinueOnError)
	fs.SetOutput(out)
	dataPath := fs.String("data", defaultDB, "SQLite database path")
	force := fs.Bool("force", false, "Force stop even if topics are currently working")
	if err := fs.Parse(args); err != nil {
		return err
	}
	absData, err := filepath.Abs(*dataPath)
	if err != nil {
		return err
	}

	if svc, ok := detectInstalledOSService(); ok && sameCleanPath(svc.DataPath, absData) {
		if st, err := readServerState(absData); err == nil && isProcessAlive(st.PID) {
			if err := checkWorkingGuard(st.Addr, *force); err != nil {
				return err
			}
		}
		return stopOSService(svc, out)
	}

	_, wasRunning, err := stopRunningServer(absData, *force, out)
	if err != nil {
		return err
	}
	if !wasRunning {
		fmt.Fprintln(out, "Clowder AI 当前未在运行")
	}
	return nil
}

func runRestartCLI(args []string, defaultDB string, out io.Writer) error {
	fs := flag.NewFlagSet("restart", flag.ContinueOnError)
	fs.SetOutput(out)
	addr := fs.String("addr", "", "HTTP listen address (defaults to previous addr or 127.0.0.1:3030)")
	dataPath := fs.String("data", defaultDB, "SQLite database path")
	force := fs.Bool("force", false, "Force restart even if topics are currently working")
	if err := fs.Parse(args); err != nil {
		return err
	}
	absData, err := filepath.Abs(*dataPath)
	if err != nil {
		return err
	}

	if svc, ok := detectInstalledOSService(); ok && sameCleanPath(svc.DataPath, absData) {
		targetAddr := svc.Addr
		if targetAddr == "" {
			targetAddr = defaultListenAddr
		}
		if st, err := readServerState(absData); err == nil && isProcessAlive(st.PID) {
			if err := checkWorkingGuard(st.Addr, *force); err != nil {
				return err
			}
			targetAddr = st.Addr
		}
		if strings.TrimSpace(*addr) != "" && *addr != svc.Addr {
			// Address changed: reinstall service plist/unit with new addr.
			return installOSService(*addr, absData, out)
		}
		return restartOSService(svc, targetAddr, out)
	}

	prevAddr, _, err := stopRunningServer(absData, *force, out)
	if err != nil {
		return err
	}
	targetAddr := strings.TrimSpace(*addr)
	if targetAddr == "" {
		if prevAddr != "" {
			targetAddr = prevAddr
		} else {
			targetAddr = defaultListenAddr
		}
	}
	exe, err := resolveExecutablePath()
	if err != nil {
		return err
	}
	return startDetachedServer(exe, targetAddr, absData, out)
}

func runStatusCLI(args []string, defaultDB string, out io.Writer) error {
	fs := flag.NewFlagSet("status", flag.ContinueOnError)
	fs.SetOutput(out)
	dataPath := fs.String("data", defaultDB, "SQLite database path")
	if err := fs.Parse(args); err != nil {
		return err
	}
	absData, err := filepath.Abs(*dataPath)
	if err != nil {
		return err
	}

	st, stateErr := readServerState(absData)
	svc, svcInstalled := detectInstalledOSService()
	svcMatches := svcInstalled && sameCleanPath(svc.DataPath, absData)

	running := false
	var h healthSnapshot
	if stateErr == nil && isProcessAlive(st.PID) {
		var ok bool
		h, ok = queryServerHealth(st.Addr)
		running = ok || isProcessAlive(st.PID)
	}

	if running {
		fmt.Fprintf(out, "状态：运行中 (pid=%d)\n", st.PID)
		fmt.Fprintf(out, "地址：%s\n", normalizeLoopbackURL(st.Addr))
		runningVer := h.Version
		if runningVer == "" {
			runningVer = st.Version
		}
		if runningVer == "" {
			runningVer = "unknown"
		}
		if runningVer != version {
			fmt.Fprintf(out, "版本：运行中 %s / 磁盘二进制 %s（可执行 clowder restart 生效）\n", runningVer, version)
		} else {
			fmt.Fprintf(out, "版本：%s\n", runningVer)
		}
		if working, err := queryWorkingTopics(st.Addr); err == nil {
			if len(working) > 0 {
				fmt.Fprintf(out, "干活中：%d 个话题（%s）\n", len(working), strings.Join(working, "、"))
			} else {
				fmt.Fprintln(out, "干活中：0（空闲，可安全重启/更新）")
			}
		}
	} else {
		fmt.Fprintln(out, "状态：未运行")
		fmt.Fprintf(out, "版本：%s\n", version)
	}

	if svcMatches {
		fmt.Fprintf(out, "开机自启：已安装（%s）\n", svc.Manager)
	} else {
		fmt.Fprintln(out, "开机自启：未安装（可用 clowder service install 开启）")
	}
	fmt.Fprintf(out, "数据：%s\n", absData)
	fmt.Fprintf(out, "日志：%s\n", serverLogPath(absData))
	return nil
}

func runLogsCLI(args []string, defaultDB string, out io.Writer) error {
	fs := flag.NewFlagSet("logs", flag.ContinueOnError)
	fs.SetOutput(out)
	dataPath := fs.String("data", defaultDB, "SQLite database path")
	lines := fs.Int("n", 80, "Number of recent log lines to show")
	follow := fs.Bool("f", false, "Follow log output")
	if err := fs.Parse(args); err != nil {
		return err
	}
	absData, err := filepath.Abs(*dataPath)
	if err != nil {
		return err
	}
	logPath := serverLogPath(absData)
	f, err := os.Open(logPath)
	if err != nil {
		if os.IsNotExist(err) {
			fmt.Fprintf(out, "暂无日志文件：%s\n", logPath)
			return nil
		}
		return err
	}
	defer f.Close()

	if err := printLastLines(f, *lines, out); err != nil {
		return err
	}
	if !*follow {
		return nil
	}

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	buf := make([]byte, 8192)
	for {
		n, readErr := f.Read(buf)
		if n > 0 {
			_, _ = out.Write(buf[:n])
		}
		if readErr != nil && !errors.Is(readErr, io.EOF) {
			return readErr
		}
		select {
		case <-sigCh:
			return nil
		case <-time.After(250 * time.Millisecond):
		}
	}
}

func printLastLines(r io.Reader, limit int, out io.Writer) error {
	if limit <= 0 {
		limit = 80
	}
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	ring := make([]string, 0, limit)
	for scanner.Scan() {
		if len(ring) < limit {
			ring = append(ring, scanner.Text())
		} else {
			copy(ring, ring[1:])
			ring[len(ring)-1] = scanner.Text()
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	for _, line := range ring {
		if _, err := fmt.Fprintln(out, line); err != nil {
			return err
		}
	}
	return nil
}

func sameCleanPath(a, b string) bool {
	if strings.TrimSpace(a) == "" || strings.TrimSpace(b) == "" {
		return false
	}
	aa, err1 := filepath.Abs(a)
	bb, err2 := filepath.Abs(b)
	if err1 != nil {
		aa = filepath.Clean(a)
	}
	if err2 != nil {
		bb = filepath.Clean(b)
	}
	return aa == bb
}
