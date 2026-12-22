package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/meow-club/clowder-ai-air/internal/companion"
	"github.com/meow-club/clowder-ai-air/internal/engine"
	"github.com/meow-club/clowder-ai-air/internal/friends"
	"github.com/meow-club/clowder-ai-air/internal/memory"
	"github.com/meow-club/clowder-ai-air/internal/runtime"
	"github.com/meow-club/clowder-ai-air/internal/store"
)

func TestDeleteAgentCleansUpActiveReferencesEndToEnd(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	ctx := context.Background()
	if _, err := st.CreateAgent(ctx, store.Agent{
		ID: "lead-cat", Name: "LeadCat", DisplayName: "LeadCat", Adapter: "mock", Available: true,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateAgent(ctx, store.Agent{
		ID: "backup-cat", Name: "BackupCat", DisplayName: "BackupCat", Adapter: "mock", Available: true,
	}); err != nil {
		t.Fatal(err)
	}

	reg := runtime.NewDefaultRegistry()
	eng := engine.New(st, reg)
	srv := New(st, eng, reg)
	defer srv.Close()
	srv.SetCompanionManager(companion.NewManager(filepath.Join(dir, "companion"), st, eng, reg))
	srv.SetMemoryDir(filepath.Join(dir, "memory"))

	frMgr, err := friends.NewManager(filepath.Join(dir, "friends.json"), nil, func(ctx context.Context) ([]store.Agent, error) {
		return st.ListResolvedAgents(ctx)
	})
	if err != nil {
		t.Fatal(err)
	}
	defer frMgr.Close()
	srv.SetFriendsManager(frMgr)

	defaultCat := "lead-cat"
	exposed := []string{"lead-cat", "backup-cat"}
	if _, err := frMgr.UpdateProfile(ctx, nil, &defaultCat, &exposed, nil, nil, nil); err != nil {
		t.Fatal(err)
	}

	if _, err := srv.memory.SetConfig(ctx, memory.Config{
		Enabled:              true,
		DreamEnabled:         true,
		DreamIntervalMinutes: 60,
		AgentID:              "lead-cat",
	}); err != nil {
		t.Fatal(err)
	}

	// Initialize companion and bind lead-cat as main cat + specific visibility memory.
	if _, err := srv.companion.EnsureReady(ctx); err != nil {
		t.Fatal(err)
	}
	mainID := "lead-cat"
	if _, err := srv.companion.UpdateConfig(ctx, companion.UpdateConfigInput{MainAgentID: &mainID}); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.companion.CreateMemory(ctx, companion.CreateMemoryInput{
		Title:         "定向记忆",
		Prompt:        "p",
		VisibleAgents: []string{"lead-cat", "backup-cat"},
		Content:       "hello",
	}); err != nil {
		t.Fatal(err)
	}

	// Create two topics:
	// - tpEndless: references lead-cat as lead + endlessMode + preferred + agentEfforts.
	// - tpApprovals: non-endless topic carrying pending approvals proposed by lead-cat.
	tpEndless, err := st.CreateTopic(ctx, store.Topic{
		Title:             "Issue 242 Endless Topic",
		LeadAgentID:       "lead-cat",
		EndlessMode:       true,
		EndlessRounds:     2,
		PreferredAgentIDs: []string{"lead-cat", "backup-cat"},
		AgentEfforts:      map[string]string{"lead-cat": "high", "backup-cat": "medium"},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertAgentSession(ctx, store.AgentSession{
		TopicID: tpEndless.ID, AgentID: "lead-cat", CLISessionID: "sess-lead", LastSeenSeq: 1,
	}); err != nil {
		t.Fatal(err)
	}
	tpApprovals, err := st.CreateTopic(ctx, store.Topic{
		Title:       "Issue 242 Approvals Topic",
		LeadAgentID: "lead-cat",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}

	// Create schedules referencing lead-cat (solo & shared).
	schedSolo, err := st.CreateSchedule(ctx, store.Schedule{
		Name: "Solo Cron", CronExpr: "0 9 * * *", Prompt: "check", AgentIDs: []string{"lead-cat"}, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	schedShared, err := st.CreateSchedule(ctx, store.Schedule{
		Name: "Shared Cron", CronExpr: "0 10 * * *", Prompt: "check", AgentIDs: []string{"lead-cat", "backup-cat"}, Enabled: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Create ingress source referencing lead-cat.
	if _, err := st.CreateIngressSource(ctx, store.IngressSourceSecret{
		IngressSource: store.IngressSource{
			ID:             "ing-242",
			Name:           "Webhook 242",
			DefaultTargets: []string{"lead-cat", "backup-cat"},
			DefaultMode:    store.EventModeWake,
			Enabled:        true,
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Create pending approvals proposed by lead-cat (one decision, one schedule.create with lead-cat in agentIds).
	decisionApr, err := eng.CreateApproval(ctx, engine.CreateApprovalInput{
		TopicID:     tpApprovals.ID,
		FromAgentID: "lead-cat",
		Kind:        store.ApprovalKindDecision,
		ActionType:  "decision.choice",
		Title:       "Choose path",
		Options:     []store.ApprovalOption{{ID: "opt-a", Label: "Path A", Recommended: true}},
	})
	if err != nil {
		t.Fatal(err)
	}
	schedPayload, _ := json.Marshal(map[string]any{
		"name":     "Pending Cron",
		"cronExpr": "0 12 * * *",
		"prompt":   "run pending",
		"agentIds": []string{"lead-cat", "backup-cat"},
	})
	schedApr, err := eng.CreateApproval(ctx, engine.CreateApprovalInput{
		TopicID:     tpApprovals.ID,
		FromAgentID: "lead-cat",
		Kind:        store.ApprovalKindAction,
		ActionType:  "schedule.create",
		Title:       "Create pending cron",
		Payload:     schedPayload,
	})
	if err != nil {
		t.Fatal(err)
	}

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Subscribe to global SSE to assert live notifications.
	sseCh, unsub := eng.Broker().Subscribe(engine.GlobalTopicKey)
	defer unsub()

	// DELETE /api/v1/agents/lead-cat -> 204
	delReq, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/v1/agents/lead-cat", nil)
	delResp, err := http.DefaultClient.Do(delReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = delResp.Body.Close()
	if delResp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE agent: want 204, got %d", delResp.StatusCode)
	}

	// Second delete -> 404
	delReq2, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/v1/agents/lead-cat", nil)
	delResp2, err := http.DefaultClient.Do(delReq2)
	if err != nil {
		t.Fatal(err)
	}
	_ = delResp2.Body.Close()
	if delResp2.StatusCode != http.StatusNotFound {
		t.Fatalf("second DELETE agent: want 404, got %d", delResp2.StatusCode)
	}

	// Verify SSE events emitted for live UI sync.
	wantEvents := map[string]bool{
		"topic_updated":     false,
		"schedules_changed": false,
		"companion_updated": false,
		"agents_changed":    false,
	}
	deadline := time.After(2 * time.Second)
	for {
		allSeen := true
		for _, ok := range wantEvents {
			if !ok {
				allSeen = false
				break
			}
		}
		if allSeen {
			break
		}
		select {
		case ev := <-sseCh:
			if _, tracked := wantEvents[ev.Type]; tracked {
				wantEvents[ev.Type] = true
			}
		case <-deadline:
			t.Fatalf("missing expected SSE events after DELETE agent: %+v", wantEvents)
		}
	}

	// 1. GET /api/v1/topics: no ghost leadAgentId, endlessMode off, preferred & efforts cleaned.
	topicsResp, err := http.Get(ts.URL + "/api/v1/topics")
	if err != nil {
		t.Fatal(err)
	}
	var topicsBody struct {
		Topics []store.Topic `json:"topics"`
	}
	if err := json.NewDecoder(topicsResp.Body).Decode(&topicsBody); err != nil {
		t.Fatal(err)
	}
	_ = topicsResp.Body.Close()
	var foundTopic *store.Topic
	for i := range topicsBody.Topics {
		if topicsBody.Topics[i].ID == tpEndless.ID {
			foundTopic = &topicsBody.Topics[i]
			break
		}
	}
	if foundTopic == nil {
		t.Fatalf("topic %s not found in GET /api/v1/topics", tpEndless.ID)
	}
	if foundTopic.LeadAgentID != "" || foundTopic.EndlessMode {
		t.Fatalf("expected cleaned lead & endlessMode=false, got lead=%q endless=%v", foundTopic.LeadAgentID, foundTopic.EndlessMode)
	}
	if !reflect.DeepEqual(foundTopic.PreferredAgentIDs, []string{"backup-cat"}) {
		t.Fatalf("expected preferredAgentIds=[backup-cat], got %v", foundTopic.PreferredAgentIDs)
	}
	if !reflect.DeepEqual(foundTopic.AgentEfforts, map[string]string{"backup-cat": "medium"}) {
		t.Fatalf("expected agentEfforts={backup-cat:medium}, got %v", foundTopic.AgentEfforts)
	}

	// 2. POST /api/v1/topics/{id}/routing/preview falls back cleanly to backup-cat.
	previewResp, err := http.Post(ts.URL+"/api/v1/topics/"+tpEndless.ID+"/routing/preview", "application/json", bytes.NewReader([]byte(`{"content":"hello"}`)))
	if err != nil {
		t.Fatal(err)
	}
	var preview engine.RoutingDecision
	if err := json.NewDecoder(previewResp.Body).Decode(&preview); err != nil {
		t.Fatal(err)
	}
	_ = previewResp.Body.Close()
	if !reflect.DeepEqual(preview.TargetAgentIDs, []string{"backup-cat"}) {
		t.Fatalf("expected routing preview targetAgentIds=[backup-cat], got %+v", preview)
	}

	// 3. GET /api/v1/schedules: no ghost agent IDs remain.
	schedResp, err := http.Get(ts.URL + "/api/v1/schedules")
	if err != nil {
		t.Fatal(err)
	}
	var schedBody struct {
		Schedules []store.Schedule `json:"schedules"`
	}
	if err := json.NewDecoder(schedResp.Body).Decode(&schedBody); err != nil {
		t.Fatal(err)
	}
	_ = schedResp.Body.Close()
	bySchedID := map[string]store.Schedule{}
	for _, sc := range schedBody.Schedules {
		bySchedID[sc.ID] = sc
	}
	if len(bySchedID[schedSolo.ID].AgentIDs) != 0 {
		t.Fatalf("expected solo schedule agentIds=[], got %v", bySchedID[schedSolo.ID].AgentIDs)
	}
	if !reflect.DeepEqual(bySchedID[schedShared.ID].AgentIDs, []string{"backup-cat"}) {
		t.Fatalf("expected shared schedule agentIds=[backup-cat], got %v", bySchedID[schedShared.ID].AgentIDs)
	}

	// 4. GET /api/v1/ingress/sources: defaultTargets cleaned.
	ingResp, err := http.Get(ts.URL + "/api/v1/ingress/sources")
	if err != nil {
		t.Fatal(err)
	}
	var ingBody struct {
		Sources []store.IngressSource `json:"sources"`
	}
	if err := json.NewDecoder(ingResp.Body).Decode(&ingBody); err != nil {
		t.Fatal(err)
	}
	_ = ingResp.Body.Close()
	if len(ingBody.Sources) != 1 || !reflect.DeepEqual(ingBody.Sources[0].DefaultTargets, []string{"backup-cat"}) {
		t.Fatalf("expected ingress defaultTargets=[backup-cat], got %+v", ingBody.Sources)
	}

	// 5. GET /api/v1/companion: mainAgentId reassigned to backup-cat & memory visibility cleaned.
	compResp, err := http.Get(ts.URL + "/api/v1/companion")
	if err != nil {
		t.Fatal(err)
	}
	var compSnap companion.Snapshot
	if err := json.NewDecoder(compResp.Body).Decode(&compSnap); err != nil {
		t.Fatal(err)
	}
	_ = compResp.Body.Close()
	if compSnap.Config.MainAgentID != "backup-cat" {
		t.Fatalf("expected companion mainAgentId=backup-cat, got %q", compSnap.Config.MainAgentID)
	}
	for _, mem := range compSnap.Memories {
		for _, vid := range mem.VisibleAgents {
			if vid == "lead-cat" {
				t.Fatalf("found deleted lead-cat in companion memory %q visibility: %v", mem.Title, mem.VisibleAgents)
			}
		}
	}

	// 6. Friends & memory subsystem configs cleaned.
	frSnap := frMgr.Snapshot(ctx)
	if frSnap.Profile.DefaultCatID == "lead-cat" {
		t.Fatalf("expected friends defaultCatId not lead-cat, got %+v", frSnap.Profile)
	}
	for _, cid := range frSnap.Profile.ExposedCatIDs {
		if cid == "lead-cat" {
			t.Fatalf("expected lead-cat removed from friends exposedCatIds, got %v", frSnap.Profile.ExposedCatIDs)
		}
	}
	memSt, err := srv.memory.Status(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if memSt.Config.AgentID != "" || memSt.Config.Enabled || memSt.Config.DreamEnabled {
		t.Fatalf("expected memory config disabled & agentId cleared, got %+v", memSt.Config)
	}

	// 7. Pending approvals proposed by deleted lead-cat resolve cleanly:
	//    - decision approval resolves without crashing or marking topic as error.
	resDecResp, err := http.Post(
		ts.URL+"/api/v1/approvals/"+decisionApr.ID+"/resolve",
		"application/json",
		bytes.NewReader([]byte(`{"decision":"choose","option":"opt-a"}`)),
	)
	if err != nil {
		t.Fatal(err)
	}
	_ = resDecResp.Body.Close()
	if resDecResp.StatusCode != http.StatusOK {
		t.Fatalf("resolve decision approval: want 200, got %d", resDecResp.StatusCode)
	}
	//    - schedule.create approval strips deleted lead-cat before persisting the new schedule.
	resSchedResp, err := http.Post(
		ts.URL+"/api/v1/approvals/"+schedApr.ID+"/resolve",
		"application/json",
		bytes.NewReader([]byte(`{"decision":"approve"}`)),
	)
	if err != nil {
		t.Fatal(err)
	}
	var resolvedSchedApr store.Approval
	if err := json.NewDecoder(resSchedResp.Body).Decode(&resolvedSchedApr); err != nil {
		t.Fatal(err)
	}
	_ = resSchedResp.Body.Close()
	if resSchedResp.StatusCode != http.StatusOK || resolvedSchedApr.ExecStatus != store.ApprovalExecSucceeded {
		t.Fatalf("resolve schedule approval failed: status=%d apr=%+v", resSchedResp.StatusCode, resolvedSchedApr)
	}
	eng.Wait()

	finalTopic, err := st.GetTopic(ctx, tpApprovals.ID)
	if err != nil {
		t.Fatal(err)
	}
	if finalTopic.Status == store.TopicError {
		t.Fatalf("expected topic not marked error after resolving deleted agent approval, note=%q", finalTopic.StatusNote)
	}

	allSchedules, err := st.ListSchedules(ctx)
	if err != nil {
		t.Fatal(err)
	}
	foundPendingCron := false
	for _, sc := range allSchedules {
		if sc.Name == "Pending Cron" {
			foundPendingCron = true
			if !reflect.DeepEqual(sc.AgentIDs, []string{"backup-cat"}) {
				t.Fatalf("expected approved schedule to strip deleted lead-cat, got %v", sc.AgentIDs)
			}
		}
	}
	if !foundPendingCron {
		t.Fatal("expected Pending Cron to be created after approval")
	}
}

func TestDeleteRunningAgentCancelsTurnAndAvoidsGhostSessionWriteback(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "running.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	ctx := context.Background()
	if _, err := st.CreateAgent(ctx, store.Agent{
		ID: "runner-cat", Name: "Runner", DisplayName: "Runner", Adapter: "mock", Available: true,
	}); err != nil {
		t.Fatal(err)
	}
	tp, err := st.CreateTopic(ctx, store.Topic{Title: "Active Turn", LeadAgentID: "runner-cat"}, nil)
	if err != nil {
		t.Fatal(err)
	}

	started := make(chan struct{})
	mock := runtime.NewMockRunner()
	mock.Handler = func(runCtx context.Context, _ runtime.RunRequest, emit func(runtime.Event)) {
		emit(runtime.Event{Kind: runtime.EventSessionInit, SessionID: "sess-inflight"})
		emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "working..."})
		close(started)
		<-runCtx.Done()
		emit(runtime.Event{Kind: runtime.EventError, Err: runCtx.Err().Error()})
	}
	reg := runtime.NewDefaultRegistry()
	reg.Register("mock", mock)
	eng := engine.New(st, reg)
	srv := New(st, eng, reg)
	defer srv.Close()

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	if _, err := eng.PostUserMessage(ctx, engine.PostInput{TopicID: tp.ID, Content: "start long job"}); err != nil {
		t.Fatal(err)
	}

	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for running turn to start")
	}

	delReq, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/v1/agents/runner-cat", nil)
	delResp, err := http.DefaultClient.Do(delReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = delResp.Body.Close()
	if delResp.StatusCode != http.StatusNoContent {
		t.Fatalf("DELETE running agent: want 204, got %d", delResp.StatusCode)
	}

	waitCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := eng.WaitContext(waitCtx); err != nil {
		t.Fatalf("running turn did not cancel cleanly after agent delete: %v", err)
	}

	sess, err := st.GetAgentSession(ctx, tp.ID, "runner-cat")
	if err != nil {
		t.Fatal(err)
	}
	if sess.CLISessionID != "" || sess.LastSeenSeq != 0 {
		t.Fatalf("expected no ghost session written back after delete, got %+v", sess)
	}

	gotTopic, err := st.GetTopic(ctx, tp.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotTopic.LeadAgentID != "" || gotTopic.Status == store.TopicWorking {
		t.Fatalf("expected topic lead cleared & not stuck working, got lead=%q status=%q", gotTopic.LeadAgentID, gotTopic.Status)
	}
}
