package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/meow-club/clowder-ai-air/internal/engine"
	"github.com/meow-club/clowder-ai-air/internal/runtime"
	"github.com/meow-club/clowder-ai-air/internal/store"
)

func TestHTTPInboxAttentionTopicsAndResponseShape(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "inbox-contract.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	reg := runtime.NewDefaultRegistry()
	eng := engine.New(st, reg)
	srv := New(st, eng, reg)
	defer srv.Close()
	h := srv.Handler()

	proj, err := st.EnsureProject(ctx, "demo", t.TempDir())
	if err != nil {
		t.Fatalf("ensure project: %v", err)
	}
	for i := 0; i < 40; i++ {
		status := store.TopicIdle
		if i == 5 {
			status = store.TopicNeedsReply
		} else if i == 25 {
			status = store.TopicError
		}
		tp, err := st.CreateTopic(ctx, store.Topic{
			Title:       fmt.Sprintf("T-%02d", i),
			Status:      status,
			LeadAgentID: "antigravity",
		}, []string{proj.ID})
		if err != nil {
			t.Fatalf("create topic %d: %v", i, err)
		}
		if status != store.TopicIdle {
			if _, err := st.CreateMessage(ctx, store.Message{
				TopicID:    tp.ID,
				Channel:    store.ChannelPublic,
				SenderType: store.SenderAgent,
				AgentID:    "codex",
				Content:    "please check",
				Status:     store.StatusComplete,
			}); err != nil {
				t.Fatalf("create msg: %v", err)
			}
		}
	}
	// Archived needs_reply topic must stay excluded from inbox.
	if _, err := st.CreateTopic(ctx, store.Topic{
		Title:    "Archived Needs Reply",
		Status:   store.TopicNeedsReply,
		Archived: true,
	}, []string{proj.ID}); err != nil {
		t.Fatalf("create archived: %v", err)
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/inbox", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/inbox: %d %s", rec.Code, rec.Body.String())
	}

	var out struct {
		PendingApprovals []store.Approval `json:"pendingApprovals"`
		HandledApprovals []store.Approval `json:"handledApprovals"`
		AttentionTopics  []store.Topic    `json:"attentionTopics"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode inbox: %v", err)
	}
	if len(out.AttentionTopics) != 2 {
		t.Fatalf("expected 2 attention topics, got %d: %+v", len(out.AttentionTopics), out.AttentionTopics)
	}
	for _, tp := range out.AttentionTopics {
		if tp.Archived {
			t.Fatalf("archived topic leaked into attentionTopics: %+v", tp)
		}
		if len(tp.Projects) != 1 || tp.Projects[0].ID != proj.ID {
			t.Fatalf("attention topic missing projects: %+v", tp)
		}
		if tp.UnreadCount != 1 {
			t.Fatalf("attention topic expected unreadCount=1, got %d", tp.UnreadCount)
		}
		if len(tp.ParticipantAgentIDs) != 2 {
			t.Fatalf("attention topic expected 2 participants (lead+sender), got %v", tp.ParticipantAgentIDs)
		}
	}
}

func TestHTTPListMessagesSQLPaginationAndDMFiltering(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "msg-page-http.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	reg := runtime.NewDefaultRegistry()
	eng := engine.New(st, reg)
	srv := New(st, eng, reg)
	defer srv.Close()
	h := srv.Handler()

	tp, err := st.CreateTopic(ctx, store.Topic{Title: "DM Flood Pagination"}, nil)
	if err != nil {
		t.Fatalf("create topic: %v", err)
	}

	// seq 1: DM, seq 2: public, seq 3: public, seq 4..8: 5 DMs, seq 9: public
	channels := []store.MessageChannel{
		store.ChannelDM,
		store.ChannelPublic,
		store.ChannelPublic,
		store.ChannelDM, store.ChannelDM, store.ChannelDM, store.ChannelDM, store.ChannelDM,
		store.ChannelPublic,
	}
	for i, ch := range channels {
		if _, err := st.CreateMessage(ctx, store.Message{
			TopicID:    tp.ID,
			Channel:    ch,
			SenderType: store.SenderAgent,
			AgentID:    "antigravity",
			Content:    fmt.Sprintf("m-%d", i+1),
			Status:     store.StatusComplete,
		}); err != nil {
			t.Fatalf("create msg %d: %v", i+1, err)
		}
	}

	// Page 1: compact=1&limit=2 must skip the 5 trailing DMs and return public seq [3, 9] with hasMore=true.
	rec1 := httptest.NewRecorder()
	h.ServeHTTP(rec1, httptest.NewRequest(http.MethodGet, "/api/v1/topics/"+tp.ID+"/messages?compact=1&limit=2", nil))
	if rec1.Code != http.StatusOK {
		t.Fatalf("page1: %d %s", rec1.Code, rec1.Body.String())
	}
	var p1 struct {
		Messages  []store.Message `json:"messages"`
		HasMore   bool            `json:"hasMore"`
		OldestSeq int64           `json:"oldestSeq"`
	}
	if err := json.Unmarshal(rec1.Body.Bytes(), &p1); err != nil {
		t.Fatalf("decode page1: %v", err)
	}
	if len(p1.Messages) != 2 || p1.Messages[0].Seq != 3 || p1.Messages[1].Seq != 9 || !p1.HasMore || p1.OldestSeq != 3 {
		t.Fatalf("unexpected page1: %+v", p1)
	}

	// Page 2: beforeSeq=3&compact=1&limit=2 must return public seq [2] with hasMore=false (seq 1 is DM).
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, httptest.NewRequest(http.MethodGet, "/api/v1/topics/"+tp.ID+"/messages?compact=1&limit=2&beforeSeq=3", nil))
	if rec2.Code != http.StatusOK {
		t.Fatalf("page2: %d %s", rec2.Code, rec2.Body.String())
	}
	var p2 struct {
		Messages  []store.Message `json:"messages"`
		HasMore   bool            `json:"hasMore"`
		OldestSeq int64           `json:"oldestSeq"`
	}
	if err := json.Unmarshal(rec2.Body.Bytes(), &p2); err != nil {
		t.Fatalf("decode page2: %v", err)
	}
	if len(p2.Messages) != 1 || p2.Messages[0].Seq != 2 || p2.HasMore || p2.OldestSeq != 2 {
		t.Fatalf("unexpected page2: %+v", p2)
	}

	// Backward compatibility: omitting limit/beforeSeq/compact returns all 9 messages (including DMs) and omits hasMore.
	recFull := httptest.NewRecorder()
	h.ServeHTTP(recFull, httptest.NewRequest(http.MethodGet, "/api/v1/topics/"+tp.ID+"/messages", nil))
	if recFull.Code != http.StatusOK {
		t.Fatalf("full list: %d %s", recFull.Code, recFull.Body.String())
	}
	var fullRaw map[string]any
	if err := json.Unmarshal(recFull.Body.Bytes(), &fullRaw); err != nil {
		t.Fatalf("decode full: %v", err)
	}
	if _, hasKey := fullRaw["hasMore"]; hasKey {
		t.Fatalf("expected hasMore omitted for legacy full list, got %v", fullRaw["hasMore"])
	}
	msgsAny, _ := fullRaw["messages"].([]any)
	if len(msgsAny) != len(channels) {
		t.Fatalf("expected %d messages for full list, got %d", len(channels), len(msgsAny))
	}

	// Non-existent topic must still return 404.
	rec404 := httptest.NewRecorder()
	h.ServeHTTP(rec404, httptest.NewRequest(http.MethodGet, "/api/v1/topics/nonexistent-topic-id/messages?limit=10", nil))
	if rec404.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for nonexistent topic, got %d %s", rec404.Code, rec404.Body.String())
	}
}

// TestHTTPListEndpointsLimitAndPaginationBudget ensures paginated/capped HTTP list
// endpoints strictly enforce limit parameters under larger datasets rather than returning full tables.
func TestHTTPListEndpointsLimitAndPaginationBudget(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "http-list-budget.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	reg := runtime.NewDefaultRegistry()
	eng := engine.New(st, reg)
	srv := New(st, eng, reg)
	defer srv.Close()
	h := srv.Handler()

	proj, err := st.EnsureProject(ctx, "budget-proj", t.TempDir())
	if err != nil {
		t.Fatalf("ensure project: %v", err)
	}
	tp, err := st.CreateTopic(ctx, store.Topic{Title: "Budget Topic"}, []string{proj.ID})
	if err != nil {
		t.Fatalf("create topic: %v", err)
	}

	const totalMessages = 120
	for i := 0; i < totalMessages; i++ {
		if _, err := st.CreateMessage(ctx, store.Message{
			TopicID:    tp.ID,
			Channel:    store.ChannelPublic,
			SenderType: store.SenderAgent,
			AgentID:    "antigravity",
			Content:    fmt.Sprintf("budget_needle message #%03d", i),
			Status:     store.StatusComplete,
		}); err != nil {
			t.Fatalf("create msg %d: %v", i, err)
		}
	}

	const totalWorks = 60
	for i := 0; i < totalWorks; i++ {
		if _, _, err := st.PublishWork(ctx, store.PublishWorkParams{
			Slug:        fmt.Sprintf("budget-work-%03d", i),
			Title:       fmt.Sprintf("Budget Work %03d", i),
			Kind:        store.WorkKindHTML,
			TopicID:     tp.ID,
			TopicTitle:  tp.Title,
			ProjectName: proj.Name,
			AgentID:     "antigravity",
			AgentName:   "Banban",
			FileName:    "index.html",
			MimeType:    "text/html; charset=utf-8",
		}, func(workID string, version int) (string, int64, error) {
			return fmt.Sprintf("%s/v%d/index.html", workID, version), 32, nil
		}); err != nil {
			t.Fatalf("publish work %d: %v", i, err)
		}
	}

	// 1. Messages endpoint honors limit=15 and sets hasMore=true.
	recMsgs := httptest.NewRecorder()
	h.ServeHTTP(recMsgs, httptest.NewRequest(http.MethodGet, "/api/v1/topics/"+tp.ID+"/messages?compact=1&limit=15", nil))
	if recMsgs.Code != http.StatusOK {
		t.Fatalf("GET messages: %d %s", recMsgs.Code, recMsgs.Body.String())
	}
	var msgResp struct {
		Messages []store.Message `json:"messages"`
		HasMore  bool            `json:"hasMore"`
	}
	if err := json.Unmarshal(recMsgs.Body.Bytes(), &msgResp); err != nil {
		t.Fatalf("decode messages: %v", err)
	}
	if len(msgResp.Messages) != 15 || !msgResp.HasMore {
		t.Fatalf("expected 15 messages with hasMore=true, got len=%d hasMore=%v", len(msgResp.Messages), msgResp.HasMore)
	}

	// 2. Works endpoint honors limit=10.
	recWorks := httptest.NewRecorder()
	h.ServeHTTP(recWorks, httptest.NewRequest(http.MethodGet, "/api/v1/works?limit=10", nil))
	if recWorks.Code != http.StatusOK {
		t.Fatalf("GET works: %d %s", recWorks.Code, recWorks.Body.String())
	}
	var worksResp struct {
		Works []store.Work `json:"works"`
	}
	if err := json.Unmarshal(recWorks.Body.Bytes(), &worksResp); err != nil {
		t.Fatalf("decode works: %v", err)
	}
	if len(worksResp.Works) != 10 {
		t.Fatalf("expected 10 works for limit=10, got %d", len(worksResp.Works))
	}

	// 3. Search endpoint honors limit=12 (and defaults to <=30 when omitted).
	recSearch := httptest.NewRecorder()
	h.ServeHTTP(recSearch, httptest.NewRequest(http.MethodGet, "/api/v1/search?q=budget_needle&limit=12", nil))
	if recSearch.Code != http.StatusOK {
		t.Fatalf("GET search: %d %s", recSearch.Code, recSearch.Body.String())
	}
	var searchResp store.SearchResult
	if err := json.Unmarshal(recSearch.Body.Bytes(), &searchResp); err != nil {
		t.Fatalf("decode search: %v", err)
	}
	if len(searchResp.Messages) != 12 {
		t.Fatalf("expected 12 search hits for limit=12, got %d", len(searchResp.Messages))
	}

	recSearchDefault := httptest.NewRecorder()
	h.ServeHTTP(recSearchDefault, httptest.NewRequest(http.MethodGet, "/api/v1/search?q=budget_needle", nil))
	if recSearchDefault.Code != http.StatusOK {
		t.Fatalf("GET search default: %d %s", recSearchDefault.Code, recSearchDefault.Body.String())
	}
	var searchDefResp store.SearchResult
	if err := json.Unmarshal(recSearchDefault.Body.Bytes(), &searchDefResp); err != nil {
		t.Fatalf("decode search default: %v", err)
	}
	if len(searchDefResp.Messages) > 30 || len(searchDefResp.Messages) == 0 {
		t.Fatalf("expected default search limit in (0, 30], got %d", len(searchDefResp.Messages))
	}
}
