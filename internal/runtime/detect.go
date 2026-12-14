package runtime

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"strings"
	"sync"
	"time"
)

// ResolveCLIBinary locates a CLI executable across explicit preferred directories,
// PATH, and common user/Homebrew install locations (so background daemons with a
// minimal LaunchAgent/systemd/Windows PATH still find user-installed CLIs).
func ResolveCLIBinary(name string, extraDirs ...string) (string, bool) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", false
	}
	if filepath.IsAbs(name) || strings.ContainsAny(name, `/\`) {
		if isExecutableFile(name) {
			return name, true
		}
		return "", false
	}

	home, _ := os.UserHomeDir()
	var preferred []string
	preferred = append(preferred, extraDirs...)
	switch strings.ToLower(name) {
	case "grok":
		if d := strings.TrimSpace(os.Getenv("GROK_BIN_DIR")); d != "" {
			preferred = append(preferred, d)
		}
		if ghome := strings.TrimSpace(os.Getenv("GROK_HOME")); ghome != "" {
			preferred = append(preferred, filepath.Join(ghome, "bin"))
		}
		if home != "" {
			preferred = append(preferred, filepath.Join(home, ".grok", "bin"))
		}
	case "claude":
		if home != "" {
			preferred = append(preferred, filepath.Join(home, ".claude", "local"))
		}
	case "opencode":
		if home != "" {
			preferred = append(preferred, filepath.Join(home, ".opencode", "bin"))
		}
	case "kimi":
		if home != "" {
			preferred = append(preferred, filepath.Join(home, ".kimi", "bin"))
		}
	}

	// 1. Official / preferred installer directories first (e.g. ~/.grok/bin beats stray npm grok.cmd).
	if p, ok := findBinaryInDirs(name, preferred); ok {
		return p, true
	}

	// 2. Standard PATH lookup.
	if p, err := exec.LookPath(name); err == nil && p != "" {
		return p, true
	}

	// 3. Common user / package-manager bin directories omitted in minimal daemon PATH.
	var fallbackDirs []string
	if home != "" {
		fallbackDirs = append(fallbackDirs,
			filepath.Join(home, ".local", "bin"),
			filepath.Join(home, ".bun", "bin"),
			filepath.Join(home, ".npm-global", "bin"),
			filepath.Join(home, "bin"),
		)
	}
	if goruntime.GOOS != "windows" && pathIncludesSystemDirs(os.Getenv("PATH")) {
		fallbackDirs = append(fallbackDirs, "/opt/homebrew/bin", "/usr/local/bin")
	}
	return findBinaryInDirs(name, fallbackDirs)
}

// pathIncludesSystemDirs guards host-wide /opt/homebrew/bin & /usr/local/bin fallbacks
// so minimal LaunchAgent/systemd PATHs (/usr/bin:/bin) discover Homebrew binaries while
// synthetic isolated test PATHs never leak host binaries.
func pathIncludesSystemDirs(pathEnv string) bool {
	for _, seg := range filepath.SplitList(pathEnv) {
		switch filepath.Clean(strings.TrimSpace(seg)) {
		case "/usr/bin", "/bin":
			return true
		}
	}
	return false
}

func findBinaryInDirs(name string, dirs []string) (string, bool) {
	candidates := []string{name}
	if goruntime.GOOS == "windows" && filepath.Ext(name) == "" {
		candidates = []string{name + ".exe", name + ".cmd", name + ".bat", name}
	}
	seen := map[string]bool{}
	for _, dir := range dirs {
		dir = strings.TrimSpace(dir)
		if dir == "" || seen[dir] {
			continue
		}
		seen[dir] = true
		for _, cand := range candidates {
			p := filepath.Join(dir, cand)
			if isExecutableFile(p) {
				return p, true
			}
		}
	}
	return "", false
}

func isExecutableFile(p string) bool {
	st, err := os.Stat(p)
	if err != nil || st.IsDir() {
		return false
	}
	if goruntime.GOOS == "windows" {
		return true
	}
	return st.Mode().Perm()&0o111 != 0
}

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
	DefaultEffortLevels []string         `json:"defaultEffortLevels,omitempty"`
	DefaultEffort       string           `json:"defaultEffort,omitempty"`
	AuthStatus          string           `json:"authStatus,omitempty"` // "logged_in" | "logged_out" | "unknown"
	AuthAccount         string           `json:"authAccount,omitempty"`
	AuthDetail          string           `json:"authDetail,omitempty"`
	CanLogin            bool             `json:"canLogin,omitempty"`
	LoginMethods        []AuthMethodSpec `json:"loginMethods,omitempty"`
	LoginManualHint     string           `json:"loginManualHint,omitempty"`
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
		if spec.Auth != nil {
			out[i].CanLogin = len(spec.Auth.Methods) > 0
			out[i].LoginMethods = append([]AuthMethodSpec{}, spec.Auth.Methods...)
			out[i].LoginManualHint = spec.Auth.ManualHint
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
				p, ok = ResolveCLIBinary(sp.Binary)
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
			if sp.Auth != nil && sp.Auth.CheckAuth != nil {
				innerWG.Add(1)
				go func() {
					defer innerWG.Done()
					st := sp.Auth.CheckAuth(ctx, p)
					out[idx].AuthStatus = st.State
					out[idx].AuthAccount = st.Account
					out[idx].AuthDetail = st.Detail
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
