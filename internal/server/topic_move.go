package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/meow-club/clowder-ai-air/internal/engine"
	"github.com/meow-club/clowder-ai-air/internal/procutil"
	"github.com/meow-club/clowder-ai-air/internal/store"
)

// Keep only recent previews in process. A token binds the selection to the
// exact topic, target, paths and file identities displayed before confirmation.
type movePreviews struct {
	attachmentMu sync.RWMutex
	mu           sync.Mutex
	plans        map[string]*topicMovePlan
}

func (m *movePreviews) put(p *topicMovePlan) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.plans == nil {
		m.plans = make(map[string]*topicMovePlan)
	}
	for k, other := range m.plans {
		if time.Since(other.created) > 15*time.Minute || other.topic.ID == p.topic.ID {
			delete(m.plans, k)
		}
	}
	m.plans[p.Token] = p
}

func (m *movePreviews) get(token, id, projectID string, consume bool) (*topicMovePlan, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.plans[token]
	if p == nil || p.topic.ID != id || p.project.ID != projectID || time.Since(p.created) > 15*time.Minute {
		return nil, store.ErrMoveChanged
	}
	if consume {
		delete(m.plans, token)
	}
	return p, nil
}

type topicMoveRequest struct {
	ProjectID     string `json:"projectId"`
	Token         string `json:"token"`
	Pick          string `json:"pick"`
	Confirm       bool   `json:"confirm"`
	MoveOriginals bool   `json:"moveOriginals"`
}

func (s *Server) handleTopicMove(w http.ResponseWriter, r *http.Request) {
	if !localStorageRequest(r) {
		writeErr(w, http.StatusForbidden, os.ErrPermission)
		return
	}
	var req topicMoveRequest
	if err := decodeJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	id := r.PathValue("id")
	var prev *topicMovePlan
	var err error
	if req.Token != "" || req.Confirm || req.Pick != "" {
		prev, err = s.topicMoves.get(req.Token, id, req.ProjectID, req.Confirm)
		if err != nil {
			writeErr(w, http.StatusConflict, err)
			return
		}
	}
	if req.Confirm {
		res, err := s.applyTopicMove(r.Context(), prev, req.MoveOriginals)
		if err != nil {
			writeErr(w, http.StatusConflict, err)
			return
		}
		writeJSON(w, http.StatusOK, res)
		return
	}
	extras := []string{}
	if req.Pick != "" {
		extras, err = s.pickMoveExtras(r.Context(), prev.Extras, req.Pick)
		if err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
	}
	p, err := s.planTopicMove(r.Context(), id, req.ProjectID, extras)
	if errors.Is(err, store.ErrNotFound) {
		writeErr(w, http.StatusNotFound, err)
		return
	}
	if err != nil {
		writeErr(w, http.StatusConflict, err)
		return
	}
	s.topicMoves.put(p)
	writeJSON(w, http.StatusOK, p)
}

func (s *Server) pickMoveExtras(ctx context.Context, prev []string, kind string) ([]string, error) {
	var paths []string
	var err error
	switch kind {
	case "folder":
		var path string
		path, err = s.pickDirFn(ctx)
		paths = []string{path}
	case "files":
		paths, err = s.pickFilesFn(ctx)
	default:
		return nil, errors.New("invalid selection")
	}
	if errors.Is(err, errLocalPickerCanceled) || errors.Is(err, errFolderPickerCanceled) {
		return prev, nil
	}
	if err != nil {
		return nil, err
	}
	next := slices.Clone(prev)
	for _, path := range paths {
		if path != "" && !slices.Contains(next, path) {
			next = append(next, path)
		}
	}
	return next, nil
}

type topicMoveResult struct {
	Topic    store.Topic `json:"topic"`
	Dir      string      `json:"dir"`
	Retained []string    `json:"retained"`
}

func (p *topicMovePlan) unchanged(next *topicMovePlan) bool {
	return p.Dir == next.Dir && os.SameFile(p.target, next.target) && p.topic.UpdatedAt.Equal(next.topic.UpdatedAt) &&
		slices.Equal(p.versions, next.versions) && slices.EqualFunc(p.Files, next.Files, func(a, b moveEntry) bool {
		return a.From == b.From && a.To == b.To && a.Kind == b.Kind && a.sameFile(b.info)
	})
}

func (a moveEntry) sameFile(info os.FileInfo) bool {
	return info != nil && info.Mode().IsRegular() && os.SameFile(info, a.info) && info.Size() == a.Size && info.ModTime().Equal(a.info.ModTime())
}

func (s *Server) applyTopicMove(ctx context.Context, p *topicMovePlan, moveOriginals bool) (topicMoveResult, error) {
	var result topicMoveResult
	next, err := s.planTopicMove(ctx, p.topic.ID, p.project.ID, p.Extras)
	if err != nil {
		return result, err
	}
	if !p.unchanged(next) {
		return result, store.ErrMoveChanged
	}
	if p.Dir != "" {
		root, err := os.OpenRoot(filepath.Dir(p.Dir))
		if err != nil {
			return result, err
		}
		defer root.Close()
		name := filepath.Base(p.Dir)
		if err = root.Mkdir(name, 0700); err != nil {
			return result, err
		}
		defer func() {
			if result.Topic.ID == "" {
				_ = root.RemoveAll(name)
			}
		}()
		if err = p.copyFiles(ctx, root, name); err != nil {
			return result, err
		}
	}
	result.Topic, err = s.commitMove(ctx, p, moveOriginals)
	if err != nil {
		return result, err
	}
	result.Dir = p.Dir
	result.Retained = p.retireSources(moveOriginals)
	if len(p.versions) > 0 {
		s.engine.Broker().Publish(engine.GlobalTopicKey, engine.SSEEvent{Type: "works_moved", Data: map[string]string{"topicId": p.topic.ID}})
	}
	return result, nil
}

// The long copy phase does not block uploads. Recheck the dedicated folders
// under the same guard as uploads so a late draft cannot be stranded.
func (s *Server) commitMove(ctx context.Context, p *topicMovePlan, originals bool) (store.Topic, error) {
	s.topicMoves.attachmentMu.Lock()
	defer s.topicMoves.attachmentMu.Unlock()
	if p.Dir != "" {
		check := &topicMovePlan{topic: p.topic, home: p.home, Dir: p.Dir, sources: map[string]string{}, names: map[string]bool{}}
		if err := s.addTopicDirs(ctx, check); err != nil {
			return store.Topic{}, err
		}
		for _, f := range check.Files {
			if p.sources[procutil.PathKey(f.From)] == "" {
				return store.Topic{}, store.ErrMoveChanged
			}
		}
		for _, f := range p.Files {
			info, err := os.Lstat(f.From)
			if err != nil || !f.sameFile(info) {
				return store.Topic{}, store.ErrMoveChanged
			}
		}
	}
	return s.engine.CommitTopicMove(ctx, p.topic, p.project, p.versions, p.paths, p.newHome(originals))
}

func (p *topicMovePlan) copyFiles(ctx context.Context, root *os.Root, name string) error {
	out, err := root.OpenRoot(name)
	if err != nil {
		return err
	}
	defer out.Close()
	for _, dir := range p.dirs {
		if err = out.MkdirAll(dir.to, 0700); err != nil {
			return err
		}
	}
	for _, entry := range p.Files {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := entry.copyTo(out); err != nil {
			return err
		}
	}
	return nil
}

func (a moveEntry) copyTo(root *os.Root) error {
	src, err := os.Open(a.From)
	if err != nil {
		return err
	}
	defer src.Close()
	info, err := src.Stat()
	if err != nil || !a.sameFile(info) {
		return store.ErrMoveChanged
	}
	if err = root.MkdirAll(filepath.Dir(a.To), 0700); err != nil {
		return err
	}
	dst, err := root.OpenFile(a.To, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600|info.Mode().Perm()&0100)
	if err != nil {
		return err
	}
	n, err := io.Copy(dst, src)
	if err == nil {
		err = dst.Sync()
	}
	if closeErr := dst.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if n != a.Size || !sameMoveContent(a.From, filepath.Join(root.Name(), a.To)) {
		return store.ErrMoveChanged
	}
	return nil
}

func (a moveEntry) shouldMove(originals bool) bool {
	return a.Kind != "snapshot" && (a.Kind != "original" || originals)
}

func (p *topicMovePlan) newHome(originals bool) store.TopicFileHome {
	home := store.TopicFileHome{Dir: p.Dir, Aliases: map[string]string{}}
	for old, rel := range p.home.Aliases {
		if to := p.sources[procutil.PathKey(filepath.Join(p.home.Dir, rel))]; to != "" {
			home.Aliases[old] = to
		}
	}
	for _, a := range p.Files {
		if !a.shouldMove(originals) {
			continue
		}
		home.Aliases[procutil.PathKey(a.From)] = a.To
		if len(p.topic.Projects) > 0 {
			if rel, err := filepath.Rel(p.topic.Projects[0].Path, a.From); err == nil && filepath.IsLocal(rel) {
				home.Aliases[procutil.PathKey(rel)] = a.To
			}
		}
	}
	return home
}

// Fail safe after commit. A concurrently edited or locked original is kept
// and reported. Only remove individual verified files and then empty folders.
func (p *topicMovePlan) retireSources(originals bool) []string {
	kept := []string{}
	for _, a := range p.Files {
		if !a.shouldMove(originals) {
			continue
		}
		info, err := os.Lstat(a.From)
		if err != nil || !a.sameFile(info) || !sameMoveContent(a.From, filepath.Join(p.Dir, a.To)) || procutil.Remove(a.From) != nil {
			kept = append(kept, a.From)
		}
	}
	if p.Dir != "" {
		for i := len(p.dirs) - 1; i >= 0; i-- {
			dir := p.dirs[i]
			if fi, err := os.Lstat(dir.from); err == nil && fi.IsDir() && os.SameFile(fi, dir.info) {
				_ = procutil.Remove(dir.from)
			}
		}
	}
	return kept
}
