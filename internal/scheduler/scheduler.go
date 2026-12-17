package scheduler

import (
	"context"
	"sync"
	"time"

	"github.com/liu-zhengdong/clowder-ai/internal/applog"
	"github.com/liu-zhengdong/clowder-ai/internal/engine"
	"github.com/liu-zhengdong/clowder-ai/internal/store"
)

const (
	defaultTickInterval = 15 * time.Second
	defaultMissedGrace  = 2 * time.Minute
)

// Scheduler manages recurring cron schedules inside the active Clowder server process.
// Missed runs older than missedGrace (e.g. while laptop slept) are skipped and advanced
// to the next future cron slot.
type Scheduler struct {
	store       *store.Store
	engine      *engine.Engine
	tickEvery   time.Duration
	missedGrace time.Duration
	nowFn       func() time.Time

	mu      sync.Mutex
	started bool
	stopCh  chan struct{}
	cancel  context.CancelFunc
	wg      sync.WaitGroup
}

func New(st *store.Store, eng *engine.Engine) *Scheduler {
	s := &Scheduler{
		store:       st,
		engine:      eng,
		tickEvery:   defaultTickInterval,
		missedGrace: defaultMissedGrace,
		nowFn:       time.Now,
	}
	if eng != nil {
		eng.AddTopicUpdatedHook(s.ObserveTopicUpdate)
	}
	return s
}

func (s *Scheduler) Start() {
	s.mu.Lock()
	if s.started {
		s.mu.Unlock()
		return
	}
	s.started = true
	s.stopCh = make(chan struct{})
	loopCtx, cancel := context.WithCancel(context.Background())
	s.cancel = cancel
	stopCh := s.stopCh
	s.mu.Unlock()

	s.reconcileStaleRunning(loopCtx)

	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		s.tick(loopCtx)
		ticker := time.NewTicker(s.tickEvery)
		defer ticker.Stop()
		for {
			select {
			case <-stopCh:
				return
			case <-ticker.C:
				s.tick(loopCtx)
			}
		}
	}()
}

func (s *Scheduler) Stop() {
	s.mu.Lock()
	if !s.started {
		s.mu.Unlock()
		return
	}
	s.started = false
	cancel := s.cancel
	s.cancel = nil
	close(s.stopCh)
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	s.wg.Wait()
}

func (s *Scheduler) publishChanged() {
	if s.engine == nil {
		return
	}
	s.engine.Broker().Publish(engine.GlobalTopicKey, engine.SSEEvent{
		Type: "schedules_changed",
		Data: map[string]any{"updatedAt": s.nowFn().UTC().Format(time.RFC3339Nano)},
	})
}

func (s *Scheduler) reconcileRunningList(ctx context.Context, list []store.Schedule) bool {
	changed := false
	for _, sc := range list {
		if sc.LastStatus != "running" {
			continue
		}
		status := "ok"
		errText := ""
		if sc.LastTopicID != "" {
			if tp, tErr := s.store.GetTopic(ctx, sc.LastTopicID); tErr == nil {
				if tp.Status == store.TopicWorking {
					continue
				}
				if tp.Status == store.TopicError {
					status = "error"
					errText = tp.StatusNote
				}
			}
		}
		if uErr := s.store.UpdateScheduleRunState(ctx, sc.ID, nil, status, errText, "", ""); uErr == nil {
			changed = true
		}
	}
	return changed
}

func (s *Scheduler) reconcileStaleRunning(ctx context.Context) {
	list, err := s.store.ListSchedules(ctx)
	if err != nil {
		return
	}
	if s.reconcileRunningList(ctx, list) {
		s.publishChanged()
	}
}

// ObserveTopicUpdate transitions any schedule waiting on tp.ID from running -> ok/error
// as soon as the topic settles.
func (s *Scheduler) ObserveTopicUpdate(tp store.Topic) {
	if tp.Status == store.TopicWorking {
		return
	}
	ctx := context.Background()
	list, err := s.store.ListSchedules(ctx)
	if err != nil {
		return
	}
	changed := false
	for _, sc := range list {
		if sc.LastStatus != "running" || sc.LastTopicID != tp.ID {
			continue
		}
		status := "ok"
		errText := ""
		if tp.Status == store.TopicError {
			status = "error"
			errText = tp.StatusNote
		}
		if uErr := s.store.UpdateScheduleRunState(ctx, sc.ID, nil, status, errText, "", ""); uErr == nil {
			changed = true
		}
	}
	if changed {
		s.publishChanged()
	}
}

func (s *Scheduler) tick(ctx context.Context) {
	list, err := s.store.ListSchedules(ctx)
	if err != nil {
		return
	}
	now := s.nowFn().UTC()
	changed := s.reconcileRunningList(ctx, list)

	for _, sc := range list {
		if !sc.Enabled {
			continue
		}
		cron, pErr := ParseCron(sc.CronExpr)
		if pErr != nil {
			continue
		}
		loc := LoadTimezone(sc.Timezone)

		if sc.NextRunAt == nil || sc.NextRunAt.IsZero() {
			next := cron.Next(now, loc)
			if !next.IsZero() {
				sc.NextRunAt = &next
				if _, uErr := s.store.UpdateSchedule(ctx, sc); uErr == nil {
					changed = true
				}
			}
			continue
		}

		dueAt := sc.NextRunAt.UTC()
		if now.Before(dueAt) {
			continue
		}

		next := cron.Next(now, loc)
		if next.IsZero() {
			continue
		}
		claimed, cErr := s.store.ClaimScheduleTick(ctx, sc.ID, *sc.NextRunAt, next)
		if cErr != nil || !claimed {
			continue
		}
		changed = true

		// User policy: skip missed runs (e.g. machine slept past trigger window) and wait for next slot.
		if now.Sub(dueAt) > s.missedGrace {
			applog.Warn("scheduler", "run.skipped", "id", applog.ShortID(sc.ID), "name", sc.Name, "due", dueAt.Format(time.RFC3339))
			continue
		}

		go s.fireSchedule(context.Background(), sc, false, now)
	}

	if changed {
		s.publishChanged()
	}
}

// RunNow triggers a schedule immediately without altering its recurring nextRunAt.
func (s *Scheduler) RunNow(ctx context.Context, id string) (store.Topic, store.Message, error) {
	sc, err := s.store.GetSchedule(ctx, id)
	if err != nil {
		return store.Topic{}, store.Message{}, err
	}
	return s.fireSchedule(ctx, sc, true, s.nowFn().UTC())
}

func (s *Scheduler) fireSchedule(ctx context.Context, sc store.Schedule, manual bool, triggerAt time.Time) (store.Topic, store.Message, error) {
	runAt := triggerAt.UTC()
	_ = s.store.UpdateScheduleRunState(ctx, sc.ID, &runAt, "running", "", "", "")
	s.publishChanged()

	tp, msg, err := s.engine.TriggerSchedule(ctx, sc, manual, triggerAt)
	if err != nil {
		applog.Error("scheduler", "run.fail", "id", applog.ShortID(sc.ID), "name", sc.Name, "manual", manual, "err", err)
		_ = s.store.UpdateScheduleRunState(ctx, sc.ID, &runAt, "error", err.Error(), tp.ID, "")
		s.publishChanged()
		return tp, msg, err
	}
	applog.Info("scheduler", "run.fired", "id", applog.ShortID(sc.ID), "name", sc.Name, "topic", applog.ShortID(tp.ID), "manual", manual)

	boundTopicID := ""
	if sc.TopicMode == store.ScheduleTopicReuse {
		boundTopicID = tp.ID
	}
	status := "running"
	if tp.Status != store.TopicWorking && len(s.engine.ActiveAgents(tp.ID)) == 0 {
		if tp.Status == store.TopicError {
			status = "error"
		} else {
			status = "ok"
		}
	}
	_ = s.store.UpdateScheduleRunState(ctx, sc.ID, &runAt, status, "", tp.ID, boundTopicID)
	s.publishChanged()
	return tp, msg, nil
}

// ComputeNextRun validates cronExpr and timezone and returns the next trigger timestamp after now.
func ComputeNextRun(cronExpr, timezone string, after time.Time) (time.Time, error) {
	cron, err := ParseCron(cronExpr)
	if err != nil {
		return time.Time{}, err
	}
	loc := LoadTimezone(timezone)
	next := cron.Next(after, loc)
	if next.IsZero() {
		return time.Time{}, errInvalidScheduleTime
	}
	return next, nil
}

var errInvalidScheduleTime = context.DeadlineExceeded
