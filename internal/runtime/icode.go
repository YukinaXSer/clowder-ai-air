package runtime

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	goruntime "runtime"
	"sort"
	"strings"
)

// ICodeRunner invokes the iCode (chrys) CLI over ACP (`icode acp --approval bypass`),
// supporting session persistence (`session/load`), model profile switching (`session/set_model`),
// structured tool calls, and token usage reporting.
type ICodeRunner struct {
	Binary string   // defaults to "icode"
	Args   []string // optional override (defaults to ["acp", "--approval", "bypass"])
}

func (r *ICodeRunner) Run(ctx context.Context, req RunRequest) (RunHandle, error) {
	bin := strings.TrimSpace(r.Binary)
	if bin == "" {
		if resolved, ok := resolveICodeBinaryPath(); ok {
			bin = resolved
		} else {
			bin = "icode"
		}
	}
	args := r.Args
	if len(args) == 0 {
		args = []string{"acp", "--approval", "bypass"}
	}
	acp := &ACPRunner{
		Binary: bin,
		Args:   args,
		Mode:   "bypass",
	}
	return acp.Run(ctx, req)
}

// DefaultICodeConfigDir returns iCode's native configuration/data directory
// (`%APPDATA%\chrys` on Windows, `~/.chrys` on Unix/macOS).
func DefaultICodeConfigDir() string {
	if goruntime.GOOS == "windows" {
		if app := strings.TrimSpace(os.Getenv("APPDATA")); app != "" {
			return filepath.Join(app, "chrys")
		}
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			return filepath.Join(home, "AppData", "Roaming", "chrys")
		}
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".chrys")
}

func resolveICodeBinaryPath() (string, bool) {
	var extraDirs []string
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if goruntime.GOOS == "windows" {
			extraDirs = append(extraDirs, filepath.Join(home, "AppData", "Local", "chrys", "bin"))
		}
		extraDirs = append(extraDirs, filepath.Join(home, ".local", "bin"))
	}
	if goruntime.GOOS == "windows" && pathIncludesSystemDirs(os.Getenv("PATH")) {
		if local := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); local != "" {
			extraDirs = append(extraDirs, filepath.Join(local, "chrys", "bin"))
		}
	}
	return ResolveCLIBinary("icode", extraDirs...)
}

type icodeModelProfileMeta struct {
	ID       string
	Name     string
	Provider string
	ModelID  string
	HasKey   bool
}

func scanICodeModelProfiles(configDir string) []icodeModelProfileMeta {
	if strings.TrimSpace(configDir) == "" {
		return nil
	}
	entries, err := os.ReadDir(filepath.Join(configDir, "models"))
	if err != nil {
		return nil
	}
	var out []icodeModelProfileMeta
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		lower := strings.ToLower(entry.Name())
		if !strings.HasSuffix(lower, ".yaml") && !strings.HasSuffix(lower, ".yml") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(configDir, "models", entry.Name()))
		if err != nil {
			continue
		}
		meta := parseICodeModelYAML(raw, strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name())))
		if meta.ID != "" && (meta.ModelID != "" || meta.HasKey) {
			out = append(out, meta)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func parseICodeModelYAML(raw []byte, fallbackID string) icodeModelProfileMeta {
	meta := icodeModelProfileMeta{ID: strings.TrimSpace(fallbackID)}
	for _, ln := range strings.Split(string(raw), "\n") {
		trimmed := strings.TrimSpace(ln)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		// Only top-level scalar keys.
		if len(ln) > 0 && (ln[0] == ' ' || ln[0] == '\t') {
			continue
		}
		k, v, ok := strings.Cut(trimmed, ":")
		if !ok {
			continue
		}
		val := unquoteYAMLValue(v)
		switch strings.TrimSpace(k) {
		case "id":
			if val != "" {
				meta.ID = val
			}
		case "name":
			meta.Name = val
		case "provider":
			meta.Provider = val
		case "model_id":
			meta.ModelID = val
		case "api_key":
			if val != "" {
				meta.HasKey = true
			}
		}
	}
	if meta.Name == "" {
		meta.Name = meta.ID
	}
	return meta
}

func probeICodeModels(ctx context.Context, binPath string) (probedModelsResult, bool) {
	tctx, cancel := context.WithTimeout(ctx, modelProbeTimeout)
	defer cancel()

	if out, ok := runProbeStdout(tctx, binPath, "model", "--json"); ok && len(out) > 0 {
		if res, parsed := parseICodeModelsJSON(out); parsed {
			return res, true
		}
	}

	// Fast fallback: read local `<chrysConfigDir>/models/*.yaml` directly.
	profiles := scanICodeModelProfiles(DefaultICodeConfigDir())
	if len(profiles) == 0 {
		return probedModelsResult{}, false
	}
	opts := make([]ModelOption, 0, len(profiles))
	for _, p := range profiles {
		opts = append(opts, ModelOption{
			ID:          p.ID,
			Label:       p.Name,
			Group:       p.Provider,
			Description: p.ModelID,
		})
	}
	return probedModelsResult{Options: opts}, true
}

func parseICodeModelsJSON(raw []byte) (probedModelsResult, bool) {
	var doc struct {
		Active string `json:"active"`
		Models []struct {
			ID       string `json:"id"`
			Name     string `json:"name"`
			Provider string `json:"provider"`
			ModelID  string `json:"modelId"`
			Active   bool   `json:"active"`
		} `json:"models"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil || len(doc.Models) == 0 {
		return probedModelsResult{}, false
	}
	activeID := strings.TrimSpace(doc.Active)
	var res probedModelsResult
	seen := map[string]bool{}
	for _, m := range doc.Models {
		id := strings.TrimSpace(m.ID)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		label := strings.TrimSpace(m.Name)
		if label == "" {
			label = id
		}
		isDef := m.Active || (activeID != "" && id == activeID)
		res.Options = append(res.Options, ModelOption{
			ID:          id,
			Label:       label,
			Group:       strings.TrimSpace(m.Provider),
			Description: strings.TrimSpace(m.ModelID),
			IsDefault:   isDef,
		})
		if isDef && res.DefaultModel == "" {
			res.DefaultModel = id
			res.DefaultModelLabel = label
		}
	}
	if len(res.Options) == 0 {
		return probedModelsResult{}, false
	}
	return res, true
}

func checkICodeAuth(ctx context.Context, binPath string) AuthStatus {
	profiles := scanICodeModelProfiles(DefaultICodeConfigDir())
	if len(profiles) > 0 {
		names := make([]string, 0, len(profiles))
		for _, p := range profiles {
			names = append(names, p.ID)
		}
		label := strings.Join(names, ", ")
		if len(names) > 2 {
			label = names[0] + ", " + names[1] + " +" + strconvItoa(len(names)-2)
		}
		return AuthStatus{State: AuthStateLoggedIn, Account: label}
	}
	if strings.TrimSpace(binPath) != "" {
		tctx, cancel := context.WithTimeout(ctx, authStatusCheckTimout)
		out, ok := runProbeStdout(tctx, binPath, "model", "--json")
		cancel()
		if ok {
			if res, parsed := parseICodeModelsJSON(out); parsed && len(res.Options) > 0 {
				acct := res.DefaultModelLabel
				if acct == "" {
					acct = res.Options[0].Label
				}
				return AuthStatus{State: AuthStateLoggedIn, Account: acct}
			}
		}
	}
	return AuthStatus{State: AuthStateLoggedOut, Detail: "未配置模型档案"}
}

func strconvItoa(n int) string {
	if n <= 0 {
		return "0"
	}
	var digits [20]byte
	i := len(digits)
	for n > 0 {
		i--
		digits[i] = byte('0' + n%10)
		n /= 10
	}
	return string(digits[i:])
}
