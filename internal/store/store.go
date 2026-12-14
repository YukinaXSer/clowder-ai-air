package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	_ "modernc.org/sqlite"
)

var ErrNotFound = errors.New("not found")

// Store is the single owner of SQLite persistence.
type Store struct {
	db *sql.DB
}

func Open(dbPath string) (*Store, error) {
	if dbPath != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(dbPath), 0o755); err != nil {
			return nil, fmt.Errorf("mkdir db dir: %w", err)
		}
	}

	dsn := dbPath
	if dbPath != ":memory:" {
		dsn = fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)", dbPath)
	} else {
		dsn = "file::memory:?cache=shared&_pragma=foreign_keys(ON)"
	}

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	s := &Store{db: db}
	if err := s.migrate(context.Background()); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) migrate(ctx context.Context) error {
	const schema = `
CREATE TABLE IF NOT EXISTS agents (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	display_name TEXT NOT NULL,
	avatar TEXT NOT NULL DEFAULT '',
	color TEXT NOT NULL DEFAULT '#2383e2',
	adapter TEXT NOT NULL,
	model TEXT NOT NULL DEFAULT '',
	role TEXT NOT NULL DEFAULT '',
	persona TEXT NOT NULL DEFAULT '',
	aliases_json TEXT NOT NULL DEFAULT '[]',
	available INTEGER NOT NULL DEFAULT 1,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS projects (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	path TEXT NOT NULL UNIQUE,
	created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS topics (
	id TEXT PRIMARY KEY,
	title TEXT NOT NULL,
	status TEXT NOT NULL DEFAULT 'needs_reply',
	status_note TEXT NOT NULL DEFAULT '',
	lead_agent_id TEXT NOT NULL DEFAULT '',
	preferred_agent_ids_json TEXT NOT NULL DEFAULT '[]',
	pinned INTEGER NOT NULL DEFAULT 0,
	auto_hops_used INTEGER NOT NULL DEFAULT 0,
	dm_count_used INTEGER NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS topic_projects (
	topic_id TEXT NOT NULL REFERENCES topics(id) ON DELETE CASCADE,
	project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
	added_at TEXT NOT NULL,
	PRIMARY KEY (topic_id, project_id)
);

CREATE TABLE IF NOT EXISTS messages (
	id TEXT PRIMARY KEY,
	topic_id TEXT NOT NULL REFERENCES topics(id) ON DELETE CASCADE,
	seq INTEGER NOT NULL,
	channel TEXT NOT NULL DEFAULT 'public',
	sender_type TEXT NOT NULL,
	sender_name TEXT NOT NULL DEFAULT '',
	agent_id TEXT NOT NULL DEFAULT '',
	recipient_agent_id TEXT NOT NULL DEFAULT '',
	content TEXT NOT NULL DEFAULT '',
	thinking TEXT NOT NULL DEFAULT '',
	tool_events_json TEXT NOT NULL DEFAULT '[]',
	action_json TEXT NOT NULL DEFAULT '',
	decision_json TEXT NOT NULL DEFAULT '',
	routing_note TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL,
	trigger_message_id TEXT NOT NULL DEFAULT '',
	hop_depth INTEGER NOT NULL DEFAULT 0,
	usage_json TEXT NOT NULL DEFAULT '',
	error_text TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	UNIQUE(topic_id, seq)
);

CREATE INDEX IF NOT EXISTS idx_messages_topic_seq ON messages(topic_id, seq);

CREATE TABLE IF NOT EXISTS agent_sessions (
	topic_id TEXT NOT NULL REFERENCES topics(id) ON DELETE CASCADE,
	agent_id TEXT NOT NULL,
	cli_session_id TEXT NOT NULL DEFAULT '',
	last_seen_seq INTEGER NOT NULL DEFAULT 0,
	updated_at TEXT NOT NULL,
	PRIMARY KEY (topic_id, agent_id)
);

CREATE TABLE IF NOT EXISTS checklist_items (
	id TEXT PRIMARY KEY,
	topic_id TEXT NOT NULL REFERENCES topics(id) ON DELETE CASCADE,
	text TEXT NOT NULL,
	done INTEGER NOT NULL DEFAULT 0,
	owner_id TEXT NOT NULL DEFAULT '',
	sort_order INTEGER NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_checklist_topic ON checklist_items(topic_id, sort_order);

CREATE TABLE IF NOT EXISTS memories (
	scope TEXT NOT NULL,
	key TEXT NOT NULL,
	content TEXT NOT NULL,
	updated_by TEXT NOT NULL DEFAULT 'user',
	updated_at TEXT NOT NULL,
	PRIMARY KEY (scope, key)
);

CREATE TABLE IF NOT EXISTS settings (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL,
	updated_at TEXT NOT NULL
);
`
	if _, err := s.db.ExecContext(ctx, schema); err != nil {
		return fmt.Errorf("migrate schema: %w", err)
	}
	// Idempotent column migrations for existing v2 SQLite files.
	_, _ = s.db.ExecContext(ctx, `ALTER TABLE topics ADD COLUMN lead_agent_id TEXT NOT NULL DEFAULT ''`)
	_, _ = s.db.ExecContext(ctx, `ALTER TABLE topics ADD COLUMN dm_count_used INTEGER NOT NULL DEFAULT 0`)
	_, _ = s.db.ExecContext(ctx, `ALTER TABLE agents ADD COLUMN avatar TEXT NOT NULL DEFAULT ''`)
	_, _ = s.db.ExecContext(ctx, `ALTER TABLE messages ADD COLUMN channel TEXT NOT NULL DEFAULT 'public'`)
	_, _ = s.db.ExecContext(ctx, `ALTER TABLE messages ADD COLUMN recipient_agent_id TEXT NOT NULL DEFAULT ''`)
	_, _ = s.db.ExecContext(ctx, `ALTER TABLE agents DROP COLUMN restrictions_json`)
	// Rename legacy "agy" harness/default agent to "antigravity".
	_, _ = s.db.ExecContext(ctx, `UPDATE agents SET adapter = 'antigravity' WHERE adapter = 'agy'`)
	_, _ = s.db.ExecContext(ctx, `
		UPDATE agents
		SET id = 'antigravity',
		    name = CASE WHEN name = 'agy' THEN 'antigravity' ELSE name END,
		    display_name = CASE WHEN UPPER(display_name) = 'AGY' THEN 'Antigravity' ELSE display_name END,
		    aliases_json = CASE WHEN aliases_json = '["agy","antigravity"]' THEN '["antigravity","agy"]' ELSE aliases_json END
		WHERE id = 'agy'
		  AND NOT EXISTS (SELECT 1 FROM agents WHERE id = 'antigravity')`)
	_, _ = s.db.ExecContext(ctx, `
		UPDATE messages
		SET agent_id = 'antigravity',
		    sender_name = CASE WHEN UPPER(sender_name) = 'AGY' THEN 'Antigravity' ELSE sender_name END
		WHERE agent_id = 'agy'
		  AND NOT EXISTS (SELECT 1 FROM agents WHERE id = 'agy')`)
	_, _ = s.db.ExecContext(ctx, `
		UPDATE messages
		SET recipient_agent_id = 'antigravity'
		WHERE recipient_agent_id = 'agy'
		  AND NOT EXISTS (SELECT 1 FROM agents WHERE id = 'agy')`)
	_, _ = s.db.ExecContext(ctx, `
		UPDATE topics
		SET lead_agent_id = 'antigravity'
		WHERE lead_agent_id = 'agy'
		  AND NOT EXISTS (SELECT 1 FROM agents WHERE id = 'agy')`)
	// Normalize legacy starter agent handles/aliases (remove baked-in model names and match DisplayName).
	for _, m := range []struct {
		id         string
		oldName    string
		newName    string
		oldAliases []string
	}{
		{"claude", "claude", "Claude", []string{`["claude","opus","sonnet"]`, `["claude"]`}},
		{"codex", "codex", "Codex", []string{`["codex","gpt"]`, `["codex"]`}},
		{"devin", "devin", "Devin", []string{`["devin"]`}},
		{"antigravity", "antigravity", "Antigravity", []string{`["antigravity","agy"]`, `["agy","antigravity"]`, `["antigravity"]`}},
		{"gemini", "gemini", "Gemini", []string{`["gemini"]`}},
		{"deepseek", "deepseek", "DeepSeek", []string{`["deepseek","ds"]`, `["deepseek"]`}},
	} {
		_, _ = s.db.ExecContext(ctx,
			`UPDATE agents SET name = ? WHERE id = ? AND name = ? AND display_name = ?`,
			m.newName, m.id, m.oldName, m.newName,
		)
		for _, oldA := range m.oldAliases {
			_, _ = s.db.ExecContext(ctx,
				`UPDATE agents SET aliases_json = '[]' WHERE id = ? AND aliases_json = ?`,
				m.id, oldA,
			)
		}
	}
	return nil
}

// MarkInterruptedStreamingMessages resets any dangling streaming messages from a previous run
// and updates any stuck `working` topics to `error` so nothing ever silently hangs.
func (s *Store) MarkInterruptedStreamingMessages(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE messages SET status = ? WHERE status = ?`,
		string(StatusInterrupted), string(StatusStreaming),
	)
	if err != nil {
		return 0, err
	}
	_, _ = s.db.ExecContext(ctx,
		`UPDATE topics SET status = ?, status_note = ? WHERE status = ?`,
		string(TopicError), "上次运行被中断，请确认是否继续", string(TopicWorking),
	)
	return res.RowsAffected()
}

// SeedDefaultAgents inserts starter agents when the agents table is empty.
func (s *Store) SeedDefaultAgents(ctx context.Context) error {
	return s.SeedAgentsForAdapters(ctx, nil)
}

// SeedAgentsForAdapters seeds starter agents only for the detected local adapters
// (falling back to all built-in templates when installedAdapters is empty).
func (s *Store) SeedAgentsForAdapters(ctx context.Context, installedAdapters []string) error {
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM agents`).Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return nil
	}

	catalog := []Agent{
		{
			ID:          "claude",
			Name:        "Claude",
			DisplayName: "Claude",
			Avatar:      "",
			Color:       "#D97757",
			Adapter:     "claude",
			Model:       "",
			Role:        "",
			Persona:     "",
			Aliases:     []string{},
			Available:   true,
		},
		{
			ID:          "codex",
			Name:        "Codex",
			DisplayName: "Codex",
			Avatar:      "",
			Color:       "#171715",
			Adapter:     "codex",
			Model:       "",
			Role:        "",
			Persona:     "",
			Aliases:     []string{},
			Available:   true,
		},
		{
			ID:          "devin",
			Name:        "Devin",
			DisplayName: "Devin",
			Avatar:      "",
			Color:       "#21C19A",
			Adapter:     "devin",
			Model:       "",
			Role:        "",
			Persona:     "",
			Aliases:     []string{},
			Available:   true,
		},
		{
			ID:          "antigravity",
			Name:        "Antigravity",
			DisplayName: "Antigravity",
			Avatar:      "",
			Color:       "#3186FF",
			Adapter:     "antigravity",
			Model:       "",
			Role:        "",
			Persona:     "",
			Aliases:     []string{},
			Available:   true,
		},
		{
			ID:          "gemini",
			Name:        "Gemini",
			DisplayName: "Gemini",
			Avatar:      "",
			Color:       "#3186FF",
			Adapter:     "gemini",
			Model:       "",
			Role:        "",
			Persona:     "",
			Aliases:     []string{},
			Available:   true,
		},
		{
			ID:          "deepseek",
			Name:        "DeepSeek",
			DisplayName: "DeepSeek",
			Avatar:      "",
			Color:       "#4D6BFE",
			Adapter:     "deepseek",
			Model:       "",
			Role:        "",
			Persona:     "",
			Aliases:     []string{},
			Available:   true,
		},
	}

	allow := map[string]bool{}
	for _, id := range installedAdapters {
		allow[id] = true
	}

	var toSeed []Agent
	if len(allow) > 0 {
		for _, a := range catalog {
			if allow[a.Adapter] {
				toSeed = append(toSeed, a)
			}
		}
	}
	if len(toSeed) == 0 {
		// Fallback starter set when no local CLI is detected (e.g. unit tests / CI).
		for _, a := range catalog {
			if a.ID == "claude" || a.ID == "codex" || a.ID == "gemini" {
				toSeed = append(toSeed, a)
			}
		}
	}

	for _, a := range toSeed {
		if _, err := s.CreateAgent(ctx, a); err != nil {
			return err
		}
	}
	return nil
}

// --- Agents ---

func (s *Store) ListAgents(ctx context.Context) ([]Agent, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, display_name, avatar, color, adapter, model, role, persona,
		       aliases_json, available, created_at, updated_at
		FROM agents ORDER BY created_at ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Agent{}
	for rows.Next() {
		a, err := scanAgent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

func (s *Store) GetAgent(ctx context.Context, id string) (Agent, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, name, display_name, avatar, color, adapter, model, role, persona,
		       aliases_json, available, created_at, updated_at
		FROM agents WHERE id = ?`, id)
	a, err := scanAgent(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Agent{}, ErrNotFound
	}
	return a, err
}

func (s *Store) CreateAgent(ctx context.Context, a Agent) (Agent, error) {
	now := time.Now().UTC()
	if strings.TrimSpace(a.ID) == "" {
		a.ID = uuid.NewString()[:8]
	}
	if strings.TrimSpace(a.Name) == "" {
		a.Name = a.ID
	}
	if strings.TrimSpace(a.DisplayName) == "" {
		a.DisplayName = a.Name
	}
	if strings.TrimSpace(a.Color) == "" {
		a.Color = "#2383e2"
	}
	if a.Aliases == nil {
		a.Aliases = []string{}
	}
	a.CreatedAt = now
	a.UpdatedAt = now

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO agents (
			id, name, display_name, avatar, color, adapter, model, role, persona,
			aliases_json, available, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.ID, a.Name, a.DisplayName, a.Avatar, a.Color, a.Adapter, a.Model, a.Role, a.Persona,
		marshalJSON(a.Aliases, "[]"),
		boolToInt(a.Available), now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano),
	)
	if err != nil {
		return Agent{}, err
	}
	return a, nil
}

func (s *Store) UpdateAgent(ctx context.Context, a Agent) (Agent, error) {
	existing, err := s.GetAgent(ctx, a.ID)
	if err != nil {
		return Agent{}, err
	}
	a.CreatedAt = existing.CreatedAt
	a.UpdatedAt = time.Now().UTC()
	if a.Aliases == nil {
		a.Aliases = []string{}
	}

	_, err = s.db.ExecContext(ctx, `
		UPDATE agents SET
			name = ?, display_name = ?, avatar = ?, color = ?, adapter = ?, model = ?,
			role = ?, persona = ?, aliases_json = ?,
			available = ?, updated_at = ?
		WHERE id = ?`,
		a.Name, a.DisplayName, a.Avatar, a.Color, a.Adapter, a.Model,
		a.Role, a.Persona, marshalJSON(a.Aliases, "[]"),
		boolToInt(a.Available), a.UpdatedAt.Format(time.RFC3339Nano), a.ID,
	)
	if err != nil {
		return Agent{}, err
	}
	return a, nil
}

func (s *Store) DeleteAgent(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM agents WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// --- Projects ---

func (s *Store) ListProjects(ctx context.Context) ([]Project, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, path, created_at FROM projects ORDER BY name ASC, created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Project{}
	for rows.Next() {
		var p Project
		var createdRaw string
		if err := rows.Scan(&p.ID, &p.Name, &p.Path, &createdRaw); err != nil {
			return nil, err
		}
		p.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdRaw)
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) EnsureProject(ctx context.Context, name, dirPath string) (Project, error) {
	cleanPath := filepath.Clean(strings.TrimSpace(dirPath))
	if cleanPath == "" || cleanPath == "." {
		return Project{}, errors.New("project path is required")
	}

	var existing Project
	var createdRaw string
	err := s.db.QueryRowContext(ctx, `SELECT id, name, path, created_at FROM projects WHERE path = ?`, cleanPath).
		Scan(&existing.ID, &existing.Name, &existing.Path, &createdRaw)
	if err == nil {
		existing.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdRaw)
		return existing, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Project{}, err
	}

	if strings.TrimSpace(name) == "" {
		name = filepath.Base(cleanPath)
	}
	p := Project{
		ID:        uuid.NewString()[:8],
		Name:      name,
		Path:      cleanPath,
		CreatedAt: time.Now().UTC(),
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO projects (id, name, path, created_at) VALUES (?, ?, ?, ?)`,
		p.ID, p.Name, p.Path, p.CreatedAt.Format(time.RFC3339Nano),
	)
	if err != nil {
		return Project{}, err
	}
	return p, nil
}

func (s *Store) DeleteProject(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM projects WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// --- Topics (M:N with Projects) ---

func (s *Store) ListTopics(ctx context.Context) ([]Topic, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, title, status, status_note, lead_agent_id, preferred_agent_ids_json, pinned, auto_hops_used, dm_count_used, created_at, updated_at
		FROM topics ORDER BY pinned DESC, updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	topics := []Topic{}
	for rows.Next() {
		t, err := scanTopic(rows)
		if err != nil {
			return nil, err
		}
		topics = append(topics, t)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	for i := range topics {
		projs, err := s.listTopicProjects(ctx, topics[i].ID)
		if err != nil {
			return nil, err
		}
		topics[i].Projects = projs
	}
	return topics, nil
}

func (s *Store) GetTopic(ctx context.Context, id string) (Topic, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, title, status, status_note, lead_agent_id, preferred_agent_ids_json, pinned, auto_hops_used, dm_count_used, created_at, updated_at
		FROM topics WHERE id = ?`, id)
	t, err := scanTopic(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Topic{}, ErrNotFound
	}
	if err != nil {
		return Topic{}, err
	}
	projs, err := s.listTopicProjects(ctx, t.ID)
	if err != nil {
		return Topic{}, err
	}
	t.Projects = projs
	return t, nil
}

func (s *Store) listTopicProjects(ctx context.Context, topicID string) ([]Project, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT p.id, p.name, p.path, p.created_at
		FROM projects p
		JOIN topic_projects tp ON tp.project_id = p.id
		WHERE tp.topic_id = ?
		ORDER BY tp.added_at ASC, p.name ASC`, topicID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Project{}
	for rows.Next() {
		var p Project
		var createdRaw string
		if err := rows.Scan(&p.ID, &p.Name, &p.Path, &createdRaw); err != nil {
			return nil, err
		}
		p.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdRaw)
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) CreateTopic(ctx context.Context, t Topic, projectIDs []string) (Topic, error) {
	now := time.Now().UTC()
	if strings.TrimSpace(t.ID) == "" {
		t.ID = uuid.NewString()
	}
	if strings.TrimSpace(t.Title) == "" {
		t.Title = "新话题"
	}
	if t.Status == "" {
		t.Status = TopicNeedsReply
	}
	if t.PreferredAgentIDs == nil {
		t.PreferredAgentIDs = []string{}
	}
	t.CreatedAt = now
	t.UpdatedAt = now

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Topic{}, err
	}
	defer func() { _ = tx.Rollback() }()

	_, err = tx.ExecContext(ctx, `
		INSERT INTO topics (
			id, title, status, status_note, lead_agent_id, preferred_agent_ids_json, pinned, auto_hops_used, dm_count_used, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		t.ID, t.Title, string(t.Status), t.StatusNote, t.LeadAgentID, marshalJSON(t.PreferredAgentIDs, "[]"),
		boolToInt(t.Pinned), t.AutoHopsUsed, t.DMCountUsed, now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano),
	)
	if err != nil {
		return Topic{}, err
	}

	for _, pid := range projectIDs {
		if strings.TrimSpace(pid) == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO topic_projects (topic_id, project_id, added_at) VALUES (?, ?, ?)`,
			t.ID, pid, now.Format(time.RFC3339Nano),
		); err != nil {
			return Topic{}, err
		}
	}

	if err := tx.Commit(); err != nil {
		return Topic{}, err
	}
	return s.GetTopic(ctx, t.ID)
}

func (s *Store) UpdateTopic(ctx context.Context, t Topic) (Topic, error) {
	existing, err := s.GetTopic(ctx, t.ID)
	if err != nil {
		return Topic{}, err
	}
	t.CreatedAt = existing.CreatedAt
	t.UpdatedAt = time.Now().UTC()
	if t.Status == "" {
		t.Status = existing.Status
	}
	if t.PreferredAgentIDs == nil {
		t.PreferredAgentIDs = existing.PreferredAgentIDs
	}

	_, err = s.db.ExecContext(ctx, `
		UPDATE topics SET
			title = ?, status = ?, status_note = ?, lead_agent_id = ?, preferred_agent_ids_json = ?,
			pinned = ?, auto_hops_used = ?, dm_count_used = ?, updated_at = ?
		WHERE id = ?`,
		t.Title, string(t.Status), t.StatusNote, t.LeadAgentID, marshalJSON(t.PreferredAgentIDs, "[]"),
		boolToInt(t.Pinned), t.AutoHopsUsed, t.DMCountUsed, t.UpdatedAt.Format(time.RFC3339Nano), t.ID,
	)
	if err != nil {
		return Topic{}, err
	}
	return s.GetTopic(ctx, t.ID)
}

func (s *Store) SetTopicProjects(ctx context.Context, topicID string, projectIDs []string) (Topic, error) {
	if _, err := s.GetTopic(ctx, topicID); err != nil {
		return Topic{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Topic{}, err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx, `DELETE FROM topic_projects WHERE topic_id = ?`, topicID); err != nil {
		return Topic{}, err
	}
	for _, pid := range projectIDs {
		if strings.TrimSpace(pid) == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO topic_projects (topic_id, project_id, added_at) VALUES (?, ?, ?)`,
			topicID, pid, now,
		); err != nil {
			return Topic{}, err
		}
	}
	if _, err := tx.ExecContext(ctx, `UPDATE topics SET updated_at = ? WHERE id = ?`, now, topicID); err != nil {
		return Topic{}, err
	}
	if err := tx.Commit(); err != nil {
		return Topic{}, err
	}
	return s.GetTopic(ctx, topicID)
}

func (s *Store) DeleteTopic(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM topics WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// --- Messages ---

func (s *Store) CreateMessage(ctx context.Context, m Message) (Message, error) {
	now := time.Now().UTC()
	if strings.TrimSpace(m.ID) == "" {
		m.ID = uuid.NewString()
	}
	if m.Status == "" {
		m.Status = StatusComplete
	}
	if m.Channel == "" {
		m.Channel = ChannelPublic
	}
	if m.ToolEvents == nil {
		m.ToolEvents = []ToolEvent{}
	}
	m.CreatedAt = now

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Message{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var nextSeq int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq), 0) + 1 FROM messages WHERE topic_id = ?`, m.TopicID).Scan(&nextSeq); err != nil {
		return Message{}, err
	}
	m.Seq = nextSeq

	usageJSON, actionJSON, decisionJSON := "", "", ""
	if m.Usage != nil {
		usageJSON = marshalJSON(m.Usage, "")
	}
	if m.Action != nil {
		actionJSON = marshalJSON(m.Action, "")
	}
	if m.Decision != nil {
		decisionJSON = marshalJSON(m.Decision, "")
	}

	_, err = tx.ExecContext(ctx, `
		INSERT INTO messages (
			id, topic_id, seq, channel, sender_type, sender_name, agent_id, recipient_agent_id, content, thinking,
			tool_events_json, action_json, decision_json, routing_note, status,
			trigger_message_id, hop_depth, usage_json, error_text, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.ID, m.TopicID, m.Seq, string(m.Channel), string(m.SenderType), m.SenderName, m.AgentID, m.RecipientAgentID, m.Content, m.Thinking,
		marshalJSON(m.ToolEvents, "[]"), actionJSON, decisionJSON, m.RoutingNote, string(m.Status),
		m.TriggerMessageID, m.HopDepth, usageJSON, m.ErrorText, now.Format(time.RFC3339Nano),
	)
	if err != nil {
		return Message{}, err
	}

	if _, err := tx.ExecContext(ctx, `UPDATE topics SET updated_at = ? WHERE id = ?`, now.Format(time.RFC3339Nano), m.TopicID); err != nil {
		return Message{}, err
	}

	if err := tx.Commit(); err != nil {
		return Message{}, err
	}
	return m, nil
}

func (s *Store) GetMessage(ctx context.Context, id string) (Message, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, topic_id, seq, channel, sender_type, sender_name, agent_id, recipient_agent_id, content, thinking,
		       tool_events_json, action_json, decision_json, routing_note, status,
		       trigger_message_id, hop_depth, usage_json, error_text, created_at
		FROM messages WHERE id = ?`, id)
	m, err := scanMessage(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Message{}, ErrNotFound
	}
	return m, err
}

func (s *Store) UpdateMessage(ctx context.Context, m Message) error {
	usageJSON, actionJSON, decisionJSON := "", "", ""
	if m.Usage != nil {
		usageJSON = marshalJSON(m.Usage, "")
	}
	if m.Action != nil {
		actionJSON = marshalJSON(m.Action, "")
	}
	if m.Decision != nil {
		decisionJSON = marshalJSON(m.Decision, "")
	}
	if m.ToolEvents == nil {
		m.ToolEvents = []ToolEvent{}
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE messages SET
			content = ?, thinking = ?, tool_events_json = ?, action_json = ?, decision_json = ?,
			routing_note = ?, status = ?, usage_json = ?, error_text = ?
		WHERE id = ?`,
		m.Content, m.Thinking, marshalJSON(m.ToolEvents, "[]"), actionJSON, decisionJSON,
		m.RoutingNote, string(m.Status), usageJSON, m.ErrorText, m.ID,
	)
	return err
}

func (s *Store) ListMessages(ctx context.Context, topicID string, afterSeq int64) ([]Message, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, topic_id, seq, channel, sender_type, sender_name, agent_id, recipient_agent_id, content, thinking,
		       tool_events_json, action_json, decision_json, routing_note, status,
		       trigger_message_id, hop_depth, usage_json, error_text, created_at
		FROM messages
		WHERE topic_id = ? AND seq > ?
		ORDER BY seq ASC`, topicID, afterSeq)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Message{}
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// --- Agent Sessions ---

func (s *Store) GetAgentSession(ctx context.Context, topicID, agentID string) (AgentSession, error) {
	var sess AgentSession
	var updatedRaw string
	err := s.db.QueryRowContext(ctx, `
		SELECT topic_id, agent_id, cli_session_id, last_seen_seq, updated_at
		FROM agent_sessions WHERE topic_id = ? AND agent_id = ?`, topicID, agentID,
	).Scan(&sess.TopicID, &sess.AgentID, &sess.CLISessionID, &sess.LastSeenSeq, &updatedRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return AgentSession{TopicID: topicID, AgentID: agentID}, nil
	}
	if err != nil {
		return AgentSession{}, err
	}
	sess.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedRaw)
	return sess, nil
}

func (s *Store) UpsertAgentSession(ctx context.Context, sess AgentSession) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO agent_sessions (topic_id, agent_id, cli_session_id, last_seen_seq, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(topic_id, agent_id) DO UPDATE SET
			cli_session_id = CASE WHEN excluded.cli_session_id != '' THEN excluded.cli_session_id ELSE agent_sessions.cli_session_id END,
			last_seen_seq = MAX(agent_sessions.last_seen_seq, excluded.last_seen_seq),
			updated_at = excluded.updated_at`,
		sess.TopicID, sess.AgentID, sess.CLISessionID, sess.LastSeenSeq, now,
	)
	return err
}

// --- Checklist Items ---

func (s *Store) ListChecklist(ctx context.Context, topicID string) ([]ChecklistItem, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, topic_id, text, done, owner_id, sort_order, created_at, updated_at
		FROM checklist_items WHERE topic_id = ? ORDER BY sort_order ASC, created_at ASC`, topicID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ChecklistItem{}
	for rows.Next() {
		var c ChecklistItem
		var doneInt int
		var createdRaw, updatedRaw string
		if err := rows.Scan(&c.ID, &c.TopicID, &c.Text, &doneInt, &c.OwnerID, &c.SortOrder, &createdRaw, &updatedRaw); err != nil {
			return nil, err
		}
		c.Done = doneInt != 0
		c.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdRaw)
		c.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedRaw)
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *Store) CreateChecklistItem(ctx context.Context, item ChecklistItem) (ChecklistItem, error) {
	now := time.Now().UTC()
	if strings.TrimSpace(item.ID) == "" {
		item.ID = uuid.NewString()[:8]
	}
	item.CreatedAt = now
	item.UpdatedAt = now

	var maxOrder int
	_ = s.db.QueryRowContext(ctx, `SELECT COALESCE(MAX(sort_order), 0) FROM checklist_items WHERE topic_id = ?`, item.TopicID).Scan(&maxOrder)
	if item.SortOrder == 0 {
		item.SortOrder = maxOrder + 10
	}

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO checklist_items (id, topic_id, text, done, owner_id, sort_order, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		item.ID, item.TopicID, item.Text, boolToInt(item.Done), item.OwnerID, item.SortOrder,
		now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano),
	)
	if err != nil {
		return ChecklistItem{}, err
	}
	return item, nil
}

func (s *Store) UpdateChecklistItem(ctx context.Context, topicID, id string, text *string, done *bool, ownerID *string) (ChecklistItem, error) {
	var c ChecklistItem
	var doneInt int
	var createdRaw, updatedRaw string
	err := s.db.QueryRowContext(ctx, `
		SELECT id, topic_id, text, done, owner_id, sort_order, created_at, updated_at
		FROM checklist_items WHERE id = ? AND topic_id = ?`, id, topicID,
	).Scan(&c.ID, &c.TopicID, &c.Text, &doneInt, &c.OwnerID, &c.SortOrder, &createdRaw, &updatedRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return ChecklistItem{}, ErrNotFound
	}
	if err != nil {
		return ChecklistItem{}, err
	}
	c.Done = doneInt != 0
	c.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdRaw)
	if text != nil {
		c.Text = strings.TrimSpace(*text)
	}
	if done != nil {
		c.Done = *done
	}
	if ownerID != nil {
		c.OwnerID = strings.TrimSpace(*ownerID)
	}
	c.UpdatedAt = time.Now().UTC()

	_, err = s.db.ExecContext(ctx, `
		UPDATE checklist_items SET text = ?, done = ?, owner_id = ?, updated_at = ?
		WHERE id = ? AND topic_id = ?`,
		c.Text, boolToInt(c.Done), c.OwnerID, c.UpdatedAt.Format(time.RFC3339Nano), id, topicID,
	)
	return c, err
}

func (s *Store) DeleteChecklistItem(ctx context.Context, topicID, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM checklist_items WHERE id = ? AND topic_id = ?`, id, topicID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// --- Memories ---

func (s *Store) ListMemories(ctx context.Context, scopes ...string) ([]Memory, error) {
	var rows *sql.Rows
	var err error
	if len(scopes) == 0 {
		rows, err = s.db.QueryContext(ctx, `
			SELECT scope, key, content, updated_by, updated_at
			FROM memories ORDER BY scope ASC, key ASC`)
	} else {
		placeholders := strings.Repeat("?,", len(scopes))
		placeholders = placeholders[:len(placeholders)-1]
		args := make([]any, len(scopes))
		for i, sc := range scopes {
			args[i] = sc
		}
		rows, err = s.db.QueryContext(ctx, fmt.Sprintf(`
			SELECT scope, key, content, updated_by, updated_at
			FROM memories WHERE scope IN (%s) ORDER BY scope ASC, key ASC`, placeholders), args...)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Memory{}
	for rows.Next() {
		var m Memory
		var updatedRaw string
		if err := rows.Scan(&m.Scope, &m.Key, &m.Content, &m.UpdatedBy, &updatedRaw); err != nil {
			return nil, err
		}
		m.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedRaw)
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *Store) PutMemory(ctx context.Context, m Memory) (Memory, error) {
	m.UpdatedAt = time.Now().UTC()
	if strings.TrimSpace(m.UpdatedBy) == "" {
		m.UpdatedBy = "user"
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO memories (scope, key, content, updated_by, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(scope, key) DO UPDATE SET
			content = excluded.content,
			updated_by = excluded.updated_by,
			updated_at = excluded.updated_at`,
		m.Scope, m.Key, m.Content, m.UpdatedBy, m.UpdatedAt.Format(time.RFC3339Nano),
	)
	return m, err
}

func (s *Store) DeleteMemory(ctx context.Context, scope, key string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM memories WHERE scope = ? AND key = ?`, scope, key)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// --- Settings / Decision API Config ---

func (s *Store) GetSetting(ctx context.Context, key string) (string, error) {
	var val string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&val)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return val, err
}

func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		key, value, now,
	)
	return err
}

func (s *Store) GetDecisionConfig(ctx context.Context) (DecisionAPIConfig, error) {
	cfg := DecisionAPIConfig{
		Enabled:             false,
		BaseURL:             os.Getenv("CLOWDER_DECISION_API_URL"),
		APIKey:              os.Getenv("CLOWDER_DECISION_API_KEY"),
		Model:               os.Getenv("CLOWDER_DECISION_MODEL"),
		ConfidenceThreshold: 0.75,
		MaxAutoHops:         6,
		RouteAfterAgent:     false,
	}
	if cfg.Model == "" {
		cfg.Model = "gpt-4o-mini"
	}

	if v, _ := s.GetSetting(ctx, "decision_enabled"); v != "" {
		cfg.Enabled = v == "true"
	}
	if v, _ := s.GetSetting(ctx, "decision_base_url"); v != "" {
		cfg.BaseURL = v
	}
	if v, _ := s.GetSetting(ctx, "decision_api_key"); v != "" {
		cfg.APIKey = v
	}
	if v, _ := s.GetSetting(ctx, "decision_model"); v != "" {
		cfg.Model = v
	}
	if v, _ := s.GetSetting(ctx, "decision_threshold"); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil && f > 0 && f <= 1 {
			cfg.ConfidenceThreshold = f
		}
	}
	if v, _ := s.GetSetting(ctx, "decision_max_auto_hops"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 30 {
			cfg.MaxAutoHops = n
		}
	}
	if v, _ := s.GetSetting(ctx, "decision_route_after_agent"); v != "" {
		cfg.RouteAfterAgent = v == "true"
	}
	if v, _ := s.GetSetting(ctx, "default_lead_agent_id"); v != "" {
		cfg.DefaultLeadAgentID = v
	}
	cfg.HasAPIKey = strings.TrimSpace(cfg.APIKey) != ""
	return cfg, nil
}

func (s *Store) SaveDecisionConfig(ctx context.Context, cfg DecisionAPIConfig) (DecisionAPIConfig, error) {
	if cfg.ConfidenceThreshold <= 0 || cfg.ConfidenceThreshold > 1 {
		cfg.ConfidenceThreshold = 0.75
	}
	if cfg.MaxAutoHops <= 0 || cfg.MaxAutoHops > 30 {
		cfg.MaxAutoHops = 6
	}
	pairs := map[string]string{
		"decision_enabled":           strconv.FormatBool(cfg.Enabled),
		"decision_base_url":          strings.TrimSpace(cfg.BaseURL),
		"decision_model":             strings.TrimSpace(cfg.Model),
		"decision_threshold":         strconv.FormatFloat(cfg.ConfidenceThreshold, 'f', 2, 64),
		"decision_max_auto_hops":     strconv.Itoa(cfg.MaxAutoHops),
		"decision_route_after_agent": strconv.FormatBool(cfg.RouteAfterAgent),
		"default_lead_agent_id":      strings.TrimSpace(cfg.DefaultLeadAgentID),
	}
	// Only overwrite API key if caller provided a non-empty value (preserves stored key when editing other fields).
	if strings.TrimSpace(cfg.APIKey) != "" {
		pairs["decision_api_key"] = strings.TrimSpace(cfg.APIKey)
	}
	for k, v := range pairs {
		if err := s.SetSetting(ctx, k, v); err != nil {
			return DecisionAPIConfig{}, err
		}
	}
	return s.GetDecisionConfig(ctx)
}

// --- Scanners ---

type scanner interface {
	Scan(dest ...any) error
}

func scanAgent(r scanner) (Agent, error) {
	var a Agent
	var aliasesRaw, createdRaw, updatedRaw string
	var avail int
	err := r.Scan(
		&a.ID, &a.Name, &a.DisplayName, &a.Avatar, &a.Color, &a.Adapter, &a.Model,
		&a.Role, &a.Persona, &aliasesRaw, &avail, &createdRaw, &updatedRaw,
	)
	if err != nil {
		return Agent{}, err
	}
	a.Aliases = []string{}
	unmarshalJSON(aliasesRaw, &a.Aliases)
	a.Available = avail != 0
	a.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdRaw)
	a.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedRaw)
	return a, nil
}

func scanTopic(r scanner) (Topic, error) {
	var t Topic
	var statusRaw, prefRaw, createdRaw, updatedRaw string
	var pinned int
	err := r.Scan(&t.ID, &t.Title, &statusRaw, &t.StatusNote, &t.LeadAgentID, &prefRaw, &pinned, &t.AutoHopsUsed, &t.DMCountUsed, &createdRaw, &updatedRaw)
	if err != nil {
		return Topic{}, err
	}
	t.Status = TopicStatus(statusRaw)
	t.PreferredAgentIDs = []string{}
	t.Projects = []Project{}
	unmarshalJSON(prefRaw, &t.PreferredAgentIDs)
	t.Pinned = pinned != 0
	t.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdRaw)
	t.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedRaw)
	return t, nil
}

func scanMessage(r scanner) (Message, error) {
	var m Message
	var channelRaw, senderRaw, statusRaw, toolsRaw, actionRaw, decisionRaw, usageRaw, createdRaw string
	err := r.Scan(
		&m.ID, &m.TopicID, &m.Seq, &channelRaw, &senderRaw, &m.SenderName, &m.AgentID, &m.RecipientAgentID, &m.Content, &m.Thinking,
		&toolsRaw, &actionRaw, &decisionRaw, &m.RoutingNote, &statusRaw,
		&m.TriggerMessageID, &m.HopDepth, &usageRaw, &m.ErrorText, &createdRaw,
	)
	if err != nil {
		return Message{}, err
	}
	if channelRaw == "" {
		m.Channel = ChannelPublic
	} else {
		m.Channel = MessageChannel(channelRaw)
	}
	m.SenderType = SenderType(senderRaw)
	m.Status = MessageStatus(statusRaw)
	m.ToolEvents = []ToolEvent{}
	unmarshalJSON(toolsRaw, &m.ToolEvents)
	if actionRaw != "" {
		var act ActionIntent
		unmarshalJSON(actionRaw, &act)
		m.Action = &act
	}
	if decisionRaw != "" {
		var dec DecisionCard
		unmarshalJSON(decisionRaw, &dec)
		m.Decision = &dec
	}
	if usageRaw != "" {
		var u Usage
		unmarshalJSON(usageRaw, &u)
		m.Usage = &u
	}
	m.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdRaw)
	return m, nil
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
