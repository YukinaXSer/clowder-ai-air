package runtime

import (
	"context"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"
)

// DetectedHarness describes a locally probeable CLI harness, its runtime availability,
// and its live (or fallback) model & reasoning effort catalog.
type DetectedHarness struct {
	ID                  string        `json:"id"`
	Label               string        `json:"label"`
	Binary              string        `json:"binary"`
	Color               string        `json:"color,omitempty"`
	SupportsSteer       bool          `json:"supportsSteer,omitempty"`
	Installed           bool          `json:"installed"`
	Path                string        `json:"path,omitempty"`
	Version             string        `json:"version,omitempty"`
	Models              []string      `json:"models"`
	ModelOptions        []ModelOption `json:"modelOptions,omitempty"`
	ModelsSource        string        `json:"modelsSource,omitempty"` // "live" | "fallback"
	DefaultModel        string        `json:"defaultModel,omitempty"`
	DefaultModelLabel   string        `json:"defaultModelLabel,omitempty"`
	DefaultEffortLevels []string      `json:"defaultEffortLevels,omitempty"`
	DefaultEffort       string        `json:"defaultEffort,omitempty"`
}

var semverRe = regexp.MustCompile(`v?\d+\.\d+(?:\.\d+)?(?:-[0-9A-Za-z.-]+)?`)

// DetectLocalHarnesses probes locally installed CLI harnesses concurrently,
// collecting their versions and live available models & reasoning effort levels
// from the single BuiltinSpecs() source of truth.
func DetectLocalHarnesses(ctx context.Context) []DetectedHarness {
	specs := BuiltinSpecs()
	out := make([]DetectedHarness, len(specs))
	var wg sync.WaitGroup

	for i, spec := range specs {
		out[i] = DetectedHarness{
			ID:                  spec.ID,
			Label:               spec.Label,
			Binary:              spec.Binary,
			Color:               spec.Color,
			SupportsSteer:       spec.SupportsSteer,
			Models:              append([]string{}, spec.FallbackModels...),
			ModelOptions:        fallbackModelOptions(spec.FallbackModels, spec.DefaultEffortLevels),
			ModelsSource:        "fallback",
			DefaultEffortLevels: append([]string{}, spec.DefaultEffortLevels...),
			DefaultEffort:       spec.DefaultEffort,
		}

		wg.Add(1)
		go func(idx int, sp AdapterSpec) {
			defer wg.Done()

			var (
				p  string
				ok bool
			)
			if sp.ResolveBinary != nil {
				p, ok = sp.ResolveBinary()
			} else if sp.Binary != "" {
				if resolved, err := exec.LookPath(sp.Binary); err == nil {
					p, ok = resolved, true
				}
			}
			if !ok || p == "" {
				return
			}
			out[idx].Installed = true
			out[idx].Path = p

			var innerWG sync.WaitGroup
			if !sp.SkipVersionProbe {
				innerWG.Add(1)
				go func() {
					defer innerWG.Done()
					out[idx].Version = probeBinaryVersion(ctx, p)
				}()
			}
			if sp.ProbeModels != nil {
				innerWG.Add(1)
				go func() {
					defer innerWG.Done()
					if probed, ok := sp.ProbeModels(ctx, p); ok {
						out[idx].ModelOptions = probed.Options
						out[idx].Models = modelIDsFromOptions(probed.Options)
						out[idx].ModelsSource = "live"
						if probed.DefaultModel != "" {
							out[idx].DefaultModel = probed.DefaultModel
						}
						if probed.DefaultModelLabel != "" {
							out[idx].DefaultModelLabel = probed.DefaultModelLabel
						}
						if len(probed.DefaultEffortLevels) > 0 {
							out[idx].DefaultEffortLevels = probed.DefaultEffortLevels
						}
						if probed.DefaultEffort != "" {
							out[idx].DefaultEffort = probed.DefaultEffort
						}
					}
				}()
			}
			innerWG.Wait()
		}(i, spec)
	}
	wg.Wait()
	return out
}

func probeBinaryVersion(ctx context.Context, binPath string) string {
	tctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	raw, ok := runProbeCombinedOutput(tctx, binPath, "--version")
	if !ok && len(raw) == 0 {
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
