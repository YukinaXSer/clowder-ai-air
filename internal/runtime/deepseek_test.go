package runtime

import (
	"encoding/json"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
)

func TestDSHDesktopDiscoveryPriorityAndVersion(t *testing.T) {
	home := t.TempDir()
	isolateDetectHomeEnv(t, home)

	// Put a standalone `dsh` CLI on PATH as fallback.
	binDir := t.TempDir()
	pathBin := filepath.Join(binDir, "dsh")
	if goruntime.GOOS == "windows" {
		pathBin = filepath.Join(binDir, "dsh.cmd")
	}
	if err := os.WriteFile(pathBin, []byte("#!/bin/sh\necho 0.1.0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)

	// Without Desktop installed, resolveDSHLaunch falls back to PATH CLI.
	plan, ok := resolveDSHLaunch()
	if !ok || plan.IsDesktop || plan.DisplayPath != pathBin {
		t.Fatalf("expected PATH fallback when Desktop absent, got ok=%v plan=%+v", ok, plan)
	}
	if IsDSHDesktopPath(pathBin) {
		t.Fatalf("PATH CLI should not be flagged as Desktop path")
	}

	// Install a fake DeepSeek Harness Desktop bundle for the current OS under DSH_DESKTOP_ROOT.
	desktopRoot := t.TempDir()
	var wantDisplay string
	var runtimeJSONPath string
	if goruntime.GOOS == "windows" {
		appRoot := filepath.Join(desktopRoot, "DeepSeek Harness")
		wantDisplay = filepath.Join(appRoot, "resources", "runtime", "cli", "bin", "dsh.cmd")
		runtimeJSONPath = filepath.Join(appRoot, "resources", "runtime", "primary-runtime", "runtime.json")
		if err := os.MkdirAll(filepath.Dir(wantDisplay), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(runtimeJSONPath), 0o755); err != nil {
			t.Fatal(err)
		}
		cmdBody := "@echo off\r\nsetlocal DisableDelayedExpansion\r\nset \"ELECTRON_RUN_AS_NODE=1\"\r\n\"%~dp0..\\..\\..\\..\\DeepSeek Harness.exe\" --expose-internals \"%~dp0..\\..\\..\\app.asar\\dsh\\node_modules\\@deepseek-ai\\dsh-desktop-host\\lib\\cli.js\" %*\r\nexit /b %errorlevel%\r\n"
		if err := os.WriteFile(wantDisplay, []byte(cmdBody), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(appRoot, "DeepSeek Harness.exe"), []byte("exe"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(appRoot, "resources", "app.asar"), []byte("asar"), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Setenv("DSH_DESKTOP_ROOT", appRoot)
	} else {
		appBundle := filepath.Join(desktopRoot, "DeepSeek Harness.app")
		wantDisplay = filepath.Join(appBundle, "Contents", "Resources", "runtime", "cli", "bin", "dsh")
		runtimeJSONPath = filepath.Join(appBundle, "Contents", "Resources", "runtime", "primary-runtime", "runtime.json")
		if err := os.MkdirAll(filepath.Dir(wantDisplay), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(runtimeJSONPath), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(wantDisplay, []byte("#!/bin/sh\necho 0.2.2-rc.5\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("DSH_DESKTOP_ROOT", appBundle)
	}
	if err := os.WriteFile(runtimeJSONPath, []byte(`{"desktopVersion":"0.2.2-rc.5"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	// Desktop must take priority over PATH CLI.
	plan, ok = resolveDSHLaunch()
	if !ok || !plan.IsDesktop || plan.DisplayPath != wantDisplay {
		t.Fatalf("expected Desktop to beat PATH CLI, got ok=%v plan=%+v (wantDisplay=%q)", ok, plan, wantDisplay)
	}
	if gotPath, ok := resolveDSHBinaryPath(); !ok || gotPath != wantDisplay {
		t.Fatalf("resolveDSHBinaryPath = (%q, %v), want (%q, true)", gotPath, ok, wantDisplay)
	}
	if !IsDSHDesktopPath(wantDisplay) {
		t.Fatalf("expected IsDSHDesktopPath(%q) = true", wantDisplay)
	}
	if ver := ReadDSHDesktopVersion(wantDisplay); ver != "v0.2.2-rc.5" {
		t.Fatalf("ReadDSHDesktopVersion = %q, want v0.2.2-rc.5", ver)
	}
}

func TestResolveWindowsDSHDesktopRootDirectElectronLaunch(t *testing.T) {
	root := filepath.Join(t.TempDir(), "DeepSeek Harness")
	dshCmd := filepath.Join(root, "resources", "runtime", "cli", "bin", "dsh.cmd")
	runtimeJSON := filepath.Join(root, "resources", "runtime", "primary-runtime", "runtime.json")
	if err := os.MkdirAll(filepath.Dir(dshCmd), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(runtimeJSON), 0o755); err != nil {
		t.Fatal(err)
	}
	cmdBody := "@echo off\r\nsetlocal DisableDelayedExpansion\r\nset \"ELECTRON_RUN_AS_NODE=1\"\r\n\"%~dp0..\\..\\..\\..\\DeepSeek Harness.exe\" --expose-internals \"%~dp0..\\..\\..\\app.asar\\dsh\\node_modules\\@deepseek-ai\\dsh-desktop-host\\lib\\cli.js\" %*\r\nexit /b %errorlevel%\r\n"
	if err := os.WriteFile(dshCmd, []byte(cmdBody), 0o644); err != nil {
		t.Fatal(err)
	}
	exe := filepath.Join(root, "DeepSeek Harness.exe")
	if err := os.WriteFile(exe, []byte("exe"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "resources", "app.asar"), []byte("asar"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(runtimeJSON, []byte(`{"desktopVersion":"0.2.2-rc.5"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	plan, ok := resolveWindowsDSHDesktopRoot(root)
	if !ok || !plan.IsDesktop {
		t.Fatalf("resolveWindowsDSHDesktopRoot failed: ok=%v plan=%+v", ok, plan)
	}
	if plan.DisplayPath != dshCmd {
		t.Fatalf("DisplayPath = %q, want %q", plan.DisplayPath, dshCmd)
	}
	if plan.Binary != exe {
		t.Fatalf("Binary = %q, want %q", plan.Binary, exe)
	}
	if plan.Env["ELECTRON_RUN_AS_NODE"] != "1" {
		t.Fatalf("expected ELECTRON_RUN_AS_NODE=1, got %+v", plan.Env)
	}
	wantEntry := filepath.Join(root, "resources", "app.asar", "dsh", "node_modules", "@deepseek-ai", "dsh-desktop-host", "lib", "cli.js")
	if len(plan.Args) != 4 || plan.Args[0] != "--expose-internals" || plan.Args[1] != wantEntry || plan.Args[2] != "--profile" || plan.Args[3] != "acp" {
		t.Fatalf("unexpected direct launch args: %#v (want entry %q)", plan.Args, wantEntry)
	}
	if !IsDSHDesktopPath(dshCmd) {
		t.Fatalf("expected IsDSHDesktopPath(%q) = true", dshCmd)
	}
	if ver := ReadDSHDesktopVersion(dshCmd); ver != "v0.2.2-rc.5" {
		t.Fatalf("ReadDSHDesktopVersion = %q, want v0.2.2-rc.5", ver)
	}
}

func TestParseACPGroupedModelOptionsDSH(t *testing.T) {
	raw := json.RawMessage(`{
		"sessionId": "s1",
		"configOptions": [{
			"id": "model",
			"name": "Model",
			"category": "model",
			"type": "select",
			"currentValue": "[\"deepseek-official\",\"deepseek-v4-flash\"]",
			"options": [
				{
					"group": "deepseek-official",
					"name": "DeepSeek",
					"options": [
						{"value": "[\"deepseek-official\",\"deepseek-v4-flash\"]", "name": "deepseek-v4-flash"}
					]
				},
				{
					"group": "deepseek-account",
					"name": "DeepSeek Account",
					"options": [
						{"value": "[\"deepseek-account\",\"deepseek-flash\"]", "name": "DeepSeek-V4.1-Flash"},
						{"value": "[\"deepseek-account\",\"deepseek-v4-pro\"]", "name": "DeepSeek-V4-Pro", "description": "Pro model"}
					]
				}
			]
		}]
	}`)

	res, ok := parseACPSessionModels(raw)
	if !ok {
		t.Fatalf("expected grouped ACP model options to parse")
	}
	if len(res.Options) != 3 {
		t.Fatalf("expected 3 grouped model options, got %d: %+v", len(res.Options), res.Options)
	}
	if res.DefaultModel != `["deepseek-official","deepseek-v4-flash"]` {
		t.Fatalf("DefaultModel = %q", res.DefaultModel)
	}
	if !strings.Contains(res.Options[1].Label, "DeepSeek Account") || !strings.Contains(res.Options[1].Label, "DeepSeek-V4.1-Flash") {
		t.Fatalf("expected group-qualified label, got %q", res.Options[1].Label)
	}

	var meta acpSessionMeta
	if err := json.Unmarshal(raw, &meta); err != nil {
		t.Fatal(err)
	}
	opt := findACPConfigOption(meta.ConfigOptions, "model")
	if got, _ := resolveACPModelOption(opt, "deepseek-v4-pro"); got != `["deepseek-account","deepseek-v4-pro"]` {
		t.Fatalf("bare model resolve = %q", got)
	}
	if got, _ := resolveACPModelOption(opt, "deepseek-account/deepseek-flash"); got != `["deepseek-account","deepseek-flash"]` {
		t.Fatalf("provider/model resolve = %q", got)
	}

	// When signed into Desktop account without DEEPSEEK_API_KEY, default model should
	// automatically promote from unauthenticated deepseek-official to deepseek-account.
	if got := pickDSHAccountDefaultModel(meta); got != `["deepseek-account","deepseek-flash"]` {
		t.Fatalf("pickDSHAccountDefaultModel = %q, want deepseek-account flash", got)
	}
	preferDSHAccountDefaultModel(&res)
	if res.DefaultModel != `["deepseek-account","deepseek-flash"]` || res.Options[0].IsDefault || !res.Options[1].IsDefault {
		t.Fatalf("preferDSHAccountDefaultModel did not promote deepseek-account option: %+v", res)
	}
}
