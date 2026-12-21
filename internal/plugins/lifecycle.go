package plugins

import (
	"context"
	"fmt"
	"log"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/meow-club/clowder-ai-air/internal/procutil"
)

const (
	lifecycleActionInstall   = "install"
	lifecycleActionUpdate    = "update"
	lifecycleActionUninstall = "uninstall"
)

var validBundledSkillNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// BundledSkill describes a skill folder bundled inside an active plugin directory.
type BundledSkill struct {
	PluginID string
	Name     string
	Dir      string
}

type installedPluginCommit struct {
	ID          string
	Manifest    Manifest
	Existed     bool
	PrevEntry   RegistryEntry
	PrevVersion string
}

func hasLifecycleHook(h *HookSpec) bool {
	if h == nil {
		return false
	}
	return h.SupportsAction(lifecycleActionInstall) ||
		h.SupportsAction(lifecycleActionUpdate) ||
		h.SupportsAction(lifecycleActionUninstall)
}

func lifecycleCapabilities(mf Manifest) []string {
	var caps []string
	if len(mf.Skills) > 0 {
		caps = append(caps, "技能包")
	}
	if hasLifecycleHook(mf.Hook) {
		caps = append(caps, "工具生命周期")
	}
	return caps
}

func validateBundledSkillPaths(pluginID string, rels []string) ([]string, error) {
	if len(rels) == 0 {
		return nil, nil
	}
	seenPaths := map[string]bool{}
	seenNames := map[string]bool{}
	out := make([]string, 0, len(rels))
	for i, raw := range rels {
		cleaned, name, err := sanitizeBundledSkillRelPath(raw)
		if err != nil {
			return nil, fmt.Errorf("插件 %q 的 skills[%d] 无效: %w", pluginID, i, err)
		}
		if seenPaths[cleaned] || seenNames[name] {
			return nil, fmt.Errorf("插件 %q 声明了重复的技能 %q", pluginID, name)
		}
		seenPaths[cleaned] = true
		seenNames[name] = true
		out = append(out, cleaned)
	}
	return out, nil
}

func sanitizeBundledSkillRelPath(raw string) (cleaned, name string, err error) {
	s := strings.TrimSpace(strings.ReplaceAll(raw, `\`, "/"))
	if s == "" {
		return "", "", fmt.Errorf("技能路径不能为空")
	}
	if strings.HasPrefix(s, "/") || strings.Contains(s, ":") {
		return "", "", fmt.Errorf("技能路径必须为相对路径")
	}
	cleaned = path.Clean(s)
	if cleaned == "." || cleaned == "" || strings.HasPrefix(cleaned, "..") {
		return "", "", fmt.Errorf("技能路径越界")
	}
	if !validViewPath(cleaned) {
		return "", "", fmt.Errorf("技能路径包含非法字符")
	}
	name = path.Base(cleaned)
	if !validBundledSkillNameRe.MatchString(name) {
		return "", "", fmt.Errorf("技能目录名 %q 不合法", name)
	}
	return cleaned, name, nil
}

func resolveBundledSkills(pluginID, pluginDir string, rels []string) []BundledSkill {
	if len(rels) == 0 || strings.TrimSpace(pluginDir) == "" {
		return nil
	}
	absRoot, err := filepath.Abs(pluginDir)
	if err != nil {
		return nil
	}
	realRoot, err := filepath.EvalSymlinks(absRoot)
	if err != nil {
		realRoot = absRoot
	}
	out := make([]BundledSkill, 0, len(rels))
	for _, rel := range rels {
		cleaned, name, err := sanitizeBundledSkillRelPath(rel)
		if err != nil {
			continue
		}
		target := filepath.Join(absRoot, filepath.FromSlash(cleaned))
		absTarget, err := filepath.Abs(target)
		if err != nil || !procutil.HasPathPrefix(absTarget, absRoot) {
			continue
		}
		st, err := os.Stat(absTarget)
		if err != nil || !st.IsDir() {
			continue
		}
		realTarget, err := filepath.EvalSymlinks(absTarget)
		if err != nil || !procutil.HasPathPrefix(realTarget, realRoot) {
			continue
		}
		if fi, err := os.Stat(filepath.Join(realTarget, "SKILL.md")); err != nil || fi.IsDir() {
			continue
		}
		out = append(out, BundledSkill{
			PluginID: pluginID,
			Name:     name,
			Dir:      realTarget,
		})
	}
	return out
}

// SetSkillSyncer registers a host-level callback that mirrors bundled plugin skills
// into the native library on every plugin reload.
func (m *Manager) SetSkillSyncer(fn func([]BundledSkill)) {
	m.mu.Lock()
	m.skillSyncer = fn
	skills := m.activeBundledSkillsLocked()
	hasLoaded := len(m.order) > 0
	m.mu.Unlock()
	if fn != nil && hasLoaded {
		fn(skills)
	}
}

// ActiveBundledSkills returns all valid skill folders bundled by enabled, healthy plugins.
func (m *Manager) ActiveBundledSkills() []BundledSkill {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.activeBundledSkillsLocked()
}

func (m *Manager) activeBundledSkillsLocked() []BundledSkill {
	var out []BundledSkill
	for _, id := range m.order {
		lp := m.loaded[id]
		if lp == nil || lp.Err != "" || !lp.Enabled || len(lp.Manifest.Skills) == 0 {
			continue
		}
		out = append(out, resolveBundledSkills(lp.ID, lp.Dir, lp.Manifest.Skills)...)
	}
	return out
}

func invokeLifecycleHook(ctx context.Context, pluginDir, pluginID string, spec *HookSpec, action string, payload map[string]any) error {
	if !spec.SupportsAction(action) {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	_, err := invokeHook(ctx, pluginDir, pluginID, spec, HookRequest{
		Action:  action,
		Payload: payload,
	})
	return err
}

func (m *Manager) runInstallLifecycleHooks(ctx context.Context, commits []installedPluginCommit) error {
	for _, item := range commits {
		action := lifecycleActionInstall
		if item.Existed && item.Manifest.Hook.SupportsAction(lifecycleActionUpdate) {
			action = lifecycleActionUpdate
		}
		if !item.Manifest.Hook.SupportsAction(action) {
			continue
		}
		pluginDir := filepath.Join(m.dir, item.ID)
		payload := map[string]any{
			"version":         item.Manifest.Version,
			"previousVersion": item.PrevVersion,
			"reinstall":       item.Existed,
		}
		if err := invokeLifecycleHook(ctx, pluginDir, item.ID, item.Manifest.Hook, action, payload); err != nil {
			if !item.Existed {
				m.rollbackFailedInstall(item.ID)
			}
			return fmt.Errorf("插件 %q 执行 %s 钩子失败: %w", item.ID, action, err)
		}
	}
	return nil
}

func (m *Manager) rollbackFailedInstall(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	_ = procutil.RemoveAll(filepath.Join(m.dir, id))
	reg := m.readRegistryLocked()
	delete(reg.Plugins, id)
	_ = m.writeRegistryLocked(reg)
}

func (m *Manager) runUpdateLifecycleHook(ctx context.Context, id string, mf Manifest, prevVersion string) error {
	action := lifecycleActionUpdate
	if !mf.Hook.SupportsAction(action) {
		action = lifecycleActionInstall
	}
	if !mf.Hook.SupportsAction(action) {
		return nil
	}
	pluginDir := filepath.Join(m.dir, id)
	return invokeLifecycleHook(ctx, pluginDir, id, mf.Hook, action, map[string]any{
		"version":         mf.Version,
		"previousVersion": prevVersion,
		"reinstall":       true,
	})
}

// RemoveContext uninstalls a plugin directory and registry entry (running its optional
// `uninstall` lifecycle hook before deleting files), then reloads registries and skills.
func (m *Manager) RemoveContext(ctx context.Context, id string) error {
	id = strings.ToLower(strings.TrimSpace(id))
	if !validPluginIDRe.MatchString(id) {
		return fmt.Errorf("无效的插件 id %q", id)
	}
	m.mu.RLock()
	lp, loaded := m.loaded[id]
	dirPath := filepath.Join(m.dir, id)
	_, statErr := os.Stat(dirPath)
	m.mu.RUnlock()

	if loaded && lp != nil && lp.Bundled && statErr != nil {
		return fmt.Errorf("预装插件 %q 不支持直接卸载，可在插件列表中停用", id)
	}
	if !loaded && statErr != nil {
		return fmt.Errorf("未找到插件 %q", id)
	}

	var hookSpec *HookSpec
	var version string
	if loaded && lp != nil && lp.Err == "" {
		hookSpec = lp.Manifest.Hook
		version = lp.Manifest.Version
	} else if statErr == nil {
		if mf, err := ParseManifest(dirPath); err == nil {
			hookSpec = mf.Hook
			version = mf.Version
		}
	}
	if hookSpec.SupportsAction(lifecycleActionUninstall) {
		uctx := ctx
		var cancel context.CancelFunc
		if uctx == nil {
			uctx, cancel = context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
		}
		if err := invokeLifecycleHook(uctx, dirPath, id, hookSpec, lifecycleActionUninstall, map[string]any{
			"version": version,
		}); err != nil {
			log.Printf("warn: plugin %q uninstall hook failed (continuing removal): %v", id, err)
		}
	}

	m.mu.Lock()
	if err := procutil.RemoveAll(dirPath); err != nil {
		m.mu.Unlock()
		return err
	}
	reg := m.readRegistryLocked()
	delete(reg.Plugins, id)
	if err := m.writeRegistryLocked(reg); err != nil {
		m.mu.Unlock()
		return err
	}
	m.mu.Unlock()

	m.Reload()
	return nil
}
