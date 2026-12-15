package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/liu-zhengdong/clowder-ai/internal/accounts"
	"github.com/liu-zhengdong/clowder-ai/internal/engine"
	"github.com/liu-zhengdong/clowder-ai/internal/runtime"
	"github.com/liu-zhengdong/clowder-ai/internal/store"
)

func TestAccountsRESTEndpointsAndSecretRedaction(t *testing.T) {
	st, err := store.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	reg := runtime.NewDefaultRegistry()
	eng := engine.New(st, reg)
	srv := New(st, eng, reg)
	defer srv.Close()

	tmp := t.TempDir()
	mgr := accounts.NewManager(filepath.Join(tmp, "accounts.json"))
	srv.SetAccountsManager(mgr)

	// 1. Add a Claude setup-token via POST /api/v1/accounts/claude-token.
	tok := "sk-ant-oat01-SecretTokenForRESTTest999"
	req := httptest.NewRequest(http.MethodPost, "/api/v1/accounts/claude-token", bytes.NewBufferString(`{"token":"`+tok+`","alias":"测试 Token"}`))
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), tok) {
		t.Fatalf("response must never leak setup-token secret")
	}

	var created struct {
		Account accounts.AccountView `json:"account"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	if created.Account.Alias != "测试 Token" {
		t.Fatalf("expected alias 测试 Token, got %q", created.Account.Alias)
	}

	// 2. Rename alias via PATCH /api/v1/accounts/{id}.
	req = httptest.NewRequest(http.MethodPatch, "/api/v1/accounts/"+created.Account.ID, bytes.NewBufferString(`{"alias":"公司 Claude"}`))
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on PATCH, got %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "公司 Claude") {
		t.Fatalf("expected updated alias in response, got %s", rec.Body.String())
	}

	// 3. Toggle auto-switch via POST /api/v1/accounts/auto-switch.
	req = httptest.NewRequest(http.MethodPost, "/api/v1/accounts/auto-switch", bytes.NewBufferString(`{"adapter":"codex","enabled":true}`))
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on auto-switch, got %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"codex":true`) {
		t.Fatalf("expected codex autoSwitch true, got %s", rec.Body.String())
	}

	// 4. Add a non-Claude/Codex adapter account via generic POST /api/v1/accounts/token.
	dsKey := "sk-deepseek-rest-test-secret-7788"
	req = httptest.NewRequest(http.MethodPost, "/api/v1/accounts/token", bytes.NewBufferString(`{"adapter":"deepseek","token":"`+dsKey+`","alias":"DS 备用 Key"}`))
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 on generic /accounts/token, got %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), dsKey) {
		t.Fatalf("generic /accounts/token response must never leak API key secret")
	}

	// 5. GET /api/v1/accounts must expose capability descriptors for EVERY built-in CLI in runtime.BuiltinSpecs().
	req = httptest.NewRequest(http.MethodGet, "/api/v1/accounts", nil)
	rec = httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on GET /api/v1/accounts, got %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), dsKey) || strings.Contains(rec.Body.String(), tok) {
		t.Fatalf("GET /api/v1/accounts leaked secret")
	}
	var snap accounts.ListSnapshot
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
		t.Fatal(err)
	}
	specs := runtime.BuiltinSpecs()
	if len(snap.Adapters) != len(specs) {
		t.Fatalf("GET /api/v1/accounts returned %d adapters, want %d matching runtime.BuiltinSpecs()", len(snap.Adapters), len(specs))
	}
	for i, sp := range specs {
		if snap.Adapters[i].ID != sp.ID {
			t.Errorf("snap.Adapters[%d].ID = %q, want %q", i, snap.Adapters[i].ID, sp.ID)
		}
	}
}
