package accounts

import (
	"encoding/json"
	"time"

	clowderruntime "github.com/liu-zhengdong/clowder-ai/internal/runtime"
)

const (
	AdapterCodex       = "codex"
	AdapterClaude      = "claude"
	AdapterAntigravity = "antigravity"
	AdapterPi          = "pi"
	AdapterKimi        = "kimi"
	AdapterOpenCode    = "opencode"
	AdapterDeepSeek    = "deepseek"
	AdapterGrok        = "grok"
	AdapterDevin       = "devin"
	AdapterGemini      = "gemini"

	AuthKindOAuth      = "oauth"
	AuthKindSetupToken = "setup_token"
	AuthKindAPIKey     = "api_key"
	AuthKindProfile    = "profile"
)

// QuotaWindow represents one rate-limit or balance window for a single account.
type QuotaWindow struct {
	Name        string     `json:"name"`
	UsedPercent float64    `json:"usedPercent"` // 0..100
	SpanSeconds int64      `json:"spanSeconds,omitempty"`
	ResetsAt    *time.Time `json:"resetsAt,omitempty"`
	Display     string     `json:"display,omitempty"` // optional text value (e.g. balance / tier)
}

// AccountQuota holds the latest cached quota reading for an account.
type AccountQuota struct {
	Plan    string        `json:"plan,omitempty"`
	Balance string        `json:"balance,omitempty"`
	Until   *time.Time    `json:"until,omitempty"`
	Windows []QuotaWindow `json:"windows"`
	ReadAt  *time.Time    `json:"readAt,omitempty"`
	Error   string        `json:"error,omitempty"`
}

// AdapterCapability describes one built-in CLI harness's multi-account support,
// derived directly from runtime.BuiltinSpecs() + internal/accounts driver registry.
type AdapterCapability struct {
	ID                 string                          `json:"id"`
	Label              string                          `json:"label"`
	Installed          bool                            `json:"installed"`
	Supported          bool                            `json:"supported"`
	CanOAuthAdd        bool                            `json:"canOAuthAdd"`
	LoginMethods       []clowderruntime.AuthMethodSpec `json:"loginMethods,omitempty"`
	CanTokenAdd        bool                            `json:"canTokenAdd"`
	TokenLabel         string                          `json:"tokenLabel,omitempty"`
	TokenPlaceholder   string                          `json:"tokenPlaceholder,omitempty"`
	TokenHint          string                          `json:"tokenHint,omitempty"`
	SupportsQuota      bool                            `json:"supportsQuota"`
	SupportsAutoSwitch bool                            `json:"supportsAutoSwitch"`
	ManualAddHint      string                          `json:"manualAddHint,omitempty"`
	UnsupportedReason  string                          `json:"unsupportedReason,omitempty"`
}

// Account is the persisted vault record inside <dataDir>/accounts.json (0600).
// Secret fields (Auth, Profile) are NEVER exposed in HTTP responses.
type Account struct {
	ID        string          `json:"id"`
	Adapter   string          `json:"adapter"`
	User      string          `json:"user"`               // canonical key (email or email · org/workspace)
	Email     string          `json:"email,omitempty"`    // extracted email when available
	Alias     string          `json:"alias,omitempty"`    // user custom nickname
	Plan      string          `json:"plan,omitempty"`     // Plus | Pro | Team | Max | API Key
	Until     *time.Time      `json:"until,omitempty"`    // subscription active until
	Source    string          `json:"source,omitempty"`   // live | oauth | magpie | setup-token | api-key
	AuthKind  string          `json:"authKind,omitempty"` // oauth | setup_token | api_key | profile
	InPool    bool            `json:"inPool"`             // participates in auto-switch pool
	Lapsed    string          `json:"lapsed,omitempty"`   // non-empty if auth expired/refused
	SeenAt    time.Time       `json:"seenAt"`
	UpdatedAt time.Time       `json:"updatedAt"`
	Auth      json.RawMessage `json:"auth,omitempty"`    // secret credential payload
	Profile   json.RawMessage `json:"profile,omitempty"` // auxiliary profile JSON (e.g. Claude oauthAccount / Gemini google_accounts)
}

// AccountView is the secret-free public view returned by REST APIs and CLI --json.
type AccountView struct {
	ID        string        `json:"id"`
	Adapter   string        `json:"adapter"`
	User      string        `json:"user"`
	Email     string        `json:"email,omitempty"`
	Alias     string        `json:"alias"`
	Plan      string        `json:"plan,omitempty"`
	Until     *time.Time    `json:"until,omitempty"`
	Source    string        `json:"source,omitempty"`
	AuthKind  string        `json:"authKind"`
	Active    bool          `json:"active"`
	InPool    bool          `json:"inPool"`
	Lapsed    string        `json:"lapsed,omitempty"`
	SeenAt    time.Time     `json:"seenAt"`
	UpdatedAt time.Time     `json:"updatedAt"`
	Quota     *AccountQuota `json:"quota,omitempty"`
}

// VaultFile is the root JSON persisted at <dataDir>/accounts.json.
type VaultFile struct {
	Version    int             `json:"version"`
	AutoSwitch map[string]bool `json:"autoSwitch,omitempty"`
	Accounts   []Account       `json:"accounts"`
}

// ListSnapshot is the full response payload for GET /api/v1/accounts.
type ListSnapshot struct {
	Adapters          []AdapterCapability `json:"adapters"`
	Accounts          []AccountView       `json:"accounts"`
	AutoSwitch        map[string]bool     `json:"autoSwitch"`
	MagpieAvailable   bool                `json:"magpieAvailable"`
	MagpieImportCount int                 `json:"magpieImportCount"`
}

// ImportResult reports the outcome of importing accounts from Magpie or a file.
type ImportResult struct {
	Imported int      `json:"imported"`
	Skipped  int      `json:"skipped"`
	Names    []string `json:"names,omitempty"`
}

// UpdatePatch holds optional editable metadata fields for PATCH /api/v1/accounts/{id}.
type UpdatePatch struct {
	Alias  *string `json:"alias,omitempty"`
	InPool *bool   `json:"inPool,omitempty"`
}

// DisplayAlias returns the user's custom alias, falling back to user/email.
func (a Account) DisplayAlias() string {
	if a.Alias != "" {
		return a.Alias
	}
	if a.User != "" {
		return a.User
	}
	if a.Email != "" {
		return a.Email
	}
	return a.ID
}
