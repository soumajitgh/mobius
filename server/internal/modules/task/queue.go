package task

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/modules/session/sessionerr"
	"github.com/soumajitgh/mobius/server/internal/platform/nanoid"
	"go.uber.org/zap"
)

// Runtime serializes queue decisions with manual session starts. Active,
// Busy, Cancel and Pending run under the session lock. Start acquires it.
type Runtime interface {
	Validate(context.Context, *sql.Tx, uuid.UUID, string) error
	Active() []string
	Busy(string) bool
	Cancel(string, string) bool
	Pending(string, string) bool
	Start(context.Context, *Candidate) error
}

type Service struct {
	db            *sql.DB
	mu            sync.Locker
	runtime       Runtime
	taskHost      *TaskHost
	logger        *zap.SugaredLogger
	lastTaskStart time.Time
}

func New(ctx context.Context, db *sql.DB, lock sync.Locker, runtime Runtime, host *TaskHost, logger *zap.SugaredLogger) (*Service, error) {
	svc := &Service{db: db, mu: lock, runtime: runtime, taskHost: host, logger: logger}
	// An interruption between claiming work and recording turn_started leaves
	// no event for recoverTurns to settle. Never replay an uncertain prompt.
	if _, err := db.ExecContext(ctx, "UPDATE agent_tasks SET status='failed',detail='Server interrupted task dispatch',updated_at=? WHERE status='running'", formatTime(time.Now())); err != nil {
		return nil, err
	}
	return svc, nil
}

func formatTime(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

type Task struct {
	ID, SessionID, ProjectName, SessionTitle, Harness, Prompt, Status, Detail string
	CreatedAt, UpdatedAt                                                      time.Time
}

type TaskBoard struct {
	Tasks      []Task
	Capacity   int
	Mode, Hold string
}

func (m *Service) EnqueueTask(ctx context.Context, owner uuid.UUID, id, prompt, key string) error {
	prompt = strings.TrimSpace(prompt)
	if !nanoid.Valid(id) || prompt == "" || utf8.RuneCountInString(prompt) > 4000 || len(key) < 8 || len(key) > 80 {
		return sessionerr.ErrInvalid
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
		return sessionerr.ErrInvalid
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err := m.runtime.Validate(ctx, tx, owner, id); err != nil {
		return err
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

func (m *Service) SetTaskMode(ctx context.Context, owner uuid.UUID, mode string) error {
	if _, ok := taskModes[mode]; !ok {
		return sessionerr.ErrInvalid
	}
	_, err := m.db.ExecContext(ctx, "INSERT INTO task_settings(owner_id,mode) VALUES(?,?) ON CONFLICT(owner_id) DO UPDATE SET mode=excluded.mode", owner.String(), mode)
	return err
}

func (m *Service) CancelTask(ctx context.Context, owner uuid.UUID, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	var sid string
	err := m.db.QueryRowContext(ctx, "SELECT session_id FROM agent_tasks WHERE id=? AND owner_id=?", id, owner.String()).Scan(&sid)
	if errors.Is(err, sql.ErrNoRows) {
		return sessionerr.ErrNotFound
	}
	if err != nil {
		return err
	}
	if m.runtime.Cancel(sid, id) {
		return nil
	}
	_, err = m.db.ExecContext(ctx, "UPDATE agent_tasks SET status='cancelled',updated_at=? WHERE id=? AND status='queued'", formatTime(time.Now()), id)
	return err
}

func (m *Service) TaskBoard(ctx context.Context, owner uuid.UUID) (TaskBoard, error) {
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
		if m.runtime.Pending(t.SessionID, t.ID) {
			t.Status = "approval"
		}
	}
	return b, nil
}
