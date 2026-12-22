package server

import (
	"context"
	"testing"

	"github.com/meow-club/clowder-ai-air/internal/runtime"
)

func TestBatchTwoTargetEdges(t *testing.T) {
	ctx := context.Background()
	t.Run("blank list still uses configured default", func(t *testing.T) {
		f := newFullLifecycleFixture(t, "")
		defer f.eng.Wait()
		s := f.do("PATCH", "/api/v1/ingress/sources/"+f.ingress.ID, `{"defaultTargets":["agent-backup"]}`)
		if s.Code != 200 {
			t.Fatal(s.Code, s.Body.String())
		}
		ag := f.backupAgent
		ag.Available = false
		if _, err := f.st.UpdateAgent(ctx, ag); err != nil {
			t.Fatal(err)
		}
		for _, tokens := range []string{`[]`, `[""]`, `["  "]`} {
			b, err := f.st.ListMessages(ctx, f.topic.ID, 0)
			if err != nil {
				t.Fatal(err)
			}
			ev := f.do("POST", "/api/v1/local/events", `{"source":"lifecycle-hook","title":"test default","mode":"wake","targets":`+tokens+`}`)
			f.eng.Wait()
			a, err := f.st.ListMessages(ctx, f.topic.ID, 0)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("targets=%s status=%d messages=%d->%d body=%s", tokens, ev.Code, len(b), len(a), ev.Body.String())
			if ev.Code != 400 || len(a) != len(b) {
				t.Error("disabled default must not redirect")
			}
		}
	})
	t.Run("model explicitly without effort", func(t *testing.T) {
		f := newFullLifecycleFixture(t, "")
		defer f.eng.Wait()
		f.eng.SetAgentReadinessResolver(nil)
		ag := f.backupAgent
		ag.Adapter = "claude"
		ag.Model = "fast-no-effort"
		if _, err := f.st.UpdateAgent(ctx, ag); err != nil {
			t.Fatal(err)
		}
		f.srv.harnessState.mu.Lock()
		f.srv.harnessState.cache = []runtime.DetectedHarness{{ID: "claude", ModelsSource: "live", DefaultEffortLevels: []string{"low", "medium", "high", "max"}, ModelOptions: []runtime.ModelOption{{ID: "pro-persist", EffortLevels: []string{"low", "high", "persistent"}}, {ID: "fast-no-effort", EffortLevels: nil}}}}
		f.srv.harnessState.mu.Unlock()
		topic := f.do("PATCH", "/api/v1/topics/"+f.topic.ID, `{"agentEfforts":{"agent-backup":"high"}}`)
		t.Log("topic patch", topic.Code, topic.Body.String())
		if topic.Code != 400 {
			t.Fatal("expected unsupported effort to fail")
		}
		var code int
		var called bool
		stub := &runtime.MockRunner{Handler: func(_ context.Context, req runtime.RunRequest, emit func(runtime.Event)) {
			if req.AgentID == f.primaryAgent.ID {
				r := f.do("POST", "/api/v1/topics/"+f.topic.ID+"/handoff", `{"fromAgentId":"agent-primary","targets":["agent-backup"],"effort":"high"}`)
				code = r.Code
				t.Log("handoff", r.Code, r.Body.String())
			} else {
				called = true
				t.Log("received", req.AgentID, req.Model, req.ReasoningEffort)
			}
			emit(runtime.Event{Kind: runtime.EventTextDelta, Text: "ok"})
		}}
		f.srv.runners.Register("mock", stub)
		f.srv.runners.Register("claude", stub)
		r := f.do("POST", "/api/v1/topics/"+f.topic.ID+"/messages", `{"content":"@primary hi"}`)
		f.eng.Wait()
		if r.Code != 201 || code != 400 || called {
			t.Errorf("post=%d handoff=%d called=%v", r.Code, code, called)
		}
	})
}
