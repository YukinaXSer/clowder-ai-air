package server

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/meow-club/clowder-ai-air/internal/cliupdate"
	"github.com/meow-club/clowder-ai-air/internal/engine"
)

const (
	cliUpdateAutoCheckKey  = "cli_update_auto_check"
	cliUpdateInitialDelay  = 5 * time.Second
	cliUpdateCheckInterval = 15 * time.Minute
)

type cliUpdateSnapshotResponse struct {
	cliupdate.Snapshot
	AutoCheck bool `json:"autoCheck"`
}

type cliUpdateLoop struct {
	server    *Server
	initDelay time.Duration
	tickEvery time.Duration

	mu      sync.Mutex
	started bool
	stopCh  chan struct{}
	cancel  context.CancelFunc
	wg      sync.WaitGroup
}

func newCLIUpdateLoop(s *Server) *cliUpdateLoop {
	return &cliUpdateLoop{
		server:    s,
		initDelay: cliUpdateInitialDelay,
		tickEvery: cliUpdateCheckInterval,
	}
}

func (l *cliUpdateLoop) Start() {
	if l == nil || l.server == nil {
		return
	}
	l.mu.Lock()
	if l.started {
		l.mu.Unlock()
		return
	}
	l.started = true
	l.stopCh = make(chan struct{})
	loopCtx, cancel := context.WithCancel(context.Background())
	l.cancel = cancel
	stopCh := l.stopCh
	l.mu.Unlock()

	l.wg.Add(1)
	go func() {
		defer l.wg.Done()
		initTimer := time.NewTimer(l.initDelay)
		select {
		case <-stopCh:
			initTimer.Stop()
			return
		case <-initTimer.C:
			l.runOnce(loopCtx)
		}
		ticker := time.NewTicker(l.tickEvery)
		defer ticker.Stop()
		for {
			select {
			case <-stopCh:
				return
			case <-ticker.C:
				l.runOnce(loopCtx)
			}
		}
	}()
}

func (l *cliUpdateLoop) Stop() {
	if l == nil {
		return
	}
	l.mu.Lock()
	if !l.started {
		l.mu.Unlock()
		return
	}
	l.started = false
	cancel := l.cancel
	l.cancel = nil
	close(l.stopCh)
	l.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	l.wg.Wait()
}

func (l *cliUpdateLoop) runOnce(parent context.Context) {
	if parent == nil {
		parent = context.Background()
	}
	ctx, cancel := context.WithTimeout(parent, 45*time.Second)
	defer cancel()
	enabled, err := l.server.cliUpdateAutoCheckEnabled(ctx)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("warn: cli update auto-check setting read failed: %v", err)
		}
		return
	}
	if !enabled {
		return
	}
	mgr := l.server.ensureCLIUpdateMgr()
	mgr.CheckAll(ctx, false)
}

func (s *Server) ensureCLIUpdateMgr() *cliupdate.Manager {
	s.cliUpdateMu.Lock()
	defer s.cliUpdateMu.Unlock()
	if s.cliUpdateMgr == nil {
		s.cliUpdateMgr = cliupdate.NewManager(cliupdate.Options{
			WorkingTopicsFn: s.workingTopicsByAdapter,
			OnChange: func(snap cliupdate.Snapshot) {
				s.publishCLIUpdateState(snap)
			},
			OnUpdated: func(_ string) {
				// Invalidate cached harness versions/models so newly released models show up immediately.
				s.harnessesMu.Lock()
				s.harnessesCache = nil
				s.harnessesMu.Unlock()
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
					defer cancel()
					_, _ = s.getHarnesses(ctx, true)
				}()
			},
		})
	}
	return s.cliUpdateMgr
}

func (s *Server) cliUpdateAutoCheckEnabled(ctx context.Context) (bool, error) {
	if s.store == nil {
		return true, nil
	}
	raw, err := s.store.GetSetting(ctx, cliUpdateAutoCheckKey)
	if err != nil {
		return false, err
	}
	if strings.TrimSpace(raw) == "" {
		return true, nil
	}
	return strconv.ParseBool(strings.TrimSpace(raw))
}

func (s *Server) publishCLIUpdateState(snap cliupdate.Snapshot) {
	if s.engine == nil {
		return
	}
	autoCheck := true
	if v, err := s.cliUpdateAutoCheckEnabled(context.Background()); err == nil {
		autoCheck = v
	}
	s.engine.Broker().Publish(engine.GlobalTopicKey, engine.SSEEvent{
		Type: "cli_update_state",
		Data: cliUpdateSnapshotResponse{
			Snapshot:  snap,
			AutoCheck: autoCheck,
		},
	})
}

func (s *Server) workingTopicsByAdapter(ctx context.Context) map[string][]cliupdate.WorkingTopicRef {
	if s.cliWorkingTopicsOverride != nil {
		return s.cliWorkingTopicsOverride(ctx)
	}
	if s.engine == nil || s.store == nil {
		return nil
	}
	slots := s.engine.ActiveSlots()
	if len(slots) == 0 {
		return nil
	}
	agents, err := s.store.ListAgents(ctx)
	if err != nil {
		return nil
	}
	agentByID := make(map[string]struct {
		adapter string
		name    string
	}, len(agents))
	for _, a := range agents {
		name := strings.TrimSpace(a.DisplayName)
		if name == "" {
			name = a.Name
		}
		agentByID[a.ID] = struct {
			adapter string
			name    string
		}{adapter: a.Adapter, name: name}
	}

	out := map[string][]cliupdate.WorkingTopicRef{}
	seen := map[string]bool{}
	for _, sl := range slots {
		ag, ok := agentByID[sl.AgentID]
		if !ok || ag.adapter == "" {
			continue
		}
		dedupeKey := ag.adapter + "|" + sl.TopicID
		if seen[dedupeKey] {
			continue
		}
		seen[dedupeKey] = true
		title := sl.TopicID
		if tp, err := s.store.GetTopic(ctx, sl.TopicID); err == nil && strings.TrimSpace(tp.Title) != "" {
			title = tp.Title
		}
		out[ag.adapter] = append(out[ag.adapter], cliupdate.WorkingTopicRef{
			TopicID:   sl.TopicID,
			Title:     title,
			AgentID:   sl.AgentID,
			AgentName: ag.name,
		})
	}
	return out
}

func (s *Server) handleGetCLIUpdates(w http.ResponseWriter, r *http.Request) {
	mgr := s.ensureCLIUpdateMgr()
	autoCheck, err := s.cliUpdateAutoCheckEnabled(r.Context())
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	snap := mgr.Snapshot(r.Context())
	// If never checked yet, trigger a non-blocking initial probe so cached data populates right away.
	if snap.CheckedAt == "" && !snap.Checking {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			mgr.CheckAll(ctx, false)
		}()
	}
	writeJSON(w, http.StatusOK, cliUpdateSnapshotResponse{
		Snapshot:  snap,
		AutoCheck: autoCheck,
	})
}

func (s *Server) handleSetCLIUpdateAutoCheck(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Enabled *bool `json:"enabled"`
	}
	if err := decodeJSON(r, &body); err != nil || body.Enabled == nil {
		writeErr(w, http.StatusBadRequest, errors.New("enabled must be a boolean"))
		return
	}
	if err := s.store.SetSetting(r.Context(), cliUpdateAutoCheckKey, strconv.FormatBool(*body.Enabled)); err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	data := map[string]bool{"enabled": *body.Enabled}
	if s.engine != nil {
		s.engine.Broker().Publish(engine.GlobalTopicKey, engine.SSEEvent{
			Type: "cli_update_auto_check",
			Data: data,
		})
	}
	writeJSON(w, http.StatusOK, data)
}

func (s *Server) handleCheckCLIUpdates(w http.ResponseWriter, r *http.Request) {
	force := r.URL.Query().Get("force") == "1" || r.URL.Query().Get("force") == "true"
	if r.Body != nil {
		var body struct {
			Force bool `json:"force"`
		}
		if err := decodeJSON(r, &body); err == nil && body.Force {
			force = true
		}
	}
	mgr := s.ensureCLIUpdateMgr()
	snap := mgr.CheckAll(r.Context(), force)
	autoCheck, _ := s.cliUpdateAutoCheckEnabled(r.Context())
	writeJSON(w, http.StatusOK, cliUpdateSnapshotResponse{
		Snapshot:  snap,
		AutoCheck: autoCheck,
	})
}

func (s *Server) handleUpgradeOneCLI(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeErr(w, http.StatusBadRequest, errors.New("missing cli id"))
		return
	}
	var body struct {
		Force bool `json:"force"`
	}
	if r.Body != nil {
		_ = decodeJSON(r, &body)
	}

	mgr := s.ensureCLIUpdateMgr()
	// Pre-check working topics synchronously so the UI can show the inline confirmation bar immediately.
	if !body.Force {
		if wt := s.workingTopicsByAdapter(r.Context())[id]; len(wt) > 0 {
			wtErr := &cliupdate.WorkingTopicsError{CLIID: id, Label: id, Topics: wt}
			for _, item := range mgr.Snapshot(r.Context()).CLIs {
				if item.ID == id {
					wtErr.Label = item.Label
					break
				}
			}
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":         wtErr.Error(),
				"code":          "working_topics",
				"workingTopics": wt,
			})
			return
		}
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
		defer cancel()
		_, _ = mgr.UpdateOne(ctx, id, body.Force)
	}()

	autoCheck, _ := s.cliUpdateAutoCheckEnabled(r.Context())
	writeJSON(w, http.StatusAccepted, cliUpdateSnapshotResponse{
		Snapshot:  mgr.Snapshot(r.Context()),
		AutoCheck: autoCheck,
	})
}

func (s *Server) handleInstallOneCLI(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" {
		writeErr(w, http.StatusBadRequest, errors.New("missing cli id"))
		return
	}

	mgr := s.ensureCLIUpdateMgr()
	snap := mgr.Snapshot(r.Context())
	var target *cliupdate.CLIStatus
	for i := range snap.CLIs {
		if snap.CLIs[i].ID == id {
			target = &snap.CLIs[i]
			break
		}
	}
	if target == nil {
		writeErr(w, http.StatusNotFound, errors.New("未知 CLI "+id))
		return
	}
	if target.Installed {
		autoCheck, _ := s.cliUpdateAutoCheckEnabled(r.Context())
		writeJSON(w, http.StatusOK, cliUpdateSnapshotResponse{
			Snapshot:  snap,
			AutoCheck: autoCheck,
		})
		return
	}
	if target.Install != nil && !target.Install.CanInstall {
		msg := target.Install.Note
		if target.Install.MissingPrereq != "" {
			msg = "需要先安装 " + target.Install.MissingPrereq
		}
		if strings.TrimSpace(msg) == "" {
			msg = target.Label + " 暂不支持自动安装，请按官方页面手动安装"
		}
		writeErr(w, http.StatusBadRequest, errors.New(msg))
		return
	}

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Minute)
		defer cancel()
		_, _ = mgr.InstallOne(ctx, id)
	}()

	autoCheck, _ := s.cliUpdateAutoCheckEnabled(r.Context())
	writeJSON(w, http.StatusAccepted, cliUpdateSnapshotResponse{
		Snapshot:  mgr.Snapshot(r.Context()),
		AutoCheck: autoCheck,
	})
}

func (s *Server) handleUpgradeAllCLIs(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Force bool `json:"force"`
	}
	if r.Body != nil {
		_ = decodeJSON(r, &body)
	}
	mgr := s.ensureCLIUpdateMgr()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
		defer cancel()
		mgr.UpdateAll(ctx, body.Force)
	}()
	autoCheck, _ := s.cliUpdateAutoCheckEnabled(r.Context())
	writeJSON(w, http.StatusAccepted, cliUpdateSnapshotResponse{
		Snapshot:  mgr.Snapshot(r.Context()),
		AutoCheck: autoCheck,
	})
}
