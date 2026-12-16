package runtime

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestParseLoginOutput(t *testing.T) {
	// 1. Grok OAuth output with callback paste prompt.
	oauthRaw := "\nSigning in with Grok...\n\nOpen this URL to sign in:\n  https://auth.x.ai/oauth2/authorize?response_type=code&client_id=abc&redirect_uri=http%3A%2F%2F127.0.0.1%3A57671%2Fcallback\n\nPaste the URL here if it doesn't connect:\n"
	u, code, accepts := parseLoginOutput(oauthRaw)
	if !strings.HasPrefix(u, "https://auth.x.ai/oauth2/authorize?") {
		t.Fatalf("unexpected oauth url: %q", u)
	}
	if code != "" {
		t.Fatalf("expected empty code for oauth flow, got %q", code)
	}
	if !accepts {
		t.Fatalf("expected acceptsInput=true for callback paste prompt")
	}

	// 2. Grok device-code output.
	devRaw := "\nTo sign in, open this URL in your browser:\n\n  https://accounts.x.ai/oauth2/device?user_code=2Y3Z-2VC5\n\nConfirm this code in your browser:\n  2Y3Z-2VC5\n"
	u, code, accepts = parseLoginOutput(devRaw)
	if u != "https://accounts.x.ai/oauth2/device?user_code=2Y3Z-2VC5" {
		t.Fatalf("unexpected device url: %q", u)
	}
	if code != "2Y3Z-2VC5" {
		t.Fatalf("expected user_code 2Y3Z-2VC5, got %q", code)
	}
	if accepts {
		t.Fatalf("expected acceptsInput=false for device flow")
	}

	// 3. Error line containing endpoint URL must NOT be misclassified as auth URL.
	errRaw := "Error: error sending request for url (https://auth.x.ai/oauth2/device/code): connection refused\n"
	u, _, _ = parseLoginOutput(errRaw)
	if u != "" {
		t.Fatalf("expected error URL ignored, got %q", u)
	}

	// 4. Browser shim capture overrides fallback parsing.
	shimRaw := "Launching browser...\n[clowder-auth-url] https://claude.ai/oauth/authorize?state=xyz\n"
	u, _, _ = parseLoginOutput(shimRaw)
	if u != "https://claude.ai/oauth/authorize?state=xyz" {
		t.Fatalf("expected shim url, got %q", u)
	}
}

func TestLoginManagerLifecycle(t *testing.T) {
	if goruntime.GOOS == "windows" {
		t.Skip("requires POSIX sh fake login CLI")
	}
	dir := t.TempDir()
	fakeCLI := filepath.Join(dir, "fake-login.sh")
	script := `#!/bin/sh
echo "Open this URL to sign in:" >&2
echo "  https://auth.example.com/login?state=123" >&2
echo "Paste the URL here if it doesn't connect:" >&2
if read -r callback; then
  case "$callback" in
    *code=ok*)
      echo "Signed in!" >&2
      exit 0
      ;;
    *)
      echo "Error: invalid callback" >&2
      exit 1
      ;;
  esac
fi
exit 1
`
	if err := os.WriteFile(fakeCLI, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	var succeededCount atomic.Int32
	mgr := NewLoginManager(func(adapterID string) {
		if adapterID == "grok" {
			succeededCount.Add(1)
		}
	})
	mgr.resolveSpecForTest = func(adapterID string) (AdapterSpec, string, bool) {
		return AdapterSpec{
			ID:     "grok",
			Label:  "Grok",
			Binary: "grok",
			Auth: &AuthSpec{
				Methods: []AuthMethodSpec{
					{ID: "oauth", Label: "浏览器登录", Args: []string{"login", "--oauth"}},
				},
				CheckAuth: func(_ context.Context, _ string) AuthStatus {
					return AuthStatus{State: AuthStateLoggedIn, Account: "tester@example.com"}
				},
			},
		}, fakeCLI, true
	}

	snap, err := mgr.Start("grok", "oauth")
	if err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	// Wait until authUrl and acceptsInput are parsed.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		cur, ok := mgr.Get(snap.FlowID)
		if !ok {
			t.Fatalf("flow disappeared")
		}
		if cur.AuthURL == "https://auth.example.com/login?state=123" && cur.AcceptsInput {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	if _, err := mgr.SendInput(snap.FlowID, "http://127.0.0.1:57671/callback?code=ok"); err != nil {
		t.Fatalf("SendInput failed: %v", err)
	}

	deadline = time.Now().Add(3 * time.Second)
	var finalSnap LoginFlowSnapshot
	for time.Now().Before(deadline) {
		finalSnap, _ = mgr.Get(snap.FlowID)
		if finalSnap.Status == "succeeded" || finalSnap.Status == "failed" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if finalSnap.Status != "succeeded" || finalSnap.Account != "tester@example.com" {
		t.Fatalf("expected succeeded with account, got %+v", finalSnap)
	}
	if succeededCount.Load() != 1 {
		t.Fatalf("expected onSucceeded callback once, got %d", succeededCount.Load())
	}
}

func TestCheckGrokAuth(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XAI_API_KEY", "")
	t.Setenv("GROK_HOME", tmp)

	if st := checkGrokAuth(context.Background(), ""); st.State != AuthStateLoggedOut {
		t.Fatalf("missing auth.json should be logged_out, got %+v", st)
	}

	// Expired token -> logged_out.
	_ = os.WriteFile(filepath.Join(tmp, "auth.json"), []byte(`{"key":"tok","email":"a@b.com","expires_at":"2020-01-01T00:00:00Z"}`), 0o600)
	if st := checkGrokAuth(context.Background(), ""); st.State != AuthStateLoggedOut {
		t.Fatalf("expired auth.json should be logged_out, got %+v", st)
	}

	// Valid future token -> logged_in.
	_ = os.WriteFile(filepath.Join(tmp, "auth.json"), []byte(`{"key":"tok","email":"a@b.com","expires_at":"2099-01-01T00:00:00Z"}`), 0o600)
	if st := checkGrokAuth(context.Background(), ""); st.State != AuthStateLoggedIn || st.Account != "a@b.com" {
		t.Fatalf("valid auth.json should be logged_in, got %+v", st)
	}

	// Real Grok Build CLI nested map schema (`{"https://accounts.x.ai": {...}}`).
	_ = os.WriteFile(filepath.Join(tmp, "auth.json"), []byte(`{"https://accounts.x.ai":{"key":"grok-key","email":"nested@x.ai","expires_at":"2099-01-01T00:00:00Z"}}`), 0o600)
	if st := checkGrokAuth(context.Background(), ""); st.State != AuthStateLoggedIn || st.Account != "nested@x.ai" {
		t.Fatalf("nested grok auth.json should be logged_in with email, got %+v", st)
	}

	// Nested map with expired token -> logged_out.
	_ = os.WriteFile(filepath.Join(tmp, "auth.json"), []byte(`{"https://accounts.x.ai":{"key":"grok-key","email":"nested@x.ai","expires_at":"2020-01-01T00:00:00Z"}}`), 0o600)
	if st := checkGrokAuth(context.Background(), ""); st.State != AuthStateLoggedOut {
		t.Fatalf("expired nested grok auth.json should be logged_out, got %+v", st)
	}
}

func TestAllAdaptersHaveAuthCheckAndModelProbe(t *testing.T) {
	specs := BuiltinSpecs()
	if len(specs) < 10 {
		t.Fatalf("expected >=10 builtin specs, got %d", len(specs))
	}
	for _, sp := range specs {
		if sp.Auth == nil || sp.Auth.CheckAuth == nil {
			t.Errorf("adapter %q missing Auth.CheckAuth", sp.ID)
		}
		if sp.ProbeModels == nil {
			t.Errorf("adapter %q missing ProbeModels", sp.ID)
		}
	}
}

func TestParseAntigravityAndDevinAuthOutputs(t *testing.T) {
	st := parseAntigravityAuthOutput("Signed in as alice@example.com (Google OAuth).\n", true)
	if st.State != AuthStateLoggedIn || st.Account != "alice@example.com" {
		t.Fatalf("unexpected agy logged-in status: %+v", st)
	}
	if st := parseAntigravityAuthOutput("Not signed in.\n", false); st.State != AuthStateLoggedOut {
		t.Fatalf("expected agy logged_out, got %+v", st)
	}
	if st := parseAntigravityAuthOutput("unknown flag: --status", false); st.State != AuthStateUnknown {
		t.Fatalf("expected agy unknown on unsupported flag, got %+v", st)
	}

	devinRaw := "Logged in (via Devin).\n\nUser:\n  Email: alice@devin.ai\n\nAccount:\n  Tier: Devin Pro\n"
	dst, ok := parseDevinAuthStatusOutput(devinRaw, true)
	if !ok || dst.State != AuthStateLoggedIn || dst.Account != "alice@devin.ai" || dst.Detail != "Devin Pro" {
		t.Fatalf("unexpected devin status: ok=%v st=%+v", ok, dst)
	}
	dstOut, ok := parseDevinAuthStatusOutput("Not logged in.", false)
	if !ok || dstOut.State != AuthStateLoggedOut {
		t.Fatalf("expected devin logged_out, got ok=%v st=%+v", ok, dstOut)
	}
	// Revoked token prints "Logged in" header followed by "Invalid token".
	dstRevoked, ok := parseDevinAuthStatusOutput("Logged in (via Devin).\nError: Invalid token, try logging out and logging in again.", true)
	if !ok || dstRevoked.State != AuthStateLoggedOut {
		t.Fatalf("expected revoked devin token to be logged_out, got ok=%v st=%+v", ok, dstRevoked)
	}
}

func TestCheckPiKimiOpenCodeDeepSeekGeminiAuth(t *testing.T) {
	// Clear interfering env vars across sub-checks.
	for _, k := range []string{
		"ANTHROPIC_API_KEY", "OPENAI_API_KEY", "GEMINI_API_KEY", "GOOGLE_API_KEY",
		"OPENROUTER_API_KEY", "DEEPSEEK_API_KEY", "KIMI_API_KEY", "MOONSHOT_API_KEY",
		"GOOGLE_CLOUD_PROJECT", "GOOGLE_GENAI_USE_VERTEXAI",
	} {
		t.Setenv(k, "")
	}

	// 1. Pi
	piDir := t.TempDir()
	t.Setenv("PI_CODING_AGENT_DIR", piDir)
	if st := checkPiAuth(context.Background(), ""); st.State != AuthStateLoggedOut {
		t.Fatalf("empty pi dir should be logged_out, got %+v", st)
	}
	_ = os.WriteFile(filepath.Join(piDir, "auth.json"), []byte(`{"openai-codex":{"type":"oauth","access":"tok"},"zai-coding-cn":{"type":"api_key","key":"k"}}`), 0o600)
	if st := checkPiAuth(context.Background(), ""); st.State != AuthStateLoggedIn || !strings.Contains(st.Account, "openai-codex") {
		t.Fatalf("populated pi auth.json should be logged_in, got %+v", st)
	}

	// 2. Kimi
	kimiDir := t.TempDir()
	t.Setenv("KIMI_SHARE_DIR", kimiDir)
	if st := checkKimiAuth(context.Background(), ""); st.State != AuthStateLoggedOut {
		t.Fatalf("empty kimi dir should be logged_out, got %+v", st)
	}
	_ = os.WriteFile(filepath.Join(kimiDir, "config.toml"), []byte("api_key = \"sk-kimi-123\"\n"), 0o600)
	if st := checkKimiAuth(context.Background(), ""); st.State != AuthStateLoggedIn {
		t.Fatalf("kimi config.toml with api_key should be logged_in, got %+v", st)
	}

	// 3. OpenCode
	ocData := t.TempDir()
	ocCfg := filepath.Join(t.TempDir(), "opencode.json")
	t.Setenv("XDG_DATA_HOME", ocData)
	t.Setenv("OPENCODE_CONFIG", ocCfg)
	isolateDetectHomeEnv(t, t.TempDir())
	if st := checkOpenCodeAuth(context.Background(), ""); st.State != AuthStateLoggedOut {
		t.Fatalf("empty opencode dir should be logged_out, got %+v", st)
	}
	_ = os.MkdirAll(filepath.Join(ocData, "opencode"), 0o755)
	_ = os.WriteFile(filepath.Join(ocData, "opencode", "auth.json"), []byte(`{"anthropic":{"type":"oauth","access":"tok"}}`), 0o600)
	if st := checkOpenCodeAuth(context.Background(), ""); st.State != AuthStateLoggedIn || st.Account != "anthropic" {
		t.Fatalf("populated opencode auth.json should be logged_in, got %+v", st)
	}

	// 4. DeepSeek (DSH)
	dshDir := t.TempDir()
	t.Setenv("DSH_HOME", dshDir)
	if st := checkDeepSeekAuth(context.Background(), ""); st.State != AuthStateLoggedOut {
		t.Fatalf("empty dsh dir should be logged_out, got %+v", st)
	}
	// Browser-session secret and anonymous device ID under records: do NOT represent
	// a signed-in DeepSeek account and must remain logged_out.
	_ = os.WriteFile(filepath.Join(dshDir, ".credentials.yaml"), []byte(
		"version: 1\nrecords:\n  client-connection/browser-session:\n    payload:\n      secret: s\n  deepseek-account-platform/device:\n    payload:\n      id: dev-123\n  deepseek-account-platform/default:\n    payload:\n      token: \"\"\nrefs:\n  MAGPIE_GATEWAY_KEY: gw-key\n",
	), 0o600)
	if st := checkDeepSeekAuth(context.Background(), ""); st.State != AuthStateLoggedOut {
		t.Fatalf("dsh credentials.yaml without API key or account grant token should be logged_out, got %+v", st)
	}
	// Signed-in DeepSeek Harness Desktop account grant under records.deepseek-account-platform/default
	// must be detected as logged_in (while ExtractDSHAPIKeyFromCredentialsYAML still ignores it).
	accountGrantYAML := "version: 1\nrecords:\n  client-connection/browser-session:\n    payload:\n      secret: s\n  deepseek-account-platform/device:\n    payload:\n      id: dev-123\n  deepseek-account-platform/default:\n    kind: grant\n    payload:\n      version: 1\n      token: secret-tok\n      issuer: https://api.deepseek.com\nrefs:\n  MAGPIE_GATEWAY_KEY: gw-key\n"
	_ = os.WriteFile(filepath.Join(dshDir, ".credentials.yaml"), []byte(accountGrantYAML), 0o600)
	if ExtractDSHAPIKeyFromCredentialsYAML([]byte(accountGrantYAML)) != "" {
		t.Fatalf("ExtractDSHAPIKeyFromCredentialsYAML must not treat desktop account grant as API key")
	}
	if st := checkDeepSeekAuth(context.Background(), ""); st.State != AuthStateLoggedIn || st.Account != "DeepSeek 账号" {
		t.Fatalf("dsh credentials.yaml with desktop account grant should be logged_in, got %+v", st)
	}
	_ = os.WriteFile(filepath.Join(dshDir, ".credentials.yaml"), []byte(
		"version: 1\nrefs:\n  DEEPSEEK_API_KEY: sk-dsh-real-key\n",
	), 0o600)
	if st := checkDeepSeekAuth(context.Background(), ""); st.State != AuthStateLoggedIn || st.Account != "DEEPSEEK_API_KEY" {
		t.Fatalf("dsh credentials.yaml with refs.DEEPSEEK_API_KEY should be logged_in, got %+v", st)
	}

	// 5. Gemini
	gemDir := t.TempDir()
	t.Setenv("GEMINI_CLI_HOME", gemDir)
	if st := checkGeminiAuth(context.Background(), ""); st.State != AuthStateLoggedOut {
		t.Fatalf("empty gemini dir should be logged_out, got %+v", st)
	}
	// Stale google_accounts.json without oauth_creds.json must NOT be treated as logged_in.
	_ = os.WriteFile(filepath.Join(gemDir, "google_accounts.json"), []byte(`{"active":"g@example.com"}`), 0o600)
	if st := checkGeminiAuth(context.Background(), ""); st.State != AuthStateLoggedOut {
		t.Fatalf("gemini google_accounts.json without oauth_creds.json should be logged_out, got %+v", st)
	}
	_ = os.WriteFile(filepath.Join(gemDir, "oauth_creds.json"), []byte(`{"access_token":"ya29.test"}`), 0o600)
	if st := checkGeminiAuth(context.Background(), ""); st.State != AuthStateLoggedIn || st.Account != "g@example.com" {
		t.Fatalf("gemini oauth creds should be logged_in with email, got %+v", st)
	}
}

func TestProbeGeminiModels(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/models" || r.URL.Query().Get("key") != "test-key" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"models":[
			{"name":"models/gemini-2.5-pro","displayName":"Gemini 2.5 Pro","supportedGenerationMethods":["generateContent"]},
			{"name":"models/gemini-2.5-flash","displayName":"Gemini 2.5 Flash","supportedGenerationMethods":["generateContent"]},
			{"name":"models/text-embedding-004","displayName":"Embedding","supportedGenerationMethods":["embedContent"]},
			{"name":"models/gemini-embedding-001","displayName":"Gemini Embedding","supportedGenerationMethods":["embedContent"]}
		]}`))
	}))
	defer srv.Close()

	gemDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(gemDir, "settings.json"), []byte(`{"model":{"name":"gemini-2.5-flash"}}`), 0o600)
	t.Setenv("GEMINI_CLI_HOME", gemDir)
	t.Setenv("GEMINI_MODEL", "")
	t.Setenv("GEMINI_API_KEY", "test-key")
	t.Setenv("GEMINI_API_BASE", srv.URL)

	res, ok := probeGeminiModels(context.Background(), "")
	if !ok {
		t.Fatalf("expected probeGeminiModels to succeed")
	}
	if len(res.Options) != 2 {
		t.Fatalf("expected 2 generative gemini models, got %+v", res.Options)
	}
	if res.DefaultModel != "gemini-2.5-flash" || !res.Options[0].IsDefault {
		t.Fatalf("expected gemini-2.5-flash as default first option, got %+v", res)
	}
}
