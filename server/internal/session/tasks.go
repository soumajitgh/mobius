package session

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/nanoid"
)

type Task struct {
	ID, SessionID, ProjectName, SessionTitle, Harness, Prompt, Status, Detail string
	CreatedAt, UpdatedAt                                                      time.Time
}

type TaskBoard struct {
	Tasks      []Task
	Capacity   int
	Mode, Hold string
}

func (m *Manager) EnqueueTask(ctx context.Context, owner uuid.UUID, id, prompt, key string) error {
	prompt = strings.TrimSpace(prompt)
	if !validID(id) || prompt == "" || utf8.RuneCountInString(prompt) > 4000 || len(key) < 8 || len(key) > 80 {
		return ErrInvalid
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var oldID, oldPrompt string
	err = tx.QueryRowContext(ctx, "SELECT session_id,prompt FROM agent_tasks WHERE owner_id=? AND request_id=?", owner.String(), key).Scan(&oldID, &oldPrompt)
	if err == nil {
		if oldID == id && oldPrompt == prompt {
			return nil
		}
		return ErrInvalid
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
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
	now := formatTime(time.Now())
	res, err := tx.ExecContext(ctx, `INSERT INTO agent_tasks(id,owner_id,session_id,request_id,prompt,status,created_at,updated_at)
 SELECT ?,?,?,?,?,'queued',?,? WHERE (SELECT count(*) FROM agent_tasks WHERE owner_id=? AND status='queued')<100`,
		nanoid.New(), owner.String(), id, key, prompt, now, now, owner.String())
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrQueueFull
	}
	return tx.Commit()
}

var ErrQueueFull = errors.New("task queue full")

func (m *Manager) SetTaskMode(ctx context.Context, owner uuid.UUID, mode string) error {
	if _, ok := taskModes[mode]; !ok {
		return ErrInvalid
	}
	_, err := m.db.ExecContext(ctx, "INSERT INTO task_settings(owner_id,mode) VALUES(?,?) ON CONFLICT(owner_id) DO UPDATE SET mode=excluded.mode", owner.String(), mode)
	return err
}

func (m *Manager) CancelTask(ctx context.Context, owner uuid.UUID, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	var sid string
	err := m.db.QueryRowContext(ctx, "SELECT session_id FROM agent_tasks WHERE id=? AND owner_id=?", id, owner.String()).Scan(&sid)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if t := m.turns[sid]; t != nil && t.taskID == id {
		t.cancel()
		return nil
	}
	_, err = m.db.ExecContext(ctx, "UPDATE agent_tasks SET status='cancelled',updated_at=? WHERE id=? AND status='queued'", formatTime(time.Now()), id)
	return err
}

func (m *Manager) TaskBoard(ctx context.Context, owner uuid.UUID) (TaskBoard, error) {
	var b TaskBoard
	err := m.db.QueryRowContext(ctx, "SELECT COALESCE((SELECT mode FROM task_settings WHERE owner_id=?),'auto')", owner.String()).Scan(&b.Mode)
	if err != nil {
		return b, err
	}
	rows, err := m.db.QueryContext(ctx, `SELECT t.id,t.session_id,p.name,s.title,s.harness_kind,t.prompt,t.status,t.detail,t.created_at,t.updated_at
 FROM agent_tasks t JOIN project_sessions s ON t.session_id=s.id JOIN projects p ON p.id=s.project_id
 WHERE t.owner_id=? AND s.owner_id=t.owner_id AND p.deleted_at IS NULL
 ORDER BY CASE t.status WHEN 'running' THEN 0 WHEN 'queued' THEN 1 ELSE 2 END,
 CASE WHEN t.status='queued' THEN t.position END,t.updated_at DESC,t.position DESC LIMIT 158`, owner.String())
	if err != nil {
		return b, err
	}
	defer rows.Close()
	running, history := 0, 0
	for rows.Next() {
		var t Task
		var created, updated string
		if err := rows.Scan(&t.ID, &t.SessionID, &t.ProjectName, &t.SessionTitle, &t.Harness, &t.Prompt, &t.Status, &t.Detail, &created, &updated); err != nil {
			return b, err
		}
		if t.CreatedAt, err = time.Parse(time.RFC3339Nano, created); err != nil {
			return b, err
		}
		if t.UpdatedAt, err = time.Parse(time.RFC3339Nano, updated); err != nil {
			return b, err
		}
		switch t.Status {
		case "running":
			running++
		case "queued":
		default:
			history++
			if history > 50 {
				continue
			}
		}
		b.Tasks = append(b.Tasks, t)
	}
	if err := rows.Err(); err != nil {
		return b, err
	}
	l := m.taskHost.load(time.Now())
	b.Capacity = min(l.capacity, taskModes[b.Mode])
	m.mu.Lock()
	defer m.mu.Unlock()
	b.Hold = m.taskHold(l, b.Mode, running, "")
	for i := range b.Tasks {
		t := &b.Tasks[i]
		if t.Status == "queued" {
			t.Detail = m.taskHold(l, b.Mode, running, t.SessionID)
		}
		if turn := m.turns[t.SessionID]; turn != nil && turn.taskID == t.ID {
			turn.mu.Lock()
			if len(turn.pending) > 0 {
				t.Status = "approval"
			}
			turn.mu.Unlock()
		}
	}
	return b, nil
}

func (m *Manager) runTasks() {
	defer m.wg.Done()
	timer := time.NewTicker(2 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-timer.C:
			if err := m.dispatchTask(m.ctx); err != nil && m.ctx.Err() == nil {
				m.logger.Warnw("dispatch queued task", "error", err)
			}
		}
	}
}

type queuedTask struct {
	id, sid, prompt, mode string
	running               int
}

// Read only the first queued task per eligible session. A busy session or
// paused account must not block unrelated work. Start at most one per sample.
func (m *Manager) dispatchTask(ctx context.Context) error {
	l := m.taskHost.load(time.Now())
	if l.hold != "" {
		return nil
	}
	rows, err := m.db.QueryContext(ctx, `SELECT t.id,t.session_id,t.prompt,COALESCE(q.mode,'auto'),
 (SELECT count(*) FROM agent_tasks r WHERE r.owner_id=t.owner_id AND r.status='running')
 FROM agent_tasks t JOIN project_sessions s ON s.id=t.session_id AND s.owner_id=t.owner_id
 JOIN projects p ON p.id=s.project_id JOIN users u ON u.id=t.owner_id
 LEFT JOIN task_settings q ON q.owner_id=t.owner_id
 WHERE t.status='queued' AND p.deleted_at IS NULL AND u.is_active AND u.deleted_at IS NULL
 AND COALESCE(q.mode,'auto')!='paused'
 AND t.position=(SELECT min(position) FROM agent_tasks a WHERE a.session_id=t.session_id AND a.status='queued')
 ORDER BY t.position`)
	if err != nil {
		return err
	}
	var candidates []queuedTask
	for rows.Next() {
		var t queuedTask
		if err := rows.Scan(&t.id, &t.sid, &t.prompt, &t.mode, &t.running); err != nil {
			rows.Close()
			return err
		}
		candidates = append(candidates, t)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, t := range candidates {
		m.mu.Lock()
		hold := m.taskHold(l, t.mode, t.running, t.sid)
		m.mu.Unlock()
		if hold != "" {
			continue
		}
		err := m.sendMessage(ctx, t.sid, MessageInput{Text: t.prompt}, &t)
		if errors.Is(err, ErrBusy) {
			continue
		}
		if err != nil {
			reason := "Could not start the task. Check the session before retrying."
			if errors.Is(err, ErrProfileRequired) {
				reason = "Choose a model in the session."
			}
			if errors.Is(err, ErrNotReady) {
				reason = "Session is not ready."
			}
			_, updateErr := m.db.ExecContext(ctx, "UPDATE agent_tasks SET status='failed',detail=?,updated_at=? WHERE id=? AND status IN ('queued','running')", reason, formatTime(time.Now()), t.id)
			if updateErr != nil {
				return updateErr
			}
			return err
		}
		return nil
	}
	return nil
}

// Caller holds m.mu, serializing the claim with manual sends and cancellation.
func (m *Manager) claimTask(ctx context.Context, t *queuedTask) error {
	now := time.Now()
	if m.taskHold(m.taskHost.load(now), t.mode, t.running, t.sid) != "" {
		return ErrBusy
	}
	result, err := m.db.ExecContext(ctx, `UPDATE agent_tasks SET status='running',updated_at=?
 WHERE id=? AND status='queued' AND COALESCE((SELECT mode FROM task_settings WHERE owner_id=agent_tasks.owner_id),'auto')=?
 AND EXISTS(SELECT 1 FROM users WHERE id=agent_tasks.owner_id AND is_active AND deleted_at IS NULL)
 AND EXISTS(SELECT 1 FROM project_sessions s JOIN projects p ON p.id=s.project_id
 WHERE s.id=agent_tasks.session_id AND s.owner_id=agent_tasks.owner_id AND p.deleted_at IS NULL)`, formatTime(now), t.id, t.mode)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return ErrBusy
	}
	m.lastTaskStart = now
	return nil
}
