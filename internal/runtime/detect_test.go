package runtime

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestParseVersionToken(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"2.1.341 (Claude Code)\n", "v2.1.341"},
		{"codex-cli 0.177.1\n", "v0.177.1"},
		{"v0.5.0-beta.1", "v0.5.0-beta.1"},
		{"", ""},
	}
	for _, tc := range cases {
		if got := parseVersionToken(tc.in); got != tc.want {
			t.Errorf("parseVersionToken(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestDetectLocalHarnessesSyntheticPath(t *testing.T) {
	binDir := t.TempDir()
	fakeClaude := filepath.Join(binDir, "claude")
	script := "#!/bin/sh\necho \"2.9.1 (Claude Code)\"\n"
	if err := os.WriteFile(fakeClaude, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", binDir)
	got := DetectLocalHarnesses(context.Background())
	if len(got) != 3 {
		t.Fatalf("expected 3 known harnesses, got %d", len(got))
	}
	if !got[0].Installed || got[0].ID != "claude" || got[0].Version != "v2.9.1" {
		t.Fatalf("expected claude detected with v2.9.1, got %+v", got[0])
	}
	if got[1].Installed || got[2].Installed {
		t.Fatalf("expected codex and gemini not installed in synthetic PATH, got %+v %+v", got[1], got[2])
	}
}
