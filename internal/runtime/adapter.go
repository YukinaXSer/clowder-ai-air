package runtime

import "context"

// AdapterSpec is the single source of truth for a built-in CLI harness:
// runtime Runner registration, local availability detection, live model probing,
// starter agent seeding, and frontend harness metadata all derive from it.
type AdapterSpec struct {
	ID                  string
	Label               string
	Binary              string
	Color               string
	SupportsSteer       bool
	SkipVersionProbe    bool
	FallbackModels      []string
	DefaultEffortLevels []string
	DefaultEffort       string

	// ResolveBinary overrides default exec.LookPath(Binary) discovery when a CLI
	// has non-standard installation locations (e.g. npx cache for DeepSeek DSH).
	ResolveBinary func() (path string, ok bool)

	// ProbeModels optionally queries live available models and reasoning efforts.
	ProbeModels func(ctx context.Context, binPath string) (probedModelsResult, bool)

	// Auth optionally defines local sign-in status checking and interactive CLI login methods.
	Auth *AuthSpec

	// NewRunner constructs the Runner registered in NewDefaultRegistry.
	NewRunner func() Runner
}

// AdapterSupportsSteer reports whether a built-in CLI adapter supports native
// mid-turn Steer() injection without interrupting the active turn.
func AdapterSupportsSteer(adapterID string) bool {
	for _, spec := range BuiltinSpecs() {
		if spec.ID == adapterID {
			return spec.SupportsSteer
		}
	}
	return false
}

// BuiltinSpecs returns all supported built-in CLI harness specs in display order.
func BuiltinSpecs() []AdapterSpec {
	return []AdapterSpec{
		{
			ID:                  "claude",
			Label:               "Claude Code",
			Binary:              "claude",
			Color:               "#D97757",
			SupportsSteer:       true,
			FallbackModels:      []string{"claude-opus-4-6", "claude-sonnet-4-6", "claude-haiku-4-5"},
			DefaultEffortLevels: []string{"low", "medium", "high", "xhigh", "max"},
			ProbeModels:         probeClaudeModels,
			Auth: &AuthSpec{
				Methods: []AuthMethodSpec{
					{ID: "oauth", Label: "浏览器登录", Args: []string{"auth", "login"}},
				},
				CheckAuth: checkClaudeAuth,
			},
			NewRunner: func() Runner { return &ClaudeRunner{} },
		},
		{
			ID:                  "codex",
			Label:               "Codex",
			Binary:              "codex",
			Color:               "#171715",
			SupportsSteer:       true,
			FallbackModels:      []string{"gpt-5.3-codex", "o3-pro", "o4-mini"},
			DefaultEffortLevels: []string{"low", "medium", "high", "xhigh"},
			ProbeModels:         probeCodexModels,
			Auth: &AuthSpec{
				Methods: []AuthMethodSpec{
					{ID: "oauth", Label: "浏览器登录", Args: []string{"login"}},
					{ID: "device", Label: "设备码登录", Args: []string{"login", "--device-auth"}},
				},
				CheckAuth: checkCodexAuth,
			},
			NewRunner: func() Runner { return &CodexRunner{} },
		},
		{
			ID:                  "antigravity",
			Label:               "Antigravity",
			Binary:              "agy",
			Color:               "#3186FF",
			FallbackModels:      []string{"gemini-2.5-pro", "claude-opus-4-6"},
			DefaultEffortLevels: []string{"none", "low", "medium", "high", "xhigh", "max"},
			ProbeModels:         probeAntigravityModels,
			Auth: &AuthSpec{
				Methods: []AuthMethodSpec{
					{ID: "oauth", Label: "浏览器登录", Args: []string{"login"}},
					{ID: "manual", Label: "手动授权码", Args: []string{"login", "--no-browser"}},
				},
				CheckAuth: checkAntigravityAuth,
			},
			NewRunner: func() Runner { return &AntigravityRunner{} },
		},
		{
			ID:                  "pi",
			Label:               "Pi",
			Binary:              "pi",
			Color:               "#10B981",
			SupportsSteer:       true,
			FallbackModels:      []string{},
			DefaultEffortLevels: []string{"off", "minimal", "low", "medium", "high", "xhigh", "max"},
			ProbeModels:         probePiModels,
			Auth: &AuthSpec{
				ManualHint: "请在终端运行 pi auth login <provider> 登录对应模型提供商",
				CheckAuth:  checkPiAuth,
			},
			NewRunner: func() Runner { return &PiRunner{} },
		},
		{
			ID:             "kimi",
			Label:          "Kimi Code",
			Binary:         "kimi",
			Color:          "#6B6F9E",
			FallbackModels: []string{"kimi-k2-thinking", "kimi-k2-0905-preview"},
			ProbeModels:    probeKimiModels,
			Auth: &AuthSpec{
				Methods: []AuthMethodSpec{
					{ID: "oauth", Label: "浏览器登录", Args: []string{"login"}},
				},
				CheckAuth: checkKimiAuth,
			},
			NewRunner: func() Runner { return &KimiRunner{} },
		},
		{
			ID:               "opencode",
			Label:            "OpenCode",
			Binary:           "opencode",
			Color:            "#C8A951",
			SkipVersionProbe: true, // LL-055: some opencode builds boot full agent on --version and ignore SIGTERM
			FallbackModels:   []string{"anthropic/claude-sonnet-4-6", "openai/gpt-5.3-codex"},
			ProbeModels:      probeOpenCodeModels,
			Auth: &AuthSpec{
				Methods: []AuthMethodSpec{
					{ID: "oauth", Label: "浏览器登录", Args: []string{"auth", "login"}},
				},
				CheckAuth: checkOpenCodeAuth,
			},
			NewRunner: func() Runner { return &OpenCodeRunner{} },
		},
		{
			ID:             "deepseek",
			Label:          "DeepSeek (DSH)",
			Binary:         "dsh",
			Color:          "#4D6BFE",
			FallbackModels: []string{"deepseek-reasoner", "deepseek-chat"},
			ResolveBinary:  resolveDSHBinaryPath,
			ProbeModels:    probeDSHModels,
			Auth: &AuthSpec{
				ManualHint: "请安装 DeepSeek Harness 桌面版（或在终端运行 dsh）完成登录，或配置 DEEPSEEK_API_KEY",
				CheckAuth:  checkDeepSeekAuth,
			},
			NewRunner: func() Runner { return &DeepSeekRunner{} },
		},
		{
			ID:                  "grok",
			Label:               "Grok",
			Binary:              "grok",
			Color:               "#171715",
			FallbackModels:      []string{"grok-4.6", "grok-4.5"},
			DefaultEffortLevels: []string{"low", "medium", "high", "xhigh"},
			DefaultEffort:       "high",
			ProbeModels:         probeGrokModels,
			Auth: &AuthSpec{
				Methods: []AuthMethodSpec{
					{ID: "oauth", Label: "浏览器登录", Args: []string{"login", "--oauth"}},
					{ID: "device", Label: "设备码登录", Args: []string{"login", "--device-code"}},
				},
				CheckAuth: checkGrokAuth,
			},
			NewRunner: func() Runner { return &GrokRunner{} },
		},
		{
			ID:             "devin",
			Label:          "Devin",
			Binary:         "devin",
			Color:          "#21C19A",
			SupportsSteer:  true,
			FallbackModels: []string{"adaptive", "swe-2.1", "swe-2"},
			ProbeModels:    probeDevinModels,
			Auth: &AuthSpec{
				Methods: []AuthMethodSpec{
					{ID: "oauth", Label: "浏览器登录", Args: []string{"auth", "login"}},
					{ID: "manual", Label: "手动令牌", Args: []string{"auth", "login", "--force-manual-token-flow"}},
				},
				CheckAuth: checkDevinAuth,
			},
			NewRunner: func() Runner { return &DevinRunner{} },
		},
		{
			ID:             "gemini",
			Label:          "Gemini CLI",
			Binary:         "gemini",
			Color:          "#3186FF",
			FallbackModels: []string{"gemini-2.5-pro", "gemini-2.5-flash", "gemini-2.5-flash-lite"},
			ProbeModels:    probeGeminiModels,
			Auth: &AuthSpec{
				ManualHint: "请在终端运行 gemini 完成 Google 账号登录，或配置 GEMINI_API_KEY",
				CheckAuth:  checkGeminiAuth,
			},
			NewRunner: func() Runner { return &GeminiRunner{} },
		},
		{
			ID:             "icode",
			Label:          "iCode",
			Binary:         "icode",
			Color:          "#8B5CF6",
			ResolveBinary:  resolveICodeBinaryPath,
			FallbackModels: []string{},
			ProbeModels:    probeICodeModels,
			Auth: &AuthSpec{
				ManualHint: "请在终端运行 icode 或在「设置 → 账号 → API 服务商」中配置模型档案",
				CheckAuth:  checkICodeAuth,
			},
			NewRunner: func() Runner { return &ICodeRunner{} },
		},
		{
			ID:             "codeagent",
			Label:          "CodeAgent",
			Binary:         "codeagent",
			Color:          "#E11D48",
			ResolveBinary:  resolveCodeAgentBinaryPath,
			FallbackModels: []string{},
			ProbeModels:    probeCodeAgentModels,
			Auth: &AuthSpec{
				Methods: []AuthMethodSpec{
					{ID: "oauth", Label: "浏览器登录", Args: []string{"auth", "login"}},
				},
				CheckAuth: checkCodeAgentAuth,
			},
			NewRunner: func() Runner { return &CodeAgentRunner{} },
		},
		{
			ID:             "relay",
			Label:          "Relay Agent",
			Binary:         "relay",
			Color:          "#0D9488",
			ResolveBinary:  resolveRelayBinaryPath,
			FallbackModels: []string{},
			ProbeModels:    probeRelayModels,
			Auth: &AuthSpec{
				Methods: []AuthMethodSpec{
					{ID: "oauth", Label: "账号登录", Args: []string{"login"}},
				},
				CheckAuth: checkRelayAuth,
			},
			NewRunner: func() Runner { return &RelayRunner{} },
		},
	}
}
