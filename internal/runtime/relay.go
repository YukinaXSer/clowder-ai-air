package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// RelayRunner invokes Relay Agent over its official ACP stdio entrypoint (`relay-acp`),
// supporting session persistence (`session/load`), unrestricted permission mode,
// model profile switching (`session/set_model`), structured tools, and token usage.
type RelayRunner struct {
	Binary string   // defaults to resolved `relay-acp`
	Args   []string // optional override (defaults to nil)
}

func (r *RelayRunner) Run(ctx context.Context, req RunRequest) (RunHandle, error) {
	bin := strings.TrimSpace(r.Binary)
	if bin == "" {
		if resolved, ok := resolveRelayACPBinaryPath(); ok {
			bin = resolved
		} else {
			bin = "relay-acp"
		}
	}
	acp := &ACPRunner{
		Binary: bin,
		Args:   r.Args,
		ConfigOptions: map[string]string{
			"permission": "unrestricted",
		},
		InitTimeout: 35 * time.Second,
	}
	return acp.Run(ctx, req)
}

// DefaultRelayUserHome returns Relay Agent's user data directory (`RELAY_USER_HOME` or `~/.relay`).
func DefaultRelayUserHome() string {
	if v := strings.TrimSpace(os.Getenv("RELAY_USER_HOME")); v != "" {
		return v
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".relay")
}

func resolveRelayBinaryPath() (string, bool) {
	if p, ok := ResolveCLIBinary("relay"); ok {
		return p, true
	}
	return ResolveCLIBinary("relay-acp")
}

func resolveRelayACPBinaryPath() (string, bool) {
	if p, ok := ResolveCLIBinary("relay-acp"); ok {
		return p, true
	}
	// If only `relay` was found on PATH, check sibling `relay-acp` in the same Scripts/bin dir.
	if relayBin, ok := ResolveCLIBinary("relay"); ok && relayBin != "" {
		if p, ok := ResolveCLIBinary("relay-acp", filepath.Dir(relayBin)); ok {
			return p, true
		}
	}
	return "", false
}

func probeRelayModels(ctx context.Context, _ string) (probedModelsResult, bool) {
	home := DefaultRelayUserHome()
	if home != "" {
		if raw, err := os.ReadFile(filepath.Join(home, "config.json")); err == nil && len(bytes.TrimSpace(raw)) > 0 {
			if res, ok := parseRelayConfigModels(raw); ok {
				return res, true
			}
		}
	}

	// Fallback: query `relay-acp` session/new if installed and config.json had no models.
	acpBin, ok := resolveRelayACPBinaryPath()
	if !ok {
		return probedModelsResult{}, false
	}
	tctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	cwd, _ := os.Getwd()
	if cwd == "" {
		cwd = os.TempDir()
	}
	conn, err := startJSONRPCConn(tctx, acpBin, nil, cwd, probeEnv(), nil, jsonrpcHandlers{})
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
	return res, len(res.Options) > 0
}

func parseRelayConfigModels(raw []byte) (probedModelsResult, bool) {
	var doc struct {
		LLMConfigs []struct {
			ID        string         `json:"id"`
			Name      string         `json:"name"`
			Provider  string         `json:"provider"`
			ModelName string         `json:"modelName"`
			ModelType string         `json:"modelType"`
			Active    bool           `json:"active"`
			Metadata  map[string]any `json:"metadata"`
		} `json:"llm_configs"`
	}
	if json.Unmarshal(bytes.TrimSpace(raw), &doc) != nil || len(doc.LLMConfigs) == 0 {
		return probedModelsResult{}, false
	}
	var res probedModelsResult
	seen := map[string]bool{}
	for _, cfg := range doc.LLMConfigs {
		if cfg.ModelType != "" && !strings.EqualFold(cfg.ModelType, "llm") {
			continue
		}
		if cfg.Metadata != nil {
			if avail, ok := cfg.Metadata["codeagent_catalog_available"].(bool); ok && !avail && !cfg.Active {
				continue
			}
		}
		id := strings.TrimSpace(cfg.ID)
		if id == "" {
			id = strings.TrimSpace(cfg.Name)
		}
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		label := strings.TrimSpace(cfg.Name)
		if label == "" {
			label = id
		}
		res.Options = append(res.Options, ModelOption{
			ID:          id,
			Label:       label,
			Group:       strings.TrimSpace(cfg.Provider),
			Description: strings.TrimSpace(cfg.ModelName),
			IsDefault:   cfg.Active,
		})
		if cfg.Active && res.DefaultModel == "" {
			res.DefaultModel = id
			res.DefaultModelLabel = label
		}
	}
	return res, len(res.Options) > 0
}

func checkRelayAuth(_ context.Context, _ string) AuthStatus {
	if strings.TrimSpace(os.Getenv("X_AUTH_TOKEN")) != "" {
		return AuthStatus{State: AuthStateLoggedIn, Account: "X_AUTH_TOKEN"}
	}
	home := DefaultRelayUserHome()
	if home == "" {
		return AuthStatus{State: AuthStateUnknown}
	}
	raw, err := os.ReadFile(filepath.Join(home, "config.json"))
	if err != nil || len(bytes.TrimSpace(raw)) == 0 {
		return AuthStatus{State: AuthStateLoggedOut, Detail: "未登录"}
	}
	return parseRelayAuthFromConfig(raw)
}

func parseRelayAuthFromConfig(raw []byte) AuthStatus {
	var doc struct {
		W3Username string `json:"w3Username"`
		W3Auth     *struct {
			Username string `json:"username"`
			Profile  *struct {
				Username string `json:"username"`
			} `json:"profile"`
			OAuth *struct {
				AccessToken  string `json:"access_token"`
				RefreshToken string `json:"refresh_token"`
				Username     string `json:"username"`
			} `json:"oauth"`
		} `json:"w3_auth"`
		LLMConfigs []struct {
			Name     string `json:"name"`
			Provider string `json:"provider"`
			APIKey   string `json:"apiKey"`
			Active   bool   `json:"active"`
		} `json:"llm_configs"`
	}
	if json.Unmarshal(bytes.TrimSpace(raw), &doc) != nil {
		return AuthStatus{State: AuthStateLoggedOut, Detail: "配置文件无效"}
	}

	user := strings.TrimSpace(doc.W3Username)
	if doc.W3Auth != nil {
		if user == "" {
			user = strings.TrimSpace(doc.W3Auth.Username)
		}
		if user == "" && doc.W3Auth.Profile != nil {
			user = strings.TrimSpace(doc.W3Auth.Profile.Username)
		}
		if doc.W3Auth.OAuth != nil {
			if user == "" {
				user = strings.TrimSpace(doc.W3Auth.OAuth.Username)
			}
			if strings.TrimSpace(doc.W3Auth.OAuth.AccessToken) != "" || strings.TrimSpace(doc.W3Auth.OAuth.RefreshToken) != "" {
				if user == "" {
					user = "W3 OAuth"
				}
				return AuthStatus{State: AuthStateLoggedIn, Account: user}
			}
		}
	}
	for _, cfg := range doc.LLMConfigs {
		if strings.TrimSpace(cfg.APIKey) != "" || (cfg.Active && strings.TrimSpace(cfg.Name) != "") {
			acct := user
			if acct == "" {
				acct = strings.TrimSpace(cfg.Name)
			}
			if acct == "" {
				acct = strings.TrimSpace(cfg.Provider)
			}
			return AuthStatus{State: AuthStateLoggedIn, Account: acct}
		}
	}
	return AuthStatus{State: AuthStateLoggedOut, Detail: "未登录"}
}
