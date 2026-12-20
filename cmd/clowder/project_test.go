package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/meow-club/clowder-ai-air/internal/engine"
	"github.com/meow-club/clowder-ai-air/internal/runtime"
	"github.com/meow-club/clowder-ai-air/internal/server"
	"github.com/meow-club/clowder-ai-air/internal/store"
)

func TestProjectCLIAddListAndRemoveByIDPathName(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "cli_project.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	reg := runtime.NewDefaultRegistry()
	eng := engine.New(st, reg)
	srv := newTestProjectServer(t, st, eng, reg)
	defer srv.Close()

	baseDir := t.TempDir()
	dirA := filepath.Join(baseDir, "alpha-missing")
	dirB := filepath.Join(baseDir, "beta-missing")
	dirC := filepath.Join(baseDir, "gamma-missing")

	var out bytes.Buffer
	if err := runProjectCLI([]string{"add", dirA, "Alpha", "--api", srv.URL, "--json"}, "", &out); err != nil {
		t.Fatalf("project add A: %v", err)
	}
	var pA store.Project
	if err := json.Unmarshal(out.Bytes(), &pA); err != nil {
		t.Fatalf("unmarshal add A: %v", err)
	}

	out.Reset()
	if err := runProjectCLI([]string{"add", dirB, "Beta", "--api", srv.URL}, "", &out); err != nil {
		t.Fatalf("project add B: %v", err)
	}
	out.Reset()
	if err := runProjectCLI([]string{"add", dirC, "Gamma", "--api", srv.URL}, "", &out); err != nil {
		t.Fatalf("project add C: %v", err)
	}

	// Remove by ID, by non-existent directory path, and by case-insensitive name (with duplicate selector deduped).
	out.Reset()
	if err := runProjectCLI([]string{"rm", pA.ID, dirB, "gamma", pA.ID, "--api", srv.URL, "--json"}, "", &out); err != nil {
		t.Fatalf("project rm multi: %v", err)
	}
	var rmRes struct {
		Removed []store.Project `json:"removed"`
	}
	if err := json.Unmarshal(out.Bytes(), &rmRes); err != nil {
		t.Fatalf("unmarshal rm output: %v (%s)", err, out.String())
	}
	if len(rmRes.Removed) != 3 {
		t.Fatalf("expected 3 removed projects, got %+v", rmRes.Removed)
	}

	remaining, err := st.ListProjects(context.Background())
	if err != nil || len(remaining) != 0 {
		t.Fatalf("expected 0 remaining projects, err=%v got=%+v", err, remaining)
	}
}

func TestProjectCLIRemoveRejectsAmbiguousOrInvalidWithoutPartialDelete(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "cli_project_ambig.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	ctx := context.Background()
	baseDir := t.TempDir()
	p1, _ := st.EnsureProject(ctx, "same", filepath.Join(baseDir, "one"))
	_, _ = st.EnsureProject(ctx, "same", filepath.Join(baseDir, "two"))

	reg := runtime.NewDefaultRegistry()
	eng := engine.New(st, reg)
	srv := newTestProjectServer(t, st, eng, reg)
	defer srv.Close()

	var out bytes.Buffer
	err = runProjectCLI([]string{"rm", "same", "--api", srv.URL}, "", &out)
	if err == nil || !strings.Contains(err.Error(), "matches multiple projects") {
		t.Fatalf("expected ambiguous error, got %v", err)
	}

	// Valid selector followed by missing selector must fail before deleting anything.
	out.Reset()
	err = runProjectCLI([]string{"rm", p1.ID, "does-not-exist", "--api", srv.URL}, "", &out)
	if err == nil || !strings.Contains(err.Error(), "not found") {
		t.Fatalf("expected not found error, got %v", err)
	}
	remaining, err := st.ListProjects(ctx)
	if err != nil || len(remaining) != 2 {
		t.Fatalf("expected both projects untouched on atomic validation failure, err=%v got=%+v", err, remaining)
	}
}

func newTestProjectServer(t *testing.T, st *store.Store, eng *engine.Engine, reg *runtime.Registry) *httptest.Server {
	t.Helper()
	srv := server.New(st, eng, reg)
	t.Cleanup(func() { srv.Close() })
	return httptest.NewServer(srv.Handler())
}
