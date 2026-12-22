package engine

import (
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/meow-club/clowder-ai-air/internal/procutil"
	"github.com/meow-club/clowder-ai-air/internal/store"
)

// Moved data belongs to the user. CleanupTopicDirs deliberately uses only the
// original, instance-private paths, even when a project is unregistered.
func (e *Engine) topicDataDir(id, subdir, fallback string) (string, error) {
	home, err := e.store.TopicFilesDir(context.Background(), id)
	if err != nil || home == "" {
		return fallback, err
	}
	dir := filepath.Join(home, subdir)
	for _, path := range []string{home, dir} {
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) && path == dir {
			continue
		}
		if err != nil {
			return "", err
		}
		if !info.IsDir() || procutil.IsLinkInfo(info) {
			return "", os.ErrPermission
		}
	}
	return dir, nil
}

// Serialize the short cutover with queue dispatch. File copies happen beforehand.
func (e *Engine) CommitTopicMove(ctx context.Context, before store.Topic, project store.Project, versions []store.TopicMoveVersion, paths map[string]string, home store.TopicFileHome) (store.Topic, error) {
	mu := e.topicDrainLock(before.ID)
	mu.Lock()
	defer mu.Unlock()
	if len(e.ActiveAgents(before.ID)) != 0 {
		return store.Topic{}, store.ErrMoveChanged
	}
	if err := e.store.CommitTopicMove(ctx, before, project, versions, paths, home); err != nil {
		return store.Topic{}, err
	}
	// After commit it is no longer safe to roll back the copied files, even if
	// the browser disconnected or the topic has since been deleted.
	updated, err := e.store.GetTopic(context.WithoutCancel(ctx), before.ID)
	if err != nil {
		updated = before
		updated.GroupName = ""
		updated.Projects = []store.Project{project}
		for i, p := range before.Projects {
			if i > 0 && p.ID != project.ID {
				updated.Projects = append(updated.Projects, p)
			}
		}
	}
	e.publishTopicUpdated(updated)
	return updated, nil
}
