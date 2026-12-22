package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"time"

	"github.com/meow-club/clowder-ai-air/internal/procutil"
)

// Only topics explicitly moved with files have a home. Keep it independent of
// later changes to project registration, which never move or delete files.
type TopicFileHome struct {
	Dir     string            `json:"dir"`
	Aliases map[string]string `json:"aliases,omitempty"` // previous path -> relative to Dir
}

const fileHomePrefix = "topic_file_home/"

func (s *Store) TopicFileHome(ctx context.Context, id string) (TopicFileHome, error) {
	raw, err := s.GetSetting(ctx, fileHomePrefix+id)
	var home TopicFileHome
	if err == nil && raw != "" {
		err = json.Unmarshal([]byte(raw), &home)
	}
	return home, err
}

func (s *Store) TopicFilesDir(ctx context.Context, id string) (string, error) {
	var dir string
	err := s.db.QueryRowContext(ctx, `SELECT json_extract(value,'$.dir') FROM settings WHERE key=?`, fileHomePrefix+id).Scan(&dir)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return dir, err
}

type TopicMoveVersion struct {
	ID, WorkID, FileName, SourcePath, StorageRelPath string
	Version                                          int
	Shared                                           bool
}

type moveQuery interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

// A slug may have been reused by another topic. The message owning each
// version takes precedence over the current gallery entry (silent publishes).
func (s *Store) TopicMoveVersions(ctx context.Context, id string) ([]TopicMoveVersion, error) {
	return topicMoveVersions(ctx, s.db, id)
}

func topicMoveVersions(ctx context.Context, q moveQuery, id string) ([]TopicMoveVersion, error) {
	rows, err := q.QueryContext(ctx, `WITH owners AS (
		SELECT v.id,v.work_id,v.file_name,v.source_path,v.storage_rel_path,v.version,
		       COALESCE(m.topic_id,w.topic_id) AS owner
		FROM work_versions v JOIN works w ON w.id=v.work_id
		LEFT JOIN messages m ON m.id=v.message_id
	)
	SELECT id,work_id,file_name,source_path,storage_rel_path,version,
	       source_path<>'' AND source_path COLLATE NOCASE IN (SELECT source_path FROM owners WHERE owner<>?)
	FROM owners WHERE owner=? ORDER BY work_id,version DESC`, id, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []TopicMoveVersion
	for rows.Next() {
		var v TopicMoveVersion
		if err := rows.Scan(&v.ID, &v.WorkID, &v.FileName, &v.SourcePath, &v.StorageRelPath, &v.Version, &v.Shared); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

var ErrMoveChanged = errors.New("话题或文件已变化，请重新预览")

// CommitTopicMove runs after copying to a fresh directory. A nil error means
// the caller can retire originals. Never return a post-commit read error here.
func (s *Store) CommitTopicMove(ctx context.Context, before Topic, dest Project, versions []TopicMoveVersion, paths map[string]string, home TopicFileHome) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var status TopicStatus
	var updated string
	if err := tx.QueryRowContext(ctx, `SELECT status,updated_at FROM topics WHERE id=?`, before.ID).Scan(&status, &updated); err != nil {
		return err
	}
	ts, err := time.Parse(time.RFC3339Nano, updated)
	if err != nil || !ts.Equal(before.UpdatedAt) || status == TopicWorking {
		return ErrMoveChanged
	}
	var current Project
	if err = tx.QueryRowContext(ctx, `SELECT name,path FROM projects WHERE id=?`, dest.ID).Scan(&current.Name, &current.Path); err != nil || current.Path != dest.Path || current.Name != dest.Name {
		return ErrMoveChanged
	}
	prev, err := listTopicProjects(ctx, tx, before.ID)
	if err != nil {
		return err
	}
	if !slices.EqualFunc(prev, before.Projects, func(a, b Project) bool { return a.ID == b.ID }) {
		return ErrMoveChanged
	}
	nowVersions, err := topicMoveVersions(ctx, tx, before.ID)
	if err != nil {
		return err
	}
	if !slices.Equal(nowVersions, versions) {
		return ErrMoveChanged
	}
	ids := []string{dest.ID}
	for i, p := range prev {
		if i > 0 && p.ID != dest.ID {
			ids = append(ids, p.ID)
		}
	}
	now := formatSortableTimestamp(time.Now())
	if err = replaceTopicProjects(ctx, tx, before.ID, ids, now); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE works SET project_name=? WHERE topic_id=?`, dest.Name, before.ID); err != nil {
		return err
	}
	if len(paths) > 0 {
		data, err := json.Marshal(paths)
		if err != nil {
			return err
		}
		if _, err = tx.ExecContext(ctx, `UPDATE work_versions AS v SET source_path=changes.value
			FROM json_each(?) AS changes WHERE v.id=changes.key`, string(data)); err != nil {
			return err
		}
	}
	if home.Dir != "" {
		if err = saveTopicHome(ctx, tx, before.ID, home, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func saveTopicHome(ctx context.Context, tx *sql.Tx, id string, home TopicFileHome, now string) error {
	data, err := json.Marshal(home)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO settings(key,value,updated_at) VALUES(?,?,?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value, updated_at=excluded.updated_at`, fileHomePrefix+id, string(data), now); err != nil {
		return err
	}
	// Preserve attachment IDs, URLs and unrelated metadata, including pending messages.
	for _, table := range []string{"messages", "queue_entries"} {
		if err = moveAttachmentPaths(ctx, tx, table, id, home); err != nil {
			return err
		}
	}
	return nil
}

func moveAttachmentPaths(ctx context.Context, tx *sql.Tx, table, id string, home TopicFileHome) error {
	rows, err := tx.QueryContext(ctx, `SELECT id,attachments_json FROM `+table+` WHERE topic_id=? AND attachments_json NOT IN ('','[]','null')`, id)
	if err != nil {
		return err
	}
	defer rows.Close()
	changes := map[string]json.RawMessage{}
	for rows.Next() {
		var key, raw string
		if err = rows.Scan(&key, &raw); err != nil {
			return err
		}
		var atts []Attachment
		if err = json.Unmarshal([]byte(raw), &atts); err != nil {
			return err
		}
		changed := false
		for i, a := range atts {
			if rel, ok := home.Aliases[procutil.PathKey(a.Path)]; ok {
				atts[i].Path = filepath.Join(home.Dir, rel)
				changed = true
			}
		}
		if changed {
			changes[key], err = json.Marshal(atts)
			if err != nil {
				return err
			}
		}
	}
	if err = rows.Err(); err != nil || len(changes) == 0 {
		return err
	}
	data, err := json.Marshal(changes)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE `+table+` AS t SET attachments_json=c.value FROM json_each(?) AS c WHERE t.id=c.key AND t.topic_id=?`, string(data), id)
	return err
}
