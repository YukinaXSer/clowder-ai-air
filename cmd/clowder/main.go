package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/liu-zhengdong/clowder-ai/internal/engine"
	"github.com/liu-zhengdong/clowder-ai/internal/runtime"
	"github.com/liu-zhengdong/clowder-ai/internal/server"
	"github.com/liu-zhengdong/clowder-ai/internal/store"
)

func main() {
	home, _ := os.UserHomeDir()
	defaultDB := filepath.Join(home, ".clowder-v2", "clowder.db")
	var err error
	sub := ""
	if len(os.Args) >= 2 {
		sub = os.Args[1]
	}
	switch sub {
	case "serve":
		err = runServer(os.Args[2:], defaultDB)
	case "start":
		err = runStartCLI(os.Args[2:], defaultDB, os.Stdout)
	case "stop":
		err = runStopCLI(os.Args[2:], defaultDB, os.Stdout)
	case "restart":
		err = runRestartCLI(os.Args[2:], defaultDB, os.Stdout)
	case "status":
		err = runStatusCLI(os.Args[2:], defaultDB, os.Stdout)
	case "logs":
		err = runLogsCLI(os.Args[2:], defaultDB, os.Stdout)
	case "service":
		err = runServiceCLI(os.Args[2:], defaultDB, os.Stdout)
	case "update":
		err = runUpdateCLI(os.Args[2:], defaultDB, os.Stdout)
	case "version", "-v", "--version":
		err = runVersionCLI(os.Stdout)
	case "help", "-h", "--help":
		printMainHelp(os.Stdout)
	case "db":
		err = runDBCLI(os.Args[2:], defaultDB, os.Stdin, os.Stdout)
	case "session":
		err = runSessionCLI(os.Args[2:], defaultDB, os.Stdout)
	case "peer":
		err = runPeerCLI(os.Args[2:])
	case "ping":
		err = runPingCLI(os.Args[2:])
	default:
		if sub != "" && !strings.HasPrefix(sub, "-") {
			err = fmt.Errorf("unknown command %q (run `clowder help` for usage)", sub)
		} else {
			err = runServer(os.Args[1:], defaultDB)
		}
	}
	if err != nil && err != flag.ErrHelp {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func printMainHelp(out io.Writer) {
	fmt.Fprintf(out, `%s

用法:
  clowder [serve] [--addr 127.0.0.1:3030] [--data ~/.clowder-v2/clowder.db]
  clowder start   [--addr ...] [--data ...] [--autostart]   后台启动服务
  clowder stop    [--data ...] [--force]                    停止后台服务
  clowder restart [--addr ...] [--data ...] [--force]       重启后台服务
  clowder status  [--data ...]                              查看运行状态与版本
  clowder logs    [--data ...] [-n 80] [-f]                 查看后台日志
  clowder service <install|uninstall|status>                管理开机自启（launchd / systemd）
  clowder update  [--check] [--version vX.Y.Z] [--from-source] [--force] [--no-restart]
  clowder version                                           查看当前版本

内部/协作子命令:
  clowder db / session / peer / ping
`, formatVersionString())
}

func runServer(args []string, defaultDB string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	addr := fs.String("addr", defaultListenAddr, "HTTP listen address")
	dataPath := fs.String("data", defaultDB, "SQLite database path")
	if err := fs.Parse(args); err != nil {
		return err
	}

	absData, err := filepath.Abs(*dataPath)
	if err != nil {
		return err
	}

	st, err := store.Open(absData)
	if err != nil {
		return fmt.Errorf("open store: %w", err)
	}
	defer st.Close()

	ctx := context.Background()
	if n, err := st.MarkInterruptedStreamingMessages(ctx); err != nil {
		log.Printf("warn: mark interrupted messages: %v", err)
	} else if n > 0 {
		log.Printf("recovered %d interrupted streaming message(s) from previous run", n)
	}

	if err := st.SeedDefaultAgents(ctx); err != nil {
		return fmt.Errorf("seed default agents: %w", err)
	}

	// Ensure current working directory is available as an initial project when projects list is empty.
	if projs, err := st.ListProjects(ctx); err == nil && len(projs) == 0 {
		if wd, err := os.Getwd(); err == nil {
			_, _ = st.EnsureProject(ctx, "", wd)
		}
	}

	reg := runtime.NewDefaultRegistry()
	eng := engine.New(st, reg, engine.NewOpenAICompatDecider())
	exePath, _ := resolveExecutablePath()
	eng.SetCLIEnv(normalizeLoopbackURL(*addr), exePath, absData)
	srv := server.New(st, eng, reg)
	srv.SetVersion(version)
	defer srv.Close()

	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return fmt.Errorf("listen %s: %w", *addr, err)
	}

	if err := writeServerState(absData, serverState{
		PID:       os.Getpid(),
		Addr:      *addr,
		DataPath:  absData,
		Version:   version,
		StartedAt: time.Now().UTC().Format(time.RFC3339),
		LogPath:   serverLogPath(absData),
	}); err != nil {
		log.Printf("warn: write server state: %v", err)
	}
	defer removeServerStateIfOwner(absData, os.Getpid())

	httpSrv := &http.Server{
		Addr:              *addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	serveErr := make(chan error, 1)
	go func() {
		log.Printf("Clowder AI %s listening on %s (db: %s)", version, normalizeLoopbackURL(*addr), absData)
		if err := httpSrv.Serve(ln); err != nil && err != http.ErrServerClosed {
			serveErr <- err
		}
		close(serveErr)
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(stop)

	select {
	case err := <-serveErr:
		return err
	case <-stop:
	}

	log.Println("shutting down...")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdownCtx)
	eng.Wait()
	return nil
}

func normalizeLoopbackURL(addr string) string {
	addr = strings.TrimSpace(addr)
	if strings.HasPrefix(addr, ":") {
		return "http://127.0.0.1" + addr
	}
	if strings.HasPrefix(addr, "0.0.0.0:") {
		return "http://127.0.0.1:" + strings.TrimPrefix(addr, "0.0.0.0:")
	}
	if strings.HasPrefix(addr, "[::]:") {
		return "http://127.0.0.1:" + strings.TrimPrefix(addr, "[::]:")
	}
	if !strings.HasPrefix(addr, "http://") && !strings.HasPrefix(addr, "https://") {
		return "http://" + addr
	}
	return addr
}

func runPeerCLI(args []string) error {
	if len(args) == 0 || args[0] != "send" {
		return fmt.Errorf("usage: clowder peer send <toAgent> <message>")
	}
	fs := flag.NewFlagSet("peer send", flag.ContinueOnError)
	apiURL := fs.String("api", os.Getenv("CLOWDER_API_URL"), "Clowder API base URL")
	topicID := fs.String("topic", os.Getenv("CLOWDER_TOPIC_ID"), "Topic ID")
	fromAgent := fs.String("from", os.Getenv("CLOWDER_AGENT_ID"), "Sender agent ID")
	if err := fs.Parse(args[1:]); err != nil {
		return err
	}

	rest := fs.Args()
	if len(rest) < 1 {
		return fmt.Errorf("usage: clowder peer send <toAgent> <message>")
	}
	toAgent := strings.TrimSpace(rest[0])
	var content string
	if len(rest) >= 2 && rest[1] != "-" {
		content = strings.Join(rest[1:], " ")
	} else {
		b, err := io.ReadAll(io.LimitReader(os.Stdin, 256*1024))
		if err != nil {
			return fmt.Errorf("read message from stdin: %w", err)
		}
		content = string(b)
	}
	content = strings.TrimSpace(content)
	if content == "" {
		return fmt.Errorf("message content cannot be empty")
	}
	if strings.TrimSpace(*apiURL) == "" || strings.TrimSpace(*topicID) == "" || strings.TrimSpace(*fromAgent) == "" {
		return fmt.Errorf("missing CLOWDER_API_URL, CLOWDER_TOPIC_ID, or CLOWDER_AGENT_ID environment variables")
	}

	payload, err := json.Marshal(map[string]string{
		"fromAgentId": strings.TrimSpace(*fromAgent),
		"toAgentId":   toAgent,
		"content":     content,
	})
	if err != nil {
		return err
	}

	endpoint := strings.TrimRight(strings.TrimSpace(*apiURL), "/") + "/api/v1/topics/" + url.PathEscape(strings.TrimSpace(*topicID)) + "/dm"
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Post(endpoint, "application/json", bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("send peer DM: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var errResp struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(body, &errResp) == nil && errResp.Error != "" {
			return fmt.Errorf("peer DM rejected: %s", errResp.Error)
		}
		return fmt.Errorf("peer DM HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var res struct {
		Delivered string `json:"delivered"`
		ToAgentID string `json:"toAgentId"`
	}
	_ = json.Unmarshal(body, &res)
	switch res.Delivered {
	case "steered":
		fmt.Printf("已实时注入 @%s 当前执行步骤（steered）\n", res.ToAgentID)
	case "queued":
		fmt.Printf("对方暂不支持中途注入，已排入 @%s 私聊队列（本轮结束后立即处理）\n", res.ToAgentID)
	case "woken":
		fmt.Printf("已唤醒空闲中的 @%s 处理私聊（仅记录在私聊折叠区）\n", res.ToAgentID)
	default:
		fmt.Printf("已发送私聊给 @%s\n", toAgent)
	}
	return nil
}

func runPingCLI(args []string) error {
	fs := flag.NewFlagSet("ping", flag.ContinueOnError)
	apiURL := fs.String("api", os.Getenv("CLOWDER_API_URL"), "Clowder API base URL")
	topicID := fs.String("topic", os.Getenv("CLOWDER_TOPIC_ID"), "Topic ID")
	fromAgent := fs.String("from", os.Getenv("CLOWDER_AGENT_ID"), "Sender agent ID")
	if err := fs.Parse(args); err != nil {
		return err
	}

	rest := fs.Args()
	var reason string
	if len(rest) >= 1 && rest[0] != "-" {
		reason = strings.Join(rest, " ")
	} else if len(rest) == 1 && rest[0] == "-" {
		b, err := io.ReadAll(io.LimitReader(os.Stdin, 64*1024))
		if err != nil {
			return fmt.Errorf("read reason from stdin: %w", err)
		}
		reason = string(b)
	}
	reason = strings.TrimSpace(reason)
	if strings.TrimSpace(*apiURL) == "" || strings.TrimSpace(*topicID) == "" {
		return fmt.Errorf("missing CLOWDER_API_URL or CLOWDER_TOPIC_ID environment variables")
	}

	payload, err := json.Marshal(map[string]string{
		"fromAgentId": strings.TrimSpace(*fromAgent),
		"reason":      reason,
	})
	if err != nil {
		return err
	}

	endpoint := strings.TrimRight(strings.TrimSpace(*apiURL), "/") + "/api/v1/topics/" + url.PathEscape(strings.TrimSpace(*topicID)) + "/ping"
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Post(endpoint, "application/json", bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("ping human: %w", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var errResp struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(body, &errResp) == nil && errResp.Error != "" {
			return fmt.Errorf("ping human rejected: %s", errResp.Error)
		}
		return fmt.Errorf("ping human HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var res struct {
		Reason string `json:"reason"`
	}
	_ = json.Unmarshal(body, &res)
	if res.Reason != "" {
		fmt.Printf("已 @ 人类并将本话题标为「等你回复」：%s\n", res.Reason)
	} else {
		fmt.Println("已 @ 人类并将本话题标为「等你回复」")
	}
	return nil
}
