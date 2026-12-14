package usage

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/liu-zhengdong/clowder-ai/internal/store"
)

func openTestStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func TestPricingCatalogAndCustomOverride(t *testing.T) {
	p := NewPricer(nil)
	// Bundled models.dev catalog must resolve major Claude/OpenAI/Gemini models.
	mp, ok := p.Lookup("claude-sonnet-4-6")
	if !ok || mp.Input <= 0 || mp.Output <= 0 {
		t.Fatalf("expected catalog price for claude-sonnet-4-6, got %+v ok=%v", mp, ok)
	}
	// Prefix / date / effort stripping fallback.
	if _, ok := p.Lookup("anthropic/claude-sonnet-4-6-20260201-high"); !ok {
		t.Fatalf("expected fuzzy match for prefixed dated model")
	}

	u := &store.Usage{
		InputTokens:      1_000_000,
		OutputTokens:     500_000,
		CacheReadTokens:  2_000_000,
		CacheWriteTokens: 100_000,
	}
	cost, priced, src := p.Cost("claude-sonnet-4-6", u)
	if !priced || src != "catalog" || cost <= 0 {
		t.Fatalf("expected catalog cost > 0, got cost=%f priced=%v src=%s", cost, priced, src)
	}

	// Custom price overrides catalog retroactively.
	pCustom := NewPricer(map[string]ModelPrice{
		"claude-sonnet-4-6": {Input: 10, Output: 20, CacheRead: 1, CacheWrite: 5},
	})
	cost2, priced2, src2 := pCustom.Cost("claude-sonnet-4-6", u)
	want := 10.0 + 10.0 + 2.0 + 0.5
	if !priced2 || src2 != "custom" || (cost2-want) > 1e-6 || (want-cost2) > 1e-6 {
		t.Fatalf("custom cost mismatch: got %f want %f src=%s", cost2, want, src2)
	}
}

func TestSummaryLedgerHeatmapAndCSV(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()

	proj, err := st.EnsureProject(ctx, "clowder", "/tmp/clowder")
	if err != nil {
		t.Fatal(err)
	}
	ag, err := st.CreateAgent(ctx, store.Agent{
		Name:        "claude-cat",
		DisplayName: "克劳德",
		Adapter:     "claude",
		Model:       "claude-sonnet-4-6",
		Color:       "#2383e2",
		Available:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	topic, err := st.CreateTopic(ctx, store.Topic{Title: "测试用量话题", PreferredAgentIDs: []string{ag.ID}}, []string{proj.ID})
	if err != nil {
		t.Fatal(err)
	}

	// Insert two complete agent messages and one error message.
	m1, err := st.CreateMessage(ctx, store.Message{
		TopicID:    topic.ID,
		SenderType: store.SenderAgent,
		SenderName: ag.DisplayName,
		AgentID:    ag.ID,
		Content:    "ok 1",
		Status:     store.StatusComplete,
		Usage: &store.Usage{
			InputTokens:      1000,
			OutputTokens:     400,
			CacheReadTokens:  9000,
			CacheWriteTokens: 500,
			ReasoningTokens:  120,
			Model:            "claude-sonnet-4-6",
			Adapter:          "claude",
			DurationMS:       4500,
			TTFTMS:           500,
			ToolCalls:        3,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = st.CreateMessage(ctx, store.Message{
		TopicID:    topic.ID,
		SenderType: store.SenderAgent,
		SenderName: ag.DisplayName,
		AgentID:    ag.ID,
		Content:    "",
		Status:     store.StatusError,
		ErrorText:  "rate limited",
		Usage: &store.Usage{
			Model:      "claude-sonnet-4-6",
			Adapter:    "claude",
			DurationMS: 800,
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	now := m1.CreatedAt.Add(time.Minute)
	sum, err := BuildSummary(ctx, st, "7d", "", "", time.UTC, now)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Totals.Calls != 2 || sum.Totals.Errors != 1 {
		t.Fatalf("unexpected calls/errors: %+v", sum.Totals)
	}
	if sum.Totals.TotalTokens != 10900 || sum.Totals.CacheReadTokens != 9000 || sum.Totals.ToolCalls != 3 {
		t.Fatalf("unexpected token totals: %+v", sum.Totals)
	}
	if sum.Totals.CacheHitRate < 0.8 || sum.Totals.CacheHitRate > 0.9 {
		t.Fatalf("unexpected cache hit rate: %f", sum.Totals.CacheHitRate)
	}
	if sum.Totals.MedianTPS != 100.0 || sum.Totals.MedianTTFTMS != 500 {
		t.Fatalf("expected 100 tok/s and 500ms ttft, got %+v", sum.Totals)
	}
	if len(sum.ByAgent) != 1 || len(sum.ByModel) != 1 || len(sum.ByProject) != 1 || len(sum.ByTopic) != 1 {
		t.Fatalf("unexpected groupings: agents=%d models=%d projects=%d topics=%d",
			len(sum.ByAgent), len(sum.ByModel), len(sum.ByProject), len(sum.ByTopic))
	}

	// Ledger filtering by status=error
	led, err := BuildLedger(ctx, st, "7d", "", "", Filter{Status: "error", Loc: time.UTC}, 0, 20, now)
	if err != nil {
		t.Fatal(err)
	}
	if led.TotalRows != 1 || len(led.Rows) != 1 || led.Rows[0].Status != "error" {
		t.Fatalf("unexpected filtered ledger: %+v", led)
	}

	// Heatmap covers 53 weeks (~365..371 days) and records today's tokens.
	hm, err := BuildHeatmap(ctx, st, Filter{Loc: time.UTC}, now)
	if err != nil {
		t.Fatal(err)
	}
	if len(hm.Days) < 365 || hm.MaxTokens != 10900 {
		t.Fatalf("unexpected heatmap: days=%d maxTokens=%d", len(hm.Days), hm.MaxTokens)
	}

	// CSV export
	var buf bytes.Buffer
	if err := WriteCSV(ctx, st, &buf, "7d", "", "", Filter{Loc: time.UTC}, now); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "claude-sonnet-4-6") || !strings.Contains(buf.String(), "测试用量话题") {
		t.Fatalf("CSV missing expected fields: %s", buf.String())
	}

	// Legacy row with no model recorded must not fabricate "<adapter>-default" or pollute unpricedModels.
	agNoModel, err := st.CreateAgent(ctx, store.Agent{
		Name: "legacy-codex", DisplayName: "Legacy Codex", Adapter: "codex", Model: "", Available: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = st.CreateMessage(ctx, store.Message{
		TopicID: topic.ID, SenderType: store.SenderAgent, SenderName: agNoModel.DisplayName,
		AgentID: agNoModel.ID, Content: "legacy", Status: store.StatusComplete,
		Usage: &store.Usage{InputTokens: 500, OutputTokens: 50},
	})
	if err != nil {
		t.Fatal(err)
	}
	sumLegacy, err := BuildSummary(ctx, st, "7d", "", "", time.UTC, time.Now().Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range sumLegacy.ByModel {
		if m.Model == "codex-default" {
			t.Fatalf("must not fabricate codex-default model name: %+v", m)
		}
	}
	if len(sumLegacy.UnpricedModels) != 0 {
		t.Fatalf("empty legacy model must not appear in unpricedModels: %+v", sumLegacy.UnpricedModels)
	}
	ledUnknown, err := BuildLedger(ctx, st, "7d", "", "", Filter{Model: "__unknown__", Loc: time.UTC}, 0, 20, time.Now().Add(time.Minute))
	if err != nil || ledUnknown.TotalRows != 1 {
		t.Fatalf("expected 1 __unknown__ model row, got total=%d err=%v", ledUnknown.TotalRows, err)
	}
}

func TestQuotaProbesAndHistory(t *testing.T) {
	st := openTestStore(t)
	ctx := context.Background()

	// Mock Codex backend
	resetAt := time.Now().Add(3 * time.Hour).Unix()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/wham/usage" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"plan_type": "pro",
			"credits":   map[string]any{"has_credits": true, "unlimited": false, "balance": "12.5"},
			"rate_limit": map[string]any{
				"primary_window": map[string]any{
					"used_percent":         23.5,
					"limit_window_seconds": 18000,
					"reset_at":             resetAt,
				},
				"secondary_window": map[string]any{
					"used_percent":         41.0,
					"limit_window_seconds": 604800,
					"reset_at":             resetAt + 86400,
				},
			},
		})
	}))
	defer srv.Close()

	// Create fake codex auth.json + fake claude .claude.json
	codexDir := t.TempDir()
	claimsJSON, _ := json.Marshal(map[string]any{"email": "user@example.com"})
	idToken := "hdr." + base64.RawURLEncoding.EncodeToString(claimsJSON) + ".sig"
	authBytes, _ := json.Marshal(map[string]any{
		"auth_mode": "chatgpt",
		"tokens": map[string]any{
			"access_token": "tok-123",
			"id_token":     idToken,
			"account_id":   "acct-1",
		},
	})
	_ = os.WriteFile(filepath.Join(codexDir, "auth.json"), authBytes, 0o600)

	claudeDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(claudeDir, ".claude.json"), []byte(`{"oauthAccount":{"emailAddress":"c@example.com","organizationName":"Max"}}`), 0o600)

	qs := NewQuotaService(st)
	qs.codexBaseURL = srv.URL
	qs.codexHomeFn = func() string { return codexDir }
	qs.claudeHomeFn = func() string { return claudeDir }
	qs.lookPathFn = func(file string) (string, error) { return "/usr/local/bin/" + file, nil }
	qs.runCmdFn = func(ctx context.Context, dir string, env []string, name string, args ...string) ([]byte, []byte, error) {
		if strings.HasSuffix(name, "agy") {
			return []byte(`{"status":"SUCCESS","command":{"name":"usage","data":{"groups":[{"name":"Gemini Models","buckets":[{"window":"5h","remaining_fraction":0.85,"reset_time":"2026-12-14T23:00:00Z"}]}]}}}`), nil, nil
		}
		if strings.HasSuffix(name, "claude") {
			return []byte(`[{"type":"result","is_error":false,"result":"Current session: 14% used · resets 5:30pm (UTC)\nCurrent week (all models): 28% used"}]`), nil, nil
		}
		return nil, nil, nil
	}

	resp := qs.GetQuotas(ctx, true, "", 7)
	if len(resp.Cards) != 3 {
		t.Fatalf("expected 3 quota cards (codex, agy, claude), got %d: %+v", len(resp.Cards), resp.Cards)
	}
	if resp.Cards[0].Provider != "codex" || resp.Cards[0].Account != "user@example.com" || len(resp.Cards[0].Windows) != 2 {
		t.Fatalf("unexpected codex card: %+v", resp.Cards[0])
	}
	if resp.Cards[1].Provider != "agy" || len(resp.Cards[1].Windows) != 1 || resp.Cards[1].Windows[0].UsedPercent != 15 {
		t.Fatalf("unexpected agy card: %+v", resp.Cards[1])
	}
	if resp.Cards[2].Provider != "claude" || len(resp.Cards[2].Windows) != 2 || resp.Cards[2].Windows[0].UsedPercent != 14 {
		t.Fatalf("unexpected claude card: %+v", resp.Cards[2])
	}
	// Snapshot history persisted in SQLite and attached back.
	if len(resp.Cards[0].Windows[0].History) != 1 {
		t.Fatalf("expected 1 persisted history point, got %+v", resp.Cards[0].Windows[0].History)
	}
}
