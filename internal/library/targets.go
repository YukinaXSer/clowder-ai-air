package library

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/liu-zhengdong/clowder-ai/internal/runtime"
)

type mcpFormat string

const (
	fmtClaude      mcpFormat = "claude"      // mcpServers.{name} with type/command/args/env or type/url/headers
	fmtCodex       mcpFormat = "codex"       // TOML [mcp_servers.{name}]
	fmtGemini      mcpFormat = "gemini"      // mcpServers.{name} with httpUrl for http
	fmtAntigravity mcpFormat = "antigravity" // mcpServers.{name} with serverUrl for remote
	fmtDevin       mcpFormat = "devin"       // mcpServers.{name} with transport: stdio|http|sse
	fmtKimi        mcpFormat = "kimi"        // mcpServers.{name} with transport/url/headers/command/args/env + toolTimeoutMs
	fmtDsh         mcpFormat = "dsh"         // YAML patch list cordis.patch.yml @deepseek-ai/dsh-mcp-client
	fmtPiNative    mcpFormat = "pi"          // mcpServers.{name} command/args/env or url/headers
	fmtGrok        mcpFormat = "grok"        // TOML [mcp_servers.{name}]
	fmtZCode       mcpFormat = "zcode"       // mcp.servers.{name} with type/command/args/env
	fmtCursor      mcpFormat = "cursor"      // mcpServers.{name} command/args/env or url/headers
	fmtOpenCode    mcpFormat = "opencode"    // mcp.{name} with type: local|remote
)

// Target describes one local AI agent / CLI and where it reads instructions, MCP, and skills.
type Target struct {
	ID               string
	Name             string
	Installed        bool
	InstructionsPath string
	OverridePath     string
	InstructionsJSON string // non-empty JSON dot path (e.g. WorkBuddy personalization.customPrompt)
	Frontmatter      string // prepended when creating file (e.g. Cursor .mdc)
	MCPPath          string
	MCPAlso          []string
	MCPFormat        mcpFormat
	SkillsDir        string
	SameAs           []string // twin targets sharing the exact same files (e.g. agy <-> antigravity)
}

type projectMCPSpec struct {
	Rel    string
	Format mcpFormat
}

var projectSkillsDirs = map[string]string{
	"claude":      ".claude/skills",
	"codex":       ".agents/skills",
	"gemini":      ".agents/skills",
	"agy":         ".agents/skills",
	"antigravity": ".agents/skills",
	"dsh":         ".agents/skills",
	"pi":          ".agents/skills",
	"kimi":        ".agents/skills",
	"grok":        ".agents/skills",
	"devin":       ".agents/skills",
	"cursor":      ".agents/skills",
	"opencode":    ".agents/skills",
	"codebuddy":   ".codebuddy/skills",
	"icode":       ".agents/skills",
	"codeagent":   ".cac/skills",
	"relay":       ".skills",
}

var projectMCPFiles = map[string]projectMCPSpec{
	"claude":      {".mcp.json", fmtClaude},
	"codex":       {".codex/config.toml", fmtCodex},
	"gemini":      {".gemini/settings.json", fmtGemini},
	"agy":         {".agents/mcp_config.json", fmtAntigravity},
	"antigravity": {".agents/mcp_config.json", fmtAntigravity},
	"pi":          {".pi/mcp.json", fmtPiNative},
	"kimi":        {".kimi/mcp.json", fmtKimi},
	"zcode":       {".zcode/config.json", fmtZCode},
	"codebuddy":   {".mcp.json", fmtClaude},
	"cursor":      {".cursor/mcp.json", fmtCursor},
	"opencode":    {"opencode.json", fmtOpenCode},
	"icode":       {".chrys/mcp.json", fmtClaude},
	"codeagent":   {".mcp.json", fmtClaude},
	"relay":       {".relay/mcp_configs/clowder.json", fmtClaude},
}

var projectInstrNames = map[string][]string{
	"claude":    {"CLAUDE.md", ".claude/CLAUDE.md"},
	"codex":     {"AGENTS.md", "AGENTS.override.md"},
	"pi":        {"AGENTS.md", "AGENTS.override.md", "CLAUDE.md"},
	"kimi":      {"AGENTS.md"},
	"opencode":  {"AGENTS.md", "CLAUDE.md"},
	"gemini":    {"GEMINI.md"},
	"devin":     {"AGENTS.md"},
	"dsh":       {"AGENTS.md"},
	"codebuddy": {"CODEBUDDY.md"},
	"cursor":    {"AGENTS.md"},
	"grok":      {"AGENTS.md"},
	"icode":     {"AGENTS.md"},
	"codeagent": {"CLAUDE.md", "AGENTS.md"},
	"relay":     {"AGENTS.md", "CLAUDE.md"},
}

var projectInstrLookupOrder = map[string][]string{
	"codex": {"AGENTS.override.md", "AGENTS.md"},
	"pi":    {"AGENTS.override.md", "AGENTS.md", "CLAUDE.md"},
}

const cursorFrontmatter = "---\ndescription: Clowder Library instructions\nalwaysApply: true\n---\n\n"

// TargetOrder defines canonical display ordering for targets.
var TargetOrder = []string{
	"claude", "codex", "agy", "antigravity", "gemini", "devin", "dsh",
	"pi", "kimi", "grok", "zcode", "codebuddy", "workbuddy", "cursor", "opencode",
	"icode", "codeagent", "relay",
}

// TargetIDForRuntimeSpec maps a runtime.BuiltinSpecs() ID to its canonical library Target ID.
// Every built-in CLI in runtime.BuiltinSpecs() MUST map to a detected Target (enforced by
// TestAllBuiltinHarnessesLibraryParity).
func TargetIDForRuntimeSpec(specID string) string {
	switch strings.ToLower(strings.TrimSpace(specID)) {
	case "deepseek":
		return "dsh"
	default:
		return strings.ToLower(strings.TrimSpace(specID))
	}
}

// DetectTargets probes homeDir (and PATH when usePATH is true) for supported local agents.
// If homeDir is empty, os.UserHomeDir() is used.
func DetectTargets(homeDir string, usePATH bool) []*Target {
	if homeDir == "" {
		homeDir, _ = os.UserHomeDir()
	}
	hasBin := func(names ...string) bool {
		if !usePATH {
			return false
		}
		for _, n := range names {
			if _, ok := runtime.ResolveCLIBinary(n); ok {
				return true
			}
		}
		return false
	}
	hasDir := func(p string) bool {
		fi, err := os.Stat(p)
		return err == nil && fi.IsDir()
	}
	hasFile := func(p string) bool {
		fi, err := os.Stat(p)
		return err == nil && !fi.IsDir()
	}

	var out []*Target

	// 1. Claude Code
	{
		dir := filepath.Join(homeDir, ".claude")
		mcp := filepath.Join(homeDir, ".claude.json")
		if env := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR")); env != "" && usePATH {
			dir = env
			mcp = filepath.Join(env, ".claude.json")
		}
		installed := hasDir(dir) || hasFile(mcp) || hasBin("claude")
		out = append(out, &Target{
			ID:               "claude",
			Name:             "Claude Code",
			Installed:        installed,
			InstructionsPath: filepath.Join(dir, "CLAUDE.md"),
			MCPPath:          mcp,
			MCPFormat:        fmtClaude,
			SkillsDir:        filepath.Join(dir, "skills"),
		})
	}

	// 2. Codex
	{
		dir := filepath.Join(homeDir, ".codex")
		if env := strings.TrimSpace(os.Getenv("CODEX_HOME")); env != "" && usePATH {
			dir = env
		}
		installed := hasDir(dir) || hasBin("codex")
		out = append(out, &Target{
			ID:               "codex",
			Name:             "Codex",
			Installed:        installed,
			InstructionsPath: filepath.Join(dir, "AGENTS.md"),
			OverridePath:     filepath.Join(dir, "AGENTS.override.md"),
			MCPPath:          filepath.Join(dir, "config.toml"),
			MCPFormat:        fmtCodex,
			SkillsDir:        filepath.Join(dir, "skills"),
		})
	}

	// 3. Antigravity CLI (agy) & 4. Antigravity App (share ~/.gemini/config)
	{
		cfgDir := filepath.Join(homeDir, ".gemini", "config")
		agyInstalled := hasDir(filepath.Join(homeDir, ".gemini", "antigravity-cli")) || hasBin("agy")
		appInstalled := hasDir(filepath.Join(homeDir, ".antigravity")) || hasDir(filepath.Join(homeDir, ".gemini", "antigravity"))
		out = append(out, &Target{
			ID:               "agy",
			Name:             "Antigravity CLI",
			Installed:        agyInstalled,
			InstructionsPath: filepath.Join(cfgDir, "GEMINI.md"),
			MCPPath:          filepath.Join(cfgDir, "mcp_config.json"),
			MCPFormat:        fmtAntigravity,
			SkillsDir:        filepath.Join(cfgDir, "skills"),
			SameAs:           []string{"antigravity"},
		})
		out = append(out, &Target{
			ID:               "antigravity",
			Name:             "Antigravity",
			Installed:        appInstalled,
			InstructionsPath: filepath.Join(cfgDir, "GEMINI.md"),
			MCPPath:          filepath.Join(cfgDir, "mcp_config.json"),
			MCPFormat:        fmtAntigravity,
			SkillsDir:        filepath.Join(cfgDir, "skills"),
			SameAs:           []string{"agy"},
		})
	}

	// 5. Gemini CLI
	{
		dir := filepath.Join(homeDir, ".gemini")
		installed := hasFile(filepath.Join(dir, "settings.json")) || hasFile(filepath.Join(dir, "GEMINI.md")) || hasBin("gemini")
		out = append(out, &Target{
			ID:               "gemini",
			Name:             "Gemini CLI",
			Installed:        installed,
			InstructionsPath: filepath.Join(dir, "GEMINI.md"),
			MCPPath:          filepath.Join(dir, "settings.json"),
			MCPFormat:        fmtGemini,
			SkillsDir:        filepath.Join(dir, "skills"),
		})
	}

	// 6. Devin CLI
	{
		dir := filepath.Join(homeDir, ".config", "devin")
		installed := hasDir(dir) || hasBin("devin")
		out = append(out, &Target{
			ID:               "devin",
			Name:             "Devin",
			Installed:        installed,
			InstructionsPath: firstExisting(dir, "AGENTS.md", "AGENT.md"),
			MCPPath:          filepath.Join(dir, "mcp_config.json"),
			MCPFormat:        fmtDevin,
			SkillsDir:        filepath.Join(dir, "skills"),
		})
	}

	// 7. DeepSeek Harness (dsh)
	{
		dir := filepath.Join(homeDir, ".dsh")
		if env := strings.TrimSpace(os.Getenv("DSH_HOME")); env != "" && usePATH {
			dir = env
		}
		patchFiles := dshPatchFiles(dir)
		installed := hasDir(dir) || hasBin("dsh", "deepseek")
		var primaryMCP string
		var alsoMCP []string
		if len(patchFiles) > 0 {
			primaryMCP = patchFiles[0]
			alsoMCP = patchFiles[1:]
		}
		out = append(out, &Target{
			ID:               "dsh",
			Name:             "DeepSeek Harness",
			Installed:        installed,
			InstructionsPath: filepath.Join(dir, "AGENTS.md"),
			MCPPath:          primaryMCP,
			MCPAlso:          alsoMCP,
			MCPFormat:        fmtDsh,
			SkillsDir:        filepath.Join(dir, "skills"),
		})
	}

	// 8. Pi
	{
		dir := filepath.Join(homeDir, ".pi", "agent")
		if env := strings.TrimSpace(os.Getenv("PI_CODING_AGENT_DIR")); env != "" && usePATH {
			dir = env
		}
		installed := hasDir(dir) || hasBin("pi")
		out = append(out, &Target{
			ID:               "pi",
			Name:             "Pi",
			Installed:        installed,
			InstructionsPath: firstExisting(dir, "AGENTS.md", "AGENTS.MD", "CLAUDE.md", "CLAUDE.MD"),
			OverridePath:     filepath.Join(dir, "AGENTS.override.md"),
			MCPPath:          filepath.Join(dir, "mcp.json"),
			MCPFormat:        fmtPiNative,
			SkillsDir:        filepath.Join(dir, "skills"),
		})
	}

	// 9. Kimi Code (2.x ~/.kimi-code or legacy kimi-cli ~/.kimi)
	{
		dir := filepath.Join(homeDir, ".kimi")
		if env := strings.TrimSpace(os.Getenv("KIMI_CODE_HOME")); env != "" && usePATH {
			dir = env
		} else if hasDir(filepath.Join(homeDir, ".kimi-code")) {
			dir = filepath.Join(homeDir, ".kimi-code")
		} else if env := strings.TrimSpace(os.Getenv("KIMI_SHARE_DIR")); env != "" && usePATH {
			dir = env
		}
		installed := hasDir(dir) || hasDir(filepath.Join(homeDir, ".kimi-code")) || hasDir(filepath.Join(homeDir, ".kimi")) || hasBin("kimi")
		out = append(out, &Target{
			ID:               "kimi",
			Name:             "Kimi Code",
			Installed:        installed,
			InstructionsPath: filepath.Join(dir, "AGENTS.md"),
			MCPPath:          filepath.Join(dir, "mcp.json"),
			MCPFormat:        fmtKimi,
			SkillsDir:        filepath.Join(dir, "skills"),
		})
	}

	// 10. Grok Build
	{
		dir := filepath.Join(homeDir, ".grok")
		if env := strings.TrimSpace(os.Getenv("GROK_HOME")); env != "" && usePATH {
			dir = env
		}
		installed := hasDir(dir) || hasBin("grok")
		out = append(out, &Target{
			ID:               "grok",
			Name:             "Grok Build",
			Installed:        installed,
			InstructionsPath: filepath.Join(dir, "AGENTS.md"),
			MCPPath:          filepath.Join(dir, "config.toml"),
			MCPFormat:        fmtGrok,
			SkillsDir:        filepath.Join(dir, "skills"),
		})
	}

	// 10. ZCode
	{
		dir := filepath.Join(homeDir, ".zcode")
		installed := hasDir(dir) || hasBin("zcode")
		out = append(out, &Target{
			ID:               "zcode",
			Name:             "ZCode",
			Installed:        installed,
			InstructionsPath: filepath.Join(dir, "AGENTS.md"),
			MCPPath:          filepath.Join(dir, "cli", "config.json"),
			MCPFormat:        fmtZCode,
			SkillsDir:        filepath.Join(dir, "skills"),
		})
	}

	// 11. CodeBuddy
	{
		dir := filepath.Join(homeDir, ".codebuddy")
		if env := strings.TrimSpace(os.Getenv("CODEBUDDY_CONFIG_DIR")); env != "" && usePATH {
			dir = env
		}
		installed := hasDir(dir) || hasBin("codebuddy")
		out = append(out, &Target{
			ID:               "codebuddy",
			Name:             "CodeBuddy",
			Installed:        installed,
			InstructionsPath: firstExisting(dir, "CODEBUDDY.md", "CODEBUDDY.mdc"),
			MCPPath:          codebuddyMCPPath(dir, homeDir),
			MCPFormat:        fmtClaude,
			SkillsDir:        filepath.Join(dir, "skills"),
		})
	}

	// 12. WorkBuddy
	{
		dir := filepath.Join(homeDir, ".workbuddy")
		if env := strings.TrimSpace(os.Getenv("WORKBUDDY_CONFIG_DIR")); env != "" && usePATH {
			dir = env
		}
		installed := hasDir(dir)
		out = append(out, &Target{
			ID:               "workbuddy",
			Name:             "WorkBuddy",
			Installed:        installed,
			InstructionsPath: filepath.Join(dir, "app", "app-config.json"),
			InstructionsJSON: "personalization.customPrompt",
			MCPPath:          filepath.Join(dir, "mcp.json"),
			MCPFormat:        fmtClaude,
			SkillsDir:        filepath.Join(dir, "skills"),
		})
	}

	// 13. Cursor
	{
		dir := filepath.Join(homeDir, ".cursor")
		installed := hasDir(dir) || hasBin("cursor")
		out = append(out, &Target{
			ID:               "cursor",
			Name:             "Cursor",
			Installed:        installed,
			InstructionsPath: filepath.Join(dir, "rules", "clowder.mdc"),
			Frontmatter:      cursorFrontmatter,
			MCPPath:          filepath.Join(dir, "mcp.json"),
			MCPFormat:        fmtCursor,
			SkillsDir:        filepath.Join(dir, "skills"),
		})
	}

	// 14. OpenCode
	{
		dir := filepath.Join(homeDir, ".config", "opencode")
		installed := hasDir(dir) || hasBin("opencode")
		out = append(out, &Target{
			ID:               "opencode",
			Name:             "OpenCode",
			Installed:        installed,
			InstructionsPath: filepath.Join(dir, "AGENTS.md"),
			MCPPath:          filepath.Join(dir, "opencode.json"),
			MCPFormat:        fmtOpenCode,
			SkillsDir:        filepath.Join(dir, "skills"),
		})
	}

	// 15. iCode (chrys)
	{
		dir := filepath.Join(homeDir, ".chrys")
		if os.PathSeparator == '\\' {
			if usePATH {
				if app := strings.TrimSpace(os.Getenv("APPDATA")); app != "" {
					dir = filepath.Join(app, "chrys")
				} else {
					dir = filepath.Join(homeDir, "AppData", "Roaming", "chrys")
				}
			} else {
				dir = filepath.Join(homeDir, "AppData", "Roaming", "chrys")
			}
		}
		installed := hasDir(dir) || hasBin("icode")
		out = append(out, &Target{
			ID:               "icode",
			Name:             "iCode",
			Installed:        installed,
			InstructionsPath: filepath.Join(dir, "AGENTS.md"),
			MCPPath:          filepath.Join(dir, "mcp.json"),
			MCPFormat:        fmtClaude,
			SkillsDir:        filepath.Join(homeDir, ".agents", "skills"),
		})
	}

	// 16. CodeAgent
	{
		dir := filepath.Join(homeDir, ".cac")
		mcp := filepath.Join(homeDir, ".cac.json")
		if env := strings.TrimSpace(os.Getenv("CODEAGENT3_CONFIG_DIR")); env != "" && usePATH {
			dir = env
			mcp = filepath.Join(env, ".cac.json")
		}
		installed := hasDir(dir) || hasFile(mcp) || hasBin("codeagent", "codeagentcli")
		out = append(out, &Target{
			ID:               "codeagent",
			Name:             "CodeAgent",
			Installed:        installed,
			InstructionsPath: filepath.Join(dir, "CLAUDE.md"),
			MCPPath:          mcp,
			MCPFormat:        fmtClaude,
			SkillsDir:        filepath.Join(dir, "skills"),
		})
	}

	// 17. Relay Agent
	{
		dir := filepath.Join(homeDir, ".relay")
		if env := strings.TrimSpace(os.Getenv("RELAY_USER_HOME")); env != "" && usePATH {
			dir = env
		}
		installed := hasDir(dir) || hasBin("relay", "relay-acp")
		out = append(out, &Target{
			ID:               "relay",
			Name:             "Relay Agent",
			Installed:        installed,
			InstructionsPath: filepath.Join(dir, "AGENTS.md"),
			MCPPath:          filepath.Join(dir, "mcp_configs", "clowder.json"),
			MCPFormat:        fmtClaude,
			SkillsDir:        filepath.Join(dir, "skills"),
		})
	}

	return out
}

func firstExisting(dir string, names ...string) string {
	for _, n := range names {
		p := filepath.Join(dir, n)
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return filepath.Join(dir, names[0])
}

func codebuddyMCPPath(dir, homeDir string) string {
	candidates := []string{
		filepath.Join(dir, ".mcp.json"),
		filepath.Join(dir, "mcp.json"),
		filepath.Join(homeDir, ".codebuddy.json"),
	}
	for _, c := range candidates {
		if _, err := os.Stat(c); err == nil {
			return c
		}
	}
	return candidates[0]
}

func dshPatchFiles(dshDir string) []string {
	profilesDir := filepath.Join(dshDir, "profiles")
	entries, err := os.ReadDir(profilesDir)
	if err != nil {
		// fallback default profile path if dsh exists without profiles yet
		return []string{filepath.Join(dshDir, "profiles", "desktop", "cordis.patch.yml")}
	}
	var files []string
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		p := filepath.Join(profilesDir, e.Name(), "cordis.patch.yml")
		if _, err := os.Stat(p); err == nil {
			files = append(files, p)
		}
	}
	sort.Strings(files)
	if len(files) == 0 {
		return []string{filepath.Join(dshDir, "profiles", "desktop", "cordis.patch.yml")}
	}
	return files
}

// TargetInfo builds the public TargetInfo for one Target.
func (t *Target) ToInfo() TargetInfo {
	info := TargetInfo{
		ID:               t.ID,
		Name:             t.Name,
		Installed:        t.Installed,
		InstructionsPath: t.InstructionsPath,
		OverridePath:     t.OverridePath,
		MCPPath:          t.MCPPath,
		MCPFormat:        string(t.MCPFormat),
		SkillsDir:        t.SkillsDir,
		SameAs:           t.SameAs,
		ProjectSkills:    projectSkillsDirs[t.ID],
		CanInstructions:  t.InstructionsPath != "",
		CanMCP:           t.MCPPath != "",
		CanSkills:        t.SkillsDir != "",
	}
	if spec, ok := projectMCPFiles[t.ID]; ok {
		info.ProjectMCP = spec.Rel
	}
	if names := projectInstrNames[t.ID]; len(names) > 0 {
		info.ProjectInstr = names[0]
	}
	if t.OverridePath != "" {
		if fi, err := os.Stat(t.OverridePath); err == nil && !fi.IsDir() {
			info.OverrideExists = true
		}
	}
	if t.Installed && t.InstructionsPath != "" {
		if raw, err := readTargetInstrText(t); err == nil && raw != "" {
			own, managed := splitManagedBlock(raw)
			info.ManagedInstr = managed != ""
			info.OwnInstrLines = countNonEmptyLines(own)
		}
	}
	return info
}

func targetMap(targets []*Target) map[string]*Target {
	m := make(map[string]*Target, len(targets))
	for _, t := range targets {
		m[t.ID] = t
	}
	return m
}

func installedTargets(targets []*Target) []*Target {
	var out []*Target
	for _, t := range targets {
		if t.Installed {
			out = append(out, t)
		}
	}
	return out
}
