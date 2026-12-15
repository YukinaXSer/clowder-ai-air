package accounts

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	clowderruntime "github.com/liu-zhengdong/clowder-ai/internal/runtime"
)

// TestAllBuiltinHarnessesAccountParity is a structural enforcement guard:
// whenever a new built-in CLI is added to runtime.BuiltinSpecs() (or a CLI gains login methods),
// this test FAILS unless internal/accounts registers an explicit AccountDriver for it.
// This prevents multi-account / CLI capabilities from ever silently covering only Claude & Codex.
func TestAllBuiltinHarnessesAccountParity(t *testing.T) {
	m := NewManager(filepath.Join(t.TempDir(), "accounts.json"))
	specs := clowderruntime.BuiltinSpecs()
	if len(specs) == 0 {
		t.Fatal("runtime.BuiltinSpecs() returned empty list")
	}

	specIDs := map[string]clowderruntime.AdapterSpec{}
	for _, sp := range specs {
		specIDs[sp.ID] = sp
		drv, ok := m.Driver(sp.ID)
		if !ok {
			t.Errorf("CLI %q (%s) 已注册在 runtime.BuiltinSpecs()，但缺少 internal/accounts AccountDriver；禁止只补齐部分 CLI", sp.ID, sp.Label)
			continue
		}
		cap := drv.Capability(sp, true)
		if cap.ID != sp.ID || cap.Label == "" {
			t.Errorf("driver %q capability metadata mismatch: %+v", sp.ID, cap)
		}
		if !cap.Supported && strings.TrimSpace(cap.UnsupportedReason) == "" {
			t.Errorf("driver %q marks Supported=false without a concrete UnsupportedReason", sp.ID)
		}
		// Any CLI that already declares interactive CLI login methods in runtime.BuiltinSpecs()
		// MUST also support OAuth isolated add-account in internal/accounts!
		if sp.Auth != nil && len(sp.Auth.Methods) > 0 {
			if !cap.Supported || !cap.CanOAuthAdd {
				t.Errorf("CLI %q 已具备内置登录方法 %v，但其多账号驱动必须启用 Supported=true & CanOAuthAdd=true", sp.ID, sp.Auth.Methods)
			}
			if len(cap.LoginMethods) != len(sp.Auth.Methods) {
				t.Errorf("CLI %q LoginMethods (%d) 与 runtime.BuiltinSpecs (%d) 不一致", sp.ID, len(cap.LoginMethods), len(sp.Auth.Methods))
			}
		}
		// Supported drivers must provide at least one way to add a 2nd account (OAuth or Token/Profile).
		if cap.Supported && !cap.CanOAuthAdd && !cap.CanTokenAdd {
			t.Errorf("CLI %q 声明 Supported=true，但 CanOAuthAdd 与 CanTokenAdd 均为 false", sp.ID)
		}
	}

	// Ensure no orphan driver exists outside runtime.BuiltinSpecs().
	for _, drv := range BuiltinDrivers() {
		if _, ok := specIDs[drv.ID()]; !ok {
			t.Errorf("orphan AccountDriver %q is not present in runtime.BuiltinSpecs()", drv.ID())
		}
	}

	// Capabilities() order must exactly mirror runtime.BuiltinSpecs().
	caps := m.Capabilities()
	if len(caps) != len(specs) {
		t.Fatalf("Capabilities() len=%d != BuiltinSpecs() len=%d", len(caps), len(specs))
	}
	for i, sp := range specs {
		if caps[i].ID != sp.ID {
			t.Errorf("Capabilities()[%d].ID = %q, want %q", i, caps[i].ID, sp.ID)
		}
	}
}

// TestAllExtraDriversRoundTripSwitch verifies live discovery, 2nd account import,
// single-holder atomic switch, and secret redaction across ALL 8 non-Codex/Claude CLIs.
func TestAllExtraDriversRoundTripSwitch(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	m := NewManager(filepath.Join(tmp, "accounts.json"))
	m.allowKeychain = false

	// Isolate EVERY single CLI path into tmp so real host files are never touched.
	m.codexHomeFn = func() string { return filepath.Join(tmp, "codex") }
	m.claudeDirFn = func() string { return filepath.Join(tmp, "claude") }
	m.claudeProfilePathFn = func() string { return filepath.Join(tmp, "claude.json") }
	m.agyTokenPathFn = func() string { return filepath.Join(tmp, "agy", "antigravity-oauth-token") }
	m.grokHomeFn = func() string { return filepath.Join(tmp, "grok") }
	m.devinCredPathFn = func() string { return filepath.Join(tmp, "devin", "credentials.toml") }
	m.kimiHomeFn = func() string { return filepath.Join(tmp, "kimi") }
	m.geminiHomeFn = func() string { return filepath.Join(tmp, "gemini") }
	m.dshHomeFn = func() string { return filepath.Join(tmp, "dsh") }
	m.opencodeAuthPathFn = func() string { return filepath.Join(tmp, "opencode", "auth.json") }
	m.piAgentDirFn = func() string { return filepath.Join(tmp, "pi") }
	m.magpieLoginsPathFn = func() string { return filepath.Join(tmp, "magpie-logins.json") }

	// 1. Antigravity: live token + isolated import + switch
	_ = writeFileAtomic(m.agyTokenPathFn(), []byte(`{"id_token_email":"agy1@example.com","token":{"access_token":"agy-a1","refresh_token":"agy-r1"}}`), 0o600)
	agyIso := t.TempDir()
	_ = writeFileAtomic(filepath.Join(agyIso, ".gemini", "antigravity-cli", "antigravity-oauth-token"), []byte(`{"id_token_email":"agy2@example.com","token":{"access_token":"agy-a2","refresh_token":"agy-r2"}}`), 0o600)
	agy2, err := m.ImportFromIsolatedDir(ctx, AdapterAntigravity, agyIso, "AGY 工作号")
	if err != nil {
		t.Fatalf("antigravity import: %v", err)
	}
	if _, err := m.Switch(ctx, agy2.ID); err != nil {
		t.Fatalf("antigravity switch: %v", err)
	}
	if raw, _ := os.ReadFile(m.agyTokenPathFn()); !strings.Contains(string(raw), "agy-a2") {
		t.Fatalf("antigravity live file did not switch: %s", string(raw))
	}

	// 2. Grok: live auth.json + AddToken + switch
	_ = writeFileAtomic(filepath.Join(m.grokHomeFn(), "auth.json"), []byte(`{"email":"grok1@example.com","access_token":"grok-tok-1"}`), 0o600)
	grok2, err := m.AddTokenAccount(ctx, AdapterGrok, "xai-second-key-9999", "Grok 备用 Key")
	if err != nil {
		t.Fatalf("grok add token: %v", err)
	}
	if _, err := m.Switch(ctx, grok2.ID); err != nil {
		t.Fatalf("grok switch: %v", err)
	}
	if raw, _ := os.ReadFile(filepath.Join(m.grokHomeFn(), "auth.json")); !strings.Contains(string(raw), "xai-second-key-9999") {
		t.Fatalf("grok live auth.json did not switch: %s", string(raw))
	}

	// 3. Devin: live credentials.toml + isolated import + switch
	_ = writeFileAtomic(m.devinCredPathFn(), []byte("email = \"devin1@example.com\"\ntoken = \"dev-tok-1\"\n"), 0o600)
	devIso := t.TempDir()
	_ = writeFileAtomic(filepath.Join(devIso, "devin", "credentials.toml"), []byte("email = \"devin2@example.com\"\ntoken = \"dev-tok-2\"\n"), 0o600)
	dev2, err := m.ImportFromIsolatedDir(ctx, AdapterDevin, devIso, "Devin 公司号")
	if err != nil {
		t.Fatalf("devin import: %v", err)
	}
	if _, err := m.Switch(ctx, dev2.ID); err != nil {
		t.Fatalf("devin switch: %v", err)
	}
	if raw, _ := os.ReadFile(m.devinCredPathFn()); !strings.Contains(string(raw), "dev-tok-2") {
		t.Fatalf("devin live credentials.toml did not switch: %s", string(raw))
	}

	// 4. Kimi: live credentials.json + AddToken + switch
	_ = writeFileAtomic(filepath.Join(m.kimiHomeFn(), "credentials.json"), []byte(`{"email":"kimi1@example.com","access_token":"kimi-tok-1"}`), 0o600)
	kimi2, err := m.AddTokenAccount(ctx, AdapterKimi, "sk-kimi-second-8888", "Kimi Key 2")
	if err != nil {
		t.Fatalf("kimi add token: %v", err)
	}
	if _, err := m.Switch(ctx, kimi2.ID); err != nil {
		t.Fatalf("kimi switch: %v", err)
	}
	if raw, _ := os.ReadFile(filepath.Join(m.kimiHomeFn(), "credentials.json")); !strings.Contains(string(raw), "sk-kimi-second-8888") {
		t.Fatalf("kimi live credentials.json did not switch: %s", string(raw))
	}

	// 5. Gemini CLI: live oauth_creds.json + AddToken + switch
	_ = writeFileAtomic(filepath.Join(m.geminiHomeFn(), "oauth_creds.json"), []byte(`{"access_token":"gem-a1","refresh_token":"gem-r1"}`), 0o600)
	_ = writeFileAtomic(filepath.Join(m.geminiHomeFn(), "google_accounts.json"), []byte(`{"active":"gem1@example.com"}`), 0o600)
	gem2, err := m.AddTokenAccount(ctx, AdapterGemini, `{"access_token":"gem-a2","refresh_token":"gem-r2"}`, "Gemini 备用")
	if err != nil {
		t.Fatalf("gemini add token: %v", err)
	}
	if _, err := m.Switch(ctx, gem2.ID); err != nil {
		t.Fatalf("gemini switch: %v", err)
	}
	if raw, _ := os.ReadFile(filepath.Join(m.geminiHomeFn(), "oauth_creds.json")); !strings.Contains(string(raw), "gem-a2") {
		t.Fatalf("gemini oauth_creds.json did not switch: %s", string(raw))
	}

	// 6. DeepSeek DSH: live .env + AddToken + switch (preserving unrelated .env lines)
	_ = writeFileAtomic(filepath.Join(m.dshHomeFn(), ".env"), []byte("FOO=bar\nDEEPSEEK_API_KEY=sk-dsh-first-1111\n"), 0o600)
	dsh2, err := m.AddTokenAccount(ctx, AdapterDeepSeek, "sk-dsh-second-2222", "DSH 账户 2")
	if err != nil {
		t.Fatalf("deepseek add token: %v", err)
	}
	if _, err := m.Switch(ctx, dsh2.ID); err != nil {
		t.Fatalf("deepseek switch: %v", err)
	}
	if raw, _ := os.ReadFile(filepath.Join(m.dshHomeFn(), ".env")); !strings.Contains(string(raw), "sk-dsh-second-2222") || !strings.Contains(string(raw), "FOO=bar") {
		t.Fatalf("deepseek .env switch failed or lost unrelated vars: %s", string(raw))
	}

	// 7. OpenCode: live auth.json + AddToken + switch
	_ = writeFileAtomic(m.opencodeAuthPathFn(), []byte(`{"anthropic":{"type":"api","key":"oc-ant-1"}}`), 0o600)
	oc2, err := m.AddTokenAccount(ctx, AdapterOpenCode, `{"openai":{"type":"api","key":"oc-oai-2"}}`, "OpenCode OpenAI")
	if err != nil {
		t.Fatalf("opencode add token: %v", err)
	}
	if _, err := m.Switch(ctx, oc2.ID); err != nil {
		t.Fatalf("opencode switch: %v", err)
	}
	if raw, _ := os.ReadFile(m.opencodeAuthPathFn()); !strings.Contains(string(raw), "oc-oai-2") {
		t.Fatalf("opencode auth.json did not switch: %s", string(raw))
	}

	// 8. Pi: live auth.json + AddToken + switch
	_ = writeFileAtomic(filepath.Join(m.piAgentDirFn(), "auth.json"), []byte(`{"zhipu":{"key":"pi-z1"}}`), 0o600)
	pi2, err := m.AddTokenAccount(ctx, AdapterPi, `{"openai":{"apiKey":"pi-o2"}}`, "Pi 配置 2")
	if err != nil {
		t.Fatalf("pi add token: %v", err)
	}
	if _, err := m.Switch(ctx, pi2.ID); err != nil {
		t.Fatalf("pi switch: %v", err)
	}
	if raw, _ := os.ReadFile(filepath.Join(m.piAgentDirFn(), "auth.json")); !strings.Contains(string(raw), "pi-o2") {
		t.Fatalf("pi auth.json did not switch: %s", string(raw))
	}

	// Verify ZERO secret leakage across all 10 adapters in public JSON!
	pubJSON, _ := json.Marshal(m.List(ctx))
	for _, secret := range []string{"agy-a2", "agy-r2", "xai-second-key-9999", "dev-tok-2", "sk-kimi-second-8888", "gem-a2", "sk-dsh-second-2222", "oc-oai-2", "pi-o2"} {
		if strings.Contains(string(pubJSON), secret) {
			t.Fatalf("public ListSnapshot leaked secret %q", secret)
		}
	}
}
