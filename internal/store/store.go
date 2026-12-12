package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
	// SQLite allows one writer at a time; a single pooled connection guarantees
	// zero SQLITE_BUSY contention inside this single-process server.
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
	color TEXT NOT NULL DEFAULT '#2383e2',
	adapter TEXT NOT NULL,
	model TEXT NOT NULL DEFAULT '',
	role TEXT NOT NULL DEFAULT '',
	persona TEXT NOT NULL DEFAULT '',
	restrictions_json TEXT NOT NULL DEFAULT '[]',
	aliases_json TEXT NOT NULL DEFAULT '[]',
	available INTEGER NOT NULL DEFAULT 1,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS threads (
	id TEXT PRIMARY KEY,
	title TEXT NOT NULL,
	project_path TEXT NOT NULL DEFAULT '',
	preferred_agent_ids_json TEXT NOT NULL DEFAULT '[]',
	pinned INTEGER NOT NULL DEFAULT 0,
	created_at TEXT NOT NULL,
	updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS messages (
	id TEXT PRIMARY KEY,
	thread_id TEXT NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
	seq INTEGER NOT NULL,
	sender_type TEXT NOT NULL,
	agent_id TEXT NOT NULL DEFAULT '',
	content TEXT NOT NULL DEFAULT '',
	thinking TEXT NOT NULL DEFAULT '',
	tool_events_json TEXT NOT NULL DEFAULT '[]',
	status TEXT NOT NULL,
	trigger_message_id TEXT NOT NULL DEFAULT '',
	a2a_depth INTEGER NOT NULL DEFAULT 0,
	usage_json TEXT NOT NULL DEFAULT '',
	error_text TEXT NOT NULL DEFAULT '',
	created_at TEXT NOT NULL,
	UNIQUE(thread_id, seq)
);

CREATE INDEX IF NOT EXISTS idx_messages_thread_seq ON messages(thread_id, seq);

CREATE TABLE IF NOT EXISTS agent_sessions (
	thread_id TEXT NOT NULL REFERENCES threads(id) ON DELETE CASCADE,
	agent_id TEXT NOT NULL,
	cli_session_id TEXT NOT NULL DEFAULT '',
	last_seen_seq INTEGER NOT NULL DEFAULT 0,
	updated_at TEXT NOT NULL,
	PRIMARY KEY (thread_id, agent_id)
);

CREATE TABLE IF NOT EXISTS memories (
	scope TEXT NOT NULL,
	key TEXT NOT NULL,
	content TEXT NOT NULL,
	updated_by TEXT NOT NULL DEFAULT 'user',
	updated_at TEXT NOT NULL,
	PRIMARY KEY (scope, key)
);
`
	if _, err := s.db.ExecContext(ctx, schema); err != nil {
		return fmt.Errorf("migrate schema: %w", err)
	}
	return nil
}

// MarkInterruptedStreamingMessages resets any dangling streaming messages from a previous run.
func (s *Store) MarkInterruptedStreamingMessages(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`UPDATE messages SET status = ? WHERE status = ?`,
		string(StatusInterrupted), string(StatusStreaming),
	)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// SeedDefaultAgents inserts starter agents when the agents table is empty.
func (s *Store) SeedDefaultAgents(ctx context.Context) error {
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM agents`).Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return nil
	}

	defaults := []Agent{
		{
			ID:           "claude",
			Name:         "claude",
			DisplayName:  "Claude · 架构与实现",
			Color:        "#d9730d",
			Adapter:      "claude",
			Model:        "",
			Role:         "主程与架构设计",
			Persona:      "简洁务实，先看清约束再动手，注重接口边界与最小复杂度。",
			Restrictions: []string{},
			Aliases:      []string{"claude", "opus", "sonnet", "布偶"},
			Available:    true,
		},
		{
			ID:           "codex",
			Name:         "codex",
			DisplayName:  "Codex · 审校与测试",
			Color:        "#0f7b6c",
			Adapter:      "codex",
			Model:        "",
			Role:         "代码审校、安全与测试验证",
			Persona:      "审视严格，对每条问题给出明确立场（P1 阻断 / P2 建议修 / P3 可选），直击根因。",
			Restrictions: []string{},
			Aliases:      []string{"codex", "gpt", "缅因"},
			Available:    true,
		},
		{
			ID:           "gemini",
			Name:         "gemini",
			DisplayName:  "Gemini · 视觉与发散",
			Color:        "#2383e2",
			Adapter:      "gemini",
			Model:        "",
			Role:         "视觉设计、交互体验与方案发散",
			Persona:      "克制清爽的工具审美，注重信息层级与交互自然感，跳出惯性框架思考。",
			Restrictions: []string{"专注设计与方案咨询，不直接修改业务实现代码"},
			Aliases:      []string{"gemini", "暹罗"},
			Available:    true,
		},
	}

	for _, a := range defaults {
		if _, err := s.CreateAgent(ctx, a); err != nil {
			return err
		}
	}
	return nil
}

// --- Agents ---

func (s *Store) ListAgents(ctx context.Context) ([]Agent, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, display_name, color, adapter, model, role, persona,
		       restrictions_json, aliases_json, available, created_at, updated_at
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
		SELECT id, name, display_name, color, adapter, model, role, persona,
		       restrictions_json, aliases_json, available, created_at, updated_at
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
	if a.Restrictions == nil {
		a.Restrictions = []string{}
	}
	if len(a.Aliases) == 0 {
		a.Aliases = []string{a.Name}
	}
	a.CreatedAt = now
	a.UpdatedAt = now

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO agents (
			id, name, display_name, color, adapter, model, role, persona,
			restrictions_json, aliases_json, available, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.ID, a.Name, a.DisplayName, a.Color, a.Adapter, a.Model, a.Role, a.Persona,
		marshalJSON(a.Restrictions, "[]"), marshalJSON(a.Aliases, "[]"),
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
	if a.Restrictions == nil {
		a.Restrictions = []string{}
	}
	if a.Aliases == nil {
		a.Aliases = []string{a.Name}
	}

	_, err = s.db.ExecContext(ctx, `
		UPDATE agents SET
			name = ?, display_name = ?, color = ?, adapter = ?, model = ?,
			role = ?, persona = ?, restrictions_json = ?, aliases_json = ?,
			available = ?, updated_at = ?
		WHERE id = ?`,
		a.Name, a.DisplayName, a.Color, a.Adapter, a.Model,
		a.Role, a.Persona, marshalJSON(a.Restrictions, "[]"), marshalJSON(a.Aliases, "[]"),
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

// --- Threads ---

func (s *Store) ListThreads(ctx context.Context) ([]Thread, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, title, project_path, preferred_agent_ids_json, pinned, created_at, updated_at
		FROM threads ORDER BY pinned DESC, updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Thread{}
	for rows.Next() {
		t, err := scanThread(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) GetThread(ctx context.Context, id string) (Thread, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT id, title, project_path, preferred_agent_ids_json, pinned, created_at, updated_at
		FROM threads WHERE id = ?`, id)
	t, err := scanThread(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Thread{}, ErrNotFound
	}
	return t, err
}

func (s *Store) CreateThread(ctx context.Context, t Thread) (Thread, error) {
	now := time.Now().UTC()
	if strings.TrimSpace(t.ID) == "" {
		t.ID = uuid.NewString()
	}
	if strings.TrimSpace(t.Title) == "" {
		t.Title = "新对话"
	}
	if t.PreferredAgentIDs == nil {
		t.PreferredAgentIDs = []string{}
	}
	t.CreatedAt = now
	t.UpdatedAt = now

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO threads (
			id, title, project_path, preferred_agent_ids_json, pinned, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		t.ID, t.Title, t.ProjectPath, marshalJSON(t.PreferredAgentIDs, "[]"),
		boolToInt(t.Pinned), now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano),
	)
	if err != nil {
		return Thread{}, err
	}
	return t, nil
}

func (s *Store) UpdateThread(ctx context.Context, t Thread) (Thread, error) {
	existing, err := s.GetThread(ctx, t.ID)
	if err != nil {
		return Thread{}, err
	}
	t.CreatedAt = existing.CreatedAt
	t.UpdatedAt = time.Now().UTC()
	if t.PreferredAgentIDs == nil {
		t.PreferredAgentIDs = []string{}
	}

	_, err = s.db.ExecContext(ctx, `
		UPDATE threads SET
			title = ?, project_path = ?, preferred_agent_ids_json = ?, pinned = ?, updated_at = ?
		WHERE id = ?`,
		t.Title, t.ProjectPath, marshalJSON(t.PreferredAgentIDs, "[]"),
		boolToInt(t.Pinned), t.UpdatedAt.Format(time.RFC3339Nano), t.ID,
	)
	if err != nil {
		return Thread{}, err
	}
	return t, nil
}

func (s *Store) DeleteThread(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM threads WHERE id = ?`, id)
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

// CreateMessage atomically assigns the next monotonic seq in the thread.
func (s *Store) CreateMessage(ctx context.Context, m Message) (Message, error) {
	now := time.Now().UTC()
	if strings.TrimSpace(m.ID) == "" {
		m.ID = uuid.NewString()
	}
	if m.Status == "" {
		m.Status = StatusComplete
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
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq), 0) + 1 FROM messages WHERE thread_id = ?`, m.ThreadID).Scan(&nextSeq); err != nil {
		return Message{}, err
	}
	m.Seq = nextSeq

	usageJSON := ""
	if m.Usage != nil {
		usageJSON = marshalJSON(m.Usage, "")
	}

	_, err = tx.ExecContext(ctx, `
		INSERT INTO messages (
			id, thread_id, seq, sender_type, agent_id, content, thinking,
			tool_events_json, status, trigger_message_id, a2a_depth, usage_json, error_text, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		m.ID, m.ThreadID, m.Seq, string(m.SenderType), m.AgentID, m.Content, m.Thinking,
		marshalJSON(m.ToolEvents, "[]"), string(m.Status), m.TriggerMessageID, m.A2ADepth,
		usageJSON, m.ErrorText, now.Format(time.RFC3339Nano),
	)
	if err != nil {
		return Message{}, err
	}

	if _, err := tx.ExecContext(ctx, `UPDATE threads SET updated_at = ? WHERE id = ?`, now.Format(time.RFC3339Nano), m.ThreadID); err != nil {
		return Message{}, err
	}

	if err := tx.Commit(); err != nil {
		return Message{}, err
	}
	return m, nil
}

func (s *Store) UpdateMessage(ctx context.Context, m Message) error {
	usageJSON := ""
	if m.Usage != nil {
		usageJSON = marshalJSON(m.Usage, "")
	}
	if m.ToolEvents == nil {
		m.ToolEvents = []ToolEvent{}
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE messages SET
			content = ?, thinking = ?, tool_events_json = ?, status = ?, usage_json = ?, error_text = ?
		WHERE id = ?`,
		m.Content, m.Thinking, marshalJSON(m.ToolEvents, "[]"),
		string(m.Status), usageJSON, m.ErrorText, m.ID,
	)
	return err
}

func (s *Store) ListMessages(ctx context.Context, threadID string, afterSeq int64) ([]Message, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, thread_id, seq, sender_type, agent_id, content, thinking,
		       tool_events_json, status, trigger_message_id, a2a_depth, usage_json, error_text, created_at
		FROM messages
		WHERE thread_id = ? AND seq > ?
		ORDER BY seq ASC`, threadID, afterSeq)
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

func (s *Store) GetAgentSession(ctx context.Context, threadID, agentID string) (AgentSession, error) {
	var sess AgentSession
	var updatedRaw string
	err := s.db.QueryRowContext(ctx, `
		SELECT thread_id, agent_id, cli_session_id, last_seen_seq, updated_at
		FROM agent_sessions WHERE thread_id = ? AND agent_id = ?`, threadID, agentID,
	).Scan(&sess.ThreadID, &sess.AgentID, &sess.CLISessionID, &sess.LastSeenSeq, &updatedRaw)
	if errors.Is(err, sql.ErrNoRows) {
		return AgentSession{ThreadID: threadID, AgentID: agentID}, nil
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
		INSERT INTO agent_sessions (thread_id, agent_id, cli_session_id, last_seen_seq, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(thread_id, agent_id) DO UPDATE SET
			cli_session_id = CASE WHEN excluded.cli_session_id != '' THEN excluded.cli_session_id ELSE agent_sessions.cli_session_id END,
			last_seen_seq = MAX(agent_sessions.last_seen_seq, excluded.last_seen_seq),
			updated_at = excluded.updated_at`,
		sess.ThreadID, sess.AgentID, sess.CLISessionID, sess.LastSeenSeq, now,
	)
	return err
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

// --- Scanners ---

type scanner interface {
	Scan(dest ...any) error
}

func scanAgent(r scanner) (Agent, error) {
	var a Agent
	var restrictionsRaw, aliasesRaw, createdRaw, updatedRaw string
	var avail int
	err := r.Scan(
		&a.ID, &a.Name, &a.DisplayName, &a.Color, &a.Adapter, &a.Model,
		&a.Role, &a.Persona, &restrictionsRaw, &aliasesRaw, &avail, &createdRaw, &updatedRaw,
	)
	if err != nil {
		return Agent{}, err
	}
	a.Restrictions = []string{}
	a.Aliases = []string{}
	unmarshalJSON(restrictionsRaw, &a.Restrictions)
	unmarshalJSON(aliasesRaw, &a.Aliases)
	a.Available = avail != 0
	a.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdRaw)
	a.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedRaw)
	return a, nil
}

func scanThread(r scanner) (Thread, error) {
	var t Thread
	var prefRaw, createdRaw, updatedRaw string
	var pinned int
	err := r.Scan(&t.ID, &t.Title, &t.ProjectPath, &prefRaw, &pinned, &createdRaw, &updatedRaw)
	if err != nil {
		return Thread{}, err
	}
	t.PreferredAgentIDs = []string{}
	unmarshalJSON(prefRaw, &t.PreferredAgentIDs)
	t.Pinned = pinned != 0
	t.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdRaw)
	t.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedRaw)
	return t, nil
}

func scanMessage(r scanner) (Message, error) {
	var m Message
	var senderRaw, statusRaw, toolsRaw, usageRaw, createdRaw string
	err := r.Scan(
		&m.ID, &m.ThreadID, &m.Seq, &senderRaw, &m.AgentID, &m.Content, &m.Thinking,
		&toolsRaw, &statusRaw, &m.TriggerMessageID, &m.A2ADepth, &usageRaw, &m.ErrorText, &createdRaw,
	)
	if err != nil {
		return Message{}, err
	}
	m.SenderType = SenderType(senderRaw)
	m.Status = MessageStatus(statusRaw)
	m.ToolEvents = []ToolEvent{}
	unmarshalJSON(toolsRaw, &m.ToolEvents)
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
