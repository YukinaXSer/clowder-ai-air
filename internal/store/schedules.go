package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

const scheduleSelectCols = `
	id, name, cron_expr, timezone, prompt, agent_ids_json, project_paths_json,
	topic_mode, topic_id, fresh_session, enabled, last_run_at, last_status, last_error,
	last_topic_id, next_run_at, created_at, updated_at`

func scanSchedule(r scanner) (Schedule, error) {
	var s Schedule
	var agentIDsRaw, projectPathsRaw, topicModeRaw string
	var freshInt, enabledInt int
	var lastRunRaw, nextRunRaw, createdRaw, updatedRaw string

	err := r.Scan(
		&s.ID, &s.Name, &s.CronExpr, &s.Timezone, &s.Prompt, &agentIDsRaw, &projectPathsRaw,
		&topicModeRaw, &s.TopicID, &freshInt, &enabledInt, &lastRunRaw, &s.LastStatus, &s.LastError,
		&s.LastTopicID, &nextRunRaw, &createdRaw, &updatedRaw,
	)
	if err != nil {
		return Schedule{}, err
	}
	s.AgentIDs = []string{}
	s.ProjectPaths = []string{}
	unmarshalJSON(agentIDsRaw, &s.AgentIDs)
	unmarshalJSON(projectPathsRaw, &s.ProjectPaths)
	if topicModeRaw == string(ScheduleTopicNew) {
		s.TopicMode = ScheduleTopicNew
	} else {
		s.TopicMode = ScheduleTopicReuse
	}
	s.FreshSession = freshInt != 0
	s.Enabled = enabledInt != 0
	if lastRunRaw != "" {
		if t, pErr := time.Parse(time.RFC3339Nano, lastRunRaw); pErr == nil {
			s.LastRunAt = &t
		}
	}
	if nextRunRaw != "" {
		if t, pErr := time.Parse(time.RFC3339Nano, nextRunRaw); pErr == nil {
			s.NextRunAt = &t
		}
	}
	s.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdRaw)
	s.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedRaw)
	return s, nil
}

func formatOptTime(t *time.Time) string {
	if t == nil || t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

func normalizeScheduleDefaults(s *Schedule) {
	if strings.TrimSpace(s.Timezone) == "" {
		s.Timezone = "Asia/Shanghai"
	}
	if s.TopicMode != ScheduleTopicNew {
		s.TopicMode = ScheduleTopicReuse
	}
	if s.AgentIDs == nil {
		s.AgentIDs = []string{}
	}
	if s.ProjectPaths == nil {
		s.ProjectPaths = []string{}
	}
}

func (s *Store) CreateSchedule(ctx context.Context, sched Schedule) (Schedule, error) {
	now := time.Now().UTC()
	if strings.TrimSpace(sched.ID) == "" {
		sched.ID = uuid.NewString()
	}
	normalizeScheduleDefaults(&sched)
	sched.CreatedAt = now
	sched.UpdatedAt = now

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO schedules (
			id, name, cron_expr, timezone, prompt, agent_ids_json, project_paths_json,
			topic_mode, topic_id, fresh_session, enabled, last_run_at, last_status, last_error,
			last_topic_id, next_run_at, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		sched.ID, strings.TrimSpace(sched.Name), strings.TrimSpace(sched.CronExpr), strings.TrimSpace(sched.Timezone),
		sched.Prompt, marshalJSON(sched.AgentIDs, "[]"), marshalJSON(sched.ProjectPaths, "[]"),
		string(sched.TopicMode), strings.TrimSpace(sched.TopicID), boolToInt(sched.FreshSession), boolToInt(sched.Enabled),
		formatOptTime(sched.LastRunAt), sched.LastStatus, sched.LastError, strings.TrimSpace(sched.LastTopicID),
		formatOptTime(sched.NextRunAt), now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano),
	)
	if err != nil {
		return Schedule{}, err
	}
	return s.GetSchedule(ctx, sched.ID)
}

func (s *Store) GetSchedule(ctx context.Context, id string) (Schedule, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+scheduleSelectCols+` FROM schedules WHERE id = ?`, id)
	sched, err := scanSchedule(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Schedule{}, ErrNotFound
	}
	return sched, err
}

func (s *Store) ListSchedules(ctx context.Context) ([]Schedule, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+scheduleSelectCols+` FROM schedules ORDER BY enabled DESC, created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []Schedule{}
	for rows.Next() {
		sc, err := scanSchedule(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, sc)
	}
	return out, rows.Err()
}

func (s *Store) UpdateSchedule(ctx context.Context, sched Schedule) (Schedule, error) {
	existing, err := s.GetSchedule(ctx, sched.ID)
	if err != nil {
		return Schedule{}, err
	}
	normalizeScheduleDefaults(&sched)
	sched.CreatedAt = existing.CreatedAt
	sched.UpdatedAt = time.Now().UTC()

	_, err = s.db.ExecContext(ctx, `
		UPDATE schedules SET
			name = ?, cron_expr = ?, timezone = ?, prompt = ?, agent_ids_json = ?, project_paths_json = ?,
			topic_mode = ?, topic_id = ?, fresh_session = ?, enabled = ?,
			last_run_at = ?, last_status = ?, last_error = ?, last_topic_id = ?, next_run_at = ?, updated_at = ?
		WHERE id = ?`,
		strings.TrimSpace(sched.Name), strings.TrimSpace(sched.CronExpr), strings.TrimSpace(sched.Timezone),
		sched.Prompt, marshalJSON(sched.AgentIDs, "[]"), marshalJSON(sched.ProjectPaths, "[]"),
		string(sched.TopicMode), strings.TrimSpace(sched.TopicID), boolToInt(sched.FreshSession), boolToInt(sched.Enabled),
		formatOptTime(sched.LastRunAt), sched.LastStatus, sched.LastError, strings.TrimSpace(sched.LastTopicID),
		formatOptTime(sched.NextRunAt), sched.UpdatedAt.Format(time.RFC3339Nano), sched.ID,
	)
	if err != nil {
		return Schedule{}, err
	}
	return s.GetSchedule(ctx, sched.ID)
}

// ClaimScheduleTick atomically advances next_run_at from prevNextRun to newNextRun
// when enabled = 1 so duplicate ticks never fire the same slot twice.
func (s *Store) ClaimScheduleTick(ctx context.Context, id string, prevNextRun, newNextRun time.Time) (bool, error) {
	now := time.Now().UTC()
	res, err := s.db.ExecContext(ctx, `
		UPDATE schedules
		SET next_run_at = ?, updated_at = ?
		WHERE id = ? AND enabled = 1 AND next_run_at = ?`,
		newNextRun.UTC().Format(time.RFC3339Nano), now.Format(time.RFC3339Nano),
		id, prevNextRun.UTC().Format(time.RFC3339Nano),
	)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *Store) UpdateScheduleRunState(ctx context.Context, id string, lastRunAt *time.Time, lastStatus, lastError, lastTopicID, boundTopicID string) error {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if lastRunAt != nil {
		_, err := s.db.ExecContext(ctx, `
			UPDATE schedules
			SET last_run_at = ?, last_status = ?, last_error = ?, last_topic_id = ?,
				topic_id = CASE WHEN ? != '' THEN ? ELSE topic_id END,
				updated_at = ?
			WHERE id = ?`,
			formatOptTime(lastRunAt), lastStatus, lastError, lastTopicID,
			boundTopicID, boundTopicID, now, id,
		)
		return err
	}
	_, err := s.db.ExecContext(ctx, `
		UPDATE schedules
		SET last_status = ?, last_error = ?, last_topic_id = CASE WHEN ? != '' THEN ? ELSE last_topic_id END,
			topic_id = CASE WHEN ? != '' THEN ? ELSE topic_id END,
			updated_at = ?
		WHERE id = ?`,
		lastStatus, lastError, lastTopicID, lastTopicID,
		boundTopicID, boundTopicID, now, id,
	)
	return err
}

func (s *Store) DeleteSchedule(ctx context.Context, id string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM schedules WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// ListScheduleRuns returns recent triggers for a schedule derived directly from persisted messages & topics.
func (s *Store) ListScheduleRuns(ctx context.Context, scheduleID string, limit int) ([]ScheduleRunSummary, error) {
	if limit <= 0 {
		limit = 15
	}
	if limit > 50 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT
			m.id,
			m.topic_id,
			COALESCE(t.title, ''),
			COALESCE(t.status, 'idle'),
			m.schedule_meta_json,
			m.created_at,
			COALESCE((
				SELECT r.content FROM messages r
				WHERE r.topic_id = m.topic_id
				  AND r.seq > m.seq
				  AND (r.channel = '' OR r.channel = 'public')
				  AND r.sender_type = 'agent'
				ORDER BY r.seq ASC
				LIMIT 1
			), ''),
			COALESCE((
				SELECT r.status FROM messages r
				WHERE r.topic_id = m.topic_id
				  AND r.seq > m.seq
				  AND (r.channel = '' OR r.channel = 'public')
				  AND r.sender_type = 'agent'
				ORDER BY r.seq ASC
				LIMIT 1
			), ''),
			COALESCE((
				SELECT r.error_text FROM messages r
				WHERE r.topic_id = m.topic_id
				  AND r.seq > m.seq
				  AND (r.channel = '' OR r.channel = 'public')
				  AND r.sender_type = 'agent'
				ORDER BY r.seq ASC
				LIMIT 1
			), '')
		FROM messages m
		JOIN topics t ON t.id = m.topic_id
		WHERE m.sender_type = 'schedule'
		  AND json_valid(m.schedule_meta_json)
		  AND json_extract(m.schedule_meta_json, '$.scheduleId') = ?
		ORDER BY m.created_at DESC
		LIMIT ?`, scheduleID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := []ScheduleRunSummary{}
	for rows.Next() {
		var item ScheduleRunSummary
		var metaRaw, createdRaw, replyContent, replyStatus, replyErr string
		var topicStatusRaw string
		if err := rows.Scan(
			&item.MessageID, &item.TopicID, &item.TopicTitle, &topicStatusRaw,
			&metaRaw, &createdRaw, &replyContent, &replyStatus, &replyErr,
		); err != nil {
			return nil, err
		}
		item.TopicState = TopicStatus(topicStatusRaw)
		if metaRaw != "" {
			var sm ScheduleMeta
			unmarshalJSON(metaRaw, &sm)
			item.Manual = sm.Manual
		}
		item.TriggeredAt, _ = time.Parse(time.RFC3339Nano, createdRaw)
		switch {
		case replyStatus == string(StatusStreaming) || item.TopicState == TopicWorking:
			item.Status = "running"
			item.Summary = "成员正在执行…"
		case replyStatus == string(StatusError) || item.TopicState == TopicError:
			item.Status = "error"
			item.Summary = firstLineExcerpt(replyErr, 120)
			if item.Summary == "" {
				item.Summary = "执行出错，请在话题中查看"
			}
		default:
			item.Status = "ok"
			item.Summary = firstLineExcerpt(replyContent, 120)
			if item.Summary == "" {
				item.Summary = "已触发"
			}
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func firstLineExcerpt(text string, maxRunes int) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		runes := []rune(line)
		if len(runes) > maxRunes {
			return string(runes[:maxRunes]) + "…"
		}
		return line
	}
	return ""
}
