package runtime

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	goruntime "runtime"
	"sort"
	"strings"
	"time"
)

// CodeAgentRunner invokes CodeAgentCLI over ACP (`codeagent --acp`), supporting
// session resume (`session/load`), permission mode switching (`bypassPermissions`),
// model selection (`session/set_model`), image attachments, and tool streaming.
type CodeAgentRunner struct {
	Binary string   // defaults to "codeagent"
	Args   []string // optional override (defaults to ["--acp"])
}

func (r *CodeAgentRunner) Run(ctx context.Context, req RunRequest) (RunHandle, error) {
	bin := strings.TrimSpace(r.Binary)
	if bin == "" {
		if resolved, ok := resolveCodeAgentBinaryPath(); ok {
			bin = resolved
		} else {
			bin = "codeagent"
		}
	}
	args := r.Args
	if len(args) == 0 {
		args = []string{"--acp"}
	}
	acp := &ACPRunner{
		Binary: bin,
		Args:   args,
		Mode:   "bypassPermissions",
	}
	return acp.Run(ctx, req)
}

// DefaultCodeAgentConfigDir returns CodeAgentCLI's config directory
// (`CODEAGENT3_CONFIG_DIR` or `~/.cac`).
func DefaultCodeAgentConfigDir() string {
	if v := strings.TrimSpace(os.Getenv("CODEAGENT3_CONFIG_DIR")); v != "" {
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".cac")
}

// DefaultCodeAgentProfilePath returns `~/.cac.json` (or `<configDir>/.cac.json`
// when CODEAGENT3_CONFIG_DIR is explicitly overridden).
func DefaultCodeAgentProfilePath(configDir string) string {
	if configDir != "" {
		home, _ := os.UserHomeDir()
		if home != "" && filepath.Clean(configDir) != filepath.Clean(filepath.Join(home, ".cac")) {
			return filepath.Join(configDir, ".cac.json")
		}
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".cac.json")
}

func resolveCodeAgentBinaryPath() (string, bool) {
	var extraDirs []string
	if goruntime.GOOS == "windows" && pathIncludesSystemDirs(os.Getenv("PATH")) {
		if pf := strings.TrimSpace(os.Getenv("ProgramFiles")); pf != "" {
			extraDirs = append(extraDirs, filepath.Join(pf, "CodeAgentCLI"))
		} else {
			extraDirs = append(extraDirs, `C:\Program Files\CodeAgentCLI`)
		}
		if local := strings.TrimSpace(os.Getenv("LOCALAPPDATA")); local != "" {
			extraDirs = append(extraDirs, filepath.Join(local, "CodeAgentCLI"))
		}
	}
	if p, ok := ResolveCLIBinary("codeagent", extraDirs...); ok {
		return p, true
	}
	return ResolveCLIBinary("codeagentcli", extraDirs...)
}

func probeCodeAgentModels(ctx context.Context, binPath string) (probedModelsResult, bool) {
	cfgDir := DefaultCodeAgentConfigDir()
	profilePath := DefaultCodeAgentProfilePath(cfgDir)
	defaultModel := readCodeAgentDefaultModel(cfgDir)

	if res, ok := readCodeAgentCachedModels(profilePath, defaultModel); ok {
		return res, true
	}

	// Fallback: query ACP `session/new` to discover live available models.
	tctx, cancel := context.WithTimeout(ctx, modelProbeTimeout)
	defer cancel()
	cwd, _ := os.Getwd()
	if cwd == "" {
		cwd = os.TempDir()
	}
	conn, err := startJSONRPCConn(tctx, binPath, []string{"--acp"}, cwd, probeEnv(), nil, jsonrpcHandlers{})
	if err != nil {
		return probedModelsResult{}, false
	}
	defer func() {
		conn.Close()
		conn.WaitReader()
	}()
	if _, err := conn.Call(tctx, "initialize", map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": map[string]any{},
		"clientInfo":         map[string]any{"name": "clowder-probe", "version": "2.0"},
	}); err != nil {
		return probedModelsResult{}, false
	}
	raw, err := conn.Call(tctx, "session/new", map[string]any{
		"cwd":        cwd,
		"mcpServers": []any{},
	})
	if err != nil {
		return probedModelsResult{}, false
	}
	var meta acpSessionMeta
	if json.Unmarshal(raw, &meta) != nil || meta.Models == nil || len(meta.Models.AvailableModels) == 0 {
		return probedModelsResult{}, false
	}
	cur := strings.TrimSpace(meta.Models.CurrentModelID)
	var res probedModelsResult
	seen := map[string]bool{}
	for _, m := range meta.Models.AvailableModels {
		id := strings.TrimSpace(m.ModelID)
		if id == "" {
			id = strings.TrimSpace(m.ID)
		}
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		label := strings.TrimSpace(m.Name)
		if label == "" {
			label = id
		}
		isDef := cur != "" && id == cur
		res.Options = append(res.Options, ModelOption{
			ID:          id,
			Label:       label,
			Description: strings.TrimSpace(m.Description),
			IsDefault:   isDef,
		})
		if isDef {
			res.DefaultModel = id
			res.DefaultModelLabel = label
		}
	}
	if len(res.Options) == 0 {
		return probedModelsResult{}, false
	}
	return res, true
}

func readCodeAgentDefaultModel(cfgDir string) string {
	if strings.TrimSpace(cfgDir) == "" {
		return ""
	}
	raw, err := os.ReadFile(filepath.Join(cfgDir, "settings.json"))
	if err != nil {
		return ""
	}
	var cfg struct {
		Model    string `json:"model"`
		Provider string `json:"provider"`
	}
	if json.Unmarshal(raw, &cfg) != nil {
		return ""
	}
	model := strings.TrimSpace(cfg.Model)
	prov := strings.TrimSpace(cfg.Provider)
	if model == "" {
		return ""
	}
	if prov != "" && !strings.Contains(model, "/") {
		return prov + "/" + model
	}
	return model
}

func readCodeAgentCachedModels(profilePath, defaultModel string) (probedModelsResult, bool) {
	if strings.TrimSpace(profilePath) == "" {
		return probedModelsResult{}, false
	}
	raw, err := os.ReadFile(profilePath)
	if err != nil {
		return probedModelsResult{}, false
	}
	var doc struct {
		EnterpriseCacheV35 string `json:"enterpriseModelOptionsCacheV3_5"`
		ProviderModels     map[string]struct {
			Models []string `json:"models"`
		} `json:"providerModelsCache"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return probedModelsResult{}, false
	}

	var opts []ModelOption
	seen := map[string]bool{}
	defNorm := strings.TrimSpace(defaultModel)
	defBare := defNorm
	if _, bare, ok := strings.Cut(defNorm, "/"); ok {
		defBare = bare
	}

	if decoded := decodeCodeAgentModelCache(doc.EnterpriseCacheV35); len(decoded) > 0 {
		var entries []struct {
			Value       string `json:"value"`
			Label       string `json:"label"`
			Description string `json:"description"`
			ProviderKey string `json:"providerKey"`
		}
		if json.Unmarshal(decoded, &entries) == nil {
			for _, e := range entries {
				val := strings.TrimSpace(e.Value)
				if val == "" {
					continue
				}
				id := val
				if pk := strings.TrimSpace(e.ProviderKey); pk != "" && !strings.Contains(val, "/") {
					id = pk + "/" + val
				}
				if seen[id] {
					continue
				}
				seen[id] = true
				label := strings.TrimSpace(e.Label)
				if label == "" {
					label = val
				}
				isDef := defNorm != "" && (id == defNorm || val == defBare)
				opts = append(opts, ModelOption{
					ID:          id,
					Label:       label,
					Group:       strings.TrimSpace(e.ProviderKey),
					Description: strings.TrimSpace(e.Description),
					IsDefault:   isDef,
				})
			}
		}
	}

	if len(opts) == 0 && len(doc.ProviderModels) > 0 {
		var names []string
		for _, entry := range doc.ProviderModels {
			for _, m := range entry.Models {
				m = strings.TrimSpace(m)
				if m != "" && !seen[m] {
					seen[m] = true
					names = append(names, m)
				}
			}
		}
		sort.Strings(names)
		for _, m := range names {
			opts = append(opts, ModelOption{
				ID:        m,
				Label:     m,
				IsDefault: defNorm != "" && (m == defNorm || m == defBare),
			})
		}
	}

	if len(opts) == 0 {
		return probedModelsResult{}, false
	}
	res := probedModelsResult{Options: opts}
	for _, o := range opts {
		if o.IsDefault {
			res.DefaultModel = o.ID
			res.DefaultModelLabel = o.Label
			break
		}
	}
	return res, true
}

func decodeCodeAgentModelCache(encoded string) []byte {
	s := strings.TrimSpace(encoded)
	if s == "" {
		return nil
	}
	// CodeAgent encodes enterpriseModelOptionsCacheV3_5 as base64("CacheV_5") + base64(json) + base64("End").
	s = strings.TrimPrefix(s, "Q2FjaGVWXzU=")
	s = strings.TrimSuffix(s, "RW5k")
	if b, err := base64.StdEncoding.DecodeString(s); err == nil && len(bytes.TrimSpace(b)) > 0 {
		return bytes.TrimSpace(b)
	}
	if b, err := base64.RawStdEncoding.DecodeString(s); err == nil && len(bytes.TrimSpace(b)) > 0 {
		return bytes.TrimSpace(b)
	}
	return nil
}

func checkCodeAgentAuth(ctx context.Context, binPath string) AuthStatus {
	for _, envKey := range []string{"X_AUTH_TOKEN", "DEVUC_REFRESH_TOKEN", "ENTERPRISE_API_KEY"} {
		if strings.TrimSpace(os.Getenv(envKey)) != "" {
			return AuthStatus{State: AuthStateLoggedIn, Account: envKey}
		}
	}
	cfgDir := DefaultCodeAgentConfigDir()
	if cfgDir != "" {
		if raw, err := os.ReadFile(filepath.Join(cfgDir, ".credentials.json")); err == nil && len(bytes.TrimSpace(raw)) > 0 {
			if st, ok := parseCodeAgentCredentialsJSON(raw, time.Now()); ok {
				return st
			}
		}
	}
	if strings.TrimSpace(binPath) != "" {
		tctx, cancel := context.WithTimeout(ctx, authStatusCheckTimout)
		out, ok := runProbeStdout(tctx, binPath, "auth", "status")
		cancel()
		if ok && len(bytes.TrimSpace(out)) > 0 {
			var doc struct {
				LoggedIn  bool   `json:"loggedIn"`
				AccountID string `json:"accountId"`
				Expired   bool   `json:"expired"`
			}
			if json.Unmarshal(bytes.TrimSpace(out), &doc) == nil {
				if doc.LoggedIn && !doc.Expired {
					acct := strings.TrimSpace(doc.AccountID)
					if acct == "" {
						acct = "DevUC"
					}
					return AuthStatus{State: AuthStateLoggedIn, Account: acct}
				}
				if doc.Expired {
					return AuthStatus{State: AuthStateLoggedOut, Detail: "登录已过期"}
				}
				return AuthStatus{State: AuthStateLoggedOut, Detail: "未登录"}
			}
		}
	}
	return AuthStatus{State: AuthStateLoggedOut, Detail: "未登录"}
}

func parseCodeAgentCredentialsJSON(raw []byte, now time.Time) (AuthStatus, bool) {
	var doc struct {
		DevUCOAuth *struct {
			AccessToken  string `json:"accessToken"`
			RefreshToken string `json:"refreshToken"`
			ExpiresAt    int64  `json:"expiresAt"`
			AccountID    string `json:"accountId"`
		} `json:"devUCOAuth"`
		XAuthToken   string `json:"xAuthToken"`
		AccessToken  string `json:"accessToken"`
		RefreshToken string `json:"refreshToken"`
		AccountID    string `json:"accountId"`
	}
	if json.Unmarshal(bytes.TrimSpace(raw), &doc) != nil {
		return AuthStatus{}, false
	}
	if doc.DevUCOAuth != nil {
		hasTok := strings.TrimSpace(doc.DevUCOAuth.AccessToken) != "" || strings.TrimSpace(doc.DevUCOAuth.RefreshToken) != ""
		if !hasTok {
			return AuthStatus{State: AuthStateLoggedOut, Detail: "未登录"}, true
		}
		if doc.DevUCOAuth.ExpiresAt > 0 && strings.TrimSpace(doc.DevUCOAuth.RefreshToken) == "" {
			if time.UnixMilli(doc.DevUCOAuth.ExpiresAt).Before(now) {
				return AuthStatus{State: AuthStateLoggedOut, Detail: "登录已过期"}, true
			}
		}
		acct := strings.TrimSpace(doc.DevUCOAuth.AccountID)
		if acct == "" {
			acct = "DevUC"
		}
		return AuthStatus{State: AuthStateLoggedIn, Account: acct}, true
	}
	if strings.TrimSpace(doc.XAuthToken) != "" || strings.TrimSpace(doc.AccessToken) != "" || strings.TrimSpace(doc.RefreshToken) != "" {
		acct := strings.TrimSpace(doc.AccountID)
		if acct == "" {
			acct = "CodeAgent"
		}
		return AuthStatus{State: AuthStateLoggedIn, Account: acct}, true
	}
	return AuthStatus{}, false
}
