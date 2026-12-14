package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/liu-zhengdong/clowder-ai/internal/engine"
	"github.com/liu-zhengdong/clowder-ai/internal/runtime"
	"github.com/liu-zhengdong/clowder-ai/internal/store"
)

func TestHTTPTopicSSEAndDecisionEndToEnd(t *testing.T) {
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
	eng := engine.New(st, reg, nil)
	srv := New(st, eng, reg)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// 1. Create multi-project topic.
	resp, err := http.Post(ts.URL+"/api/v1/topics", "application/json", strings.NewReader(`{"title":"跨仓测试","projectPaths":["/tmp/repoA","/tmp/repoB"]}`))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("create topic failed: err=%v status=%v", err, resp.StatusCode)
	}
	var tp store.Topic
	_ = json.NewDecoder(resp.Body).Decode(&tp)
	_ = resp.Body.Close()
	if len(tp.Projects) != 2 {
		t.Fatalf("expected 2 attached projects, got %+v", tp.Projects)
	}

	// 2. Subscribe to SSE before posting message.
	sseCtx, sseCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer sseCancel()
	sseReq, _ := http.NewRequestWithContext(sseCtx, http.MethodGet, ts.URL+"/api/v1/topics/"+tp.ID+"/events", nil)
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
	postBody, _ := json.Marshal(map[string]string{"content": "@claude 你好", "senderName": "政东"})
	postResp, err := http.Post(ts.URL+"/api/v1/topics/"+tp.ID+"/messages", "application/json", bytes.NewReader(postBody))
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

	// 4. Verify checklist + scene endpoint.
	clResp, err := http.Post(ts.URL+"/api/v1/topics/"+tp.ID+"/checklist", "application/json", strings.NewReader(`{"text":"核对单测","ownerId":"claude"}`))
	if err != nil || clResp.StatusCode != http.StatusCreated {
		t.Fatalf("create checklist failed: err=%v status=%v", err, clResp.StatusCode)
	}
	_ = clResp.Body.Close()

	sceneResp, err := http.Get(ts.URL + "/api/v1/topics/" + tp.ID + "/scene")
	if err != nil || sceneResp.StatusCode != http.StatusOK {
		t.Fatalf("get scene failed: err=%v", err)
	}
	var scene engine.SceneSnapshot
	_ = json.NewDecoder(sceneResp.Body).Decode(&scene)
	_ = sceneResp.Body.Close()
	if len(scene.Checklist) != 1 || scene.Checklist[0].Text != "核对单测" {
		t.Fatalf("unexpected scene checklist: %+v", scene.Checklist)
	}

	// 5. Verify activeAgents serializes as JSON [] (never null) when idle.
	msgResp, err := http.Get(ts.URL + "/api/v1/topics/" + tp.ID + "/messages")
	if err != nil {
		t.Fatalf("get messages: %v", err)
	}
	var raw map[string]any
	_ = json.NewDecoder(msgResp.Body).Decode(&raw)
	_ = msgResp.Body.Close()
	if _, ok := raw["activeAgents"].([]any); !ok {
		t.Fatalf("expected activeAgents to be JSON array, got %#v", raw["activeAgents"])
	}
}

func TestHTTPPeerDMEndpoint(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "dm.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	_, _ = st.CreateAgent(ctx, store.Agent{ID: "claude", Name: "claude", DisplayName: "Claude", Adapter: "mock", Available: true})
	_, _ = st.CreateAgent(ctx, store.Agent{ID: "codex", Name: "codex", DisplayName: "Codex", Adapter: "mock", Available: true})

	reg := runtime.NewDefaultRegistry()
	eng := engine.New(st, reg, nil)
	srv := New(st, eng, reg)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	tp, _ := st.CreateTopic(ctx, store.Topic{Title: "DM HTTP"}, nil)
	dmResp, err := http.Post(
		ts.URL+"/api/v1/topics/"+tp.ID+"/dm",
		"application/json",
		strings.NewReader(`{"fromAgentId":"claude","toAgentId":"codex","content":"字段名用 user_id"}`),
	)
	if err != nil || dmResp.StatusCode != http.StatusCreated {
		t.Fatalf("post dm failed: err=%v status=%v", err, dmResp.StatusCode)
	}
	var out engine.PeerDMResult
	_ = json.NewDecoder(dmResp.Body).Decode(&out)
	_ = dmResp.Body.Close()

	if out.Delivered != "woken" || out.Message.Channel != store.ChannelDM || out.Message.RecipientAgentID != "codex" {
		t.Fatalf("unexpected dm result: %+v", out)
	}
	eng.Wait()

	msgs, _ := st.ListMessages(ctx, tp.ID, 0)
	if len(msgs) < 2 || msgs[0].Channel != store.ChannelDM || msgs[1].Channel != store.ChannelDM {
		t.Fatalf("expected DM + quiet DM reply in dm channel, got %+v", msgs)
	}
}

func TestHTTPFSTreeAndPickEndpoints(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "fs.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	reg := runtime.NewDefaultRegistry()
	eng := engine.New(st, reg, nil)
	srv := New(st, eng, reg)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Build a sample repo dir with ignored entries and mixed files/dirs.
	root := t.TempDir()
	for _, d := range []string{".git", "node_modules", "web", "cmd"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{".DS_Store", "README.md", "AGENTS.md"} {
		if err := os.WriteFile(filepath.Join(root, f), []byte("ok"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// Missing path returns 400.
	badResp, err := http.Get(ts.URL + "/api/v1/fs/tree")
	if err != nil || badResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 on missing path, got err=%v status=%v", err, badResp.StatusCode)
	}
	_ = badResp.Body.Close()

	// Valid dir returns dirs first then files, excluding ignored names.
	treeResp, err := http.Get(ts.URL + "/api/v1/fs/tree?path=" + url.QueryEscape(root))
	if err != nil || treeResp.StatusCode != http.StatusOK {
		t.Fatalf("get tree failed: err=%v status=%v", err, treeResp.StatusCode)
	}
	var tree struct {
		Entries []struct {
			Name  string `json:"name"`
			IsDir bool   `json:"isDir"`
		} `json:"entries"`
	}
	_ = json.NewDecoder(treeResp.Body).Decode(&tree)
	_ = treeResp.Body.Close()
	if len(tree.Entries) != 4 {
		t.Fatalf("expected 4 filtered entries, got %+v", tree.Entries)
	}
	if tree.Entries[0].Name != "cmd" || !tree.Entries[0].IsDir ||
		tree.Entries[1].Name != "web" || !tree.Entries[1].IsDir ||
		tree.Entries[2].Name != "AGENTS.md" || tree.Entries[2].IsDir ||
		tree.Entries[3].Name != "README.md" || tree.Entries[3].IsDir {
		t.Fatalf("unexpected tree order/entries: %+v", tree.Entries)
	}

	// Pick endpoint: picked path, canceled, unsupported.
	srv.pickDirFn = func(_ context.Context) (string, error) {
		return root + "/", nil
	}
	p1, err := http.Post(ts.URL+"/api/v1/fs/pick", "application/json", nil)
	if err != nil || p1.StatusCode != http.StatusOK {
		t.Fatalf("pick failed: err=%v status=%v", err, p1.StatusCode)
	}
	var pickOut map[string]any
	_ = json.NewDecoder(p1.Body).Decode(&pickOut)
	_ = p1.Body.Close()
	if pickOut["path"] != filepath.Clean(root) {
		t.Fatalf("expected cleaned path %q, got %#v", filepath.Clean(root), pickOut)
	}

	srv.pickDirFn = func(_ context.Context) (string, error) { return "", errFolderPickerCanceled }
	p2, _ := http.Post(ts.URL+"/api/v1/fs/pick", "application/json", nil)
	var cancelOut map[string]any
	_ = json.NewDecoder(p2.Body).Decode(&cancelOut)
	_ = p2.Body.Close()
	if cancelOut["canceled"] != true {
		t.Fatalf("expected canceled=true, got %#v", cancelOut)
	}

	srv.pickDirFn = func(_ context.Context) (string, error) { return "", errFolderPickerUnsupported }
	p3, _ := http.Post(ts.URL+"/api/v1/fs/pick", "application/json", nil)
	var unsupOut map[string]any
	_ = json.NewDecoder(p3.Body).Decode(&unsupOut)
	_ = p3.Body.Close()
	if unsupOut["unsupported"] != true {
		t.Fatalf("expected unsupported=true, got %#v", unsupOut)
	}
}
