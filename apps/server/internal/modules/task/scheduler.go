package task

import (
	"context"
	"errors"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/session/sessionerr"
)

func (m *Service) Run(ctx context.Context) {
	timer := time.NewTicker(2 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
			if err := m.dispatchTask(ctx); err != nil && ctx.Err() == nil {
				m.logger.Warnw("dispatch queued task", "error", err)
			}
		}
	}
}

type Candidate struct {
	ID, SessionID, Prompt, mode string
	running                     int
}

type candidateRow struct {
	ID        string `gorm:"column:id"`
	SessionID string `gorm:"column:session_id"`
	Prompt    string `gorm:"column:prompt"`
	Mode      string `gorm:"column:mode"`
	Running   int    `gorm:"column:running"`
}

// Read only the first queued task per eligible session. A busy session or
// paused account must not block unrelated work. Start at most one per sample.
func (m *Service) dispatchTask(ctx context.Context) error {
	l := m.taskHost.load(time.Now())
	if l.hold != "" {
		return nil
	}
	var rows []candidateRow
	if err := m.db.WithContext(ctx).
		Table("agent_tasks t").
		Select("t.id, t.session_id, t.prompt, COALESCE(q.mode, 'auto') AS mode, (SELECT count(*) FROM agent_tasks r WHERE r.owner_id = t.owner_id AND r.status = 'running') AS running").
		Joins("JOIN project_sessions s ON s.id = t.session_id AND s.owner_id = t.owner_id").
		Joins("JOIN projects p ON p.id = s.project_id").
		Joins("JOIN users u ON u.id = t.owner_id").
		Joins("LEFT JOIN task_settings q ON q.owner_id = t.owner_id").
		Where("t.status = 'queued' AND p.deleted_at IS NULL AND u.is_active AND u.deleted_at IS NULL AND COALESCE(q.mode, 'auto') <> 'paused' AND t.position = (SELECT min(position) FROM agent_tasks a WHERE a.session_id = t.session_id AND a.status = 'queued')").
		Order("t.position").
		Scan(&rows).Error; err != nil {
		return err
	}
	for _, r := range rows {
		t := Candidate{ID: r.ID, SessionID: r.SessionID, Prompt: r.Prompt, mode: r.Mode, running: r.Running}
		m.mu.Lock()
		hold := m.taskHold(l, t.mode, t.running, t.SessionID)
		m.mu.Unlock()
		if hold != "" {
			continue
		}
		err := m.runtime.Start(ctx, &t)
		if errors.Is(err, sessionerr.ErrBusy) {
			continue
		}
		if err != nil {
			reason := "Could not start the task. Check the session before retrying."
			if errors.Is(err, sessionerr.ErrProfileRequired) {
				reason = "Choose a model in the session."
			}
			if errors.Is(err, sessionerr.ErrNotReady) {
				reason = "Session is not ready."
			}
			if updateErr := m.db.WithContext(ctx).
				Model(&agentTaskRecord{}).
				Where("id = ? AND status IN ?", t.ID, []string{"queued", "running"}).
				Updates(map[string]any{"status": "failed", "detail": reason, "updated_at": formatTime(time.Now())}).Error; updateErr != nil {
				return updateErr
			}
			return err
		}
		return nil
	}
	return nil
}

// Caller holds m.mu, serializing the claim with manual sends and cancellation.
func (m *Service) Claim(ctx context.Context, t *Candidate) error {
	now := time.Now()
	if m.taskHold(m.taskHost.load(now), t.mode, t.running, t.SessionID) != "" {
		return sessionerr.ErrBusy
	}
	res := m.db.WithContext(ctx).
		Model(&agentTaskRecord{}).
		Where(`id = ? AND status = 'queued'
			AND COALESCE((SELECT mode FROM task_settings WHERE owner_id = agent_tasks.owner_id), 'auto') = ?
			AND EXISTS(SELECT 1 FROM users WHERE id = agent_tasks.owner_id AND is_active AND deleted_at IS NULL)
			AND EXISTS(SELECT 1 FROM project_sessions s JOIN projects p ON p.id = s.project_id
				WHERE s.id = agent_tasks.session_id AND s.owner_id = agent_tasks.owner_id AND p.deleted_at IS NULL)`,
			t.ID, t.mode).
		Updates(map[string]any{"status": "running", "updated_at": formatTime(now)})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected != 1 {
		return sessionerr.ErrBusy
	}
	m.lastTaskStart = now
	return nil
}
