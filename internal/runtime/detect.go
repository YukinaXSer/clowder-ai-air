package runtime

import (
	"context"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

// DetectedHarness describes a locally probeable CLI harness and its runtime availability.
type DetectedHarness struct {
	ID        string   `json:"id"`
	Label     string   `json:"label"`
	Binary    string   `json:"binary"`
	Installed bool     `json:"installed"`
	Path      string   `json:"path,omitempty"`
	Version   string   `json:"version,omitempty"`
	Models    []string `json:"models"`
}

var knownHarnesses = []DetectedHarness{
	{
		ID:     "claude",
		Label:  "Claude Code",
		Binary: "claude",
		Models: []string{"claude-opus-4-6", "claude-sonnet-4-6", "claude-haiku-4-5"},
	},
	{
		ID:     "codex",
		Label:  "Codex",
		Binary: "codex",
		Models: []string{"gpt-5.3-codex", "o3-pro", "o4-mini"},
	},
	{
		ID:     "devin",
		Label:  "Devin",
		Binary: "devin",
		Models: []string{"adaptive", "swe-2.1", "swe-2"},
	},
	{
		ID:     "antigravity",
		Label:  "Antigravity",
		Binary: "agy",
		Models: []string{"gemini-2.5-pro", "claude-opus-4-6"},
	},
	{
		ID:     "gemini",
		Label:  "Gemini CLI",
		Binary: "gemini",
		Models: []string{"gemini-2.5-pro", "gemini-2.5-flash"},
	},
	{
		ID:     "deepseek",
		Label:  "DeepSeek",
		Binary: "deepseek",
		Models: []string{"deepseek-r1", "deepseek-v3"},
	},
}

var semverRe = regexp.MustCompile(`v?\d+\.\d+(?:\.\d+)?(?:-[0-9A-Za-z.-]+)?`)

// DetectLocalHarnesses probes $PATH concurrently for supported CLI harnesses and their versions.
func DetectLocalHarnesses(ctx context.Context) []DetectedHarness {
	out := make([]DetectedHarness, len(knownHarnesses))
	var wg sync.WaitGroup

	for i, spec := range knownHarnesses {
		out[i] = spec
		out[i].Models = append([]string{}, spec.Models...)
		wg.Add(1)
		go func(idx int, bin string) {
			defer wg.Done()
			p, err := exec.LookPath(bin)
			if err != nil {
				return
			}
			out[idx].Installed = true
			out[idx].Path = p
			out[idx].Version = probeBinaryVersion(ctx, p)
		}(i, spec.Binary)
	}
	wg.Wait()
	return out
}

func probeBinaryVersion(ctx context.Context, binPath string) string {
	tctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	raw, err := exec.CommandContext(tctx, binPath, "--version").CombinedOutput()
	if err != nil && len(raw) == 0 {
		return ""
	}
	return parseVersionToken(string(raw))
}

func parseVersionToken(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if m := semverRe.FindString(s); m != "" {
		if !strings.HasPrefix(m, "v") {
			return "v" + m
		}
		return m
	}
	line := strings.Split(s, "\n")[0]
	if len(line) > 24 {
		line = line[:24]
	}
	return strings.TrimSpace(line)
}
