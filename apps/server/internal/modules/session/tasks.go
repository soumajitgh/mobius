package session

import (
	"context"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session/task"
	"gorm.io/gorm"
)

type TaskHost = task.TaskHost
type Task = task.Task
type TaskBoard = task.TaskBoard

var ErrQueueFull = task.ErrQueueFull

type taskRuntime struct{ m *Manager }

func (r taskRuntime) Validate(ctx context.Context, tx *gorm.DB, owner uuid.UUID, id string) error {
	s, err := getSession(ctx, tx, id)
	if err != nil {
		return err
	}
	if s.OwnerID != owner {
		return ErrNotFound
	}
	if err := activeProject(ctx, tx, s.ProjectID); err != nil {
		return err
	}
	if s.Status != Ready {
		return ErrNotReady
	}
	if s.ProfileID == "" {
		return ErrProfileRequired
	}
	return nil
}

func (r taskRuntime) Active() []string {
	ids := make([]string, 0, len(r.m.turns)+len(r.m.starts))
	for id := range r.m.turns {
		ids = append(ids, id)
	}
	for id := range r.m.starts {
		ids = append(ids, id)
	}
	return ids
}

func (r taskRuntime) Busy(id string) bool { return r.m.busy(id) }

func (r taskRuntime) Cancel(sid, id string) bool {
	if t := r.m.turns[sid]; t != nil && t.taskID == id {
		t.cancel()
		return true
	}
	return false
}

func (r taskRuntime) Pending(sid, id string) bool {
	t := r.m.turns[sid]
	if t == nil || t.taskID != id {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.pending) > 0
}

func (r taskRuntime) Start(ctx context.Context, c *task.Candidate) error {
	return r.m.sendMessage(ctx, c.SessionID, MessageInput{Text: c.Prompt}, c)
}

func (m *Manager) TaskBoard(ctx context.Context, owner uuid.UUID) (TaskBoard, error) {
	return m.tasks.TaskBoard(ctx, owner)
}

func (m *Manager) TaskMode(ctx context.Context, owner uuid.UUID) (string, error) {
	return m.tasks.TaskMode(ctx, owner)
}

func (m *Manager) SetTaskMode(ctx context.Context, owner uuid.UUID, mode string) error {
	return m.tasks.SetTaskMode(ctx, owner, mode)
}

func (m *Manager) EnqueueTask(ctx context.Context, owner uuid.UUID, id, prompt, key string) (Task, error) {
	return m.tasks.EnqueueTask(ctx, owner, id, prompt, key)
}

func (m *Manager) CancelTask(ctx context.Context, owner uuid.UUID, id string) error {
	return m.tasks.CancelTask(ctx, owner, id)
}

func (m *Manager) GetTask(ctx context.Context, owner uuid.UUID, id string) (Task, error) {
	return m.tasks.GetTask(ctx, owner, id)
}
func (m *Manager) TaskPage(ctx context.Context, owner uuid.UUID, sid, status string, before int64, limit int) ([]Task, int64, error) {
	return m.tasks.Page(ctx, owner, sid, status, before, limit)
}

func (m *Manager) QueueStatus(ctx context.Context, owner uuid.UUID) (TaskBoard, error) {
	return m.tasks.QueueStatus(ctx, owner)
}

func (m *Manager) PruneTasks(ctx context.Context, before time.Time) (int64, error) {
	return m.tasks.Prune(ctx, before)
}
