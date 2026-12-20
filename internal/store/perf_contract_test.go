package store

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

type sqlQueryLog struct {
	mu      sync.Mutex
	queries []string
}

func (l *sqlQueryLog) record(q string) {
	l.mu.Lock()
	l.queries = append(l.queries, q)
	l.mu.Unlock()
}

func (l *sqlQueryLog) reset() {
	l.mu.Lock()
	l.queries = nil
	l.mu.Unlock()
}

func (l *sqlQueryLog) snapshot() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]string, len(l.queries))
	copy(out, l.queries)
	return out
}

type countingDriver struct {
	base driver.Driver
	log  *sqlQueryLog
}

func (d *countingDriver) Open(name string) (driver.Conn, error) {
	c, err := d.base.Open(name)
	if err != nil {
		return nil, err
	}
	return &countingConn{Conn: c, log: d.log}, nil
}

type countingConn struct {
	driver.Conn
	log *sqlQueryLog
}

func (c *countingConn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	c.log.record(query)
	if qc, ok := c.Conn.(driver.QueryerContext); ok {
		return qc.QueryContext(ctx, query, args)
	}
	return nil, driver.ErrSkip
}

func (c *countingConn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	c.log.record(query)
	if pc, ok := c.Conn.(driver.ConnPrepareContext); ok {
		return pc.PrepareContext(ctx, query)
	}
	return c.Conn.Prepare(query)
}

var countingDriverSeq atomic.Int64

func wrapStoreWithQueryCounter(t *testing.T, s *Store) *sqlQueryLog {
	t.Helper()
	log := &sqlQueryLog{}
	drvName := fmt.Sprintf("sqlite-count-%d", countingDriverSeq.Add(1))
	sql.Register(drvName, &countingDriver{base: s.db.Driver(), log: log})
	dsn := fmt.Sprintf("file:%s?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(ON)&_pragma=synchronous(NORMAL)", s.path)
	db, err := sql.Open(drvName, dsn)
	if err != nil {
		t.Fatalf("open counting sqlite: %v", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	oldDB := s.db
	s.db = db
	t.Cleanup(func() {
		_ = db.Close()
		s.db = oldDB
	})
	return log
}

func explainQueryPlan(t *testing.T, s *Store, query string, args ...any) string {
	t.Helper()
	rows, err := s.db.QueryContext(context.Background(), "EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		t.Fatalf("EXPLAIN QUERY PLAN failed: %v\nquery: %s", err, query)
	}
	defer rows.Close()
	var lines []string
	for rows.Next() {
		var id, parent, notused int
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatalf("scan query plan: %v", err)
		}
		lines = append(lines, detail)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("rows err: %v", err)
	}
	return strings.Join(lines, "\n")
}

func TestListTopicsAndAttentionTopicsNoNPlusOneAndIndexPlan(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "scale-200.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	// Create 5 projects.
	projs := make([]Project, 5)
	for i := range projs {
		p, err := st.EnsureProject(ctx, fmt.Sprintf("proj-%d", i), filepath.Join(t.TempDir(), fmt.Sprintf("p%d", i)))
		if err != nil {
			t.Fatalf("ensure project %d: %v", i, err)
		}
		projs[i] = p
	}

	// Seed 200 active topics (197 idle, 2 needs_reply, 1 error) + 5 archived needs_reply topics.
	const activeCount = 200
	attentionIDs := make([]string, 0, 3)
	for i := 0; i < activeCount; i++ {
		status := TopicIdle
		switch i {
		case 17, 109:
			status = TopicNeedsReply
		case 188:
			status = TopicError
		}
		pIDs := []string{projs[i%len(projs)].ID}
		if i%3 == 0 {
			pIDs = append(pIDs, projs[(i+1)%len(projs)].ID)
		}
		tp, err := st.CreateTopic(ctx, Topic{
			Title:             fmt.Sprintf("Topic %03d", i),
			Status:            status,
			LeadAgentID:       "antigravity",
			PreferredAgentIDs: []string{"codex"},
		}, pIDs)
		if err != nil {
			t.Fatalf("create active topic %d: %v", i, err)
		}
		if status == TopicNeedsReply || status == TopicError {
			attentionIDs = append(attentionIDs, tp.ID)
		}
		if _, err := st.CreateMessage(ctx, Message{
			TopicID:    tp.ID,
			Channel:    ChannelPublic,
			SenderType: SenderAgent,
			AgentID:    "antigravity",
			Content:    fmt.Sprintf("reply %d", i),
			Status:     StatusComplete,
		}); err != nil {
			t.Fatalf("create msg %d: %v", i, err)
		}
	}
	for i := 0; i < 5; i++ {
		if _, err := st.CreateTopic(ctx, Topic{
			Title:    fmt.Sprintf("Archived Attention %d", i),
			Status:   TopicNeedsReply,
			Archived: true,
		}, []string{projs[0].ID}); err != nil {
			t.Fatalf("create archived topic %d: %v", i, err)
		}
	}

	// Verify EXPLAIN QUERY PLAN uses the indexed paths (no full table scan on topics for attention query,
	// no temp B-tree sort for ListMessagesPage).
	attPlan := explainQueryPlan(
		t, st,
		`SELECT `+topicSelectCols+` FROM topics t WHERE t.archived_at = '' AND t.status IN ('needs_reply', 'error') `+topicActiveOrderClause,
	)
	if !strings.Contains(attPlan, "idx_topics_archived_status") {
		t.Fatalf("expected ListAttentionTopics query plan to use idx_topics_archived_status, got:\n%s", attPlan)
	}

	pagePlan := explainQueryPlan(
		t, st,
		`SELECT `+st.messageSelectSQL()+` FROM messages WHERE topic_id = ? AND seq < ? AND channel != ? ORDER BY seq DESC LIMIT ?`,
		attentionIDs[0], int64(50), string(ChannelDM), 21,
	)
	if !strings.Contains(pagePlan, "idx_messages_topic_seq") && !strings.Contains(pagePlan, "sqlite_autoindex_messages") {
		t.Fatalf("expected ListMessagesPage query plan to use topic_id/seq index, got:\n%s", pagePlan)
	}
	if strings.Contains(strings.ToUpper(pagePlan), "USE TEMP B-TREE FOR ORDER BY") {
		t.Fatalf("expected ListMessagesPage to avoid temp B-tree sort, got:\n%s", pagePlan)
	}

	// Verify actual participant lookup queries (both batched 1/2/3/200/500 IDs and single-topic)
	// use topic_id index and NEVER fall back to idx_messages_sender_created full agent-message scan.
	singleAgentPlan := explainQueryPlan(
		t, st,
		`SELECT agent_id FROM messages WHERE topic_id = ? AND +sender_type = 'agent' AND agent_id != '' GROUP BY agent_id ORDER BY MIN(seq) ASC`,
		attentionIDs[0],
	)
	if !strings.Contains(singleAgentPlan, "topic_id=?") || strings.Contains(singleAgentPlan, "idx_messages_sender_created") {
		t.Fatalf("single-topic participant query must use topic_id index, got:\n%s", singleAgentPlan)
	}
	for _, n := range []int{2, 3, 200, 500} {
		args := make([]any, n)
		for i := 0; i < n; i++ {
			args[i] = fmt.Sprintf("topic-%03d", i)
		}
		batchPlan := explainQueryPlan(
			t, st,
			`SELECT topic_id, agent_id FROM messages WHERE topic_id IN (`+placeholders(n)+`) AND +sender_type = 'agent' AND agent_id != '' GROUP BY topic_id, agent_id ORDER BY topic_id ASC, MIN(seq) ASC`,
			args...,
		)
		if !strings.Contains(batchPlan, "topic_id=?") || strings.Contains(batchPlan, "idx_messages_sender_created") {
			t.Fatalf("batch(%d) participant query must use topic_id index instead of sender_type scan, got:\n%s", n, batchPlan)
		}
	}

	// Switch to counting DB wrapper to verify exact SQL counts (no N+1).
	qlog := wrapStoreWithQueryCounter(t, st)

	// 1. ListTopics at 200-topic scale must execute constant O(1) queries (3 queries total, 1 topic_projects query).
	qlog.reset()
	allTopics, err := st.ListTopics(ctx)
	if err != nil {
		t.Fatalf("ListTopics: %v", err)
	}
	listQueries := qlog.snapshot()
	if len(allTopics) != activeCount {
		t.Fatalf("expected %d active topics, got %d", activeCount, len(allTopics))
	}
	if len(listQueries) > 4 {
		t.Fatalf("N+1 regression in ListTopics for %d topics: executed %d queries (expected <= 4)", activeCount, len(listQueries))
	}
	topicProjQueries := 0
	for _, q := range listQueries {
		if strings.Contains(q, "topic_projects") {
			topicProjQueries++
		}
	}
	if topicProjQueries != 1 {
		t.Fatalf("expected exactly 1 batched topic_projects query for %d topics, got %d", activeCount, topicProjQueries)
	}
	// Spot-check hydrated projects, unread count, and participants.
	for _, tp := range allTopics {
		if len(tp.Projects) == 0 {
			t.Fatalf("topic %s missing hydrated projects", tp.ID)
		}
		if tp.UnreadCount != 1 {
			t.Fatalf("topic %s expected unreadCount=1, got %d", tp.ID, tp.UnreadCount)
		}
		if len(tp.ParticipantAgentIDs) < 2 {
			t.Fatalf("topic %s expected merged participants, got %v", tp.ID, tp.ParticipantAgentIDs)
		}
	}

	// 2. ListAttentionTopics returns exact same records/order as filtering ListTopics, without full-table message scan.
	expectedAttention := make([]Topic, 0, 3)
	for _, tp := range allTopics {
		if tp.Status == TopicNeedsReply || tp.Status == TopicError {
			expectedAttention = append(expectedAttention, tp)
		}
	}
	qlog.reset()
	gotAttention, err := st.ListAttentionTopics(ctx)
	if err != nil {
		t.Fatalf("ListAttentionTopics: %v", err)
	}
	attQueries := qlog.snapshot()
	if len(gotAttention) != 3 {
		t.Fatalf("expected 3 attention topics, got %d", len(gotAttention))
	}
	if !reflect.DeepEqual(gotAttention, expectedAttention) {
		t.Fatalf("ListAttentionTopics mismatch with ListTopics filter:\ngot=%+v\nwant=%+v", gotAttention, expectedAttention)
	}
	if len(attQueries) > 4 {
		t.Fatalf("ListAttentionTopics executed too many queries: %d", len(attQueries))
	}
	for _, q := range attQueries {
		if strings.Contains(q, "FROM messages") && !strings.Contains(q, "topic_id IN (") && !strings.Contains(q, "m.topic_id = t.id") {
			t.Fatalf("ListAttentionTopics performed unscoped messages query:\n%s", q)
		}
	}

	// 3. When 0 topics need attention, ListAttentionTopics runs only 1 SQL query and never touches messages/topic_projects separately.
	for _, id := range attentionIDs {
		tp, err := st.GetTopic(ctx, id)
		if err != nil {
			t.Fatalf("get topic %s: %v", id, err)
		}
		tp.Status = TopicIdle
		if _, err := st.UpdateTopic(ctx, tp); err != nil {
			t.Fatalf("reset topic %s: %v", id, err)
		}
	}
	qlog.reset()
	emptyAttention, err := st.ListAttentionTopics(ctx)
	if err != nil {
		t.Fatalf("ListAttentionTopics (empty): %v", err)
	}
	emptyQueries := qlog.snapshot()
	if emptyAttention == nil || len(emptyAttention) != 0 {
		t.Fatalf("expected non-nil empty slice, got %#v", emptyAttention)
	}
	if len(emptyQueries) != 1 {
		t.Fatalf("expected exactly 1 SQL query when 0 attention topics exist, got %d:\n%v", len(emptyQueries), emptyQueries)
	}
}

func TestListMessagesPageContract(t *testing.T) {
	ctx := context.Background()
	st, err := Open(filepath.Join(t.TempDir(), "messages-page.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()

	tp, err := st.CreateTopic(ctx, Topic{Title: "Pagination Contract"}, nil)
	if err != nil {
		t.Fatalf("create topic: %v", err)
	}

	// Seed 10 interleaved messages:
	// DM:     seq 1, 3, 5, 6, 9
	// Public: seq 2, 4, 7, 8, 10
	channels := []MessageChannel{
		ChannelDM, ChannelPublic, ChannelDM, ChannelPublic, ChannelDM,
		ChannelDM, ChannelPublic, ChannelPublic, ChannelDM, ChannelPublic,
	}
	for i, ch := range channels {
		if _, err := st.CreateMessage(ctx, Message{
			TopicID:    tp.ID,
			Channel:    ch,
			SenderType: SenderAgent,
			AgentID:    "antigravity",
			Content:    fmt.Sprintf("msg-%d-%s", i+1, ch),
			Status:     StatusComplete,
		}); err != nil {
			t.Fatalf("create msg %d: %v", i+1, err)
		}
	}

	seqsOf := func(msgs []Message) []int64 {
		out := make([]int64, len(msgs))
		for i, m := range msgs {
			out[i] = m.Seq
		}
		return out
	}

	qlog := wrapStoreWithQueryCounter(t, st)

	// 1. ExcludeDM + Limit=2: must filter DM in SQL BEFORE LIMIT so page has full 2 public messages [8, 10].
	qlog.reset()
	p1, err := st.ListMessagesPage(ctx, tp.ID, MessagePageOptions{Limit: 2, ExcludeDM: true})
	if err != nil {
		t.Fatalf("page1: %v", err)
	}
	if !reflect.DeepEqual(seqsOf(p1.Messages), []int64{8, 10}) || !p1.HasMore {
		t.Fatalf("page1 unexpected: seqs=%v hasMore=%v", seqsOf(p1.Messages), p1.HasMore)
	}
	qs := qlog.snapshot()
	if len(qs) != 1 || !strings.Contains(qs[0], "ORDER BY seq DESC LIMIT ?") || !strings.Contains(qs[0], "channel != ?") {
		t.Fatalf("expected single SQL DESC LIMIT query with DM predicate, got %v", qs)
	}

	// 2. Older page beforeSeq=8, Limit=2, ExcludeDM=true -> [4, 7], hasMore=true (seq 2 remains).
	p2, err := st.ListMessagesPage(ctx, tp.ID, MessagePageOptions{BeforeSeq: 8, Limit: 2, ExcludeDM: true})
	if err != nil {
		t.Fatalf("page2: %v", err)
	}
	if !reflect.DeepEqual(seqsOf(p2.Messages), []int64{4, 7}) || !p2.HasMore {
		t.Fatalf("page2 unexpected: seqs=%v hasMore=%v", seqsOf(p2.Messages), p2.HasMore)
	}

	// 3. Final older page beforeSeq=4, Limit=2, ExcludeDM=true -> [2], hasMore=false
	// even though seq 1 is an older DM!
	p3, err := st.ListMessagesPage(ctx, tp.ID, MessagePageOptions{BeforeSeq: 4, Limit: 2, ExcludeDM: true})
	if err != nil {
		t.Fatalf("page3: %v", err)
	}
	if !reflect.DeepEqual(seqsOf(p3.Messages), []int64{2}) || p3.HasMore {
		t.Fatalf("page3 unexpected (older DM must not cause hasMore=true): seqs=%v hasMore=%v", seqsOf(p3.Messages), p3.HasMore)
	}

	// 4. Exact-fit boundary: 5 total public messages, Limit=5 -> hasMore=false (despite seq 1 DM).
	exact, err := st.ListMessagesPage(ctx, tp.ID, MessagePageOptions{Limit: 5, ExcludeDM: true})
	if err != nil {
		t.Fatalf("exact page: %v", err)
	}
	if !reflect.DeepEqual(seqsOf(exact.Messages), []int64{2, 4, 7, 8, 10}) || exact.HasMore {
		t.Fatalf("exact boundary unexpected: seqs=%v hasMore=%v", seqsOf(exact.Messages), exact.HasMore)
	}

	// 5. One-over boundary: Limit=4 -> [4, 7, 8, 10], hasMore=true.
	over, err := st.ListMessagesPage(ctx, tp.ID, MessagePageOptions{Limit: 4, ExcludeDM: true})
	if err != nil {
		t.Fatalf("over page: %v", err)
	}
	if !reflect.DeepEqual(seqsOf(over.Messages), []int64{4, 7, 8, 10}) || !over.HasMore {
		t.Fatalf("over boundary unexpected: seqs=%v hasMore=%v", seqsOf(over.Messages), over.HasMore)
	}

	// 6. Include DM (ExcludeDM=false): Limit=3 -> [8, 9, 10], hasMore=true; beforeSeq=8, Limit=3 -> [5, 6, 7], hasMore=true.
	allP1, err := st.ListMessagesPage(ctx, tp.ID, MessagePageOptions{Limit: 3})
	if err != nil {
		t.Fatalf("allP1: %v", err)
	}
	if !reflect.DeepEqual(seqsOf(allP1.Messages), []int64{8, 9, 10}) || !allP1.HasMore {
		t.Fatalf("allP1 unexpected: seqs=%v hasMore=%v", seqsOf(allP1.Messages), allP1.HasMore)
	}
	allP2, err := st.ListMessagesPage(ctx, tp.ID, MessagePageOptions{BeforeSeq: 8, Limit: 3})
	if err != nil {
		t.Fatalf("allP2: %v", err)
	}
	if !reflect.DeepEqual(seqsOf(allP2.Messages), []int64{5, 6, 7}) || !allP2.HasMore {
		t.Fatalf("allP2 unexpected: seqs=%v hasMore=%v", seqsOf(allP2.Messages), allP2.HasMore)
	}

	// 7. AfterSeq + Limit: only considers rows strictly > AfterSeq.
	afterMore, err := st.ListMessagesPage(ctx, tp.ID, MessagePageOptions{AfterSeq: 4, Limit: 2, ExcludeDM: true})
	if err != nil {
		t.Fatalf("afterMore: %v", err)
	}
	if !reflect.DeepEqual(seqsOf(afterMore.Messages), []int64{8, 10}) || !afterMore.HasMore {
		t.Fatalf("afterMore unexpected: seqs=%v hasMore=%v", seqsOf(afterMore.Messages), afterMore.HasMore)
	}
	afterExact, err := st.ListMessagesPage(ctx, tp.ID, MessagePageOptions{AfterSeq: 7, Limit: 2, ExcludeDM: true})
	if err != nil {
		t.Fatalf("afterExact: %v", err)
	}
	if !reflect.DeepEqual(seqsOf(afterExact.Messages), []int64{8, 10}) || afterExact.HasMore {
		t.Fatalf("afterExact unexpected: seqs=%v hasMore=%v", seqsOf(afterExact.Messages), afterExact.HasMore)
	}

	// 8. Backward compatibility when Limit == 0: returns all matching messages in ascending seq order, hasMore=false.
	fullAll, err := st.ListMessagesPage(ctx, tp.ID, MessagePageOptions{})
	if err != nil {
		t.Fatalf("fullAll: %v", err)
	}
	if len(fullAll.Messages) != 10 || fullAll.HasMore || fullAll.Messages[0].Seq != 1 || fullAll.Messages[9].Seq != 10 {
		t.Fatalf("fullAll unexpected: len=%d hasMore=%v", len(fullAll.Messages), fullAll.HasMore)
	}
	fullPub, err := st.ListMessagesPage(ctx, tp.ID, MessagePageOptions{ExcludeDM: true})
	if err != nil {
		t.Fatalf("fullPub: %v", err)
	}
	if !reflect.DeepEqual(seqsOf(fullPub.Messages), []int64{2, 4, 7, 8, 10}) || fullPub.HasMore {
		t.Fatalf("fullPub unexpected: seqs=%v hasMore=%v", seqsOf(fullPub.Messages), fullPub.HasMore)
	}

	// 9. Empty range returns non-nil empty slice and hasMore=false.
	empty, err := st.ListMessagesPage(ctx, tp.ID, MessagePageOptions{AfterSeq: 8, BeforeSeq: 5, Limit: 10})
	if err != nil {
		t.Fatalf("empty range: %v", err)
	}
	if empty.Messages == nil || len(empty.Messages) != 0 || empty.HasMore {
		t.Fatalf("empty range unexpected: %#v", empty)
	}
}

func TestLegacyDBWithoutArchivedAtColumnUpgradesCleanly(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "legacy-no-archived-at.db")

	// 1. Fresh DB must create idx_topics_archived_status cleanly.
	st, err := Open(dbPath)
	if err != nil {
		t.Fatalf("open fresh store: %v", err)
	}
	created, err := st.CreateTopic(ctx, Topic{Title: "Legacy Topic", Status: TopicNeedsReply, NeedsReplyNote: "请确认"}, nil)
	if err != nil {
		t.Fatalf("create topic: %v", err)
	}
	assertIndexExists := func(s *Store, name string) {
		t.Helper()
		var cnt int
		if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type = 'index' AND name = ?`, name).Scan(&cnt); err != nil {
			t.Fatalf("check index %s: %v", name, err)
		}
		if cnt != 1 {
			t.Fatalf("expected index %s to exist, count=%d", name, cnt)
		}
	}
	assertIndexExists(st, "idx_topics_archived_status")

	// 2. Simulate pre-archived_at legacy database by dropping index and archived_at column.
	if _, err := st.db.ExecContext(ctx, `DROP INDEX IF EXISTS idx_topics_archived_status`); err != nil {
		t.Fatalf("drop index: %v", err)
	}
	if _, err := st.db.ExecContext(ctx, `ALTER TABLE topics DROP COLUMN archived_at`); err != nil {
		t.Fatalf("drop archived_at: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatalf("close legacy db: %v", err)
	}

	// 3. Reopening legacy DB must migrate archived_at before creating idx_topics_archived_status and preserve existing topic.
	upgraded, err := Open(dbPath)
	if err != nil {
		t.Fatalf("reopen legacy DB without archived_at failed: %v", err)
	}
	assertIndexExists(upgraded, "idx_topics_archived_status")
	got, err := upgraded.GetTopic(ctx, created.ID)
	if err != nil || got.Title != "Legacy Topic" || got.Archived {
		t.Fatalf("read legacy topic after upgrade: got=%+v err=%v", got, err)
	}
	att, err := upgraded.ListAttentionTopics(ctx)
	if err != nil || len(att) != 1 || att[0].ID != created.ID {
		t.Fatalf("ListAttentionTopics after upgrade: att=%+v err=%v", att, err)
	}
	if err := upgraded.Close(); err != nil {
		t.Fatalf("close upgraded db: %v", err)
	}

	// 4. Second reopen must remain idempotent.
	reopened, err := Open(dbPath)
	if err != nil {
		t.Fatalf("reopen upgraded DB: %v", err)
	}
	defer reopened.Close()
	assertIndexExists(reopened, "idx_topics_archived_status")
}
