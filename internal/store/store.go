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
	reasoning_effort TEXT NOT NULL DEFAULT '',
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
	external_key TEXT NOT NULL DEFAULT '',
	status TEXT NOT NULL DEFAULT 'idle',
	status_note TEXT NOT NULL DEFAULT '',
	needs_reply_note TEXT NOT NULL DEFAULT '',
	last_read_seq INTEGER NOT NULL DEFAULT 0,
	lead_agent_id TEXT NOT NULL DEFAULT '',
	preferred_agent_ids_json TEXT NOT NULL DEFAULT '[]',
	pinned INTEGER NOT NULL DEFAULT 0,
	archived_at TEXT NOT NULL DEFAULT '',
	auto_hops_used INTEGER NOT NULL DEFAULT 0,
	dm_count_used INTEGER NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS topic_projects (
	topic_id TEXT NOT NULL REFERENCES topics(id) ON DELETE CASCADE,
	project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
	position INTEGER NOT NULL DEFAULT 0,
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
	peer_topic_id TEXT NOT NULL DEFAULT '',
	peer_topic_title TEXT NOT NULL DEFAULT '',
	peer_direction TEXT NOT NULL DEFAULT '',
	content TEXT NOT NULL DEFAULT '',
	attachments_json TEXT NOT NULL DEFAULT '[]',
	thinking TEXT NOT NULL DEFAULT '',
	tool_events_json TEXT NOT NULL DEFAULT '[]',
	action_json TEXT NOT NULL DEFAULT '',
	decision_json TEXT NOT NULL DEFAULT '',
	work_ref_json TEXT NOT NULL DEFAULT '',
	event_meta_json TEXT NOT NULL DEFAULT '',
	routing_note TEXT NOT NULL DEFAULT '',
	ping_reason TEXT NOT NULL DEFAULT '',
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

CREATE TABLE IF NOT EXISTS agent_seen_messages (
	topic_id TEXT NOT NULL REFERENCES topics(id) ON DELETE CASCADE,
	agent_id TEXT NOT NULL,
	message_id TEXT NOT NULL REFERENCES messages(id) ON DELETE CASCADE,
	seen_at TEXT NOT NULL,
	PRIMARY KEY (topic_id, agent_id, message_id)
);

CREATE INDEX IF NOT EXISTS idx_agent_seen_topic_agent ON agent_seen_messages(topic_id, agent_id);

CREATE TABLE IF NOT EXISTS settings (
	key TEXT PRIMARY KEY,
	value TEXT NOT NULL,
	updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS works (
	id TEXT PRIMARY KEY,
	slug TEXT NOT NULL,
	title TEXT NOT NULL,
	kind TEXT NOT NULL,
	topic_id TEXT NOT NULL DEFAULT '',
	topic_title TEXT NOT NULL DEFAULT '',
	project_name TEXT NOT NULL DEFAULT '',
	agent_id TEXT NOT NULL DEFAULT '',
	agent_name TEXT NOT NULL DEFAULT '',
	latest_version INTEGER NOT NULL DEFAULT 1,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_works_slug ON works(slug);
CREATE INDEX IF NOT EXISTS idx_works_topic_updated ON works(topic_id, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_works_updated ON works(updated_at DESC);

CREATE TABLE IF NOT EXISTS work_versions (
	id TEXT PRIMARY KEY,
	work_id TEXT NOT NULL REFERENCES works(id) ON DELETE CASCADE,
	version INTEGER NOT NULL,
	file_name TEXT NOT NULL,
	mime_type TEXT NOT NULL,
	size_bytes INTEGER NOT NULL DEFAULT 0,
	note TEXT NOT NULL DEFAULT '',
	excerpt TEXT NOT NULL DEFAULT '',
	source_path TEXT NOT NULL DEFAULT '',
	storage_rel_path TEXT NOT NULL,
	message_id TEXT NOT NULL DEFAULT '',
	agent_id TEXT NOT NULL DEFAULT '',
	agent_name TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	UNIQUE(work_id, version)
);

CREATE INDEX IF NOT EXISTS idx_work_versions_work_ver ON work_versions(work_id, version DESC);

CREATE TABLE IF NOT EXISTS ingress_sources (
	id TEXT PRIMARY KEY,
	name TEXT NOT NULL,
	token_prefix TEXT NOT NULL DEFAULT '',
	token_hash TEXT NOT NULL DEFAULT '',
	hmac_secret TEXT NOT NULL DEFAULT '',
	default_project_id TEXT NOT NULL DEFAULT '',
	default_topic_id TEXT NOT NULL DEFAULT '',
	default_targets_json TEXT NOT NULL DEFAULT '[]',
	default_mode TEXT NOT NULL DEFAULT 'wake',
	max_wakes_per_hour INTEGER NOT NULL DEFAULT 10,
	enabled INTEGER NOT NULL DEFAULT 1,
	last_event_at TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS event_receipts (
	source_id TEXT NOT NULL,
	idempotency_key TEXT NOT NULL,
	topic_id TEXT NOT NULL DEFAULT '',
	message_id TEXT NOT NULL DEFAULT '',
	action TEXT NOT NULL DEFAULT '',
	woke INTEGER NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL,
	PRIMARY KEY (source_id, idempotency_key)
);

CREATE INDEX IF NOT EXISTS idx_event_receipts_source_created ON event_receipts(source_id, created_at);

CREATE INDEX IF NOT EXISTS idx_messages_sender_created ON messages(sender_type, created_at);

CREATE TABLE IF NOT EXISTS quota_snapshots (
	id INTEGER PRIMARY KEY AUTOINCREMENT,
	provider TEXT NOT NULL,
	account TEXT NOT NULL DEFAULT '',
	window_name TEXT NOT NULL,
	used_percent REAL NOT NULL,
	resets_at TEXT NOT NULL DEFAULT '',
	recorded_at TEXT NOT NULL
);

CREATE INDEX IF NOT EXISTS idx_quota_snapshots_lookup ON quota_snapshots(provider, account, window_name, recorded_at);
`
	if _, err := s.db.ExecContext(ctx, schema); err != nil {
		return fmt.Errorf("migrate schema: %w", err)
	}
	// Idempotent column migrations for existing v2 SQLite files.
	_, _ = s.db.ExecContext(ctx, `ALTER TABLE topics ADD COLUMN external_key TEXT NOT NULL DEFAULT ''`)
	_, _ = s.db.ExecContext(ctx, `CREATE UNIQUE INDEX IF NOT EXISTS idx_topics_external_key ON topics(external_key) WHERE external_key != ''`)
	_, _ = s.db.ExecContext(ctx, `ALTER TABLE topics ADD COLUMN lead_agent_id TEXT NOT NULL DEFAULT ''`)
	_, _ = s.db.ExecContext(ctx, `ALTER TABLE topics ADD COLUMN dm_count_used INTEGER NOT NULL DEFAULT 0`)
	_, _ = s.db.ExecContext(ctx, `ALTER TABLE topics ADD COLUMN needs_reply_note TEXT NOT NULL DEFAULT ''`)
	_, _ = s.db.ExecContext(ctx, `ALTER TABLE topics ADD COLUMN last_read_seq INTEGER NOT NULL DEFAULT 0`)
	_, _ = s.db.ExecContext(ctx, `ALTER TABLE topics ADD COLUMN archived_at TEXT NOT NULL DEFAULT ''`)
	_, _ = s.db.ExecContext(ctx, `ALTER TABLE agents ADD COLUMN avatar TEXT NOT NULL DEFAULT ''`)
	_, _ = s.db.ExecContext(ctx, `ALTER TABLE agents ADD COLUMN reasoning_effort TEXT NOT NULL DEFAULT ''`)
	_, _ = s.db.ExecContext(ctx, `ALTER TABLE messages ADD COLUMN channel TEXT NOT NULL DEFAULT 'public'`)
	_, _ = s.db.ExecContext(ctx, `ALTER TABLE messages ADD COLUMN recipient_agent_id TEXT NOT NULL DEFAULT ''`)
	_, _ = s.db.ExecContext(ctx, `ALTER TABLE messages ADD COLUMN peer_topic_id TEXT NOT NULL DEFAULT ''`)
	_, _ = s.db.ExecContext(ctx, `ALTER TABLE messages ADD COLUMN peer_topic_title TEXT NOT NULL DEFAULT ''`)
	_, _ = s.db.ExecContext(ctx, `ALTER TABLE messages ADD COLUMN peer_direction TEXT NOT NULL DEFAULT ''`)
	_, _ = s.db.ExecContext(ctx, `ALTER TABLE messages ADD COLUMN ping_reason TEXT NOT NULL DEFAULT ''`)
	_, _ = s.db.ExecContext(ctx, `ALTER TABLE messages ADD COLUMN attachments_json TEXT NOT NULL DEFAULT '[]'`)
	_, _ = s.db.ExecContext(ctx, `ALTER TABLE messages ADD COLUMN work_ref_json TEXT NOT NULL DEFAULT ''`)
	_, _ = s.db.ExecContext(ctx, `ALTER TABLE messages ADD COLUMN event_meta_json TEXT NOT NULL DEFAULT ''`)
	_, _ = s.db.ExecContext(ctx, `ALTER TABLE topic_projects ADD COLUMN position INTEGER NOT NULL DEFAULT 0`)
	_, _ = s.db.ExecContext(ctx, `ALTER TABLE agents DROP COLUMN restrictions_json`)
	_, _ = s.db.ExecContext(ctx, `ALTER TABLE agents DROP COLUMN role`)
	_, _ = s.db.ExecContext(ctx, `ALTER TABLE agents DROP COLUMN persona`)
	// Normalize legacy topic statuses: `done` -> `idle`, and passive legacy `needs_reply` -> `idle`.
	_, _ = s.db.ExecContext(ctx, `UPDATE topics SET status = 'idle' WHERE status = 'done'`)
	_, _ = s.db.ExecContext(ctx, `
		UPDATE topics
		SET status = 'idle', status_note = ''
		WHERE status = 'needs_reply'
		  AND needs_reply_note = ''
		  AND (
		    status_note = ''
		    OR status_note IN ('等待第一条消息', '已手动停止', '已暂停自动接力')
		    OR status_note LIKE '%已回复%'
		    OR status_note LIKE '%等你查看%'
		  )`)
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
	if err := s.migrateSearchFTS(ctx); err != nil {
		return err
	}
	if err := s.migrateSeenMessagesBackfill(ctx); err != nil {
		return err
	}
	return nil
}

// migrateSeenMessagesBackfill performs a one-time conservative backfill for pre-existing
// agent_sessions created before exact per-message seen tracking existed.
// It only marks messages the agent definitely saw (its own completed messages and their
// direct trigger messages), leaving other peers' messages unmarked so any previously
// skipped peer replies (e.g. late-finishing concurrent turns) are cleanly recovered.
func (s *Store) migrateSeenMessagesBackfill(ctx context.Context) error {
	val, err := s.GetSetting(ctx, "schema_seen_messages_backfilled")
	if err != nil {
		return err
	}
	if val == "1" {
		return nil
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = s.db.ExecContext(ctx, `
		INSERT OR IGNORE INTO agent_seen_messages (topic_id, agent_id, message_id, seen_at)
		SELECT s.topic_id, s.agent_id, m.id, ?
		FROM agent_sessions s
		JOIN messages m ON m.topic_id = s.topic_id
		WHERE s.cli_session_id != ''
		  AND m.status != 'streaming'
		  AND (
		    (m.sender_type = 'agent' AND m.agent_id = s.agent_id)
		    OR m.id IN (
		      SELECT own.trigger_message_id
		      FROM messages own
		      WHERE own.topic_id = s.topic_id
		        AND own.sender_type = 'agent'
		        AND own.agent_id = s.agent_id
		        AND own.trigger_message_id != ''
		    )
		  )`, now)
	if err != nil {
		return err
	}
	return s.SetSetting(ctx, "schema_seen_messages_backfilled", "1")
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
		SELECT id, name, display_name, avatar, color, adapter, model, reasoning_effort,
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
		SELECT id, name, display_name, avatar, color, adapter, model, reasoning_effort,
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

	a.Model = strings.TrimSpace(a.Model)
	a.ReasoningEffort = strings.TrimSpace(a.ReasoningEffort)
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO agents (
			id, name, display_name, avatar, color, adapter, model, reasoning_effort,
			aliases_json, available, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.ID, a.Name, a.DisplayName, a.Avatar, a.Color, a.Adapter, a.Model, a.ReasoningEffort,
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

	a.Model = strings.TrimSpace(a.Model)
	a.ReasoningEffort = strings.TrimSpace(a.ReasoningEffort)
	_, err = s.db.ExecContext(ctx, `
		UPDATE agents SET
			name = ?, display_name = ?, avatar = ?, color = ?, adapter = ?, model = ?, reasoning_effort = ?,
			aliases_json = ?, available = ?, updated_at = ?
		WHERE id = ?`,
		a.Name, a.DisplayName, a.Avatar, a.Color, a.Adapter, a.Model, a.ReasoningEffort,
		marshalJSON(a.Aliases, "[]"),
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

const topicSelectCols = `
	t.id, t.title, t.external_key, t.status, t.status_note, t.needs_reply_note, t.last_read_seq,
	(SELECT COUNT(*) FROM messages m
	 WHERE m.topic_id = t.id
	   AND (m.channel = '' OR m.channel = 'public')
	   AND m.sender_type IN ('agent', 'event')
	   AND m.status = 'complete'
	   AND m.seq > t.last_read_seq) AS unread_count,
	t.lead_agent_id, t.preferred_agent_ids_json, t.pinned, t.archived_at, t.auto_hops_used, t.dm_count_used, t.created_at, t.updated_at`

func (s *Store) ListTopics(ctx context.Context) ([]Topic, error) {
	return s.listTopicsQuery(ctx, `WHERE t.archived_at = ''`, `ORDER BY t.pinned DESC, t.updated_at DESC`)
}

func (s *Store) ListArchivedTopics(ctx context.Context) ([]Topic, error) {
	return s.listTopicsQuery(ctx, `WHERE t.archived_at != ''`, `ORDER BY t.archived_at DESC, t.updated_at DESC`)
}

func (s *Store) ListAllTopics(ctx context.Context) ([]Topic, error) {
	return s.listTopicsQuery(ctx, ``, `ORDER BY t.pinned DESC, t.updated_at DESC`)
}

func (s *Store) listTopicsQuery(ctx context.Context, whereClause, orderClause string) ([]Topic, error) {
	query := `SELECT ` + topicSelectCols + ` FROM topics t`
	if whereClause != "" {
		query += ` ` + whereClause
	}
	if orderClause != "" {
		query += ` ` + orderClause
	}
	rows, err := s.db.QueryContext(ctx, query)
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
	row := s.db.QueryRowContext(ctx, `SELECT `+topicSelectCols+` FROM topics t WHERE t.id = ?`, id)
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
		ORDER BY tp.position ASC, tp.added_at ASC, p.name ASC`, topicID)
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
		t.Status = TopicIdle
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

	archivedAtRaw := ""
	if t.Archived {
		if t.ArchivedAt != nil {
			archivedAtRaw = t.ArchivedAt.UTC().Format(time.RFC3339Nano)
		} else {
			archivedAtRaw = now.Format(time.RFC3339Nano)
		}
	}

	_, err = tx.ExecContext(ctx, `
		INSERT INTO topics (
			id, title, external_key, status, status_note, needs_reply_note, last_read_seq, lead_agent_id, preferred_agent_ids_json, pinned, archived_at, auto_hops_used, dm_count_used, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		t.ID, t.Title, strings.TrimSpace(t.ExternalKey), string(t.Status), t.StatusNote, t.NeedsReplyNote, t.LastReadSeq, t.LeadAgentID, marshalJSON(t.PreferredAgentIDs, "[]"),
		boolToInt(t.Pinned), archivedAtRaw, t.AutoHopsUsed, t.DMCountUsed, now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano),
	)
	if err != nil {
		return Topic{}, err
	}

	if err := insertTopicProjects(ctx, tx, t.ID, projectIDs, now.Format(time.RFC3339Nano)); err != nil {
		return Topic{}, err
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
	if strings.TrimSpace(t.ExternalKey) == "" {
		t.ExternalKey = existing.ExternalKey
	}

	if t.LastReadSeq < existing.LastReadSeq {
		t.LastReadSeq = existing.LastReadSeq
	}

	archivedAtRaw := ""
	if t.Archived {
		if t.ArchivedAt != nil && !t.ArchivedAt.IsZero() {
			archivedAtRaw = t.ArchivedAt.UTC().Format(time.RFC3339Nano)
		} else if existing.ArchivedAt != nil && !existing.ArchivedAt.IsZero() {
			archivedAtRaw = existing.ArchivedAt.UTC().Format(time.RFC3339Nano)
		} else {
			archivedAtRaw = t.UpdatedAt.Format(time.RFC3339Nano)
		}
	}

	_, err = s.db.ExecContext(ctx, `
		UPDATE topics SET
			title = ?, external_key = ?, status = ?, status_note = ?, needs_reply_note = ?, last_read_seq = ?,
			lead_agent_id = ?, preferred_agent_ids_json = ?,
			pinned = ?, archived_at = ?, auto_hops_used = ?, dm_count_used = ?, updated_at = ?
		WHERE id = ?`,
		t.Title, strings.TrimSpace(t.ExternalKey), string(t.Status), t.StatusNote, t.NeedsReplyNote, t.LastReadSeq,
		t.LeadAgentID, marshalJSON(t.PreferredAgentIDs, "[]"),
		boolToInt(t.Pinned), archivedAtRaw, t.AutoHopsUsed, t.DMCountUsed, t.UpdatedAt.Format(time.RFC3339Nano), t.ID,
	)
	if err != nil {
		return Topic{}, err
	}
	return s.GetTopic(ctx, t.ID)
}

// MarkTopicRead monotonically advances last_read_seq without bumping updated_at
// so reading a topic clears its unread badge without reordering the sidebar.
func (s *Store) MarkTopicRead(ctx context.Context, topicID string, upToSeq int64) (Topic, error) {
	if _, err := s.GetTopic(ctx, topicID); err != nil {
		return Topic{}, err
	}
	if upToSeq > 0 {
		_, err := s.db.ExecContext(ctx, `
			UPDATE topics
			SET last_read_seq = CASE WHEN ? > last_read_seq THEN ? ELSE last_read_seq END
			WHERE id = ?`, upToSeq, upToSeq, topicID)
		if err != nil {
			return Topic{}, err
		}
	} else {
		_, err := s.db.ExecContext(ctx, `
			UPDATE topics
			SET last_read_seq = MAX(
				last_read_seq,
				COALESCE((SELECT MAX(seq) FROM messages WHERE topic_id = ? AND status != ?), 0)
			)
			WHERE id = ?`, topicID, string(StatusStreaming), topicID)
		if err != nil {
			return Topic{}, err
		}
	}
	return s.GetTopic(ctx, topicID)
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
	if err := insertTopicProjects(ctx, tx, topicID, projectIDs, now); err != nil {
		return Topic{}, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE topics SET updated_at = ? WHERE id = ?`, now, topicID); err != nil {
		return Topic{}, err
	}
	if err := tx.Commit(); err != nil {
		return Topic{}, err
	}
	return s.GetTopic(ctx, topicID)
}

func insertTopicProjects(ctx context.Context, tx *sql.Tx, topicID string, projectIDs []string, addedAt string) error {
	seen := make(map[string]struct{}, len(projectIDs))
	pos := 0
	for _, rawPID := range projectIDs {
		pid := strings.TrimSpace(rawPID)
		if pid == "" {
			continue
		}
		if _, dup := seen[pid]; dup {
			continue
		}
		seen[pid] = struct{}{}
		if _, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO topic_projects (topic_id, project_id, position, added_at) VALUES (?, ?, ?, ?)`,
			topicID, pid, pos, addedAt,
		); err != nil {
			return err
		}
		pos++
	}
	return nil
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

const messageSelectCols = `
	id, topic_id, seq, channel, sender_type, sender_name, agent_id, recipient_agent_id,
	peer_topic_id, peer_topic_title, peer_direction, content, attachments_json, thinking,
	tool_events_json, action_json, decision_json, work_ref_json, event_meta_json, routing_note, ping_reason, status,
	trigger_message_id, hop_depth, usage_json, error_text, created_at`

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
	if m.Attachments == nil {
		m.Attachments = []Attachment{}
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

	usageJSON, actionJSON, decisionJSON, workRefJSON, eventMetaJSON := "", "", "", "", ""
	if m.Usage != nil {
		usageJSON = marshalJSON(m.Usage, "")
	}
	if m.Action != nil {
		actionJSON = marshalJSON(m.Action, "")
	}
	if m.Decision != nil {
		decisionJSON = marshalJSON(m.Decision, "")
	}
	if m.WorkRef != nil {
		workRefJSON = marshalJSON(m.WorkRef, "")
	}
	if m.EventMeta != nil {
		eventMetaJSON = marshalJSON(m.EventMeta, "")
	}

	_, err = tx.ExecContext(ctx, `
		INSERT INTO messages (
			id, topic_id, seq, channel, sender_type, sender_name, agent_id, recipient_agent_id,
			peer_topic_id, peer_topic_title, peer_direction, content, attachments_json, thinking,
			tool_events_json, action_json, decision_json, work_ref_json, event_meta_json, routing_note, ping_reason, status,
			trigger_message_id, hop_depth, usage_json, error_text, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.ID, m.TopicID, m.Seq, string(m.Channel), string(m.SenderType), m.SenderName, m.AgentID, m.RecipientAgentID,
		m.PeerTopicID, m.PeerTopicTitle, string(m.PeerDirection), m.Content, marshalJSON(m.Attachments, "[]"), m.Thinking,
		marshalJSON(m.ToolEvents, "[]"), actionJSON, decisionJSON, workRefJSON, eventMetaJSON, m.RoutingNote, m.PingReason, string(m.Status),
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
	row := s.db.QueryRowContext(ctx, `SELECT `+messageSelectCols+` FROM messages WHERE id = ?`, id)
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
	if m.Attachments == nil {
		m.Attachments = []Attachment{}
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE messages SET
			content = ?, attachments_json = ?, thinking = ?, tool_events_json = ?, action_json = ?, decision_json = ?,
			routing_note = ?, ping_reason = ?, status = ?, usage_json = ?, error_text = ?
		WHERE id = ?`,
		m.Content, marshalJSON(m.Attachments, "[]"), m.Thinking, marshalJSON(m.ToolEvents, "[]"), actionJSON, decisionJSON,
		m.RoutingNote, m.PingReason, string(m.Status), usageJSON, m.ErrorText, m.ID,
	)
	return err
}

// FinalizeMessage persists a completed/errored/interrupted message and commits its final timeline
// position. If newer messages were appended while this message was streaming, it is atomically
// promoted to MAX(seq)+1 so causal order, unread counts, and peer LastSeenSeq watermarks remain exact.
func (s *Store) FinalizeMessage(ctx context.Context, m Message) (Message, error) {
	now := time.Now().UTC()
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
	if m.Attachments == nil {
		m.Attachments = []Attachment{}
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Message{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var currentSeq int64
	if err := tx.QueryRowContext(ctx, `SELECT seq FROM messages WHERE id = ?`, m.ID).Scan(&currentSeq); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Message{}, ErrNotFound
		}
		return Message{}, err
	}

	var maxSeq int64
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq), 0) FROM messages WHERE topic_id = ?`, m.TopicID).Scan(&maxSeq); err != nil {
		return Message{}, err
	}

	finalSeq := currentSeq
	if currentSeq < maxSeq {
		finalSeq = maxSeq + 1
	}
	m.Seq = finalSeq
	m.CreatedAt = now

	_, err = tx.ExecContext(ctx, `
		UPDATE messages SET
			seq = ?, content = ?, attachments_json = ?, thinking = ?, tool_events_json = ?, action_json = ?, decision_json = ?,
			routing_note = ?, ping_reason = ?, status = ?, usage_json = ?, error_text = ?, created_at = ?
		WHERE id = ?`,
		m.Seq, m.Content, marshalJSON(m.Attachments, "[]"), m.Thinking, marshalJSON(m.ToolEvents, "[]"), actionJSON, decisionJSON,
		m.RoutingNote, m.PingReason, string(m.Status), usageJSON, m.ErrorText, now.Format(time.RFC3339Nano), m.ID,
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

func (s *Store) ListMessages(ctx context.Context, topicID string, afterSeq int64) ([]Message, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+messageSelectCols+` FROM messages WHERE topic_id = ? AND seq > ? ORDER BY seq ASC`, topicID, afterSeq)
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

// ListRecentMessages returns up to `limit` latest messages of a topic in ascending seq order.
func (s *Store) ListRecentMessages(ctx context.Context, topicID string, limit int) ([]Message, error) {
	if limit <= 0 {
		limit = 10
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+messageSelectCols+` FROM messages WHERE topic_id = ? ORDER BY seq DESC LIMIT ?`, topicID, limit)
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
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for l, r := 0, len(out)-1; l < r; l, r = l+1, r-1 {
		out[l], out[r] = out[r], out[l]
	}
	return out, nil
}

// LatestPublicMessagesByTopic returns the latest non-empty completed public message per topic.
func (s *Store) LatestPublicMessagesByTopic(ctx context.Context) (map[string]Message, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+messageSelectCols+`
		FROM (
			SELECT *, ROW_NUMBER() OVER (PARTITION BY topic_id ORDER BY seq DESC) AS rn
			FROM messages
			WHERE (channel = '' OR channel = 'public')
			  AND status != 'streaming'
			  AND TRIM(content) != ''
		)
		WHERE rn = 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := map[string]Message{}
	for rows.Next() {
		m, err := scanMessage(rows)
		if err != nil {
			return nil, err
		}
		out[m.TopicID] = m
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

// ClearAgentSession resets both the persisted CLI session binding and all exact
// delivered-message markers for (topicID, agentID) so the next turn rebuilds
// full topic context from scratch.
func (s *Store) ClearAgentSession(ctx context.Context, topicID, agentID string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.ExecContext(ctx,
		`DELETE FROM agent_seen_messages WHERE topic_id = ? AND agent_id = ?`,
		topicID, agentID,
	); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM agent_sessions WHERE topic_id = ? AND agent_id = ?`,
		topicID, agentID,
	); err != nil {
		return err
	}
	return tx.Commit()
}

// ListSeenMessageIDs returns the exact set of message IDs already delivered to
// (topicID, agentID) in its current CLI session.
func (s *Store) ListSeenMessageIDs(ctx context.Context, topicID, agentID string) (map[string]bool, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT message_id FROM agent_seen_messages WHERE topic_id = ? AND agent_id = ?`,
		topicID, agentID,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := map[string]bool{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out[id] = true
	}
	return out, rows.Err()
}

// MarkMessagesSeen atomically records that the given message IDs have been delivered
// to (topicID, agentID). Empty IDs are skipped; duplicates are ignored idempotently.
func (s *Store) MarkMessagesSeen(ctx context.Context, topicID, agentID string, messageIDs []string) error {
	if len(messageIDs) == 0 {
		return nil
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	stmt, err := tx.PrepareContext(ctx, `
		INSERT OR IGNORE INTO agent_seen_messages (topic_id, agent_id, message_id, seen_at)
		VALUES (?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()

	for _, id := range messageIDs {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		if _, err := stmt.ExecContext(ctx, topicID, agentID, id, now); err != nil {
			return err
		}
	}
	return tx.Commit()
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
		&a.ID, &a.Name, &a.DisplayName, &a.Avatar, &a.Color, &a.Adapter, &a.Model, &a.ReasoningEffort,
		&aliasesRaw, &avail, &createdRaw, &updatedRaw,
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
	var statusRaw, prefRaw, archivedRaw, createdRaw, updatedRaw string
	var pinned int
	err := r.Scan(
		&t.ID, &t.Title, &t.ExternalKey, &statusRaw, &t.StatusNote, &t.NeedsReplyNote, &t.LastReadSeq, &t.UnreadCount,
		&t.LeadAgentID, &prefRaw, &pinned, &archivedRaw, &t.AutoHopsUsed, &t.DMCountUsed, &createdRaw, &updatedRaw,
	)
	if err != nil {
		return Topic{}, err
	}
	t.Status = TopicStatus(statusRaw)
	t.PreferredAgentIDs = []string{}
	t.Projects = []Project{}
	unmarshalJSON(prefRaw, &t.PreferredAgentIDs)
	t.Pinned = pinned != 0
	if strings.TrimSpace(archivedRaw) != "" {
		t.Archived = true
		if parsed, pErr := time.Parse(time.RFC3339Nano, archivedRaw); pErr == nil {
			t.ArchivedAt = &parsed
		}
	}
	t.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdRaw)
	t.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedRaw)
	return t, nil
}

func scanMessage(r scanner) (Message, error) {
	var m Message
	var channelRaw, peerDirRaw, senderRaw, statusRaw, attachmentsRaw, toolsRaw, actionRaw, decisionRaw, workRefRaw, eventMetaRaw, usageRaw, createdRaw string
	err := r.Scan(
		&m.ID, &m.TopicID, &m.Seq, &channelRaw, &senderRaw, &m.SenderName, &m.AgentID, &m.RecipientAgentID,
		&m.PeerTopicID, &m.PeerTopicTitle, &peerDirRaw, &m.Content, &attachmentsRaw, &m.Thinking,
		&toolsRaw, &actionRaw, &decisionRaw, &workRefRaw, &eventMetaRaw, &m.RoutingNote, &m.PingReason, &statusRaw,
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
	m.PeerDirection = PeerDirection(peerDirRaw)
	m.SenderType = SenderType(senderRaw)
	m.Status = MessageStatus(statusRaw)
	if attachmentsRaw != "" && attachmentsRaw != "[]" {
		unmarshalJSON(attachmentsRaw, &m.Attachments)
	}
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
	if workRefRaw != "" {
		var wr WorkCardRef
		unmarshalJSON(workRefRaw, &wr)
		m.WorkRef = &wr
	}
	if eventMetaRaw != "" {
		var em EventMeta
		unmarshalJSON(eventMetaRaw, &em)
		m.EventMeta = &em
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
