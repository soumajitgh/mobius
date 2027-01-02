package session

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/platform/database"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/nanoid"
	"gorm.io/gorm"
)

type turnKey struct{}

// NewTurnContext carries the correlation ID through message, push and PR dispatch.
func NewTurnContext(ctx context.Context) (context.Context, string) {
	id := nanoid.New()
	return context.WithValue(ctx, turnKey{}, id), id
}

type TurnInfo struct {
	ID, Status string
	CreatedAt  time.Time
}

// Turn reads the existing turn boundaries, including recovery after a restart.
func (m *Manager) Turn(ctx context.Context, id, turnID string) (TurnInfo, error) {
	var info TurnInfo
	if !validID(turnID) {
		return info, ErrNotFound
	}
	var start, end sessionEventRecord
	q := m.db.WithContext(ctx)
	err := q.Where("session_id=? AND type=? AND item_id=?", id, EventTurnStarted, turnID).Take(&start).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return info, ErrNotFound
	}
	if err != nil {
		return info, err
	}
	info.ID, info.Status = turnID, "running"
	info.CreatedAt, err = database.ParseTimestamp(start.CreatedAt)
	if err != nil {
		return info, err
	}
	// Recovery of interrupted turns may have written an unlabelled end.
	err = q.Where("session_id=? AND type=? AND seq>? AND (item_id=? OR item_id='')", id, EventTurnEnded, start.Seq, turnID).Order("seq").Take(&end).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return info, nil
	}
	if err != nil {
		return info, err
	}
	var d eventData
	if err := json.Unmarshal([]byte(end.Data), &d); err != nil {
		return info, err
	}
	switch d.StopReason {
	case "error":
		info.Status = "failed"
	case "cancelled":
		info.Status = "cancelled"
	default:
		info.Status = "completed"
	}
	return info, nil
}

func (m *Manager) CancelTurn(ctx context.Context, id, turnID string) error {
	m.mu.Lock()
	t := m.turns[id]
	m.mu.Unlock()
	if t == nil || t.id != turnID {
		_, err := m.Turn(ctx, id, turnID)
		return err
	}
	t.cancel()
	return nil
}

// StopRuntime releases the host without removing the workspace or transcript.
func (m *Manager) StopRuntime(ctx context.Context, id string) error {
	s, err := m.Get(ctx, id)
	if err != nil {
		return err
	}
	m.mu.Lock()
	if m.busy(id) {
		m.mu.Unlock()
		return ErrBusy
	}
	m.switching[id] = true
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.switching, id)
		m.mu.Unlock()
	}()
	if h := m.dropHost(id); h != nil {
		h.stop()
	}
	m.closeTerminals(id)
	m.closeBrowserViews(id)
	m.closeEditor(id)
	return m.runtime.StopSession(ctx, s.ProjectID, id)
}
