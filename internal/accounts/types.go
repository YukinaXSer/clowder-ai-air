package accounts

import (
	"encoding/json"
	"time"
)

const (
	AdapterCodex  = "codex"
	AdapterClaude = "claude"

	AuthKindOAuth      = "oauth"
	AuthKindSetupToken = "setup_token"
)

// QuotaWindow represents one rate-limit window (e.g. 5 小时 / 7 天) for a single account.
type QuotaWindow struct {
	Name        string     `json:"name"`
	UsedPercent float64    `json:"usedPercent"` // 0..100
	SpanSeconds int64      `json:"spanSeconds,omitempty"`
	ResetsAt    *time.Time `json:"resetsAt,omitempty"`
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

// Account is the persisted vault record inside <dataDir>/accounts.json (0600).
// Secret fields (Auth, Profile) are NEVER exposed in HTTP responses.
type Account struct {
	ID        string          `json:"id"`
	Adapter   string          `json:"adapter"`            // codex | claude
	User      string          `json:"user"`               // canonical key (email or email · workspace/org)
	Email     string          `json:"email,omitempty"`    // extracted email when available
	Alias     string          `json:"alias,omitempty"`    // user custom nickname
	Plan      string          `json:"plan,omitempty"`     // Pro | Plus | Team | Max
	Until     *time.Time      `json:"until,omitempty"`    // subscription active until
	Source    string          `json:"source,omitempty"`   // live | oauth | magpie | setup-token
	AuthKind  string          `json:"authKind,omitempty"` // oauth | setup_token
	InPool    bool            `json:"inPool"`             // participates in auto-switch pool
	Lapsed    string          `json:"lapsed,omitempty"`   // non-empty if auth expired/refused
	SeenAt    time.Time       `json:"seenAt"`
	UpdatedAt time.Time       `json:"updatedAt"`
	Auth      json.RawMessage `json:"auth,omitempty"`    // secret credential payload
	Profile   json.RawMessage `json:"profile,omitempty"` // Claude oauthAccount JSON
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
	Accounts          []AccountView   `json:"accounts"`
	AutoSwitch        map[string]bool `json:"autoSwitch"`
	MagpieAvailable   bool            `json:"magpieAvailable"`
	MagpieImportCount int             `json:"magpieImportCount"`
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

// DisplayAlias returns the user's custom alias, falling back to email/user.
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
