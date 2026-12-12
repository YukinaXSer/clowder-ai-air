package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/liu-zhengdong/clowder-ai/internal/engine"
	"github.com/liu-zhengdong/clowder-ai/internal/runtime"
	"github.com/liu-zhengdong/clowder-ai/internal/store"
)

func TestHTTPAndSSEEndToEnd(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "http.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	_, err = st.CreateAgent(ctx, store.Agent{
		ID: "claude", Name: "claude", DisplayName: "Claude", Adapter: "mock", Aliases: []string{"claude"}, Available: true,
	})
	if err != nil {
		t.Fatalf("create agent: %v", err)
	}

	reg := runtime.NewDefaultRegistry()
	eng := engine.New(st, reg)
	srv := New(st, eng, reg)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Create thread.
	resp, err := http.Post(ts.URL+"/api/v1/threads", "application/json", strings.NewReader(`{"title":"测试帖","projectPath":"/tmp"}`))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("create thread failed: err=%v status=%v", err, resp.StatusCode)
	}
	var th store.Thread
	_ = json.NewDecoder(resp.Body).Decode(&th)
	_ = resp.Body.Close()

	// 2. Subscribe to SSE before posting message.
	sseCtx, sseCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer sseCancel()
	sseReq, _ := http.NewRequestWithContext(sseCtx, http.MethodGet, ts.URL+"/api/v1/threads/"+th.ID+"/events", nil)
	sseResp, err := http.DefaultClient.Do(sseReq)
	if err != nil {
		t.Fatalf("sse connect: %v", err)
	}
	defer sseResp.Body.Close()

	gotDone := make(chan bool, 1)
	go func() {
		scanner := bufio.NewScanner(sseResp.Body)
		for scanner.Scan() {
			if strings.HasPrefix(scanner.Text(), "event: message_done") {
				gotDone <- true
				return
			}
		}
	}()

	// 3. Post message.
	postBody, _ := json.Marshal(map[string]string{"content": "@claude 你好"})
	postResp, err := http.Post(ts.URL+"/api/v1/threads/"+th.ID+"/messages", "application/json", bytes.NewReader(postBody))
	if err != nil || postResp.StatusCode != http.StatusCreated {
		t.Fatalf("post message failed: err=%v status=%v", err, postResp.StatusCode)
	}
	_ = postResp.Body.Close()

	select {
	case <-gotDone:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for SSE message_done")
	}
	eng.Wait()

	// 4. Verify persisted messages.
	listResp, err := http.Get(ts.URL + "/api/v1/threads/" + th.ID + "/messages")
	if err != nil || listResp.StatusCode != http.StatusOK {
		t.Fatalf("list messages failed: %v", err)
	}
	var listData struct {
		Messages []store.Message `json:"messages"`
	}
	_ = json.NewDecoder(listResp.Body).Decode(&listData)
	_ = listResp.Body.Close()

	if len(listData.Messages) != 2 || listData.Messages[1].Status != store.StatusComplete {
		t.Fatalf("expected 2 completed messages, got: %+v", listData.Messages)
	}
}
