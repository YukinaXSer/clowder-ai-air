//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/liu-zhengdong/clowder-ai/internal/localserver"
)

// TestHotReloadPreservesRunningSession verifies real multi-process zero-downtime hot
// handover: an old `clowder serve` process running a live mock turn hands its TCP socket
// to a newly compiled successor via `clowder reload`, keeps the turn alive without marking
// it interrupted, and exits cleanly once the turn finishes.
func TestHotReloadPreservesRunningSession(t *testing.T) {
	tmpDir := t.TempDir()
	binOld := filepath.Join(tmpDir, "clowder-v1")
	binNew := filepath.Join(tmpDir, "clowder-v2")

	buildBin := func(outPath, ver string) {
		t.Helper()
		cmd := exec.Command("go", "build", "-ldflags", "-X main.version="+ver, "-o", outPath, ".")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("build %s failed: %v\n%s", ver, err, string(out))
		}
	}
	buildBin(binOld, "v2.0.0-old")
	buildBin(binNew, "v2.0.0-new")

	dbPath := filepath.Join(tmpDir, "clowder.db")

	// Start old server on an ephemeral loopback port.
	oldCmd := exec.Command(binOld, "serve", "--addr", "127.0.0.1:0", "--data", dbPath)
	oldCmd.Env = append(os.Environ(), "CLOWDER_MOCK_DELAY_MS=1800")
	var oldLog bytes.Buffer
	oldCmd.Stdout = &oldLog
	oldCmd.Stderr = &oldLog
	if err := oldCmd.Start(); err != nil {
		t.Fatalf("start old server: %v", err)
	}
	oldExited := make(chan error, 1)
	go func() { oldExited <- oldCmd.Wait() }()

	// Wait for server.json and healthy endpoint.
	var st *localserver.State
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if s, err := localserver.ReadState(dbPath); err == nil && s.PID == oldCmd.Process.Pid && s.Addr != "" {
			if h, ok := localserver.QueryHealth(s.Addr); ok && h.Version == "v2.0.0-old" {
				st = s
				break
			}
		}
		time.Sleep(80 * time.Millisecond)
	}
	if st == nil {
		_ = oldCmd.Process.Kill()
		t.Fatalf("old server did not become healthy; log:\n%s", oldLog.String())
	}
	baseURL := localserver.NormalizeLoopbackURL(st.Addr)

	// Ensure we clean up whichever new server takes over.
	t.Cleanup(func() {
		if cur, err := localserver.ReadState(dbPath); err == nil && cur.PID > 0 && cur.PID != oldCmd.Process.Pid {
			_ = stopServerProcess(cur.PID, true)
		}
		_ = oldCmd.Process.Kill()
	})

	// Create a mock agent and a topic, then post a message so a turn is actively running.
	postJSON := func(path string, body any) map[string]any {
		t.Helper()
		b, _ := json.Marshal(body)
		resp, err := http.Post(baseURL+path, "application/json", bytes.NewReader(b))
		if err != nil {
			t.Fatalf("POST %s: %v", path, err)
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			t.Fatalf("POST %s HTTP %d: %v", path, resp.StatusCode, out)
		}
		return out
	}

	agResp := postJSON("/api/v1/agents", map[string]any{
		"name":        "slowcat",
		"displayName": "SlowCat",
		"adapter":     "mock",
		"available":   true,
	})
	agentID, _ := agResp["id"].(string)
	if agentID == "" {
		t.Fatalf("missing mock agent id: %v", agResp)
	}

	tpResp := postJSON("/api/v1/topics", map[string]any{
		"title":             "Self-Edit Hot Reload Test",
		"preferredAgentIds": []string{agentID},
	})
	topicID, _ := tpResp["id"].(string)
	if topicID == "" {
		t.Fatalf("missing topic id: %v", tpResp)
	}

	// Trigger a slow mock turn (1800ms via CLOWDER_MOCK_DELAY_MS) so it is genuinely
	// in-flight when `clowder reload` runs.
	postJSON("/api/v1/topics/"+topicID+"/messages", map[string]any{
		"content": "@slowcat please run self-reload test",
	})
	time.Sleep(150 * time.Millisecond)

	// Trigger `clowder reload` using the NEW binary!
	reloadCmd := exec.Command(binNew, "reload", "--data", dbPath, "--no-desktop", "--timeout", "20s")
	reloadOut, err := reloadCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("clowder reload failed: %v\noutput:\n%s\nold log:\n%s", err, string(reloadOut), oldLog.String())
	}
	if !strings.Contains(string(reloadOut), "热重启完成") || !strings.Contains(string(reloadOut), "v2.0.0-new") {
		t.Fatalf("unexpected reload output:\n%s", string(reloadOut))
	}
	if !strings.Contains(string(reloadOut), "后台静默排空 1 个活跃话题") {
		t.Fatalf("expected draining 1 active topic in reload output, got:\n%s", string(reloadOut))
	}

	// Immediately verify the SAME port is now served by v2.0.0-new with ZERO downtime!
	h, ok := localserver.QueryHealth(st.Addr)
	if !ok || h.Version != "v2.0.0-new" {
		t.Fatalf("expected v2.0.0-new on %s immediately after reload, got ok=%v health=%+v", st.Addr, ok, h)
	}

	// Verify server.json now points to the new PID.
	newSt, err := localserver.ReadState(dbPath)
	if err != nil || newSt.PID == oldCmd.Process.Pid || newSt.Version != "v2.0.0-new" {
		t.Fatalf("unexpected server.json after handover: %+v err=%v", newSt, err)
	}

	// Wait for old process to finish draining and exit cleanly with code 0.
	select {
	case exitErr := <-oldExited:
		if exitErr != nil {
			t.Fatalf("old process exited with error: %v\nlog:\n%s", exitErr, oldLog.String())
		}
	case <-time.After(15 * time.Second):
		t.Fatalf("timed out waiting for old process to drain and exit\nlog:\n%s", oldLog.String())
	}

	// Verify the agent's reply completed cleanly (NOT interrupted / NOT error).
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+"/api/v1/topics/"+topicID+"/messages", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("list messages from new server: %v", err)
	}
	defer resp.Body.Close()
	var msgList struct {
		Messages []struct {
			SenderType string `json:"senderType"`
			Status     string `json:"status"`
			Content    string `json:"content"`
		} `json:"messages"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&msgList); err != nil {
		t.Fatalf("decode messages: %v", err)
	}
	foundComplete := false
	for _, m := range msgList.Messages {
		if m.SenderType == "agent" {
			if m.Status == "interrupted" || m.Status == "error" {
				t.Fatalf("agent message was interrupted/errored during hot reload: %+v", m)
			}
			if m.Status == "complete" {
				foundComplete = true
			}
		}
	}
	if !foundComplete {
		t.Fatalf("expected completed agent reply after hot reload drain, got %+v", msgList.Messages)
	}
}
