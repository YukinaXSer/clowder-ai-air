package websearch

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCodexSearchParsingAndFallback(t *testing.T) {
	// 1. Mock Codex alpha/search endpoint
	codexFail := false
	codexSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if codexFail {
			http.Error(w, "rate limited", http.StatusTooManyRequests)
			return
		}
		if r.URL.Path != "/alpha/search" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "Bearer test-token" || r.Header.Get("ChatGPT-Account-Id") != "acct-1" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		outStr := "Go 1.24 Release (https://go.dev/blog/go1.24)\n\ue200cite\ue202r1\ue201 [wordlim: 50]\nGo 1.24 brings generic type aliases.\n" + strings.Repeat("-", 80) + "\nSecond Hit (https://example.com/2)\n\ue200cite\ue202r2\ue201\nAnother useful snippet."
		_ = json.NewEncoder(w).Encode(map[string]any{
			"output": outStr,
			"results": []map[string]any{
				{"ref_id": "r1", "title": "Go 1.24 Release", "url": "https://go.dev/blog/go1.24", "snippet": "fallback snippet"},
				{"ref_id": "r2", "title": "Second Hit", "url": "https://example.com/2", "snippet": "second snippet"},
			},
		})
	}))
	defer codexSrv.Close()

	// 2. Mock Context.dev keyless fallback endpoint
	ctxSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"results": []map[string]any{
				{"title": "Context Fallback", "url": "https://context.example/hit", "description": "Keyless fallback hit"},
			},
		})
	}))
	defer ctxSrv.Close()

	// Seed mock ~/.codex/auth.json
	codexHome := t.TempDir()
	authJSON := `{"tokens":{"access_token":"test-token","account_id":"acct-1"}}`
	if err := os.WriteFile(filepath.Join(codexHome, "auth.json"), []byte(authJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	svc := NewService()
	svc.codexHomeFn = func() string { return codexHome }
	svc.codexBaseURL = codexSrv.URL
	svc.contextURL = ctxSrv.URL
	svc.youFreeURL = "http://127.0.0.1:1/unused"

	// Priority 1: Codex succeeds
	res, err := svc.Search(context.Background(), SearchRequest{Query: "go 1.24", Count: 5})
	if err != nil {
		t.Fatalf("Search via Codex: %v", err)
	}
	if res.Source != "Codex 订阅搜索" || len(res.Results) != 2 {
		t.Fatalf("unexpected codex result: %+v", res)
	}
	if strings.Contains(res.Results[0].Snippet, "\ue200") || !strings.Contains(res.Results[0].Snippet, "generic type aliases") {
		t.Fatalf("unexpected snippet: %q", res.Results[0].Snippet)
	}

	// Priority 2: When Codex fails (429), automatically falls back to Context.dev keyless
	codexFail = true
	res2, err := svc.Search(context.Background(), SearchRequest{Query: "go 1.24", Count: 5})
	if err != nil {
		t.Fatalf("Search fallback: %v", err)
	}
	if res2.Source != "Context.dev (免 Key)" || len(res2.Results) != 1 || res2.Results[0].Title != "Context Fallback" {
		t.Fatalf("unexpected fallback result: %+v", res2)
	}
}

func TestFetchHTMLMarkdownPaginationAndSSRF(t *testing.T) {
	pageSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><head><title>Demo Page</title><style>body{color:red}</style></head>
		<body><script>evil()</script><h1>Hello World</h1><p>Visit <a href="/docs">the docs</a> for details.</p></body></html>`))
	}))
	defer pageSrv.Close()

	// 1. Default service blocks loopback/private URLs (SSRF guard)
	strictSvc := NewService()
	if _, err := strictSvc.Fetch(context.Background(), FetchRequest{URL: pageSrv.URL}); err == nil {
		t.Fatalf("expected SSRF guard to block loopback URL %s", pageSrv.URL)
	}

	// 2. With allowPrivateFetch in unit test, verify HTML->Markdown + pagination
	svc := NewService()
	svc.allowPrivateFetch = true
	fetched, err := svc.Fetch(context.Background(), FetchRequest{URL: pageSrv.URL, MaxChars: 40, Offset: 0})
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if !strings.Contains(fetched.Text, "# Demo Page") || fetched.NextOffset == 0 {
		t.Fatalf("unexpected first page fetch: %+v", fetched)
	}
	fetched2, err := svc.Fetch(context.Background(), FetchRequest{URL: pageSrv.URL, MaxChars: 200, Offset: fetched.NextOffset})
	if err != nil {
		t.Fatalf("Fetch page 2: %v", err)
	}
	full := fetched.Text + fetched2.Text
	if !strings.Contains(full, "[the docs]("+pageSrv.URL+"/docs)") || strings.Contains(full, "evil()") {
		t.Fatalf("unexpected markdown conversion:\n%s", full)
	}
}

func TestMCPStdioAndHTTPEndToEnd(t *testing.T) {
	ctxSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"results": []map[string]any{
				{"title": "Clowder Hit", "url": "https://clowder.example", "description": "Found via MCP"},
			},
		})
	}))
	defer ctxSrv.Close()

	svc := NewService()
	svc.codexHomeFn = func() string { return "" }
	svc.contextURL = ctxSrv.URL

	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/web-search/mcp", svc.ServeMCP)
	srv := httptest.NewServer(mux)
	defer srv.Close()

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list","params":{}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"web_search","arguments":{"query":"clowder"}}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := ServeStdio(strings.NewReader(input), &out, srv.URL); err != nil {
		t.Fatalf("ServeStdio: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 RPC responses, got %d:\n%s", len(lines), out.String())
	}
	if !strings.Contains(lines[1], `"web_search"`) || !strings.Contains(lines[1], `"web_fetch"`) {
		t.Fatalf("tools/list missing expected tools: %s", lines[1])
	}
	if !strings.Contains(lines[2], "Clowder Hit") {
		t.Fatalf("tools/call missing search hit: %s", lines[2])
	}
}
