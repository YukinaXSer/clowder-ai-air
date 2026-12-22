package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

func TestHTTPInboxAttentionMessageTargets(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "inbox-targets.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	reg := runtime.NewDefaultRegistry()
	eng := engine.New(st, reg)
	srv := New(st, eng, reg)
	defer srv.Close()
	h := srv.Handler()

	// 1. Ping topic: selects latest public ping_reason message (ignoring DM & later plain replies).
	tpPing, err := st.CreateTopic(ctx, store.Topic{
		Title:          "Ping Topic",
		Status:         store.TopicNeedsReply,
		NeedsReplyNote: "Codex @了你：请确认方案",
		LeadAgentID:    "antigravity",
	}, nil)
	if err != nil {
		t.Fatalf("create ping topic: %v", err)
	}
	pingMsg, err := st.CreateMessage(ctx, store.Message{
		TopicID:    tpPing.ID,
		Channel:    store.ChannelPublic,
		SenderType: store.SenderAgent,
		AgentID:    "codex",
		Content:    "请拍板方案 A/B",
		PingReason: "请确认方案",
		Status:     store.StatusComplete,
	})
	if err != nil {
		t.Fatalf("create ping msg: %v", err)
	}
	if _, err := st.CreateMessage(ctx, store.Message{
		TopicID:    tpPing.ID,
		Channel:    store.ChannelDM,
		SenderType: store.SenderAgent,
		AgentID:    "claude",
		Content:    "dm",
		PingReason: "should-ignore-dm",
		Status:     store.StatusComplete,
	}); err != nil {
		t.Fatalf("create dm msg: %v", err)
	}
	if _, err := st.CreateMessage(ctx, store.Message{
		TopicID:    tpPing.ID,
		Channel:    store.ChannelPublic,
		SenderType: store.SenderAgent,
		AgentID:    "antigravity",
		Content:    "sibling reply without ping",
		Status:     store.StatusComplete,
	}); err != nil {
		t.Fatalf("create sibling msg: %v", err)
	}

	// 2. Error topic: selects latest public error message (ignoring older ping_reason).
	tpErr, err := st.CreateTopic(ctx, store.Topic{
		Title:       "Error Topic",
		Status:      store.TopicError,
		StatusNote:  "执行失败",
		LeadAgentID: "antigravity",
	}, nil)
	if err != nil {
		t.Fatalf("create error topic: %v", err)
	}
	if _, err := st.CreateMessage(ctx, store.Message{
		TopicID:    tpErr.ID,
		Channel:    store.ChannelPublic,
		SenderType: store.SenderAgent,
		AgentID:    "codex",
		Content:    "earlier ping",
		PingReason: "old ping",
		Status:     store.StatusComplete,
	}); err != nil {
		t.Fatalf("create old ping msg: %v", err)
	}
	errMsg, err := st.CreateMessage(ctx, store.Message{
		TopicID:    tpErr.ID,
		Channel:    store.ChannelPublic,
		SenderType: store.SenderAgent,
		AgentID:    "claude",
		ErrorText:  "boom",
		Status:     store.StatusError,
	})
	if err != nil {
		t.Fatalf("create error msg: %v", err)
	}

	// 3. External notify event topic: selects the event message marked as needs_reply.
	tpEvt, err := st.CreateTopic(ctx, store.Topic{
		Title:          "Event Topic",
		Status:         store.TopicNeedsReply,
		NeedsReplyNote: "磁盘告警",
	}, nil)
	if err != nil {
		t.Fatalf("create event topic: %v", err)
	}
	evtMsg, err := st.CreateMessage(ctx, store.Message{
		TopicID:     tpEvt.ID,
		Channel:     store.ChannelPublic,
		SenderType:  store.SenderEvent,
		Content:     "disk 95%",
		RoutingNote: "已标为等你回复",
		Status:      store.StatusComplete,
	})
	if err != nil {
		t.Fatalf("create event msg: %v", err)
	}

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/inbox", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/inbox: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		AttentionTopics []store.Topic `json:"attentionTopics"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode inbox: %v", err)
	}
	byID := make(map[string]store.Topic, len(out.AttentionTopics))
	for _, tp := range out.AttentionTopics {
		byID[tp.ID] = tp
	}
	if got := byID[tpPing.ID]; got.AttentionMessageID != pingMsg.ID || got.AttentionAgentID != "codex" {
		t.Fatalf("ping topic attention target = (%q, %q), want (%q, %q)", got.AttentionMessageID, got.AttentionAgentID, pingMsg.ID, "codex")
	}
	if got := byID[tpErr.ID]; got.AttentionMessageID != errMsg.ID || got.AttentionAgentID != "claude" {
		t.Fatalf("error topic attention target = (%q, %q), want (%q, %q)", got.AttentionMessageID, got.AttentionAgentID, errMsg.ID, "claude")
	}
	if got := byID[tpEvt.ID]; got.AttentionMessageID != evtMsg.ID || got.AttentionAgentID != "" {
		t.Fatalf("event topic attention target = (%q, %q), want (%q, %q)", got.AttentionMessageID, got.AttentionAgentID, evtMsg.ID, "")
	}

	// Verify GetTopic agrees with ListAttentionTopics/inbox.
	gotPing, err := st.GetTopic(ctx, tpPing.ID)
	if err != nil {
		t.Fatalf("GetTopic ping: %v", err)
	}
	if gotPing.AttentionMessageID != pingMsg.ID || gotPing.AttentionAgentID != "codex" {
		t.Fatalf("GetTopic ping attention target = (%q, %q), want (%q, %q)", gotPing.AttentionMessageID, gotPing.AttentionAgentID, pingMsg.ID, "codex")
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

func TestListMessagesStepsSummaryAndDetailContract(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "steps-summary.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer st.Close()
	reg := runtime.NewDefaultRegistry()
	eng := engine.New(st, reg)
	srv := New(st, eng, reg)
	defer srv.Close()
	h := srv.Handler()

	tp, err := st.CreateTopic(ctx, store.Topic{Title: "Heavy Steps Topic"}, nil)
	if err != nil {
		t.Fatalf("create topic: %v", err)
	}
	otherTopic, err := st.CreateTopic(ctx, store.Topic{Title: "Other Topic"}, nil)
	if err != nil {
		t.Fatalf("create other topic: %v", err)
	}

	bigInput := `{"CommandLine":"` + strings.Repeat("echo hello; ", 800) + `"}`
	bigOutput := strings.Repeat("stdout line\n", 1200)
	bigThinking := strings.Repeat("deep reasoning thought ", 80)
	bigToolName := "set -e\n" + strings.Repeat("echo script_line\n", 120)
	exitZero := 0
	ts := time.Now().UTC().Truncate(time.Second)

	doneMsg, err := st.CreateMessage(ctx, store.Message{
		TopicID:    tp.ID,
		Channel:    store.ChannelPublic,
		SenderType: store.SenderAgent,
		AgentID:    "antigravity",
		Content:    "Done prose reply",
		Thinking:   bigThinking,
		Status:     store.StatusComplete,
		ToolEvents: []store.ToolEvent{
			{ID: "th-1", Type: "thinking", ToolName: "Thinking", Output: bigThinking, DurationMS: 420, Timestamp: ts},
			{ID: "t-1", Type: "tool_use", ToolName: "run_command", Input: bigInput, Status: "ok", TextOffset: 0, Timestamp: ts},
			{
				ID:         "t-1",
				Type:       "tool_result",
				ToolName:   "run_command",
				Output:     bigOutput,
				Status:     "ok",
				ExitCode:   &exitZero,
				DurationMS: 1250,
				Images:     []store.ToolImage{{URL: "/api/v1/topics/" + tp.ID + "/attachments/timg_abc", Name: "shot.png"}},
				Timestamp:  ts.Add(time.Second),
			},
			{ID: "t-2", Type: "tool_use", ToolName: bigToolName, Status: "ok", Timestamp: ts.Add(1500 * time.Millisecond)},
			{ID: "st-1", Type: "steer", ToolName: "steer", Input: "用户", Output: "改下方案", RefMessageID: "ref-1", TextOffset: 5, Timestamp: ts.Add(2 * time.Second)},
		},
	})
	if err != nil {
		t.Fatalf("create done msg: %v", err)
	}

	liveMsg, err := st.CreateMessage(ctx, store.Message{
		TopicID:    tp.ID,
		Channel:    store.ChannelPublic,
		SenderType: store.SenderAgent,
		AgentID:    "antigravity",
		Content:    "Streaming...",
		Status:     store.StatusStreaming,
		ToolEvents: []store.ToolEvent{
			{ID: "live-1", Type: "tool_use", ToolName: "run_command", Input: `{"command":"make test"}`, Output: "live tail", Status: "pending", Timestamp: ts},
		},
	})
	if err != nil {
		t.Fatalf("create live msg: %v", err)
	}

	recFull := httptest.NewRecorder()
	h.ServeHTTP(recFull, httptest.NewRequest(http.MethodGet, "/api/v1/topics/"+tp.ID+"/messages?limit=20", nil))
	if recFull.Code != http.StatusOK {
		t.Fatalf("GET full messages: %d %s", recFull.Code, recFull.Body.String())
	}

	recSummary := httptest.NewRecorder()
	h.ServeHTTP(recSummary, httptest.NewRequest(http.MethodGet, "/api/v1/topics/"+tp.ID+"/messages?limit=20&steps=summary", nil))
	if recSummary.Code != http.StatusOK {
		t.Fatalf("GET summary messages: %d %s", recSummary.Code, recSummary.Body.String())
	}
	if recSummary.Body.Len() >= recFull.Body.Len()/4 {
		t.Fatalf("expected summary response (%d bytes) to be much smaller than full (%d bytes)", recSummary.Body.Len(), recFull.Body.Len())
	}

	var sumResp struct {
		Messages []store.Message `json:"messages"`
	}
	if err := json.Unmarshal(recSummary.Body.Bytes(), &sumResp); err != nil {
		t.Fatalf("decode summary: %v", err)
	}
	if len(sumResp.Messages) != 2 {
		t.Fatalf("expected 2 messages, got %d", len(sumResp.Messages))
	}
	gotDone := sumResp.Messages[0]
	if !gotDone.ToolEventsSlimmed {
		t.Fatalf("expected done message to set toolEventsSlimmed=true")
	}
	if len(gotDone.ToolEvents) != 5 {
		t.Fatalf("expected 5 tool events preserved, got %d", len(gotDone.ToolEvents))
	}
	if gotDone.ToolEvents[0].Output != "…" || gotDone.ToolEvents[0].DurationMS != 420 {
		t.Fatalf("expected thinking event slimmed to ellipsis with duration preserved, got %+v", gotDone.ToolEvents[0])
	}
	if gotDone.ToolEvents[1].Input != "" || gotDone.ToolEvents[1].ToolName != "run_command" {
		t.Fatalf("expected tool_use input stripped, got %+v", gotDone.ToolEvents[1])
	}
	if gotDone.ToolEvents[2].Output != "" || len(gotDone.ToolEvents[2].Images) != 1 || gotDone.ToolEvents[2].DurationMS != 1250 {
		t.Fatalf("expected tool_result output stripped while keeping images & duration, got %+v", gotDone.ToolEvents[2])
	}
	if len(gotDone.ToolEvents[3].ToolName) > 80 {
		t.Fatalf("expected oversized toolName truncated in summary, got len=%d", len(gotDone.ToolEvents[3].ToolName))
	}
	if gotDone.ToolEvents[4].Type != "steer" || gotDone.ToolEvents[4].Input != "用户" || gotDone.ToolEvents[4].Output != "改下方案" || gotDone.ToolEvents[4].RefMessageID != "ref-1" {
		t.Fatalf("expected steer event kept intact, got %+v", gotDone.ToolEvents[4])
	}

	gotLive := sumResp.Messages[1]
	if gotLive.ID != liveMsg.ID || gotLive.ToolEventsSlimmed {
		t.Fatalf("expected streaming message not slimmed: %+v", gotLive)
	}
	if len(gotLive.ToolEvents) != 1 || gotLive.ToolEvents[0].Input == "" || gotLive.ToolEvents[0].Output != "live tail" {
		t.Fatalf("expected streaming tool event intact, got %+v", gotLive.ToolEvents)
	}

	// Detail endpoint returns full thinking and toolEvents for the requested message.
	recDetail := httptest.NewRecorder()
	h.ServeHTTP(recDetail, httptest.NewRequest(http.MethodGet, "/api/v1/topics/"+tp.ID+"/messages/"+doneMsg.ID+"/steps", nil))
	if recDetail.Code != http.StatusOK {
		t.Fatalf("GET steps detail: %d %s", recDetail.Code, recDetail.Body.String())
	}
	var detailResp struct {
		MessageID  string            `json:"messageId"`
		Thinking   string            `json:"thinking"`
		ToolEvents []store.ToolEvent `json:"toolEvents"`
	}
	if err := json.Unmarshal(recDetail.Body.Bytes(), &detailResp); err != nil {
		t.Fatalf("decode steps detail: %v", err)
	}
	if detailResp.MessageID != doneMsg.ID || detailResp.Thinking != bigThinking {
		t.Fatalf("unexpected detail header/thinking: id=%s thinkingLen=%d", detailResp.MessageID, len(detailResp.Thinking))
	}
	if len(detailResp.ToolEvents) != 5 || detailResp.ToolEvents[1].Input != bigInput || detailResp.ToolEvents[2].Output != bigOutput || detailResp.ToolEvents[3].ToolName != bigToolName {
		t.Fatalf("expected full toolEvents payload from detail endpoint, got lens %d/%d/%d", len(detailResp.ToolEvents[1].Input), len(detailResp.ToolEvents[2].Output), len(detailResp.ToolEvents[3].ToolName))
	}

	// Cross-topic and unknown message IDs must return 404.
	recCross := httptest.NewRecorder()
	h.ServeHTTP(recCross, httptest.NewRequest(http.MethodGet, "/api/v1/topics/"+otherTopic.ID+"/messages/"+doneMsg.ID+"/steps", nil))
	if recCross.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for cross-topic steps fetch, got %d", recCross.Code)
	}
	recMissing := httptest.NewRecorder()
	h.ServeHTTP(recMissing, httptest.NewRequest(http.MethodGet, "/api/v1/topics/"+tp.ID+"/messages/no-such-msg/steps", nil))
	if recMissing.Code != http.StatusNotFound {
		t.Fatalf("expected 404 for missing message steps fetch, got %d", recMissing.Code)
	}
}
