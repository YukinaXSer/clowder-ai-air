package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/liu-zhengdong/clowder-ai/internal/engine"
	"github.com/liu-zhengdong/clowder-ai/internal/runtime"
	"github.com/liu-zhengdong/clowder-ai/internal/store"
)

func TestTopicVisualsAndFilePreviewEndpoints(t *testing.T) {
	tmp := t.TempDir()
	dbPath := filepath.Join(tmp, "clowder.db")
	repoDir := filepath.Join(tmp, "repo")
	outsideDir := filepath.Join(tmp, "outside")
	if err := os.MkdirAll(filepath.Join(repoDir, "pkg"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outsideDir, 0755); err != nil {
		t.Fatal(err)
	}

	sampleGo := "package pkg\n\nfunc Add(a, b int) int {\n\treturn a + b\n}\n"
	if err := os.WriteFile(filepath.Join(repoDir, "pkg", "math.go"), []byte(sampleGo), 0644); err != nil {
		t.Fatal(err)
	}
	secretFile := filepath.Join(outsideDir, "secret.txt")
	if err := os.WriteFile(secretFile, []byte("top-secret"), 0644); err != nil {
		t.Fatal(err)
	}
	// Symlink escape attempt inside repo pointing outside.
	_ = os.Symlink(secretFile, filepath.Join(repoDir, "escape.txt"))

	// Tiny 1x1 PNG bytes.
	pngBytes := []byte{
		0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a,
		0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
		0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01,
		0x08, 0x06, 0x00, 0x00, 0x00, 0x1f, 0x15, 0xc4,
		0x89, 0x00, 0x00, 0x00, 0x0a, 0x49, 0x44, 0x41,
		0x54, 0x78, 0x9c, 0x63, 0x00, 0x01, 0x00, 0x00,
		0x05, 0x00, 0x01, 0x0d, 0x0a, 0x2d, 0xb4, 0x00,
		0x00, 0x00, 0x00, 0x49, 0x45, 0x4e, 0x44, 0xae,
		0x42, 0x60, 0x82,
	}
	if err := os.WriteFile(filepath.Join(repoDir, "shot.png"), pngBytes, 0644); err != nil {
		t.Fatal(err)
	}

	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	reg := runtime.NewDefaultRegistry()
	eng := engine.New(st, reg, nil)
	eng.SetCLIEnv("http://127.0.0.1:3030", "/usr/local/bin/clowder", dbPath)
	srv := New(st, eng, reg)
	defer srv.Close()
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	ctx := context.Background()
	proj, err := st.EnsureProject(ctx, "repo", repoDir)
	if err != nil {
		t.Fatal(err)
	}
	tp, err := st.CreateTopic(ctx, store.Topic{Title: "Visual Test"}, []string{proj.ID})
	if err != nil {
		t.Fatal(err)
	}

	// Populate topic visual scratch dir.
	visualDir, err := eng.TopicVisualDir(tp.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(visualDir, 0700); err != nil {
		t.Fatal(err)
	}
	htmlBody := "<!doctype html><html><body><h1>Chart</h1></body></html>"
	if err := os.WriteFile(filepath.Join(visualDir, "chart-1.html"), []byte(htmlBody), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(visualDir, "huge.html"), bytes.Repeat([]byte("a"), maxVisualHTMLBytes+10), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(visualDir, "bad.txt"), []byte("nope"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(visualDir, "thumb.png"), pngBytes, 0644); err != nil {
		t.Fatal(err)
	}

	// 1. Fetch valid HTML visual -> 200 + strict sandbox CSP.
	resp, err := http.Get(ts.URL + "/api/v1/topics/" + tp.ID + "/visuals/chart-1.html")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for chart-1.html, got %d: %s", resp.StatusCode, body)
	}
	if !strings.Contains(resp.Header.Get("Content-Security-Policy"), "sandbox allow-scripts") {
		t.Fatalf("missing sandbox CSP header: %q", resp.Header.Get("Content-Security-Policy"))
	}
	if string(body) != htmlBody {
		t.Fatalf("unexpected html body: %q", body)
	}

	// 2. Oversize HTML visual -> 413.
	resp, err = http.Get(ts.URL + "/api/v1/topics/" + tp.ID + "/visuals/huge.html")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("expected 413 for huge.html, got %d", resp.StatusCode)
	}

	// 3. Disallowed extension -> 415; dotfile -> 400.
	resp, err = http.Get(ts.URL + "/api/v1/topics/" + tp.ID + "/visuals/bad.txt")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415 for bad.txt, got %d", resp.StatusCode)
	}

	resp, err = http.Get(ts.URL + "/api/v1/topics/" + tp.ID + "/visuals/.hidden.html")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 for dotfile, got %d", resp.StatusCode)
	}

	// 4. Valid PNG visual -> 200 image/png.
	resp, err = http.Get(ts.URL + "/api/v1/topics/" + tp.ID + "/visuals/thumb.png")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("expected 200 image/png, got %d %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}

	// 5. File preview with relative path and line range.
	q := url.QueryEscape("pkg/math.go:3-4")
	resp, err = http.Get(ts.URL + "/api/v1/topics/" + tp.ID + "/file?path=" + q)
	if err != nil {
		t.Fatal(err)
	}
	var preview struct {
		RelPath    string `json:"relPath"`
		Language   string `json:"language"`
		FocusStart int    `json:"focusStart"`
		FocusEnd   int    `json:"focusEnd"`
		Content    string `json:"content"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&preview)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for file preview, got %d", resp.StatusCode)
	}
	if preview.RelPath != "pkg/math.go" || preview.Language != "go" || preview.FocusStart != 3 || preview.FocusEnd != 4 {
		t.Fatalf("unexpected file preview metadata: %+v", preview)
	}
	if !strings.Contains(preview.Content, "func Add") {
		t.Fatalf("unexpected file preview content: %q", preview.Content)
	}

	// 6. Outside path and symlink escape -> 403.
	resp, err = http.Get(ts.URL + "/api/v1/topics/" + tp.ID + "/file?path=" + url.QueryEscape(secretFile))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for outside file, got %d", resp.StatusCode)
	}

	resp, err = http.Get(ts.URL + "/api/v1/topics/" + tp.ID + "/file?path=" + url.QueryEscape("escape.txt"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for symlink escape, got %d", resp.StatusCode)
	}

	// 7. Raw image file -> 200, raw Go file -> 415.
	resp, err = http.Get(ts.URL + "/api/v1/topics/" + tp.ID + "/file?path=" + url.QueryEscape("shot.png") + "&raw=1")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("expected 200 image/png for raw image, got %d %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}

	resp, err = http.Get(ts.URL + "/api/v1/topics/" + tp.ID + "/file?path=" + url.QueryEscape("pkg/math.go") + "&raw=1")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415 for raw non-image, got %d", resp.StatusCode)
	}
}
