package store

import (
	"context"
	"fmt"
	"strings"

	"github.com/liu-zhengdong/clowder-ai/internal/runtime"
)

// UIStyle controls the instance-wide presentation preset ("catcafe" default or "minimal").
type UIStyle string

const (
	UIStyleCatCafe UIStyle = "catcafe"
	UIStyleMinimal UIStyle = "minimal"
)

const (
	settingUIStyle                  = "ui_style"
	settingAgentCustomNameMigrated  = "schema_agent_custom_name_migrated"
	AvatarGlyphSentinel             = "glyph:"
)

// CatCafePreset defines the built-in cat-cafe identity for one runtime.BuiltinSpecs() CLI.
type CatCafePreset struct {
	Adapter     string `json:"adapter"`
	Nickname    string `json:"nickname"`
	Breed       string `json:"breed"`
	MinimalName string `json:"minimalName"`
	Avatar      string `json:"avatar"`
	AccentColor string `json:"accentColor"`
}

type catCafePresetMeta struct {
	Nickname    string
	Breed       string
	Avatar      string
	AccentColor string
}

// catCafePresetRegistry maps every built-in CLI in runtime.BuiltinSpecs() to its Cat Cafe identity.
// Exhaustiveness against runtime.BuiltinSpecs() is enforced by TestAllBuiltinHarnessesThemeParity.
var catCafePresetRegistry = map[string]catCafePresetMeta{
	"claude": {
		Nickname:    "宪宪",
		Breed:       "布偶猫",
		Avatar:      "/avatars/cats/claude.jpg",
		AccentColor: "#9B7EBD",
	},
	"codex": {
		Nickname:    "砚砚",
		Breed:       "缅因猫",
		Avatar:      "/avatars/cats/codex.jpg",
		AccentColor: "#5B8C5A",
	},
	"antigravity": {
		Nickname:    "斑斑",
		Breed:       "孟加拉猫",
		Avatar:      "/avatars/cats/antigravity.jpg",
		AccentColor: "#D4853A",
	},
	"pi": {
		Nickname:    "派派",
		Breed:       "橘白短毛猫",
		Avatar:      "/avatars/cats/pi.jpg",
		AccentColor: "#10B981",
	},
	"kimi": {
		Nickname:    "墨墨",
		Breed:       "梵花猫",
		Avatar:      "/avatars/cats/kimi.jpg",
		AccentColor: "#6B6F9E",
	},
	"opencode": {
		Nickname:    "金哥",
		Breed:       "金渐层",
		Avatar:      "/avatars/cats/opencode.jpg",
		AccentColor: "#C8A951",
	},
	"deepseek": {
		Nickname:    "鲸鲸",
		Breed:       "深海小鲸猫",
		Avatar:      "/avatars/cats/deepseek.jpg",
		AccentColor: "#3B7EA1",
	},
	"grok": {
		Nickname:    "黑豆",
		Breed:       "孟买黑猫",
		Avatar:      "/avatars/cats/grok.jpg",
		AccentColor: "#57534E",
	},
	"devin": {
		Nickname:    "丁丁",
		Breed:       "奶牛美短猫",
		Avatar:      "/avatars/cats/devin.jpg",
		AccentColor: "#21C19A",
	},
	"gemini": {
		Nickname:    "烁烁",
		Breed:       "暹罗猫",
		Avatar:      "/avatars/cats/gemini.jpg",
		AccentColor: "#5B9BD5",
	},
	"icode": {
		Nickname:    "小艾",
		Breed:       "银渐层英短",
		Avatar:      "/avatars/cats/icode.jpg",
		AccentColor: "#0EA5E9",
	},
	"codeagent": {
		Nickname:    "阿码",
		Breed:       "三花猫",
		Avatar:      "/avatars/cats/codeagent.jpg",
		AccentColor: "#E11D48",
	},
	"relay": {
		Nickname:    "雷雷",
		Breed:       "俄罗斯蓝猫",
		Avatar:      "/avatars/cats/relay.jpg",
		AccentColor: "#6366F1",
	},
}

// NormalizeUIStyle maps persisted/unknown values to a valid UIStyle (defaulting to Cat Cafe).
func NormalizeUIStyle(raw string) UIStyle {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case string(UIStyleMinimal):
		return UIStyleMinimal
	default:
		return UIStyleCatCafe
	}
}

// ParseUIStyle strictly parses a client-supplied UIStyle value.
func ParseUIStyle(raw string) (UIStyle, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case string(UIStyleCatCafe):
		return UIStyleCatCafe, true
	case string(UIStyleMinimal):
		return UIStyleMinimal, true
	default:
		return "", false
	}
}

// MinimalAdapterName returns the canonical short name for a built-in CLI adapter (e.g. "Claude").
func MinimalAdapterName(adapter string) string {
	id := strings.ToLower(strings.TrimSpace(adapter))
	for _, sp := range runtime.BuiltinSpecs() {
		if sp.ID == id {
			if parts := strings.Fields(sp.Label); len(parts) > 0 {
				return parts[0]
			}
			return sp.Label
		}
	}
	return ""
}

// BuiltinCatCafePresets returns all Cat Cafe presets in canonical runtime.BuiltinSpecs() order.
func BuiltinCatCafePresets() []CatCafePreset {
	specs := runtime.BuiltinSpecs()
	out := make([]CatCafePreset, 0, len(specs))
	for _, sp := range specs {
		meta, ok := catCafePresetRegistry[sp.ID]
		if !ok {
			continue
		}
		minName := sp.Label
		if parts := strings.Fields(sp.Label); len(parts) > 0 {
			minName = parts[0]
		}
		out = append(out, CatCafePreset{
			Adapter:     sp.ID,
			Nickname:    meta.Nickname,
			Breed:       meta.Breed,
			MinimalName: minName,
			Avatar:      meta.Avatar,
			AccentColor: meta.AccentColor,
		})
	}
	return out
}

// CatCafePresetFor looks up the built-in Cat Cafe preset for an adapter ID.
func CatCafePresetFor(adapter string) (CatCafePreset, bool) {
	id := strings.ToLower(strings.TrimSpace(adapter))
	meta, ok := catCafePresetRegistry[id]
	if !ok {
		return CatCafePreset{}, false
	}
	minName := MinimalAdapterName(id)
	if minName == "" {
		return CatCafePreset{}, false
	}
	return CatCafePreset{
		Adapter:     id,
		Nickname:    meta.Nickname,
		Breed:       meta.Breed,
		MinimalName: minName,
		Avatar:      meta.Avatar,
		AccentColor: meta.AccentColor,
	}, true
}

// ResolveAgentForStyle returns a copy of a with DisplayName and Name dynamically resolved
// for style whenever the member has not been given a custom name.
// Avatar is kept as-is ("" means follow active style default in UI).
func ResolveAgentForStyle(a Agent, style UIStyle) Agent {
	if a.CustomName {
		return a
	}
	style = NormalizeUIStyle(string(style))
	switch style {
	case UIStyleCatCafe:
		if preset, ok := CatCafePresetFor(a.Adapter); ok {
			a.DisplayName = preset.Nickname
			a.Name = preset.Nickname
		}
	case UIStyleMinimal:
		if minName := MinimalAdapterName(a.Adapter); minName != "" {
			a.DisplayName = minName
			a.Name = minName
		}
	}
	return a
}

// ResolveAgentsForStyle applies ResolveAgentForStyle across a slice of agents.
func ResolveAgentsForStyle(agents []Agent, style UIStyle) []Agent {
	out := make([]Agent, len(agents))
	for i, a := range agents {
		out[i] = ResolveAgentForStyle(a, style)
	}
	return out
}

// ImplicitMentionAliases returns cross-style @mention handles for a non-customized built-in agent
// so both "@宪宪" and "@Claude" (and "@claude") continue to route seamlessly in either style.
func ImplicitMentionAliases(a Agent) []string {
	if a.CustomName {
		return nil
	}
	preset, ok := CatCafePresetFor(a.Adapter)
	if !ok {
		return nil
	}
	raw := []string{preset.Nickname, preset.MinimalName, preset.Adapter}
	seen := map[string]bool{}
	out := make([]string, 0, len(raw))
	for _, item := range raw {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		low := strings.ToLower(item)
		if seen[low] {
			continue
		}
		seen[low] = true
		out = append(out, item)
	}
	return out
}

// GetUIStyle reads the persisted instance UI style (defaulting to catcafe).
func (s *Store) GetUIStyle(ctx context.Context) (UIStyle, error) {
	val, err := s.GetSetting(ctx, settingUIStyle)
	if err != nil {
		return UIStyleCatCafe, err
	}
	return NormalizeUIStyle(val), nil
}

// SetUIStyle validates and persists the instance UI style.
func (s *Store) SetUIStyle(ctx context.Context, style UIStyle) error {
	parsed, ok := ParseUIStyle(string(style))
	if !ok {
		return fmt.Errorf("invalid ui style %q", style)
	}
	return s.SetSetting(ctx, settingUIStyle, string(parsed))
}

// ListResolvedAgents lists all agents resolved for the current instance UI style.
func (s *Store) ListResolvedAgents(ctx context.Context) ([]Agent, error) {
	agents, err := s.ListAgents(ctx)
	if err != nil {
		return nil, err
	}
	style, err := s.GetUIStyle(ctx)
	if err != nil {
		return agents, nil
	}
	return ResolveAgentsForStyle(agents, style), nil
}

// GetResolvedAgent fetches a single agent resolved for the current instance UI style.
func (s *Store) GetResolvedAgent(ctx context.Context, id string) (Agent, error) {
	a, err := s.GetAgent(ctx, id)
	if err != nil {
		return Agent{}, err
	}
	style, err := s.GetUIStyle(ctx)
	if err != nil {
		return a, nil
	}
	return ResolveAgentForStyle(a, style), nil
}
