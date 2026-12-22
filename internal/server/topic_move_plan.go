package server

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/google/uuid"
	"github.com/meow-club/clowder-ai-air/internal/procutil"
	"github.com/meow-club/clowder-ai-air/internal/store"
)

type moveEntry struct {
	From string `json:"from"`
	To   string `json:"to"`
	Kind string `json:"kind"`
	Size int64  `json:"size"`
	info os.FileInfo
}

type moveDir struct {
	from, to string
	info     os.FileInfo
}

type topicMovePlan struct {
	Token    string      `json:"token"`
	Dir      string      `json:"dir"`
	Files    []moveEntry `json:"files"`
	Extras   []string    `json:"extras"`
	created  time.Time
	topic    store.Topic
	project  store.Project
	target   os.FileInfo
	home     store.TopicFileHome
	versions []store.TopicMoveVersion
	paths    map[string]string
	sources  map[string]string
	names    map[string]bool
	dirs     []moveDir
}

func (s *Server) planTopicMove(ctx context.Context, id, projectID string, extras []string) (*topicMovePlan, error) {
	tp, err := s.store.GetTopic(ctx, id)
	if err != nil {
		return nil, err
	}
	if tp.Status == store.TopicWorking || len(s.engine.ActiveAgents(id)) != 0 {
		return nil, errors.New("话题正在运行，结束后才能迁移")
	}
	projects, err := s.store.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(projects, func(p store.Project) bool { return p.ID == projectID })
	if i < 0 {
		return nil, store.ErrNotFound
	}
	if len(tp.Projects) > 0 && tp.Projects[0].ID == projectID {
		return nil, errors.New("请选择其他项目")
	}
	p := &topicMovePlan{Token: uuid.NewString(), created: time.Now(), topic: tp, project: projects[i],
		Files: []moveEntry{}, Extras: extras, paths: map[string]string{}, sources: map[string]string{}, names: map[string]bool{}}
	p.Dir, p.target, err = moveDestination(tp, p.project.Path)
	if err != nil {
		return nil, err
	}
	p.home, err = s.store.TopicFileHome(ctx, id)
	if err != nil {
		return nil, err
	}
	if err = s.addTopicDirs(ctx, p); err != nil {
		return nil, err
	}
	for _, src := range extras {
		if err = s.addPickedPath(ctx, p, src, projects); err != nil {
			return nil, err
		}
	}
	p.versions, err = s.store.TopicMoveVersions(ctx, id)
	if err != nil {
		return nil, err
	}
	if len(p.versions) > 0 {
		if err = s.addDeliverables(ctx, p); err != nil {
			return nil, err
		}
	}
	if len(p.Files) == 0 && len(extras) != 0 {
		return nil, errors.New("所选目录中没有可迁移的文件")
	}
	if len(p.Files) == 0 && p.home.Dir == "" {
		p.Dir = ""
	}
	return p, nil
}

func moveDestination(tp store.Topic, root string) (string, os.FileInfo, error) {
	if !filepath.IsAbs(root) {
		return "", nil, errors.New("项目需要绝对路径")
	}
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", nil, err
	}
	info, err := os.Stat(root)
	if err != nil || !info.IsDir() {
		return "", nil, errors.New("项目目录不可用")
	}
	title := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '-'
		}
		return r
	}, tp.Title)
	r := []rune(title)
	title = strings.Trim(string(r[:min(42, len(r))]), ". ")
	if title == "" {
		title = "Topic"
	}
	if err := validateWorkDownloadFileName(tp.ID); err != nil {
		return "", nil, err
	}
	base := title + "-" + tp.ID[:min(8, len(tp.ID))]
	for n := 0; n < maxWorkDownloadFiles; n++ {
		name := base
		if n > 0 {
			name = fmt.Sprintf("%s (%d)", base, n)
		}
		dest := filepath.Join(root, name)
		if _, err := os.Lstat(dest); errors.Is(err, os.ErrNotExist) {
			return dest, info, nil
		} else if err != nil {
			return "", nil, err
		}
	}
	return "", nil, errors.New("目标目录重名过多")
}

func (s *Server) addTopicDirs(ctx context.Context, p *topicMovePlan) error {
	if p.home.Dir != "" {
		return p.addTree(ctx, p.home.Dir, "", "managed")
	}
	attachments, err := s.engine.TopicAttachmentsDir(p.topic.ID)
	if err != nil {
		return err
	}
	visuals, err := s.engine.TopicVisualDir(p.topic.ID)
	if err != nil {
		return err
	}
	for _, d := range []struct{ dir, name string }{{attachments, "attachments"}, {visuals, "visuals"}} {
		if _, err := os.Lstat(d.dir); errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err := p.addTree(ctx, d.dir, d.name, "managed"); err != nil {
			return err
		}
	}
	return nil
}

// Extra sources only come from the host's native chooser. Never interpret
// message text, shell commands or paths supplied by the browser as a move list.
func (s *Server) addPickedPath(ctx context.Context, p *topicMovePlan, src string, projects []store.Project) error {
	if !filepath.IsAbs(src) || procutil.IsLink(src) {
		return os.ErrPermission
	}
	src, err := filepath.EvalSymlinks(src)
	if err != nil {
		return err
	}
	home, _ := os.UserHomeDir()
	if procutil.HasPathPrefix(home, src) || procutil.HasPathPrefix(s.engine.DataPath(), src) ||
		procutil.HasPathPrefix(src, filepath.Dir(s.engine.DataPath())) ||
		procutil.HasPathPrefix(src, s.engine.DataPath()+".works") || procutil.HasPathPrefix(src, s.engine.DataPath()+".attachments") ||
		procutil.HasPathPrefix(src, s.engine.DataPath()+".visuals") || procutil.HasPathPrefix(src, p.project.Path) {
		return errors.New("请只选择话题专属的文件或子目录")
	}
	for _, project := range projects {
		if procutil.HasPathPrefix(project.Path, src) {
			return errors.New("不能移动整个已登记项目")
		}
	}
	return p.addTree(ctx, src, filepath.Join("files", filepath.Base(src)), "extra")
}

func (p *topicMovePlan) addTree(ctx context.Context, src, prefix, kind string) error {
	if procutil.HasPathPrefix(p.Dir, src) {
		return errors.New("目标不能位于待移动目录内")
	}
	return filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if err = ctx.Err(); err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if procutil.IsLinkInfo(info) || strings.EqualFold(d.Name(), ".git") {
			return fmt.Errorf("不能迁移链接或 Git 元数据：%s", path)
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if info.IsDir() {
			if len(p.dirs) >= maxWorkDownloadFiles {
				return errors.New("子目录太多，请缩小选择范围")
			}
			p.dirs = append(p.dirs, moveDir{path, filepath.Join(prefix, rel), info})
			return nil
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("不能迁移特殊文件：%s", path)
		}
		_, err = p.add(path, filepath.Join(prefix, rel), kind, info)
		return err
	})
}

func (p *topicMovePlan) add(src, rel, kind string, info os.FileInfo) (string, error) {
	key := procutil.PathKey(src)
	if prev := p.sources[key]; prev != "" {
		return prev, nil
	}
	if !filepath.IsLocal(rel) || rel == "." {
		return "", os.ErrPermission
	}
	if len(p.Files) >= maxWorkDownloadFiles {
		return "", errors.New("文件太多，请缩小选择范围")
	}
	for n := 0; ; n++ {
		to := filepath.Join(filepath.Dir(rel), workDownloadFileName(filepath.Base(rel), n))
		name := strings.ToLower(to)
		if p.names[name] {
			continue
		}
		p.names[name] = true
		p.sources[key] = to
		p.Files = append(p.Files, moveEntry{From: src, To: to, Kind: kind, Size: info.Size(), info: info})
		return to, nil
	}
}

func (s *Server) addDeliverables(ctx context.Context, p *topicMovePlan) error {
	root, err := s.engineWorksRoot()
	if err != nil {
		return err
	}
	for _, v := range p.versions {
		if err = ctx.Err(); err != nil {
			return err
		}
		rel, err := p.addVersion(root, v)
		if err != nil {
			return err
		}
		p.paths[v.ID] = filepath.Join(p.Dir, rel)
	}
	return nil
}

func (p *topicMovePlan) addVersion(root string, v store.TopicMoveVersion) (string, error) {
	if err := validateWorkDownloadFileName(v.FileName); err != nil {
		return "", err
	}
	if err := validateWorkDownloadFileName(v.WorkID); err != nil {
		return "", err
	}
	src := filepath.Clean(v.SourcePath)
	// Carry project-local edits on subsequent moves. The library's immutable
	// versions continue to be served exclusively from the original store.
	if prev := p.sources[procutil.PathKey(src)]; prev != "" && procutil.HasPathPrefix(src, p.home.Dir) {
		return prev, nil
	}
	snapshot := filepath.Join(root, v.WorkID, fmt.Sprintf("v%d", v.Version), v.FileName)
	if !procutil.SamePath(snapshot, filepath.Join(root, filepath.FromSlash(v.StorageRelPath))) {
		return "", os.ErrPermission
	}
	snapshot, err := resolveWithinRoot(snapshot, root)
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(snapshot)
	if err != nil || !info.Mode().IsRegular() {
		return "", fmt.Errorf("无法读取交付件：%s", v.FileName)
	}
	rel := filepath.Join("works", v.WorkID, fmt.Sprintf("v%d", v.Version), v.FileName)
	if p.matchesOriginal(src, root, v, snapshot, info) {
		if prev := p.sources[procutil.PathKey(src)]; prev != "" {
			return prev, nil
		}
		sourceInfo, err := os.Lstat(src)
		if err != nil {
			return "", err
		}
		name := v.FileName
		if len(p.topic.Projects) > 0 {
			if subpath, err := filepath.Rel(p.topic.Projects[0].Path, src); err == nil && filepath.IsLocal(subpath) {
				name = subpath
			}
		}
		return p.add(src, filepath.Join("files", name), "original", sourceInfo)
	}
	return p.add(snapshot, rel, "snapshot", info)
}

// sourcePath is publisher-supplied metadata, never sufficient by itself to
// remove a file. Require a matching plain file and an explicit user choice.
func (p *topicMovePlan) matchesOriginal(src, root string, v store.TopicMoveVersion, snapshot string, info os.FileInfo) bool {
	if v.Shared || !filepath.IsAbs(src) || filepath.Base(src) != v.FileName ||
		procutil.HasPathPrefix(src, root) || procutil.HasPathPrefix(src, p.project.Path) ||
		strings.Contains(filepath.ToSlash(src), "/.") {
		return false
	}
	if len(p.topic.Projects) > 0 {
		if !procutil.HasPathPrefix(src, p.topic.Projects[0].Path) {
			return false
		}
	} else {
		home, _ := os.UserHomeDir()
		if !procutil.HasPathPrefix(src, home) && !procutil.HasPathPrefix(src, os.TempDir()) {
			return false
		}
	}
	parent := filepath.Dir(src)
	resolved, err := filepath.EvalSymlinks(parent)
	if err != nil || !procutil.SamePath(resolved, parent) {
		return false
	}
	fi, err := os.Lstat(src)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() != info.Size() || os.SameFile(fi, info) {
		return false
	}
	return sameMoveContent(src, snapshot)
}

func sameMoveContent(a, b string) bool {
	digest := func(path string) ([]byte, error) {
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		h := sha256.New()
		_, err = io.Copy(h, f)
		return h.Sum(nil), err
	}
	first, err := digest(a)
	if err != nil {
		return false
	}
	second, err := digest(b)
	return err == nil && slices.Equal(first, second)
}
