package main

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestFilterDesktopArgsDropsMacOSPSN(t *testing.T) {
	got := filterDesktopArgs([]string{"-psn_0_12345", "--addr", "127.0.0.1:3030"})
	if len(got) != 2 || got[0] != "--addr" || got[1] != "127.0.0.1:3030" {
		t.Fatalf("unexpected filtered args: %v", got)
	}
}

func TestResolveOrStartBackendAttachesToHealthyServer(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/health" {
			_, _ = w.Write([]byte(`{"status":"ok","version":"v2.0.0"}`))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()

	addr := strings.TrimPrefix(srv.URL, "http://")
	dbPath := filepath.Join(t.TempDir(), "clowder.db")

	target, err := resolveOrStartBackend(addr, dbPath, "v2.0.0", nil)
	if err != nil {
		t.Fatalf("resolveOrStartBackend failed: %v", err)
	}
	if !target.Attached || target.Instance != nil {
		t.Fatalf("expected to attach to existing server, got %+v", target)
	}
	if target.URL != srv.URL {
		t.Fatalf("expected URL %q, got %q", srv.URL, target.URL)
	}
}

func TestResolveOrStartBackendStartsEmbeddedWhenNoneRunning(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "clowder.db")
	target, err := resolveOrStartBackend("127.0.0.1:0", dbPath, "v2.0.0-test", nil)
	if err != nil {
		t.Fatalf("resolveOrStartBackend failed: %v", err)
	}
	defer func() {
		if target.Instance != nil {
			_ = target.Instance.Close(t.Context())
		}
	}()
	if target.Attached || target.Instance == nil {
		t.Fatalf("expected embedded instance, got %+v", target)
	}
	if !strings.HasPrefix(target.URL, "http://127.0.0.1:") {
		t.Fatalf("unexpected URL: %q", target.URL)
	}
}
