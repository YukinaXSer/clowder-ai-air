package library

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/meow-club/clowder-ai-air/internal/procutil"
)

// PluginBundledSkill describes a skill directory provided by an active plugin.
type PluginBundledSkill struct {
	PluginID string
	Name     string
	Dir      string
}

// SyncPluginSkills reconciles plugin-owned skills in the native library with the
// currently active plugins. User-owned skills (PluginID == "") are never overwritten,
// unchanged plugin skills are a fast no-op, and skills from disabled or uninstalled
// plugins are removed and withdrawn from all synced agents.
func (m *Manager) SyncPluginSkills(desired []PluginBundledSkill) (SyncResult, error) {
	desiredByName := indexValidPluginSkills(desired)

	m.mu.Lock()
	defer m.mu.Unlock()

	lib, isFresh, err := m.loadLocked()
	if err != nil {
		return SyncResult{}, err
	}
	changed, err := m.reconcilePluginSkillsLocked(lib, desiredByName)
	if err != nil {
		return SyncResult{}, err
	}
	if !changed {
		return SyncResult{}, nil
	}
	if err := m.materializeFreshBuiltinsLocked(lib, isFresh); err != nil {
		return SyncResult{}, err
	}
	res := m.syncLocked(lib, m.targets())
	if err := m.saveLocked(lib); err != nil {
		return res, err
	}
	return res, nil
}

func indexValidPluginSkills(desired []PluginBundledSkill) map[string]PluginBundledSkill {
	out := make(map[string]PluginBundledSkill, len(desired))
	for _, item := range desired {
		pid := strings.TrimSpace(item.PluginID)
		name := strings.TrimSpace(item.Name)
		dir := strings.TrimSpace(item.Dir)
		if pid == "" || dir == "" || validateSkillName(name) != nil {
			continue
		}
		if _, dup := out[name]; dup {
			continue
		}
		if _, _, hasMD := readSkillMeta(dir); !hasMD {
			continue
		}
		out[name] = PluginBundledSkill{PluginID: pid, Name: name, Dir: dir}
	}
	return out
}

func (m *Manager) reconcilePluginSkillsLocked(lib *Library, desiredByName map[string]PluginBundledSkill) (bool, error) {
	changed := false
	// 1. Remove skills whose owning plugin was disabled, uninstalled, or dropped the skill.
	for i := len(lib.Skills) - 1; i >= 0; i-- {
		sk := lib.Skills[i]
		if strings.TrimSpace(sk.PluginID) == "" {
			continue
		}
		want, ok := desiredByName[sk.Name]
		if ok && want.PluginID == sk.PluginID {
			continue
		}
		lib.Skills = slices.Delete(lib.Skills, i, i+1)
		for _, p := range lib.Projects {
			delete(p.Skills, sk.Name)
		}
		_ = removeAllForce(m.skillPath(sk.Name))
		changed = true
	}

	// 2. Install or update desired plugin-owned skills without touching user-owned ones.
	existingByName := make(map[string]int, len(lib.Skills))
	for i := range lib.Skills {
		existingByName[lib.Skills[i].Name] = i
	}
	names := make([]string, 0, len(desiredByName))
	for name := range desiredByName {
		names = append(names, name)
	}
	sort.Strings(names)

	now := time.Now().UTC().Format(time.RFC3339)
	for _, name := range names {
		want := desiredByName[name]
		updated, err := m.reconcileOnePluginSkillLocked(lib, existingByName, want, now)
		if err != nil {
			return changed, err
		}
		if updated {
			changed = true
		}
	}
	return changed, nil
}

func (m *Manager) reconcileOnePluginSkillLocked(
	lib *Library,
	existingByName map[string]int,
	want PluginBundledSkill,
	now string,
) (bool, error) {
	dst := m.skillPath(want.Name)
	_, desc, _ := readSkillMeta(want.Dir)

	if idx, exists := existingByName[want.Name]; exists {
		sk := &lib.Skills[idx]
		if strings.TrimSpace(sk.PluginID) != want.PluginID {
			// Owned by the user or another plugin: never overwrite.
			return false, nil
		}
		same, err := skillDirsMatch(want.Dir, dst)
		if err != nil {
			return false, err
		}
		if same && sk.Description == desc {
			return false, nil
		}
		if err := m.replaceSkillDirAtomic(want.Dir, dst, want.Name); err != nil {
			return false, err
		}
		sk.Description = desc
		sk.Source = "plugin:" + want.PluginID
		sk.UpdatedAt = now
		return true, nil
	}

	if _, err := os.Lstat(dst); err == nil {
		// Unmanaged folder already exists on disk in library/skills; leave it untouched.
		return false, nil
	}
	if err := m.replaceSkillDirAtomic(want.Dir, dst, want.Name); err != nil {
		return false, err
	}
	lib.Skills = append(lib.Skills, Skill{
		Name:        want.Name,
		Description: desc,
		Agents:      []string{},
		AllAgents:   true,
		PluginID:    want.PluginID,
		Source:      "plugin:" + want.PluginID,
		UpdatedAt:   now,
	})
	existingByName[want.Name] = len(lib.Skills) - 1
	return true, nil
}

func (m *Manager) replaceSkillDirAtomic(srcDir, dstDir, name string) error {
	if err := os.MkdirAll(m.skillsRoot(), 0o755); err != nil {
		return err
	}
	stage := filepath.Join(m.skillsRoot(), ".clowder-stage-"+name+"-"+generateShortID())
	if err := copyDirContents(srcDir, stage); err != nil {
		_ = removeAllForce(stage)
		return fmt.Errorf("copy plugin skill %s: %w", name, err)
	}
	var oldDir string
	if _, err := os.Lstat(dstDir); err == nil {
		oldDir = filepath.Join(m.skillsRoot(), ".clowder-old-"+name+"-"+generateShortID())
		if err := procutil.RenameWithRetry(dstDir, oldDir); err != nil {
			_ = removeAllForce(stage)
			return err
		}
	}
	if err := procutil.RenameWithRetry(stage, dstDir); err != nil {
		if oldDir != "" {
			_ = procutil.RenameWithRetry(oldDir, dstDir)
		}
		_ = removeAllForce(stage)
		return err
	}
	if oldDir != "" {
		_ = removeAllForce(oldDir)
	}
	return nil
}

func skillDirsMatch(dirA, dirB string) (bool, error) {
	if fi, err := os.Stat(dirB); err != nil || !fi.IsDir() {
		return false, nil
	}
	hashA, err := skillDirFingerprint(dirA)
	if err != nil {
		return false, err
	}
	hashB, err := skillDirFingerprint(dirB)
	if err != nil {
		return false, nil
	}
	return hashA == hashB, nil
}

func skillDirFingerprint(root string) (string, error) {
	var files []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != root && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Name() == skillCopyMarker || d.Name() == legacyMagpieCopyMark {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		files = append(files, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return "", err
	}
	sort.Strings(files)
	h := sha256.New()
	for _, rel := range files {
		h.Write([]byte(rel))
		h.Write([]byte{0})
		f, err := os.Open(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			return "", err
		}
		_, copyErr := io.Copy(h, f)
		f.Close()
		if copyErr != nil {
			return "", copyErr
		}
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
