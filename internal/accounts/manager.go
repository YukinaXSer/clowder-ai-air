package accounts

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Manager owns the single-holder multi-account credential vault (<dataDir>/accounts.json),
// live host synchronization, atomic switching, Magpie import, per-account quota probing,
// and optional auto-switch on quota exhaustion.
type Manager struct {
	vaultPath string

	mu          sync.Mutex
	quotas      map[string]AccountQuota
	onSwitchFns []func(adapter string)

	httpClient          *http.Client
	codexBaseURL        string
	claudeBaseURL       string
	codexHomeFn         func() string
	claudeDirFn         func() string
	claudeProfilePathFn func() string
	magpieLoginsPathFn  func() string
	allowKeychain       bool
	runCmdFn            func(ctx context.Context, dir string, env []string, name string, args ...string) ([]byte, []byte, error)
}

// DefaultVaultPathForDB returns <dir-of-db>/accounts.json.
func DefaultVaultPathForDB(dbPath string) string {
	if strings.TrimSpace(dbPath) == "" || dbPath == ":memory:" {
		return filepath.Join(os.TempDir(), "clowder-accounts-memory.json")
	}
	abs, err := filepath.Abs(dbPath)
	if err != nil {
		abs = dbPath
	}
	return filepath.Join(filepath.Dir(abs), "accounts.json")
}

func defaultMagpieLoginsPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, ".config", "magpie", "logins.json")
}

func runCmdDefault(ctx context.Context, dir string, env []string, name string, args ...string) ([]byte, []byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	if env != nil {
		cmd.Env = env
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.Bytes(), stderr.Bytes(), err
}

func NewManager(vaultPath string) *Manager {
	m := &Manager{
		vaultPath:     vaultPath,
		quotas:        map[string]AccountQuota{},
		httpClient:    &http.Client{Timeout: 12 * time.Second},
		codexBaseURL:  "https://chatgpt.com/backend-api",
		claudeBaseURL: "https://api.anthropic.com",
		codexHomeFn:   defaultCodexHome,
		claudeDirFn:   defaultClaudeDir,
		magpieLoginsPathFn: defaultMagpieLoginsPath,
		allowKeychain: true,
		runCmdFn:      runCmdDefault,
	}
	m.claudeProfilePathFn = func() string {
		return defaultClaudeProfilePath(m.claudeDirFn())
	}
	return m
}

// OnSwitch registers a callback fired whenever an adapter switches active account.
func (m *Manager) OnSwitch(fn func(adapter string)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if fn != nil {
		m.onSwitchFns = append(m.onSwitchFns, fn)
	}
}

func (m *Manager) notifySwitch(adapter string) {
	m.mu.Lock()
	fns := append([]func(string){}, m.onSwitchFns...)
	m.mu.Unlock()
	for _, fn := range fns {
		fn(adapter)
	}
}

func (m *Manager) readVaultLocked() VaultFile {
	v := VaultFile{
		Version:    1,
		AutoSwitch: map[string]bool{AdapterCodex: false, AdapterClaude: false},
		Accounts:   []Account{},
	}
	raw, err := os.ReadFile(m.vaultPath)
	if err != nil || len(bytes.TrimSpace(raw)) == 0 {
		return v
	}
	if err := json.Unmarshal(raw, &v); err != nil {
		return VaultFile{
			Version:    1,
			AutoSwitch: map[string]bool{AdapterCodex: false, AdapterClaude: false},
			Accounts:   []Account{},
		}
	}
	if v.Version == 0 {
		v.Version = 1
	}
	if v.AutoSwitch == nil {
		v.AutoSwitch = map[string]bool{}
	}
	for _, adp := range []string{AdapterCodex, AdapterClaude} {
		if _, ok := v.AutoSwitch[adp]; !ok {
			v.AutoSwitch[adp] = false
		}
	}
	return v
}

func (m *Manager) writeVaultLocked(v VaultFile) error {
	if m.vaultPath == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(m.vaultPath), 0o700); err != nil {
		return err
	}
	out, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	out = append(out, '\n')
	return writeFileAtomic(m.vaultPath, out, 0o600)
}

func stableAccountID(adapter, user string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(adapter)) + ":" + strings.ToLower(strings.TrimSpace(user))))
	return adapter + "-" + hex.EncodeToString(sum[:6])
}

func upsertAccount(list []Account, incoming Account) ([]Account, Account) {
	now := time.Now().UTC()
	if incoming.ID == "" {
		incoming.ID = stableAccountID(incoming.Adapter, incoming.User)
	}
	if incoming.SeenAt.IsZero() {
		incoming.SeenAt = now
	}
	incoming.UpdatedAt = now
	if incoming.AuthKind == "" {
		incoming.AuthKind = AuthKindOAuth
	}

	for i := range list {
		if list[i].Adapter == incoming.Adapter &&
			(list[i].ID == incoming.ID || strings.EqualFold(list[i].User, incoming.User)) {
			// Preserve user-owned metadata (ID, Alias, InPool) while updating fresher credentials.
			existing := list[i]
			if existing.Alias != "" && incoming.Alias == "" {
				incoming.Alias = existing.Alias
			}
			if existing.Alias != "" && incoming.Source == "live" {
				incoming.Alias = existing.Alias
			}
			incoming.ID = existing.ID
			incoming.InPool = existing.InPool
			if incoming.Plan == "" {
				incoming.Plan = existing.Plan
			}
			if incoming.Until == nil {
				incoming.Until = existing.Until
			}
			if incoming.Source == "live" && existing.Source != "" && existing.Source != "live" {
				incoming.Source = existing.Source
			}
			if len(incoming.Auth) == 0 {
				incoming.Auth = existing.Auth
			}
			if len(incoming.Profile) == 0 {
				incoming.Profile = existing.Profile
			}
			list[i] = incoming
			return list, list[i]
		}
	}
	list = append(list, incoming)
	return list, incoming
}

// syncLiveLocked discovers the host CLI's currently signed-in Codex and Claude accounts,
// persisting the latest rotated tokens back into the vault and returning live account IDs per adapter.
func (m *Manager) syncLiveLocked(ctx context.Context, v *VaultFile) (liveIDs map[string]string, changed bool) {
	liveIDs = map[string]string{}
	now := time.Now().UTC()

	// 1. Codex live (~/.codex/auth.json or Keychain)
	if raw, ok := m.readCodexLiveRaw(ctx, m.codexHomeFn()); ok {
		if id, _, parsed := parseCodexAuth(raw); parsed {
			accID := stableAccountID(AdapterCodex, id.User)
			inc := Account{
				ID:       accID,
				Adapter:  AdapterCodex,
				User:     id.User,
				Email:    id.Email,
				Plan:     id.Plan,
				Until:    id.Until,
				Source:   "live",
				AuthKind: AuthKindOAuth,
				InPool:   true,
				Lapsed:   "",
				SeenAt:   now,
				Auth:     json.RawMessage(raw),
			}
			var saved Account
			v.Accounts, saved = upsertAccount(v.Accounts, inc)
			liveIDs[AdapterCodex] = saved.ID
			changed = true
		}
	}

	// 2. Claude live (setup-token override in settings.json OR OAuth credentials + .claude.json)
	claudeDir := m.claudeDirFn()
	if tok := m.readClaudeSettingsToken(claudeDir); tok != "" {
		authBytes, _ := json.Marshal(map[string]string{"setupToken": tok})
		if user, email, plan, kind, _, parsed := parseClaudeAuthAndProfile(authBytes, nil); parsed {
			inc := Account{
				ID:       stableAccountID(AdapterClaude, user),
				Adapter:  AdapterClaude,
				User:     user,
				Email:    email,
				Plan:     plan,
				Source:   "setup-token",
				AuthKind: kind,
				InPool:   true,
				SeenAt:   now,
				Auth:     authBytes,
			}
			var saved Account
			v.Accounts, saved = upsertAccount(v.Accounts, inc)
			liveIDs[AdapterClaude] = saved.ID
			changed = true
		}
	}
	if authRaw, profRaw, ok := m.readClaudeOAuthLive(ctx, claudeDir, false); ok {
		if user, email, plan, kind, _, parsed := parseClaudeAuthAndProfile(authRaw, profRaw); parsed {
			inc := Account{
				ID:       stableAccountID(AdapterClaude, user),
				Adapter:  AdapterClaude,
				User:     user,
				Email:    email,
				Plan:     plan,
				Source:   "live",
				AuthKind: kind,
				InPool:   true,
				Lapsed:   "",
				SeenAt:   now,
				Auth:     authRaw,
				Profile:  profRaw,
			}
			var saved Account
			v.Accounts, saved = upsertAccount(v.Accounts, inc)
			if liveIDs[AdapterClaude] == "" {
				liveIDs[AdapterClaude] = saved.ID
			}
			changed = true
		}
	}
	return liveIDs, changed
}

// List syncs live CLI accounts and returns the secret-free view of all remembered accounts.
func (m *Manager) List(ctx context.Context) ListSnapshot {
	m.mu.Lock()
	v := m.readVaultLocked()
	liveIDs, changed := m.syncLiveLocked(ctx, &v)
	if changed {
		_ = m.writeVaultLocked(v)
	}
	quotasCopy := make(map[string]AccountQuota, len(m.quotas))
	for k, q := range m.quotas {
		quotasCopy[k] = q
	}
	m.mu.Unlock()

	views := make([]AccountView, 0, len(v.Accounts))
	for _, a := range v.Accounts {
		av := toAccountView(a, liveIDs[a.Adapter] == a.ID, quotasCopy[a.ID])
		views = append(views, av)
	}
	sort.SliceStable(views, func(i, j int) bool {
		if views[i].Adapter != views[j].Adapter {
			return adapterOrder(views[i].Adapter) < adapterOrder(views[j].Adapter)
		}
		if views[i].Active != views[j].Active {
			return views[i].Active
		}
		if (views[i].Lapsed == "") != (views[j].Lapsed == "") {
			return views[i].Lapsed == ""
		}
		return strings.ToLower(views[i].Alias) < strings.ToLower(views[j].Alias)
	})

	magpieAvail, magpieCount := m.inspectMagpieImportable(v.Accounts)
	autoCopy := map[string]bool{}
	for k, val := range v.AutoSwitch {
		autoCopy[k] = val
	}
	return ListSnapshot{
		Accounts:          views,
		AutoSwitch:        autoCopy,
		MagpieAvailable:   magpieAvail,
		MagpieImportCount: magpieCount,
	}
}

func adapterOrder(a string) int {
	switch a {
	case AdapterCodex:
		return 0
	case AdapterClaude:
		return 1
	default:
		return 9
	}
}

func toAccountView(a Account, active bool, q AccountQuota) AccountView {
	var qPtr *AccountQuota
	if q.ReadAt != nil || len(q.Windows) > 0 || q.Error != "" {
		cp := q
		qPtr = &cp
	}
	plan := a.Plan
	if plan == "" && q.Plan != "" {
		plan = q.Plan
	}
	until := a.Until
	if until == nil && q.Until != nil {
		until = q.Until
	}
	kind := a.AuthKind
	if kind == "" {
		kind = AuthKindOAuth
	}
	return AccountView{
		ID:        a.ID,
		Adapter:   a.Adapter,
		User:      a.User,
		Email:     a.Email,
		Alias:     a.DisplayAlias(),
		Plan:      plan,
		Until:     until,
		Source:    a.Source,
		AuthKind:  kind,
		Active:    active,
		InPool:    a.InPool,
		Lapsed:    a.Lapsed,
		SeenAt:    a.SeenAt,
		UpdatedAt: a.UpdatedAt,
		Quota:     qPtr,
	}
}

// ActiveAccount returns the currently active account view for an adapter (if any).
func (m *Manager) ActiveAccount(ctx context.Context, adapter string) (AccountView, bool) {
	snap := m.List(ctx)
	for _, a := range snap.Accounts {
		if a.Adapter == adapter && a.Active {
			return a, true
		}
	}
	return AccountView{}, false
}

// Switch atomically swaps the host CLI's credential to the target account (single-holder handoff):
// outgoing refreshed credentials are first saved back to the vault before writing target credentials.
func (m *Manager) Switch(ctx context.Context, idOrQuery string) (AccountView, error) {
	q := strings.TrimSpace(idOrQuery)
	if q == "" {
		return AccountView{}, errors.New("account id is required")
	}

	m.mu.Lock()
	v := m.readVaultLocked()
	// 1. Capture the host CLI's freshest live credentials BEFORE overwriting them!
	liveIDs, _ := m.syncLiveLocked(ctx, &v)

	idx := findAccountIndex(v.Accounts, q, "")
	if idx < 0 {
		m.mu.Unlock()
		return AccountView{}, fmt.Errorf("未找到账号 %q", idOrQuery)
	}
	target := v.Accounts[idx]
	if target.Lapsed != "" {
		m.mu.Unlock()
		return AccountView{}, fmt.Errorf("账号「%s」登录已失效，请重新登录后再切换", target.DisplayAlias())
	}
	if len(bytes.TrimSpace(target.Auth)) == 0 {
		m.mu.Unlock()
		return AccountView{}, fmt.Errorf("账号「%s」缺少保存的凭证", target.DisplayAlias())
	}

	if liveIDs[target.Adapter] == target.ID {
		_ = m.writeVaultLocked(v)
		qSnap := m.quotas[target.ID]
		m.mu.Unlock()
		return toAccountView(target, true, qSnap), nil
	}

	// Save outgoing live credentials to disk first so nothing can be lost if write fails.
	if err := m.writeVaultLocked(v); err != nil {
		m.mu.Unlock()
		return AccountView{}, fmt.Errorf("保存当前凭证快照失败: %w", err)
	}

	var writeErr error
	switch target.Adapter {
	case AdapterCodex:
		writeErr = m.writeCodexLiveRaw(ctx, m.codexHomeFn(), target.Auth)
	case AdapterClaude:
		if target.AuthKind == AuthKindSetupToken {
			_, _, _, _, tok, ok := parseClaudeAuthAndProfile(target.Auth, nil)
			if !ok {
				writeErr = errors.New("无效的 Claude setup-token")
			} else {
				writeErr = m.writeClaudeSettingsToken(m.claudeDirFn(), tok)
			}
		} else {
			writeErr = m.writeClaudeOAuthLive(ctx, m.claudeDirFn(), target.Auth, target.Profile)
		}
	default:
		writeErr = fmt.Errorf("暂不支持切换 %s 账号", target.Adapter)
	}
	if writeErr != nil {
		m.mu.Unlock()
		return AccountView{}, writeErr
	}

	v.Accounts[idx].InPool = true
	v.Accounts[idx].SeenAt = time.Now().UTC()
	v.Accounts[idx].UpdatedAt = time.Now().UTC()
	_ = m.writeVaultLocked(v)
	qSnap := m.quotas[target.ID]
	adapter := target.Adapter
	out := toAccountView(v.Accounts[idx], true, qSnap)
	m.mu.Unlock()

	m.notifySwitch(adapter)
	return out, nil
}

// SwitchByAdapter matches an account within a specific adapter by id, alias, email, or user.
func (m *Manager) SwitchByAdapter(ctx context.Context, adapter, query string) (AccountView, error) {
	m.mu.Lock()
	v := m.readVaultLocked()
	_, _ = m.syncLiveLocked(ctx, &v)
	idx := findAccountIndex(v.Accounts, query, strings.ToLower(strings.TrimSpace(adapter)))
	if idx < 0 {
		m.mu.Unlock()
		return AccountView{}, fmt.Errorf("未找到 %s 账号 %q", adapter, query)
	}
	id := v.Accounts[idx].ID
	m.mu.Unlock()
	return m.Switch(ctx, id)
}

func findAccountIndex(list []Account, query, adapterFilter string) int {
	q := strings.ToLower(strings.TrimSpace(query))
	for i, a := range list {
		if adapterFilter != "" && a.Adapter != adapterFilter {
			continue
		}
		if strings.ToLower(a.ID) == q {
			return i
		}
	}
	for i, a := range list {
		if adapterFilter != "" && a.Adapter != adapterFilter {
			continue
		}
		if strings.ToLower(a.User) == q || strings.ToLower(a.Email) == q || strings.ToLower(a.Alias) == q {
			return i
		}
	}
	return -1
}

// Update edits an account's custom alias and/or inPool status.
func (m *Manager) Update(ctx context.Context, id string, patch UpdatePatch) (AccountView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	v := m.readVaultLocked()
	liveIDs, _ := m.syncLiveLocked(ctx, &v)
	idx := findAccountIndex(v.Accounts, id, "")
	if idx < 0 {
		return AccountView{}, fmt.Errorf("未找到账号 %q", id)
	}
	if patch.Alias != nil {
		v.Accounts[idx].Alias = strings.TrimSpace(*patch.Alias)
	}
	if patch.InPool != nil {
		v.Accounts[idx].InPool = *patch.InPool
	}
	v.Accounts[idx].UpdatedAt = time.Now().UTC()
	if err := m.writeVaultLocked(v); err != nil {
		return AccountView{}, err
	}
	return toAccountView(v.Accounts[idx], liveIDs[v.Accounts[idx].Adapter] == v.Accounts[idx].ID, m.quotas[v.Accounts[idx].ID]), nil
}

// Remove forgets an account from Clowder's vault (never revokes remote subscriptions).
// If the account is currently active and another non-lapsed account exists for the same adapter,
// it switches to the next available account first; if it is the only host live account, refuses to drop it.
func (m *Manager) Remove(ctx context.Context, id string) error {
	m.mu.Lock()
	v := m.readVaultLocked()
	liveIDs, _ := m.syncLiveLocked(ctx, &v)
	idx := findAccountIndex(v.Accounts, id, "")
	if idx < 0 {
		m.mu.Unlock()
		return fmt.Errorf("未找到账号 %q", id)
	}
	target := v.Accounts[idx]
	isActive := liveIDs[target.Adapter] == target.ID

	var nextID string
	for _, a := range v.Accounts {
		if a.Adapter == target.Adapter && a.ID != target.ID && a.Lapsed == "" {
			nextID = a.ID
			break
		}
	}
	if isActive && nextID == "" {
		m.mu.Unlock()
		return errors.New("当前仅剩这 1 个本机活跃账号；如需退出请在终端执行对应 CLI logout")
	}
	m.mu.Unlock()

	if isActive && nextID != "" {
		if _, err := m.Switch(ctx, nextID); err != nil {
			return fmt.Errorf("切换至备用账号失败: %w", err)
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	v = m.readVaultLocked()
	filtered := make([]Account, 0, len(v.Accounts))
	for _, a := range v.Accounts {
		if a.ID != target.ID {
			filtered = append(filtered, a)
		}
	}
	v.Accounts = filtered
	delete(m.quotas, target.ID)
	return m.writeVaultLocked(v)
}

// SetAutoSwitch toggles automatic failover switching on quota exhaustion for an adapter.
func (m *Manager) SetAutoSwitch(adapter string, enabled bool) (map[string]bool, error) {
	adp := strings.ToLower(strings.TrimSpace(adapter))
	if adp != AdapterCodex && adp != AdapterClaude {
		return nil, fmt.Errorf("不支持的适配器 %q", adapter)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	v := m.readVaultLocked()
	v.AutoSwitch[adp] = enabled
	if err := m.writeVaultLocked(v); err != nil {
		return nil, err
	}
	cp := map[string]bool{}
	for k, val := range v.AutoSwitch {
		cp[k] = val
	}
	return cp, nil
}

// PrepareIsolatedLoginDir creates a temporary isolated config directory for signing in
// an additional Codex or Claude account without touching the currently active host account.
func (m *Manager) PrepareIsolatedLoginDir(adapter string) (dir string, extraEnv map[string]string, stripEnv []string, err error) {
	adp := strings.ToLower(strings.TrimSpace(adapter))
	switch adp {
	case AdapterCodex:
		dir, err = os.MkdirTemp("", "clowder-codex-login-*")
		if err != nil {
			return "", nil, nil, err
		}
		// Force file-based auth.json inside the isolated dir so Keychain is never touched.
		_ = os.WriteFile(filepath.Join(dir, "config.toml"), []byte("cli_auth_credentials_store = \"file\"\n"), 0o600)
		return dir, map[string]string{
			"CODEX_HOME": dir,
		}, []string{"OPENAI_API_KEY", "CODEX_API_KEY"}, nil
	case AdapterClaude:
		dir, err = os.MkdirTemp("", "clowder-claude-login-*")
		if err != nil {
			return "", nil, nil, err
		}
		return dir, map[string]string{
			"CLAUDE_CONFIG_DIR": dir,
		}, []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN"}, nil
	default:
		return "", nil, nil, fmt.Errorf("暂不支持为 %s 添加多账号", adapter)
	}
}

// ImportFromIsolatedDir reads newly authorized credentials from a temporary login directory
// and saves them into the vault without disturbing the active live account.
func (m *Manager) ImportFromIsolatedDir(ctx context.Context, adapter, dir, alias string) (AccountView, error) {
	adp := strings.ToLower(strings.TrimSpace(adapter))
	now := time.Now().UTC()
	alias = strings.TrimSpace(alias)

	var inc Account
	switch adp {
	case AdapterCodex:
		raw, err := os.ReadFile(filepath.Join(dir, "auth.json"))
		if err != nil || len(bytes.TrimSpace(raw)) == 0 {
			return AccountView{}, errors.New("未在登录目录检测到 Codex 凭证，请确认授权已完成")
		}
		id, _, ok := parseCodexAuth(raw)
		if !ok {
			return AccountView{}, errors.New("无法解析 Codex 登录凭证")
		}
		inc = Account{
			ID:       stableAccountID(AdapterCodex, id.User),
			Adapter:  AdapterCodex,
			User:     id.User,
			Email:    id.Email,
			Alias:    alias,
			Plan:     id.Plan,
			Until:    id.Until,
			Source:   "oauth",
			AuthKind: AuthKindOAuth,
			InPool:   true,
			Lapsed:   "",
			SeenAt:   now,
			Auth:     bytes.TrimSpace(raw),
		}
	case AdapterClaude:
		authRaw, profRaw, ok := m.readClaudeOAuthLive(ctx, dir, true)
		if !ok {
			return AccountView{}, errors.New("未在登录目录检测到 Claude 凭证，请确认授权已完成")
		}
		user, email, plan, kind, _, parsed := parseClaudeAuthAndProfile(authRaw, profRaw)
		if !parsed {
			return AccountView{}, errors.New("无法解析 Claude 登录凭证")
		}
		inc = Account{
			ID:       stableAccountID(AdapterClaude, user),
			Adapter:  AdapterClaude,
			User:     user,
			Email:    email,
			Alias:    alias,
			Plan:     plan,
			Source:   "oauth",
			AuthKind: kind,
			InPool:   true,
			Lapsed:   "",
			SeenAt:   now,
			Auth:     authRaw,
			Profile:  profRaw,
		}
	default:
		return AccountView{}, fmt.Errorf("不支持的适配器 %q", adapter)
	}

	m.mu.Lock()
	v := m.readVaultLocked()
	liveIDs, _ := m.syncLiveLocked(ctx, &v)
	var saved Account
	v.Accounts, saved = upsertAccount(v.Accounts, inc)
	if alias != "" {
		for i := range v.Accounts {
			if v.Accounts[i].ID == saved.ID {
				v.Accounts[i].Alias = alias
				saved = v.Accounts[i]
				break
			}
		}
	}
	err := m.writeVaultLocked(v)
	qSnap := m.quotas[saved.ID]
	m.mu.Unlock()
	if err != nil {
		return AccountView{}, err
	}
	return toAccountView(saved, liveIDs[saved.Adapter] == saved.ID, qSnap), nil
}

// AddClaudeSetupToken saves a long-lived `claude setup-token` (`sk-ant-oat01-...`) into the vault.
func (m *Manager) AddClaudeSetupToken(ctx context.Context, token, alias string) (AccountView, error) {
	tok := strings.TrimSpace(token)
	if !isValidClaudeSetupToken(tok) {
		return AccountView{}, errors.New("无效的 setup-token（应以 sk-ant-oat01- 开头）")
	}
	authBytes, _ := json.Marshal(map[string]string{"setupToken": tok})
	user, email, plan, kind, _, ok := parseClaudeAuthAndProfile(authBytes, nil)
	if !ok {
		return AccountView{}, errors.New("无效的 setup-token")
	}
	alias = strings.TrimSpace(alias)
	now := time.Now().UTC()
	inc := Account{
		ID:       stableAccountID(AdapterClaude, user),
		Adapter:  AdapterClaude,
		User:     user,
		Email:    email,
		Alias:    alias,
		Plan:     plan,
		Source:   "setup-token",
		AuthKind: kind,
		InPool:   true,
		Lapsed:   "",
		SeenAt:   now,
		Auth:     authBytes,
	}
	m.mu.Lock()
	v := m.readVaultLocked()
	liveIDs, _ := m.syncLiveLocked(ctx, &v)
	var saved Account
	v.Accounts, saved = upsertAccount(v.Accounts, inc)
	if alias != "" {
		for i := range v.Accounts {
			if v.Accounts[i].ID == saved.ID {
				v.Accounts[i].Alias = alias
				saved = v.Accounts[i]
				break
			}
		}
	}
	err := m.writeVaultLocked(v)
	qSnap := m.quotas[saved.ID]
	m.mu.Unlock()
	if err != nil {
		return AccountView{}, err
	}
	return toAccountView(saved, liveIDs[saved.Adapter] == saved.ID, qSnap), nil
}

type magpieSavedLogin struct {
	ID      string          `json:"id"`
	Agent   string          `json:"agent"`
	User    string          `json:"user"`
	Plan    string          `json:"plan"`
	Seen    time.Time       `json:"seen"`
	On      bool            `json:"on"`
	Auth    json.RawMessage `json:"auth"`
	Profile json.RawMessage `json:"profile"`
	Lapsed  string          `json:"lapsed"`
	Hidden  string          `json:"hidden"`
}

func (m *Manager) inspectMagpieImportable(existing []Account) (available bool, importable int) {
	p := m.magpieLoginsPathFn()
	if p == "" {
		return false, 0
	}
	raw, err := os.ReadFile(p)
	if err != nil || len(bytes.TrimSpace(raw)) == 0 {
		return false, 0
	}
	var entries []magpieSavedLogin
	if json.Unmarshal(raw, &entries) != nil {
		return false, 0
	}
	available = true
	for _, e := range entries {
		if e.Hidden != "" || len(bytes.TrimSpace(e.Auth)) == 0 || string(bytes.TrimSpace(e.Auth)) == "null" {
			continue
		}
		if e.Agent != AdapterCodex && e.Agent != AdapterClaude {
			continue
		}
		if findAccountIndex(existing, e.User, e.Agent) < 0 {
			importable++
		}
	}
	return available, importable
}

// ImportFromMagpie imports Codex and Claude accounts from ~/.config/magpie/logins.json
// (skipping already-known accounts and hidden/unsupported entries).
func (m *Manager) ImportFromMagpie(ctx context.Context) (ImportResult, error) {
	p := m.magpieLoginsPathFn()
	if p == "" {
		return ImportResult{}, errors.New("未定位到 Magpie 登录文件")
	}
	raw, err := os.ReadFile(p)
	if err != nil {
		return ImportResult{}, fmt.Errorf("未找到 Magpie 登录文件 (%s)", p)
	}
	var entries []magpieSavedLogin
	if err := json.Unmarshal(raw, &entries); err != nil {
		return ImportResult{}, fmt.Errorf("解析 Magpie logins.json 失败: %w", err)
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	v := m.readVaultLocked()
	_, _ = m.syncLiveLocked(ctx, &v)

	var res ImportResult
	now := time.Now().UTC()
	for _, e := range entries {
		if e.Hidden != "" || len(bytes.TrimSpace(e.Auth)) == 0 || string(bytes.TrimSpace(e.Auth)) == "null" {
			continue
		}
		if e.Agent != AdapterCodex && e.Agent != AdapterClaude {
			continue
		}
		var inc Account
		switch e.Agent {
		case AdapterCodex:
			id, _, ok := parseCodexAuth(e.Auth)
			if !ok {
				continue
			}
			user := id.User
			if user == "" {
				user = strings.TrimSpace(e.User)
			}
			if findAccountIndex(v.Accounts, user, AdapterCodex) >= 0 {
				res.Skipped++
				continue
			}
			plan := id.Plan
			if plan == "" {
				plan = normalizeCodexPlan(e.Plan)
			}
			inc = Account{
				ID:       stableAccountID(AdapterCodex, user),
				Adapter:  AdapterCodex,
				User:     user,
				Email:    id.Email,
				Plan:     plan,
				Until:    id.Until,
				Source:   "magpie",
				AuthKind: AuthKindOAuth,
				InPool:   true,
				Lapsed:   strings.TrimSpace(e.Lapsed),
				SeenAt:   now,
				Auth:     e.Auth,
			}
		case AdapterClaude:
			user, email, plan, kind, _, ok := parseClaudeAuthAndProfile(e.Auth, e.Profile)
			if !ok {
				continue
			}
			if user == "" {
				user = strings.TrimSpace(e.User)
			}
			if findAccountIndex(v.Accounts, user, AdapterClaude) >= 0 {
				res.Skipped++
				continue
			}
			if plan == "" {
				plan = e.Plan
			}
			inc = Account{
				ID:       stableAccountID(AdapterClaude, user),
				Adapter:  AdapterClaude,
				User:     user,
				Email:    email,
				Plan:     plan,
				Source:   "magpie",
				AuthKind: kind,
				InPool:   true,
				Lapsed:   strings.TrimSpace(e.Lapsed),
				SeenAt:   now,
				Auth:     e.Auth,
				Profile:  e.Profile,
			}
		}
		var saved Account
		v.Accounts, saved = upsertAccount(v.Accounts, inc)
		res.Imported++
		res.Names = append(res.Names, saved.DisplayAlias())
	}

	if res.Imported > 0 {
		if err := m.writeVaultLocked(v); err != nil {
			return res, err
		}
	}
	return res, nil
}

// ProbeQuota fetches live rate-limit windows for a single account ID and caches them.
func (m *Manager) ProbeQuota(ctx context.Context, id string) (AccountView, error) {
	m.mu.Lock()
	v := m.readVaultLocked()
	liveIDs, changed := m.syncLiveLocked(ctx, &v)
	if changed {
		_ = m.writeVaultLocked(v)
	}
	idx := findAccountIndex(v.Accounts, id, "")
	if idx < 0 {
		m.mu.Unlock()
		return AccountView{}, fmt.Errorf("未找到账号 %q", id)
	}
	acc := v.Accounts[idx]
	isActive := liveIDs[acc.Adapter] == acc.ID
	m.mu.Unlock()

	now := time.Now().UTC()
	var q AccountQuota
	var markLapsed bool
	switch acc.Adapter {
	case AdapterCodex:
		q, markLapsed = m.probeCodexAccountQuota(ctx, acc, now)
	case AdapterClaude:
		q, markLapsed = m.probeClaudeAccountQuota(ctx, acc, now)
	default:
		return AccountView{}, fmt.Errorf("暂不支持查询 %s 额度", acc.Adapter)
	}

	m.mu.Lock()
	v = m.readVaultLocked()
	if i := findAccountIndex(v.Accounts, acc.ID, ""); i >= 0 {
		if markLapsed {
			v.Accounts[i].Lapsed = q.Error
		} else if q.Error == "" {
			v.Accounts[i].Lapsed = ""
			if q.Plan != "" {
				v.Accounts[i].Plan = q.Plan
			}
			if q.Until != nil {
				v.Accounts[i].Until = q.Until
			}
		}
		_ = m.writeVaultLocked(v)
		acc = v.Accounts[i]
	}
	// Preserve previous good windows on transient non-auth errors so UI never blanks out.
	if q.Error != "" && !markLapsed {
		if prev, had := m.quotas[acc.ID]; had && len(prev.Windows) > 0 && len(q.Windows) == 0 {
			prev.Error = q.Error
			q = prev
		}
	}
	m.quotas[acc.ID] = q
	m.mu.Unlock()

	return toAccountView(acc, isActive, q), nil
}

// ProbeAll concurrently refreshes quota readings for all non-lapsed accounts.
func (m *Manager) ProbeAll(ctx context.Context) ListSnapshot {
	snap := m.List(ctx)
	var wg sync.WaitGroup
	for _, a := range snap.Accounts {
		if a.Lapsed != "" {
			continue
		}
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			_, _ = m.ProbeQuota(ctx, id)
		}(a.ID)
	}
	wg.Wait()
	return m.List(ctx)
}

// MaybeAutoSwitch checks whether auto-switch is enabled for adapter and whether the active
// account's cached quota is exhausted (>= 100%). If so, atomically switches to the next
// in-pool account with available headroom and returns its AccountView.
func (m *Manager) MaybeAutoSwitch(ctx context.Context, adapter string) (switchedTo *AccountView, switched bool) {
	adp := strings.ToLower(strings.TrimSpace(adapter))
	if adp != AdapterCodex && adp != AdapterClaude {
		return nil, false
	}

	m.mu.Lock()
	v := m.readVaultLocked()
	if !v.AutoSwitch[adp] {
		m.mu.Unlock()
		return nil, false
	}
	liveIDs, _ := m.syncLiveLocked(ctx, &v)
	activeID := liveIDs[adp]
	if activeID == "" {
		m.mu.Unlock()
		return nil, false
	}
	activeQuota := m.quotas[activeID]
	m.mu.Unlock()

	// Refresh active quota if we have never read it or reading is older than 2 minutes.
	now := time.Now().UTC()
	if activeQuota.ReadAt == nil || now.Sub(*activeQuota.ReadAt) > 2*time.Minute {
		if refreshed, err := m.ProbeQuota(ctx, activeID); err == nil && refreshed.Quota != nil {
			activeQuota = *refreshed.Quota
		}
	}
	if !isQuotaExhausted(activeQuota, now) {
		return nil, false
	}

	// Find candidate in-pool accounts with headroom.
	snap := m.List(ctx)
	for _, cand := range snap.Accounts {
		if cand.Adapter != adp || cand.ID == activeID || !cand.InPool || cand.Lapsed != "" {
			continue
		}
		q := cand.Quota
		if q == nil || q.ReadAt == nil || now.Sub(*q.ReadAt) > 3*time.Minute {
			if probed, err := m.ProbeQuota(ctx, cand.ID); err == nil {
				q = probed.Quota
			}
		}
		if q != nil && !isQuotaExhausted(*q, now) && q.Error == "" {
			if target, err := m.Switch(ctx, cand.ID); err == nil {
				return &target, true
			}
		}
	}
	return nil, false
}

func isQuotaExhausted(q AccountQuota, now time.Time) bool {
	if len(q.Windows) == 0 {
		return false
	}
	for _, w := range q.Windows {
		if w.ResetsAt != nil && !w.ResetsAt.After(now) {
			continue
		}
		if w.UsedPercent >= 99.5 {
			return true
		}
	}
	return false
}

// BestCodexAuth returns an accessToken and accountID for built-in websearch,
// preferring the active live Codex account and falling back to another non-lapsed vault account.
func (m *Manager) BestCodexAuth(ctx context.Context) (accessToken, accountID, email string, ok bool) {
	m.mu.Lock()
	v := m.readVaultLocked()
	liveIDs, _ := m.syncLiveLocked(ctx, &v)
	m.mu.Unlock()

	tryAcc := func(a Account) (string, string, string, bool) {
		if a.Adapter != AdapterCodex || a.Lapsed != "" {
			return "", "", "", false
		}
		id, p, parsed := parseCodexAuth(a.Auth)
		if !parsed || strings.TrimSpace(p.Tokens.AccessToken) == "" {
			return "", "", "", false
		}
		return strings.TrimSpace(p.Tokens.AccessToken), strings.TrimSpace(id.AccountID), id.Email, true
	}

	liveID := liveIDs[AdapterCodex]
	for _, a := range v.Accounts {
		if a.ID == liveID {
			if tok, aid, em, ok := tryAcc(a); ok {
				return tok, aid, em, true
			}
		}
	}
	for _, a := range v.Accounts {
		if a.ID == liveID {
			continue
		}
		if tok, aid, em, ok := tryAcc(a); ok {
			return tok, aid, em, true
		}
	}
	return "", "", "", false
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpPath)
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return err
	}
	return os.Rename(tmpPath, path)
}
