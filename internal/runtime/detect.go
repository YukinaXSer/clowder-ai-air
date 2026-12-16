package runtime

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	goruntime "runtime"
	"sort"
	"strconv"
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

	// 3. Common user / package-manager / version-manager bin directories omitted in minimal daemon or GUI app PATH.
	var fallbackDirs []string
	if home != "" {
		fallbackDirs = append(fallbackDirs,
			filepath.Join(home, ".local", "bin"),
			filepath.Join(home, ".local", "share", "mise", "shims"),
			filepath.Join(home, ".asdf", "shims"),
			filepath.Join(home, ".volta", "bin"),
			filepath.Join(home, ".fnm", "aliases", "default", "bin"),
			filepath.Join(home, ".local", "share", "fnm", "aliases", "default", "bin"),
			filepath.Join(home, ".bun", "bin"),
			filepath.Join(home, ".npm-global", "bin"),
			filepath.Join(home, ".npm-packages", "bin"),
			filepath.Join(home, ".yarn", "bin"),
			filepath.Join(home, ".config", "yarn", "global", "node_modules", ".bin"),
			filepath.Join(home, ".cargo", "bin"),
			filepath.Join(home, "bin"),
		)
		switch goruntime.GOOS {
		case "darwin":
			fallbackDirs = append(fallbackDirs,
				filepath.Join(home, "Library", "Application Support", "fnm", "aliases", "default", "bin"),
				filepath.Join(home, "Library", "pnpm"),
			)
		case "windows":
			if appData := strings.TrimSpace(os.Getenv("APPDATA")); appData != "" {
				fallbackDirs = append(fallbackDirs, filepath.Join(appData, "npm"))
			}
			if localAppData := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); localAppData != "" {
				fallbackDirs = append(fallbackDirs,
					filepath.Join(localAppData, "agy", "bin"),
					filepath.Join(localAppData, "pnpm"),
					filepath.Join(localAppData, "Volta", "bin"),
				)
			}
			fallbackDirs = append(fallbackDirs, filepath.Join(home, "scoop", "shims"))
		default:
			fallbackDirs = append(fallbackDirs, filepath.Join(home, ".local", "share", "pnpm"))
		}
		fallbackDirs = append(fallbackDirs, nvmNodeBinDirs(home)...)
	}
	if goruntime.GOOS != "windows" && pathIncludesSystemDirs(os.Getenv("PATH")) {
		fallbackDirs = append(fallbackDirs, "/opt/homebrew/bin", "/usr/local/bin")
	}
	return findBinaryInDirs(name, fallbackDirs)
}

// nvmNodeBinDirs returns installed nvm Node version bin directories sorted newest-first.
func nvmNodeBinDirs(home string) []string {
	var roots []string
	if home != "" {
		roots = append(roots, filepath.Join(home, ".nvm"))
	}
	if nvmDir := strings.TrimSpace(os.Getenv("NVM_DIR")); nvmDir != "" && pathIncludesSystemDirs(os.Getenv("PATH")) {
		roots = append(roots, nvmDir)
	}
	var out []string
	seen := map[string]bool{}
	for _, nvmDir := range roots {
		versionsRoot := filepath.Join(nvmDir, "versions", "node")
		entries, err := os.ReadDir(versionsRoot)
		if err != nil || len(entries) == 0 {
			continue
		}
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			if e.IsDir() {
				names = append(names, e.Name())
			}
		}
		sort.Slice(names, func(i, j int) bool {
			return compareVersionDesc(names[i], names[j])
		})
		for _, n := range names {
			dir := filepath.Join(versionsRoot, n, "bin")
			if !seen[dir] {
				seen[dir] = true
				out = append(out, dir)
			}
		}
	}
	return out
}

func compareVersionDesc(a, b string) bool {
	pa := parseNumericVersion(a)
	pb := parseNumericVersion(b)
	for i := 0; i < len(pa) && i < len(pb); i++ {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return a > b
}

func parseNumericVersion(s string) [3]int {
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")
	if idx := strings.IndexAny(s, "-+"); idx >= 0 {
		s = s[:idx]
	}
	parts := strings.Split(s, ".")
	var out [3]int
	for i := 0; i < len(parts) && i < 3; i++ {
		out[i], _ = strconv.Atoi(parts[i])
	}
	return out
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

func resolveSpecBinary(sp AdapterSpec) (string, bool) {
	if sp.ResolveBinary != nil {
		return sp.ResolveBinary()
	}
	if sp.Binary != "" {
		return ResolveCLIBinary(sp.Binary)
	}
	return "", false
}

// DetectInstalledAdapters quickly scans local executables (no subprocess probes)
// and returns installed built-in adapter IDs in canonical BuiltinSpecs() order.
func DetectInstalledAdapters() []string {
	specs := BuiltinSpecs()
	installed := make([]string, 0, len(specs))
	for _, sp := range specs {
		if p, ok := resolveSpecBinary(sp); ok && p != "" {
			installed = append(installed, sp.ID)
		}
	}
	return installed
}

// DetectReadyAdapters probes installed built-in CLI harnesses concurrently for auth readiness,
// returning (ready, installed, unauthenticated) adapter IDs in canonical BuiltinSpecs() order.
// Adapters whose auth state is explicitly logged_out are excluded from `ready`;
// `logged_in` and `unknown` (e.g. offline/probe timeout) are conservatively retained in `ready`.
func DetectReadyAdapters(ctx context.Context) (ready []string, installed []string, unauth []string) {
	specs := BuiltinSpecs()
	type probeResult struct {
		installed bool
		loggedOut bool
	}
	results := make([]probeResult, len(specs))
	var wg sync.WaitGroup
	for i, sp := range specs {
		p, ok := resolveSpecBinary(sp)
		if !ok || p == "" {
			continue
		}
		results[i].installed = true
		if sp.Auth == nil || sp.Auth.CheckAuth == nil {
			continue
		}
		wg.Add(1)
		go func(idx int, spec AdapterSpec, binPath string) {
			defer wg.Done()
			tctx, cancel := context.WithTimeout(ctx, authStatusCheckTimout)
			defer cancel()
			st := spec.Auth.CheckAuth(tctx, binPath)
			if st.State == AuthStateLoggedOut {
				results[idx].loggedOut = true
			}
		}(i, sp, p)
	}
	wg.Wait()

	ready = make([]string, 0, len(specs))
	installed = make([]string, 0, len(specs))
	unauth = make([]string, 0, len(specs))
	for i, sp := range specs {
		if !results[i].installed {
			continue
		}
		installed = append(installed, sp.ID)
		if results[i].loggedOut {
			unauth = append(unauth, sp.ID)
		} else {
			ready = append(ready, sp.ID)
		}
	}
	return ready, installed, unauth
}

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

			p, ok := resolveSpecBinary(sp)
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
	// Windows npm .cmd shims spawn cmd.exe -> node.exe and routinely exceed 1.5s
	// under concurrent startup warmup; give them a wider timeout window.
	timeout := 1500 * time.Millisecond
	if goruntime.GOOS == "windows" {
		timeout = 5 * time.Second
	}
	tctx, cancel := context.WithTimeout(ctx, timeout)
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
