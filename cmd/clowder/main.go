package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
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
	switch {
	case len(os.Args) >= 2 && os.Args[1] == "db":
		err = runDBCLI(os.Args[2:], defaultDB, os.Stdin, os.Stdout)
	case len(os.Args) >= 2 && os.Args[1] == "session":
		err = runSessionCLI(os.Args[2:], defaultDB, os.Stdout)
	case len(os.Args) >= 2 && os.Args[1] == "peer":
		err = runPeerCLI(os.Args[2:])
	case len(os.Args) >= 2 && os.Args[1] == "ping":
		err = runPingCLI(os.Args[2:])
	default:
		runServer(defaultDB)
	}
	if err != nil && err != flag.ErrHelp {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func runServer(defaultDB string) {
	addr := flag.String("addr", "127.0.0.1:3030", "HTTP listen address")
	dataPath := flag.String("data", defaultDB, "SQLite database path")
	flag.Parse()

	st, err := store.Open(*dataPath)
	if err != nil {
		log.Fatalf("open store: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	if n, err := st.MarkInterruptedStreamingMessages(ctx); err != nil {
		log.Printf("warn: mark interrupted messages: %v", err)
	} else if n > 0 {
		log.Printf("recovered %d interrupted streaming message(s) from previous run", n)
	}

	if err := st.SeedDefaultAgents(ctx); err != nil {
		log.Fatalf("seed default agents: %v", err)
	}

	// Ensure current working directory is available as an initial project when projects list is empty.
	if projs, err := st.ListProjects(ctx); err == nil && len(projs) == 0 {
		if wd, err := os.Getwd(); err == nil {
			_, _ = st.EnsureProject(ctx, "", wd)
		}
	}

	reg := runtime.NewDefaultRegistry()
	eng := engine.New(st, reg, engine.NewOpenAICompatDecider())
	exePath, _ := os.Executable()
	absData, err := filepath.Abs(*dataPath)
	if err != nil {
		log.Fatal(err)
	}
	eng.SetCLIEnv(normalizeLoopbackURL(*addr), exePath, absData)
	srv := server.New(st, eng, reg)
	defer srv.Close()

	httpSrv := &http.Server{
		Addr:              *addr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Printf("Clowder AI v2 listening on http://%s (db: %s)", *addr, *dataPath)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("http server: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop

	log.Println("shutting down...")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdownCtx)
	eng.Wait()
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
