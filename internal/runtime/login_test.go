package runtime

import (
	"context"
	"os"
	"path/filepath"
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
}
