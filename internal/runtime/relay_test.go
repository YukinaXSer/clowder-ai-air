package runtime

import "testing"

func TestParseRelayConfigModelsAndAuth(t *testing.T) {
	raw := []byte(`{
		"w3Username": "l00937164",
		"w3_auth": {
			"method": "oauth",
			"oauth": {"access_token": "tok-1", "refresh_token": "ref-1"}
		},
		"llm_configs": [
			{"id": "dead-1", "name": "Old Model", "provider": "codeagent", "modelName": "old", "modelType": "llm", "active": false, "metadata": {"codeagent_catalog_available": false}},
			{"id": "e847798c5587", "name": "GLM-5.2(Tencent-MaaS)", "provider": "codeagent", "modelName": "maas-glm-5.2", "modelType": "llm", "active": true, "metadata": {"codeagent_catalog_available": true}},
			{"id": "f3996d1791e4", "name": "Qwen3.7-Plus", "provider": "codeagent", "modelName": "maas-qwen3.7-plus", "modelType": "llm", "active": false}
		]
	}`)

	res, ok := parseRelayConfigModels(raw)
	if !ok {
		t.Fatal("parseRelayConfigModels failed")
	}
	if len(res.Options) != 2 {
		t.Fatalf("expected 2 available llm options (skipping unavailable catalog model), got %d: %+v", len(res.Options), res.Options)
	}
	if res.DefaultModel != "e847798c5587" || res.DefaultModelLabel != "GLM-5.2(Tencent-MaaS)" {
		t.Fatalf("unexpected default model: %+v", res)
	}

	st := parseRelayAuthFromConfig(raw)
	if st.State != AuthStateLoggedIn || st.Account != "l00937164" {
		t.Fatalf("unexpected auth status: %+v", st)
	}
}
