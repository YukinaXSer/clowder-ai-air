package usage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	_ "time/tzdata"

	clowderruntime "github.com/liu-zhengdong/clowder-ai/internal/runtime"
	"github.com/liu-zhengdong/clowder-ai/internal/store"
)

// QuotaPoint is a single historical sample of a quota window for sparkline curves.
type QuotaPoint struct {
	At          time.Time `json:"at"`
	UsedPercent float64   `json:"usedPercent"`
}

// QuotaWindow represents one rate-limit or credit window on a subscription card.
type QuotaWindow struct {
	Name        string       `json:"name"`
	Group       string       `json:"group,omitempty"`
	UsedPercent float64      `json:"usedPercent"` // 0..100
	SpanSeconds int64        `json:"spanSeconds,omitempty"`
	ResetsAt    *time.Time   `json:"resetsAt,omitempty"`
	Display     string       `json:"display,omitempty"` // optional text-only value
	History     []QuotaPoint `json:"history,omitempty"`
}

// QuotaCard represents one local subscription provider's current quota status.
type QuotaCard struct {
	Provider string        `json:"provider"` // codex | agy | claude | devin | zai | kimi | deepseek | grok
	Name     string        `json:"name"`
	Account  string        `json:"account,omitempty"`
	Plan     string        `json:"plan,omitempty"`
	Balance  string        `json:"balance,omitempty"`
	Until    *time.Time    `json:"until,omitempty"`
	Windows  []QuotaWindow `json:"windows"`
	ReadAt   *time.Time    `json:"readAt,omitempty"`
	Error    string        `json:"error,omitempty"`
	Held     bool          `json:"held,omitempty"`
}

type QuotasResponse struct {
	Cards     []QuotaCard `json:"cards"`
	Days      int         `json:"days"`
	FetchedAt time.Time   `json:"fetchedAt"`
}

// QuotaService probes local CLI subscription quotas with TTL caching and SQLite history persistence.
type QuotaService struct {
	store      *store.Store
	httpClient *http.Client
	ttl        time.Duration

	mu              sync.Mutex
	cached          map[string]QuotaCard
	cachedAt        map[string]time.Time
	claudePassive   []QuotaWindow
	claudePassiveAt time.Time
	claudeOverage   *bool

	// Overridable hooks for deterministic unit tests.
	codexBaseURL    string
	zaiCNBaseURL    string
	zaiGlobalURL    string
	kimiCodeBaseURL string
	moonshotCNURL   string
	moonshotAIURL   string
	deepseekBaseURL string
	codexHomeFn     func() string
	claudeHomeFn    func() string
	piAgentDirFn    func() string
	kimiHomeFn      func() string
	dshHomeFn       func() string
	devinCredPathFn func() string
	grokHomeFn      func() string
	envLookupFn     func(string) string
	runCmdFn        func(ctx context.Context, dir string, env []string, name string, args ...string) ([]byte, []byte, error)
	lookPathFn      func(file string) (string, error)
}

func NewQuotaService(st *store.Store) *QuotaService {
	return &QuotaService{
		store: st,
		httpClient: &http.Client{
			Timeout: 12 * time.Second,
		},
		ttl:             5 * time.Minute,
		cached:          map[string]QuotaCard{},
		cachedAt:        map[string]time.Time{},
		codexBaseURL:    "https://chatgpt.com/backend-api",
		zaiCNBaseURL:    "https://open.bigmodel.cn",
		zaiGlobalURL:    "https://api.z.ai",
		kimiCodeBaseURL: "https://api.kimi.com/coding/v1",
		moonshotCNURL:   "https://api.moonshot.cn",
		moonshotAIURL:   "https://api.moonshot.ai",
		deepseekBaseURL: "https://api.deepseek.com",
		codexHomeFn:     defaultCodexHome,
		claudeHomeFn:    defaultClaudeHome,
		piAgentDirFn:    defaultPiAgentDir,
		kimiHomeFn:      defaultKimiHome,
		dshHomeFn:       defaultDSHHome,
		devinCredPathFn: defaultDevinCredPath,
		grokHomeFn:      defaultGrokHome,
		envLookupFn:     os.Getenv,
		runCmdFn:        runCommandDefault,
		lookPathFn:      defaultLookPath,
	}
}

func defaultLookPath(file string) (string, error) {
	if p, ok := clowderruntime.ResolveCLIBinary(file); ok {
		return p, nil
	}
	return exec.LookPath(file)
}

// ObserveClaudeRateLimit ingests passive `rate_limit_event` frames emitted during
// normal Claude Code turns so the Usage dashboard stays fresh even if `/usage`
// is temporarily rate-limited.
func (qs *QuotaService) ObserveClaudeRateLimit(info clowderruntime.ClaudeRateLimitInfo) {
	now := time.Now().UTC()
	var win *QuotaWindow
	if kind := strings.ToLower(strings.TrimSpace(info.RateLimitType)); kind != "" {
		name, span := claudePassiveWindowSpec(kind)
		if name != "" {
			pct := info.Utilization
			if pct >= 0 && pct <= 1.0 {
				pct *= 100
			}
			w := QuotaWindow{
				Name:        name,
				UsedPercent: math.Min(100, math.Max(0, math.Round(pct*10)/10)),
				SpanSeconds: span,
			}
			if info.ResetsAt > 0 {
				t := time.Unix(info.ResetsAt, 0).UTC()
				w.ResetsAt = &t
			}
			win = &w
		}
	}
	if win == nil && info.IsUsingOverage == nil {
		return
	}

	qs.mu.Lock()
	defer qs.mu.Unlock()
	if info.IsUsingOverage != nil {
		v := *info.IsUsingOverage
		qs.claudeOverage = &v
	}
	if win != nil {
		merged := mergeQuotaWindow(qs.claudePassive, *win)
		qs.claudePassive = merged
		qs.claudePassiveAt = now
		// Also refresh the live cached Claude card in-place when present.
		if card, ok := qs.cached["claude"]; ok && card.Error == "" {
			card.Windows = mergeQuotaWindow(card.Windows, *win)
			if info.IsUsingOverage != nil {
				card.Windows = applyClaudeOverageWindow(card.Windows, *info.IsUsingOverage)
			}
			tNow := now
			card.ReadAt = &tNow
			qs.cached["claude"] = card
		}
	}
}

func claudePassiveWindowSpec(kind string) (name string, spanSecs int64) {
	switch kind {
	case "five_hour":
		return "5 小时", 5 * 3600
	case "seven_day":
		return "7 天", 7 * 86400
	case "seven_day_opus":
		return "7 天 · Opus", 7 * 86400
	case "seven_day_sonnet":
		return "7 天 · Sonnet", 7 * 86400
	case "seven_day_overage_included":
		return "7 天 · Fable", 7 * 86400
	default:
		return "", 0
	}
}

func mergeQuotaWindow(existing []QuotaWindow, incoming QuotaWindow) []QuotaWindow {
	out := make([]QuotaWindow, 0, len(existing)+1)
	replaced := false
	for _, w := range existing {
		if w.Name == incoming.Name && w.Group == incoming.Group {
			out = append(out, incoming)
			replaced = true
		} else {
			out = append(out, w)
		}
	}
	if !replaced {
		out = append(out, incoming)
	}
	sort.SliceStable(out, func(i, j int) bool {
		return claudeWindowOrder(out[i].Name) < claudeWindowOrder(out[j].Name)
	})
	return out
}

func applyClaudeOverageWindow(ws []QuotaWindow, active bool) []QuotaWindow {
	out := make([]QuotaWindow, 0, len(ws)+1)
	for _, w := range ws {
		if w.Name == "超额用量" {
			continue
		}
		out = append(out, w)
	}
	if active {
		out = append(out, QuotaWindow{Name: "超额用量", Display: "使用中"})
	}
	return out
}

func claudeWindowOrder(name string) int {
	switch name {
	case "5 小时":
		return 0
	case "7 天":
		return 1
	case "7 天 · Opus":
		return 2
	case "7 天 · Sonnet":
		return 3
	case "7 天 · Fable":
		return 4
	case "超额额度":
		return 5
	case "超额用量":
		return 6
	default:
		return 10
	}
}

func defaultCodexHome() string {
	if env := strings.TrimSpace(os.Getenv("CODEX_HOME")); env != "" {
		return env
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".codex")
}

func defaultClaudeHome() string {
	if env := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR")); env != "" {
		return env
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return home
}

func runCommandDefault(ctx context.Context, dir string, env []string, name string, args ...string) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	if len(env) > 0 {
		cmd.Env = env
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.Bytes(), stderr.Bytes(), err
}

// InvalidateProvider clears cached quota state for one provider (e.g. after switching accounts).
func (qs *QuotaService) InvalidateProvider(provider string) {
	prov := strings.ToLower(strings.TrimSpace(provider))
	if prov == "" {
		return
	}
	qs.mu.Lock()
	delete(qs.cached, prov)
	delete(qs.cachedAt, prov)
	if prov == "claude" {
		qs.claudePassive = nil
		qs.claudePassiveAt = time.Time{}
		qs.claudeOverage = nil
	}
	qs.mu.Unlock()
}

// GetQuotas returns all detected local subscription quota cards with history curves attached.
func (qs *QuotaService) GetQuotas(ctx context.Context, forceRefresh bool, onlyProvider string, historyDays int) QuotasResponse {
	if historyDays < 0 {
		historyDays = 0
	}
	if historyDays > 60 {
		historyDays = 60
	}
	now := time.Now().UTC()

	providers := []string{"codex", "agy", "claude", "zai", "kimi", "deepseek", "devin", "grok"}
	var wg sync.WaitGroup
	results := make([]*QuotaCard, len(providers))

	for i, prov := range providers {
		i, prov := i, prov
		wg.Add(1)
		go func() {
			defer wg.Done()
			force := forceRefresh && (onlyProvider == "" || strings.EqualFold(onlyProvider, prov))
			card, present := qs.fetchOne(ctx, prov, force, now)
			if present {
				results[i] = &card
			}
		}()
	}
	wg.Wait()

	cards := make([]QuotaCard, 0, len(providers))
	for _, c := range results {
		if c != nil {
			cards = append(cards, *c)
		}
	}

	if historyDays > 0 && qs.store != nil && len(cards) > 0 {
		since := now.AddDate(0, 0, -historyDays)
		if snaps, err := qs.store.ListQuotaSnapshots(ctx, since); err == nil && len(snaps) > 0 {
			attachHistory(cards, snaps)
		}
	}

	return QuotasResponse{
		Cards:     cards,
		Days:      historyDays,
		FetchedAt: now,
	}
}

func (qs *QuotaService) fetchOne(ctx context.Context, prov string, force bool, now time.Time) (QuotaCard, bool) {
	if !force {
		qs.mu.Lock()
		card, ok := qs.cached[prov]
		at := qs.cachedAt[prov]
		qs.mu.Unlock()
		if ok && now.Sub(at) < qs.ttl {
			return adjustElapsedWindows(card, now), true
		}
	}

	var card QuotaCard
	var present bool
	switch prov {
	case "codex":
		card, present = qs.probeCodex(ctx, now)
	case "agy":
		card, present = qs.probeAgy(ctx, now)
	case "claude":
		card, present = qs.probeClaude(ctx, now)
	case "zai":
		card, present = qs.probeZai(ctx, now)
	case "kimi":
		card, present = qs.probeKimi(ctx, now)
	case "deepseek":
		card, present = qs.probeDeepSeek(ctx, now)
	case "devin":
		card, present = qs.probeDevin(ctx, now)
	case "grok":
		card, present = qs.probeGrok(ctx, now)
	}
	if !present {
		return QuotaCard{}, false
	}

	// Keep previous good windows on transient error so UI never blanks out.
	qs.mu.Lock()
	prev, hadPrev := qs.cached[prov]
	if card.Error != "" && hadPrev && len(prev.Windows) > 0 && len(card.Windows) == 0 {
		prev.Error = card.Error
		card = prev
	} else {
		qs.cached[prov] = card
		qs.cachedAt[prov] = now
	}
	qs.mu.Unlock()

	if card.Error == "" && qs.store != nil {
		for _, w := range card.Windows {
			if w.Display != "" && w.UsedPercent == 0 && w.ResetsAt == nil {
				continue
			}
			winKey := w.Name
			if w.Group != "" {
				winKey = w.Group + " · " + w.Name
			}
			_ = qs.store.InsertQuotaSnapshot(ctx, store.QuotaSnapshot{
				Provider:    card.Provider,
				Account:     card.Account,
				WindowName:  winKey,
				UsedPercent: w.UsedPercent,
				ResetsAt:    w.ResetsAt,
				RecordedAt:  now,
			}, 5*time.Minute)
		}
	}

	return adjustElapsedWindows(card, now), true
}

func attachHistory(cards []QuotaCard, snaps []store.QuotaSnapshot) {
	type hKey struct {
		provider string
		account  string
		window   string
	}
	grouped := map[hKey][]QuotaPoint{}
	for _, s := range snaps {
		k := hKey{provider: s.Provider, account: s.Account, window: s.WindowName}
		grouped[k] = append(grouped[k], QuotaPoint{At: s.RecordedAt, UsedPercent: s.UsedPercent})
	}
	for ci := range cards {
		c := &cards[ci]
		for wi := range c.Windows {
			w := &c.Windows[wi]
			winKey := w.Name
			if w.Group != "" {
				winKey = w.Group + " · " + w.Name
			}
			pts := grouped[hKey{provider: c.Provider, account: c.Account, window: winKey}]
			if len(pts) > 120 {
				// Downsample evenly while keeping first and last points.
				pts = downsamplePoints(pts, 120)
			}
			w.History = pts
		}
	}
}

func downsamplePoints(pts []QuotaPoint, maxPts int) []QuotaPoint {
	if len(pts) <= maxPts || maxPts < 2 {
		return pts
	}
	out := make([]QuotaPoint, 0, maxPts)
	step := float64(len(pts)-1) / float64(maxPts-1)
	for i := 0; i < maxPts; i++ {
		idx := int(math.Round(float64(i) * step))
		if idx >= len(pts) {
			idx = len(pts) - 1
		}
		out = append(out, pts[idx])
	}
	return out
}

func adjustElapsedWindows(card QuotaCard, now time.Time) QuotaCard {
	out := card
	if len(card.Windows) == 0 {
		return out
	}
	out.Windows = make([]QuotaWindow, len(card.Windows))
	for i, w := range card.Windows {
		if w.ResetsAt != nil && !w.ResetsAt.After(now) {
			w.UsedPercent = 0
			w.ResetsAt = nil
		}
		out.Windows[i] = w
	}
	return out
}

// --- 1. Codex (ChatGPT) Quota Probe ---

type codexAuthFile struct {
	AuthMode string `json:"auth_mode"`
	Tokens   struct {
		AccessToken string `json:"access_token"`
		IDToken     string `json:"id_token"`
		AccountID   string `json:"account_id"`
	} `json:"tokens"`
}

type codexWhamUsage struct {
	PlanType string `json:"plan_type"`
	Credits  *struct {
		Has       bool   `json:"has_credits"`
		Unlimited bool   `json:"unlimited"`
		Balance   string `json:"balance"`
	} `json:"credits"`
	RateLimit struct {
		Allowed      *bool            `json:"allowed"`
		LimitReached *bool            `json:"limit_reached"`
		Primary      *codexWhamWindow `json:"primary_window"`
		Secondary    *codexWhamWindow `json:"secondary_window"`
	} `json:"rate_limit"`
	SpendControl *struct {
		Reached         bool `json:"reached"`
		IndividualLimit *struct {
			Unit       string `json:"unit"`
			Limit      any    `json:"limit"`
			Used       any    `json:"used"`
			ResetAt    any    `json:"reset_at"`
			ResetAfter any    `json:"reset_after_seconds"`
		} `json:"individual_limit"`
	} `json:"spend_control"`
}

type codexWhamWindow struct {
	UsedPercent        float64 `json:"used_percent"`
	LimitWindowSeconds int64   `json:"limit_window_seconds"`
	ResetAfterSeconds  int64   `json:"reset_after_seconds"`
	ResetAt            int64   `json:"reset_at"`
}

func (qs *QuotaService) readCodexAuthBytes(ctx context.Context, home string) ([]byte, bool) {
	if raw, err := os.ReadFile(filepath.Join(home, "auth.json")); err == nil && len(bytes.TrimSpace(raw)) > 0 {
		return raw, true
	}
	// Codex 0.162+ may store credentials in macOS Keychain ("Codex Auth") when
	// config.toml configures `cli_auth_credentials_store = "keyring"` or `"auto"`.
	if runtime.GOOS != "darwin" {
		return nil, false
	}
	if !codexConfigUsesKeychain(home) {
		return nil, false
	}
	acct := codexKeychainAccount(home)
	if acct == "" {
		return nil, false
	}
	tctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	stdout, _, err := qs.runCmdFn(tctx, "", nil, "security", "find-generic-password", "-s", "Codex Auth", "-a", acct, "-w")
	if err != nil || len(bytes.TrimSpace(stdout)) == 0 {
		return nil, false
	}
	return bytes.TrimSpace(stdout), true
}

var codexCredStoreRe = regexp.MustCompile(`(?m)^\s*cli_auth_credentials_store\s*=\s*"([^"]+)"`)

func codexConfigUsesKeychain(home string) bool {
	raw, err := os.ReadFile(filepath.Join(home, "config.toml"))
	if err != nil {
		return false
	}
	m := codexCredStoreRe.FindStringSubmatch(string(raw))
	if len(m) != 2 {
		return false
	}
	mode := strings.ToLower(strings.TrimSpace(m[1]))
	return mode == "keyring" || mode == "auto"
}

func codexKeychainAccount(home string) string {
	canonical, err := filepath.EvalSymlinks(home)
	if err != nil || canonical == "" {
		canonical = filepath.Clean(home)
	}
	sum := sha256.Sum256([]byte(canonical))
	return "cli|" + hex.EncodeToString(sum[:])[:16]
}

func (qs *QuotaService) probeCodex(ctx context.Context, now time.Time) (QuotaCard, bool) {
	home := qs.codexHomeFn()
	if home == "" {
		return QuotaCard{}, false
	}
	raw, ok := qs.readCodexAuthBytes(ctx, home)
	if !ok {
		return QuotaCard{}, false
	}
	var auth codexAuthFile
	if json.Unmarshal(raw, &auth) != nil || auth.Tokens.AccessToken == "" {
		return QuotaCard{}, false
	}

	claims := decodeJWTClaims(auth.Tokens.IDToken)
	email, _ := claims["email"].(string)
	until := extractChatGPTUntil(claims, now)

	card := QuotaCard{
		Provider: "codex",
		Name:     "Codex · ChatGPT",
		Account:  email,
		Until:    until,
		Windows:  []QuotaWindow{},
	}

	reqCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	url := strings.TrimRight(qs.codexBaseURL, "/") + "/wham/usage"
	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, url, nil)
	if err != nil {
		card.Error = err.Error()
		return card, true
	}
	req.Header.Set("Authorization", "Bearer "+auth.Tokens.AccessToken)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", fmt.Sprintf("codex_cli_rs/0.160.0 (%s; %s)", runtime.GOOS, runtime.GOARCH))
	if auth.Tokens.AccountID != "" {
		req.Header.Set("chatgpt-account-id", auth.Tokens.AccountID)
	}

	resp, err := qs.httpClient.Do(req)
	if err != nil {
		card.Error = fmt.Sprintf("请求失败: %v", err)
		return card, true
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 512<<10))
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		card.Error = "登录态已过期，请重新运行 codex login"
		return card, true
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		card.Error = fmt.Sprintf("上游返回 HTTP %d", resp.StatusCode)
		return card, true
	}

	var data codexWhamUsage
	if err := json.Unmarshal(body, &data); err != nil {
		card.Error = "无法解析 Codex 额度响应"
		return card, true
	}

	card.Plan = strings.TrimSpace(data.PlanType)
	if data.Credits != nil && data.Credits.Has && !data.Credits.Unlimited {
		if n, perr := strconv.ParseFloat(strings.TrimSpace(data.Credits.Balance), 64); perr == nil && n > 0 && !math.IsNaN(n) {
			card.Balance = fmt.Sprintf("%.2f credits", n)
		}
	}
	if data.RateLimit.Primary != nil {
		card.Windows = append(card.Windows, convertCodexWindow(*data.RateLimit.Primary, now))
	}
	if data.RateLimit.Secondary != nil {
		card.Windows = append(card.Windows, convertCodexWindow(*data.RateLimit.Secondary, now))
	}
	if len(card.Windows) == 0 && data.SpendControl != nil && data.SpendControl.IndividualLimit != nil {
		il := data.SpendControl.IndividualLimit
		lim := anyFloat(il.Limit)
		used := anyFloat(il.Used)
		if lim > 0 && used >= 0 {
			pct := math.Min(100, math.Max(0, (used/lim)*100))
			w := QuotaWindow{
				Name:        "Spending limit",
				UsedPercent: math.Round(pct*10) / 10,
			}
			if ra := int64(anyFloat(il.ResetAt)); ra > 0 {
				t := time.Unix(ra, 0).UTC()
				w.ResetsAt = &t
			}
			card.Windows = append(card.Windows, w)
		}
	}
	if data.RateLimit.LimitReached != nil && *data.RateLimit.LimitReached {
		card.Held = true
	}
	tNow := now
	card.ReadAt = &tNow
	return card, true
}

func convertCodexWindow(w codexWhamWindow, now time.Time) QuotaWindow {
	name := formatWindowSpan(w.LimitWindowSeconds)
	pct := math.Min(100, math.Max(0, math.Round(w.UsedPercent*10)/10))
	out := QuotaWindow{
		Name:        name,
		UsedPercent: pct,
		SpanSeconds: w.LimitWindowSeconds,
	}
	if w.ResetAt > 0 {
		t := time.Unix(w.ResetAt, 0).UTC()
		out.ResetsAt = &t
	} else if w.ResetAfterSeconds > 0 {
		t := now.Add(time.Duration(w.ResetAfterSeconds) * time.Second).UTC()
		out.ResetsAt = &t
	}
	return out
}

func formatWindowSpan(secs int64) string {
	switch {
	case secs <= 0:
		return "Window"
	case secs == 18000:
		return "5 小时"
	case secs == 604800:
		return "7 天"
	case secs%86400 == 0:
		return fmt.Sprintf("%d 天", secs/86400)
	case secs%3600 == 0:
		return fmt.Sprintf("%d 小时", secs/3600)
	default:
		return fmt.Sprintf("%d 分钟", secs/60)
	}
}

func decodeJWTClaims(tok string) map[string]any {
	parts := strings.Split(tok, ".")
	if len(parts) < 2 {
		return nil
	}
	b, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return nil
	}
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		return nil
	}
	return m
}

func extractChatGPTUntil(claims map[string]any, now time.Time) *time.Time {
	if claims == nil {
		return nil
	}
	authMap, _ := claims["https://api.openai.com/auth"].(map[string]any)
	if authMap == nil {
		return nil
	}
	s, _ := authMap["chatgpt_subscription_active_until"].(string)
	if s == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil || !t.After(now) {
		return nil
	}
	return &t
}

func anyFloat(v any) float64 {
	switch x := v.(type) {
	case float64:
		return x
	case string:
		n, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		if err == nil {
			return n
		}
	}
	return -1
}

// --- 2. Antigravity (`agy usage --json`) Quota Probe ---

type agyUsagePayload struct {
	Status  string `json:"status"`
	Command *struct {
		Name string `json:"name"`
		Data *struct {
			Groups []struct {
				Name    string `json:"name"`
				Buckets []struct {
					ID                string  `json:"id"`
					Name              string  `json:"name"`
					Window            string  `json:"window"`
					RemainingFraction float64 `json:"remaining_fraction"`
					ResetTime         string  `json:"reset_time"`
				} `json:"buckets"`
			} `json:"groups"`
		} `json:"data"`
	} `json:"command"`
}

func (qs *QuotaService) probeAgy(ctx context.Context, now time.Time) (QuotaCard, bool) {
	bin, err := qs.lookPathFn("agy")
	if err != nil || bin == "" {
		return QuotaCard{}, false
	}

	reqCtx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	stdout, stderr, runErr := qs.runCmdFn(reqCtx, "", nil, bin, "usage", "--json")

	card := QuotaCard{
		Provider: "agy",
		Name:     "Antigravity",
		Account:  qs.probeAgyAccount(ctx, bin),
		Windows:  []QuotaWindow{},
	}

	var parsed agyUsagePayload
	if jErr := json.Unmarshal(bytes.TrimSpace(stdout), &parsed); jErr != nil {
		// If `agy` is an older version without `usage` subcommand, don't clutter UI with an error card.
		combined := strings.ToLower(string(stderr) + " " + string(stdout))
		if strings.Contains(combined, "unknown command") || strings.Contains(combined, "unrecognized") {
			return QuotaCard{}, false
		}
		if runErr != nil {
			card.Error = strings.TrimSpace(string(stderr))
			if card.Error == "" {
				card.Error = runErr.Error()
			}
			return card, true
		}
		return QuotaCard{}, false
	}
	if parsed.Command == nil || parsed.Command.Data == nil {
		if runErr != nil {
			card.Error = runErr.Error()
			return card, true
		}
		return QuotaCard{}, false
	}

	for _, g := range parsed.Command.Data.Groups {
		for _, b := range g.Buckets {
			usedPct := math.Min(100, math.Max(0, (1.0-b.RemainingFraction)*100.0))
			usedPct = math.Round(usedPct*10) / 10
			winLabel := b.Window
			var span int64
			switch strings.ToLower(b.Window) {
			case "5h":
				winLabel = "5 小时"
				span = 5 * 3600
			case "weekly":
				winLabel = "7 天"
				span = 7 * 86400
			default:
				if b.Name != "" {
					winLabel = b.Name
				}
			}
			w := QuotaWindow{
				Name:        winLabel,
				Group:       g.Name,
				UsedPercent: usedPct,
				SpanSeconds: span,
			}
			if b.ResetTime != "" {
				if t, err := time.Parse(time.RFC3339, b.ResetTime); err == nil {
					utc := t.UTC()
					w.ResetsAt = &utc
				}
			}
			card.Windows = append(card.Windows, w)
		}
	}
	// Order 5h before 7d within each group for readability.
	sort.SliceStable(card.Windows, func(i, j int) bool {
		if card.Windows[i].Group != card.Windows[j].Group {
			return false
		}
		return card.Windows[i].SpanSeconds < card.Windows[j].SpanSeconds
	})

	tNow := now
	card.ReadAt = &tNow
	return card, true
}

// --- 3. Claude Code (`claude -p /usage`) Quota Probe ---

type claudeProfile struct {
	OAuthAccount *struct {
		EmailAddress     string `json:"emailAddress"`
		OrganizationName string `json:"organizationName"`
		SeatTier         string `json:"seatTier"`
		BillingType      string `json:"billingType"`
	} `json:"oauthAccount"`
}

func (qs *QuotaService) probeClaude(ctx context.Context, now time.Time) (QuotaCard, bool) {
	home := qs.claudeHomeFn()
	if home == "" {
		return QuotaCard{}, false
	}
	profPath := filepath.Join(home, ".claude.json")
	raw, err := os.ReadFile(profPath)
	if err != nil {
		return QuotaCard{}, false
	}
	var prof claudeProfile
	if json.Unmarshal(raw, &prof) != nil || prof.OAuthAccount == nil {
		// No Claude.ai OAuth subscription signed in locally (e.g. API key / proxy only).
		return QuotaCard{}, false
	}
	bin, err := qs.lookPathFn("claude")
	if err != nil || bin == "" {
		return QuotaCard{}, false
	}

	card := QuotaCard{
		Provider: "claude",
		Name:     "Claude Code",
		Account:  prof.OAuthAccount.EmailAddress,
		Plan:     prof.OAuthAccount.OrganizationName,
		Windows:  []QuotaWindow{},
	}

	tmpDir, err := os.MkdirTemp("", "clowder-claude-usage-")
	if err != nil {
		card.Error = err.Error()
		return card, true
	}
	defer os.RemoveAll(tmpDir)

	reqCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()

	args := []string{
		"-p", "/usage",
		"--output-format", "json",
		"--verbose",
		"--tools", "",
		"--strict-mcp-config",
		"--setting-sources", "",
		"--no-session-persistence",
	}
	env := cleanClaudeUsageEnv(os.Environ())
	stdout, stderr, runErr := qs.runCmdFn(reqCtx, tmpDir, env, bin, args...)

	parsed, parseErr := extractClaudeUsageOutput(stdout)
	if parseErr != nil && runErr != nil {
		if fallback := qs.passiveClaudeWindows(now); len(fallback) > 0 {
			card.Windows = fallback
			tNow := now
			card.ReadAt = &tNow
			return card, true
		}
		msg := strings.TrimSpace(string(stderr))
		if msg == "" {
			msg = runErr.Error()
		}
		card.Error = msg
		return card, true
	}

	ws, err := parseClaudeUsageText(parsed.resultText, parsed.limits, parsed.extraUsage, parsed.hasEmptyLimits, now)
	if err != nil {
		if prof.OAuthAccount.SeatTier == "enterprise_usage_based" || prof.OAuthAccount.BillingType == "usage_based" {
			card.Windows = []QuotaWindow{{Name: "限额", Display: "按量计费（无固定窗口）"}}
			tNow := now
			card.ReadAt = &tNow
			return card, true
		}
		if fallback := qs.passiveClaudeWindows(now); len(fallback) > 0 {
			card.Windows = fallback
			tNow := now
			card.ReadAt = &tNow
			return card, true
		}
		card.Error = err.Error()
		return card, true
	}
	card.Windows = ws
	tNow := now
	card.ReadAt = &tNow
	return card, true
}

func (qs *QuotaService) passiveClaudeWindows(now time.Time) []QuotaWindow {
	qs.mu.Lock()
	defer qs.mu.Unlock()
	if len(qs.claudePassive) == 0 || now.Sub(qs.claudePassiveAt) > time.Hour {
		return nil
	}
	out := append([]QuotaWindow{}, qs.claudePassive...)
	if qs.claudeOverage != nil && *qs.claudeOverage {
		out = applyClaudeOverageWindow(out, true)
	}
	return out
}

func cleanClaudeUsageEnv(base []string) []string {
	out := make([]string, 0, len(base)+3)
	for _, kv := range base {
		k, _, _ := strings.Cut(kv, "=")
		switch k {
		case "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC", "ANTHROPIC_BASE_URL", "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN":
			continue
		}
		out = append(out, kv)
	}
	return append(out, "DISABLE_TELEMETRY=1", "DISABLE_ERROR_REPORTING=1", "DISABLE_AUTOUPDATER=1")
}

type claudeReportLimit struct {
	Label       string  `json:"label"`
	Utilization float64 `json:"utilization"`
	ResetsAt    string  `json:"resets_at"`
}

type claudeExtraUsage struct {
	IsEnabled    bool    `json:"is_enabled"`
	UsedCredits  float64 `json:"used_credits"`
	MonthlyLimit float64 `json:"monthly_limit"`
	Currency     string  `json:"currency"`
}

type claudeUsageExtracted struct {
	resultText     string
	limits         []claudeReportLimit
	extraUsage     *claudeExtraUsage
	hasEmptyLimits bool
}

func extractClaudeUsageOutput(raw []byte) (claudeUsageExtracted, error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return claudeUsageExtracted{}, errors.New("empty claude /usage output")
	}
	// --output-format json --verbose emits a JSON array of messages; fallback to single object.
	var arr []json.RawMessage
	if json.Unmarshal(raw, &arr) != nil {
		arr = []json.RawMessage{raw}
	}
	var res claudeUsageExtracted
	for _, item := range arr {
		var msg struct {
			Type        string `json:"type"`
			IsError     bool   `json:"is_error"`
			Result      string `json:"result"`
			UsageReport *struct {
				Limits     []claudeReportLimit `json:"limits"`
				ExtraUsage *claudeExtraUsage   `json:"extra_usage"`
			} `json:"usage_report"`
		}
		if json.Unmarshal(item, &msg) != nil {
			continue
		}
		if msg.UsageReport != nil {
			if len(msg.UsageReport.Limits) > 0 {
				res.limits = append(res.limits, msg.UsageReport.Limits...)
			} else if msg.UsageReport.Limits != nil {
				res.hasEmptyLimits = true
			}
			if msg.UsageReport.ExtraUsage != nil && msg.UsageReport.ExtraUsage.IsEnabled {
				res.extraUsage = msg.UsageReport.ExtraUsage
			}
		}
		if msg.Type == "result" {
			if msg.IsError {
				return res, errors.New(strings.TrimSpace(msg.Result))
			}
			res.resultText = msg.Result
		}
	}
	return res, nil
}

var (
	ansiStripRE        = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)
	claudeUsageLine    = regexp.MustCompile(`(?i)^Current (session|week(?: \(([^)]+)\))?):\s*([0-9.]+)% used(?:\s*[·•-]\s*resets (.+))?$`)
	claudeOveragesRe   = regexp.MustCompile(`(?i)using your overages`)
	claudeNotYourLimRe = regexp.MustCompile(`(?i)\(not your usage limit\)`)
	claudeCountsLineRe = regexp.MustCompile(`(?: · )?Last [0-9]+[a-z]+ · [0-9][0-9,]* requests? · [0-9][0-9,]* sessions?`)
	claudeDeniedLineRe = regexp.MustCompile(`(?i)\b(401|403)\b|not (logged|signed) in|signed out|sign-in (has )?expired|unauthorized|forbidden|authentication (failed|required)|invalid (access )?token`)
)

func parseClaudeUsageText(text string, reportLimits []claudeReportLimit, extra *claudeExtraUsage, hasEmptyLimits bool, now time.Time) ([]QuotaWindow, error) {
	cleaned := strings.TrimSpace(ansiStripRE.ReplaceAllString(text, ""))
	var out []QuotaWindow
	seen := map[string]bool{}
	usingOverages := false

	for _, line := range strings.Split(cleaned, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if claudeOveragesRe.MatchString(trimmed) {
			usingOverages = true
			continue
		}
		// Strip local activity summary ("Last 7d · 403 requests · 388 sessions") and
		// temporary usage-page throttle note "(not your usage limit)" before checking auth errors.
		sanitized := strings.TrimSpace(claudeNotYourLimRe.ReplaceAllString(claudeCountsLineRe.ReplaceAllString(trimmed, ""), ""))
		if sanitized != "" && claudeDeniedLineRe.MatchString(sanitized) {
			return nil, errors.New(sanitized)
		}

		m := claudeUsageLine.FindStringSubmatch(trimmed)
		if m == nil {
			continue
		}
		used, err := strconv.ParseFloat(m[3], 64)
		if err != nil {
			continue
		}
		w := QuotaWindow{
			Name:        "5 小时",
			UsedPercent: math.Min(100, math.Max(0, math.Round(used*10)/10)),
			SpanSeconds: 5 * 3600,
		}
		if strings.ToLower(m[1]) != "session" {
			w.Name = "7 天"
			w.SpanSeconds = 7 * 86400
			scope := strings.TrimSpace(m[2])
			scopeLower := strings.ToLower(scope)
			if strings.HasSuffix(scopeLower, " only") {
				scope = strings.TrimSpace(scope[:len(scope)-len(" only")])
			}
			if scope != "" && !strings.EqualFold(scope, "all models") {
				w.Name = "7 天 · " + scope
			}
		}
		if seen[w.Name] {
			continue
		}
		seen[w.Name] = true
		if t, ok := parseClaudeResetTime(m[4], now, time.Duration(w.SpanSeconds)*time.Second); ok {
			utc := t.UTC()
			w.ResetsAt = &utc
		}
		out = append(out, w)
	}

	if len(out) == 0 && len(reportLimits) > 0 {
		for _, rl := range reportLimits {
			pct := rl.Utilization
			if pct <= 1.0 && pct > 0 {
				pct = pct * 100
			}
			w := QuotaWindow{
				Name:        firstNonEmpty(rl.Label, "Window"),
				UsedPercent: math.Min(100, math.Max(0, math.Round(pct*10)/10)),
			}
			if t, err := time.Parse(time.RFC3339, rl.ResetsAt); err == nil {
				utc := t.UTC()
				w.ResetsAt = &utc
			}
			out = append(out, w)
		}
	}

	if extra != nil && extra.MonthlyLimit > 0 {
		pct := math.Min(100, math.Max(0, math.Round((extra.UsedCredits/extra.MonthlyLimit)*1000)/10))
		cur := strings.ToUpper(strings.TrimSpace(extra.Currency))
		if cur == "" {
			cur = "USD"
		}
		out = append(out, QuotaWindow{
			Name:        fmt.Sprintf("超额额度 (%.2f/%.2f %s)", extra.UsedCredits/100, extra.MonthlyLimit/100, cur),
			UsedPercent: pct,
		})
	}
	if usingOverages {
		out = applyClaudeOverageWindow(out, true)
	}

	if len(out) == 0 {
		if hasEmptyLimits {
			return []QuotaWindow{{Name: "限额", Display: "按量计费（无固定窗口）"}}, nil
		}
		return nil, errors.New("未读取到 Claude 订阅限额窗口")
	}
	return out, nil
}

func parseClaudeResetTime(s string, now time.Time, span time.Duration) (time.Time, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return time.Time{}, false
	}
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t, true
	}
	loc := time.Local
	if i := strings.LastIndex(s, "("); i >= 0 && strings.HasSuffix(s, ")") {
		if l, err := time.LoadLocation(strings.TrimSpace(s[i+1 : len(s)-1])); err == nil {
			loc = l
		}
		s = strings.TrimSpace(s[:i])
	}
	s = strings.ReplaceAll(strings.ReplaceAll(s, "AM", "am"), "PM", "pm")
	ref := now.In(loc)
	latest := ref.Add(span + 2*time.Hour)

	for _, layout := range []string{
		"Jan 2 at 3:04pm", "Jan 2 at 3pm", "Jan 2, 2006 at 3:04pm", "Jan 2, 2006 at 3pm",
		"Jan 2, 3:04pm", "Jan 2, 3pm", "Jan 2, 2006, 3:04pm", "Jan 2, 2006, 3pm",
	} {
		t, err := time.ParseInLocation(layout, s, loc)
		if err != nil {
			continue
		}
		if t.Year() != 0 {
			return t, true
		}
		for y := ref.Year() - 1; y <= ref.Year()+1; y++ {
			cand := time.Date(y, t.Month(), t.Day(), t.Hour(), t.Minute(), 0, 0, loc)
			if !cand.Before(ref.Add(-24*time.Hour)) && !cand.After(latest) {
				return cand, true
			}
		}
	}
	for _, layout := range []string{"3:04pm", "3pm"} {
		c, err := time.ParseInLocation(layout, s, loc)
		if err != nil {
			continue
		}
		for d := 0; d <= 2; d++ {
			cand := time.Date(ref.Year(), ref.Month(), ref.Day()+d, c.Hour(), c.Minute(), 0, 0, loc)
			if !cand.Before(ref) && !cand.After(latest) {
				return cand, true
			}
		}
	}
	return time.Time{}, false
}
