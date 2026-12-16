package runtime

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestParseICodeModelsJSONAndYAML(t *testing.T) {
	raw := []byte(`{"active":"lingxi","models":[
		{"id":"codeagent-glm","name":"codeagent GLM-5.2","provider":"openai","modelId":"maas-glm-5.2","active":false},
		{"id":"lingxi","name":"灵犀公共","provider":"openai","modelId":"lingxi","active":true}
	]}`)
	res, ok := parseICodeModelsJSON(raw)
	if !ok {
		t.Fatal("parseICodeModelsJSON failed")
	}
	if len(res.Options) != 2 {
		t.Fatalf("expected 2 options, got %d", len(res.Options))
	}
	if res.DefaultModel != "lingxi" || res.DefaultModelLabel != "灵犀公共" {
		t.Fatalf("unexpected default: %+v", res)
	}

	meta := parseICodeModelYAML([]byte("id: custom\nname: \"My Model\"\nprovider: openai\nmodel_id: gpt-4.1\napi_key: sk-test\n"), "fallback")
	if meta.ID != "custom" || meta.Name != "My Model" || meta.Provider != "openai" || meta.ModelID != "gpt-4.1" || !meta.HasKey {
		t.Fatalf("unexpected parsed YAML meta: %+v", meta)
	}
}

func TestCodeAgentModelCacheAndCredentials(t *testing.T) {
	payload := `[{"value":"GLM-5.2-Auto","label":"GLM-5.2 Auto","description":"desc","providerKey":"w3"},{"value":"Qwen3.7-Max","label":"Qwen3.7 Max","providerKey":"w3"}]`
	encoded := "Q2FjaGVWXzU=" + base64.StdEncoding.EncodeToString([]byte(payload)) + "RW5k"

	tmp := t.TempDir()
	profilePath := filepath.Join(tmp, ".cac.json")
	if err := os.WriteFile(profilePath, []byte(`{"enterpriseModelOptionsCacheV3_5":"`+encoded+`"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	res, ok := readCodeAgentCachedModels(profilePath, "w3/GLM-5.2-Auto")
	if !ok || len(res.Options) != 2 {
		t.Fatalf("readCodeAgentCachedModels failed: ok=%v opts=%+v", ok, res.Options)
	}
	if res.DefaultModel != "w3/GLM-5.2-Auto" || !res.Options[0].IsDefault {
		t.Fatalf("expected w3/GLM-5.2-Auto default, got %+v", res)
	}

	now := time.UnixMilli(1700000000000)
	st, ok := parseCodeAgentCredentialsJSON([]byte(`{"devUCOAuth":{"accountId":"u123","accessToken":"tok","refreshToken":"ref","expiresAt":1800000000000}}`), now)
	if !ok || st.State != AuthStateLoggedIn || st.Account != "u123" {
		t.Fatalf("unexpected valid cred status: ok=%v st=%+v", ok, st)
	}

	stExp, ok := parseCodeAgentCredentialsJSON([]byte(`{"devUCOAuth":{"accountId":"u123","accessToken":"tok","expiresAt":1600000000000}}`), now)
	if !ok || stExp.State != AuthStateLoggedOut {
		t.Fatalf("expected expired cred without refreshToken to be logged_out, got ok=%v st=%+v", ok, stExp)
	}
}
