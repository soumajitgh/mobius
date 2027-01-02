package task

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session/sessionerr"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/database"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/nanoid"
	"go.uber.org/zap"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Runtime serializes queue decisions with manual session starts. Active,
// Busy, Cancel and Pending run under the session lock. Start acquires it.
type Runtime interface {
	Validate(context.Context, *gorm.DB, uuid.UUID, string) error
	Active() []string
	Busy(string) bool
	Cancel(string, string) bool
	Pending(string, string) bool
	Start(context.Context, *Candidate) error
}

type Service struct {
	db            *gorm.DB
	mu            sync.Locker
	runtime       Runtime
	taskHost      *TaskHost
	logger        *zap.SugaredLogger
	lastTaskStart time.Time
}

type agentTaskRecord struct {
	Position  int64  `gorm:"column:position;primaryKey;autoIncrement"`
	ID        string `gorm:"column:id"`
	OwnerID   string `gorm:"column:owner_id"`
	RequestID string `gorm:"column:request_id"`
	SessionID string `gorm:"column:session_id"`
	Prompt    string `gorm:"column:prompt"`
	Status    string `gorm:"column:status"`
	Detail    string `gorm:"column:detail"`
	CreatedAt string `gorm:"column:created_at"`
	UpdatedAt string `gorm:"column:updated_at"`
}

func (agentTaskRecord) TableName() string { return "agent_tasks" }

type taskSettingsRecord struct {
	OwnerID string `gorm:"column:owner_id;primaryKey"`
	Mode    string `gorm:"column:mode"`
}

func (taskSettingsRecord) TableName() string { return "task_settings" }

func New(ctx context.Context, db *gorm.DB, lock sync.Locker, runtime Runtime, host *TaskHost, logger *zap.SugaredLogger) (*Service, error) {
	svc := &Service{db: db, mu: lock, runtime: runtime, taskHost: host, logger: logger}
	// An interruption between claiming work and recording turn_started leaves
	// no event for recoverTurns to settle. Never replay an uncertain prompt.
	if err := db.WithContext(ctx).
		Model(&agentTaskRecord{}).
		Where("status = ?", "running").
		Updates(map[string]any{
			"status":     "failed",
			"detail":     "Server interrupted task dispatch",
			"updated_at": formatTime(time.Now()),
		}).Error; err != nil {
		return nil, err
	}
	return svc, nil
}

func formatTime(t time.Time) string { return database.FormatTimestamp(t) }

type Task struct {
	ID, SessionID, ProjectName, SessionTitle, Harness, Prompt, Status, Detail string
	CreatedAt, UpdatedAt                                                      time.Time
}

type TaskBoard struct {
	Tasks      []Task
	Capacity   int
	Mode, Hold string
}

func (m *Service) EnqueueTask(ctx context.Context, owner uuid.UUID, id, prompt, key string) (Task, error) {
	prompt = strings.TrimSpace(prompt)
	if !nanoid.Valid(id) || prompt == "" || utf8.RuneCountInString(prompt) > 4000 || len(key) < 8 || len(key) > 80 {
		return Task{}, sessionerr.ErrInvalid
	}
	var taskID string
	err := m.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var existing agentTaskRecord
		err := tx.Select("id, session_id, prompt").
			Where("owner_id = ? AND request_id = ?", owner.String(), key).
			Take(&existing).Error
		if err == nil {
			if existing.SessionID == id && existing.Prompt == prompt {
				taskID = existing.ID
				return nil
			}
			return sessionerr.ErrInvalid
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		if err := m.runtime.Validate(ctx, tx, owner, id); err != nil {
			return err
		}
		var queued int64
		if err := tx.Model(&agentTaskRecord{}).
			Where("owner_id = ? AND status = ?", owner.String(), "queued").
			Count(&queued).Error; err != nil {
			return err
		}
		if queued >= 100 {
			return ErrQueueFull
		}
		now := formatTime(time.Now())
		rec := agentTaskRecord{
			ID:        nanoid.New(),
			OwnerID:   owner.String(),
			SessionID: id,
			RequestID: key,
			Prompt:    prompt,
			Status:    "queued",
			CreatedAt: now,
			UpdatedAt: now,
		}
		if err := tx.Create(&rec).Error; err != nil {
			return err
		}
		taskID = rec.ID
		return nil
	})
	if err != nil {
		return Task{}, err
	}
	return m.GetTask(ctx, owner, taskID)
}

func (m *Service) GetTask(ctx context.Context, owner uuid.UUID, id string) (Task, error) {
	var r taskBoardRow
	err := m.db.WithContext(ctx).
		Table("agent_tasks t").
		Select("t.id, t.session_id, p.name AS project_name, s.title AS session_title, s.harness_kind, t.prompt, t.status, t.detail, t.created_at, t.updated_at").
		Joins("JOIN project_sessions s ON t.session_id = s.id").
		Joins("JOIN projects p ON p.id = s.project_id").
		Where("t.id = ? AND t.owner_id = ? AND s.owner_id = t.owner_id AND p.deleted_at IS NULL", id, owner.String()).
		Take(&r).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return Task{}, sessionerr.ErrNotFound
	}
	if err != nil {
		return Task{}, err
	}
	return m.view(r)
}

func (m *Service) view(r taskBoardRow) (Task, error) {
	var err error
	t := Task{
		ID:           r.ID,
		SessionID:    r.SessionID,
		ProjectName:  r.ProjectName,
		SessionTitle: r.SessionTitle,
		Harness:      r.HarnessKind,
		Prompt:       r.Prompt,
		Status:       r.Status,
		Detail:       r.Detail,
	}
	if t.CreatedAt, err = database.ParseTimestamp(r.CreatedAt); err != nil {
		return Task{}, err
	}
	if t.UpdatedAt, err = database.ParseTimestamp(r.UpdatedAt); err != nil {
		return Task{}, err
	}
	if t.Status == "running" {
		m.mu.Lock()
		if m.runtime.Pending(t.SessionID, t.ID) {
			t.Status = "approval"
		}
		m.mu.Unlock()
	}
	return t, nil
}

func (m *Service) TaskMode(ctx context.Context, owner uuid.UUID) (string, error) {
	var settings taskSettingsRecord
	err := m.db.WithContext(ctx).
		Select("mode").
		Where("owner_id = ?", owner.String()).
		Take(&settings).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "auto", nil
	}
	if err != nil {
		return "", err
	}
	return settings.Mode, nil
}

var ErrQueueFull = errors.New("task queue full")

func (m *Service) SetTaskMode(ctx context.Context, owner uuid.UUID, mode string) error {
	return SaveMode(ctx, m.db, owner, mode)
}
func SaveMode(ctx context.Context, db *gorm.DB, owner uuid.UUID, mode string) error {
	if _, ok := taskModes[mode]; !ok {
		return sessionerr.ErrInvalid
	}
	rec := taskSettingsRecord{OwnerID: owner.String(), Mode: mode}
	return db.WithContext(ctx).
		Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "owner_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"mode"}),
		}).
		Create(&rec).Error
}

func (m *Service) CancelTask(ctx context.Context, owner uuid.UUID, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	var rec agentTaskRecord
	err := m.db.WithContext(ctx).
		Select("session_id").
		Where("id = ? AND owner_id = ?", id, owner.String()).
		Take(&rec).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return sessionerr.ErrNotFound
	}
	if err != nil {
		return err
	}
	if m.runtime.Cancel(rec.SessionID, id) {
		return nil
	}
	return m.db.WithContext(ctx).
		Model(&agentTaskRecord{}).
		Where("id = ? AND status = ?", id, "queued").
		Updates(map[string]any{"status": "cancelled", "updated_at": formatTime(time.Now())}).Error
}

type taskBoardRow struct {
	Position     int64
	ID           string `gorm:"column:id"`
	SessionID    string `gorm:"column:session_id"`
	ProjectName  string `gorm:"column:project_name"`
	SessionTitle string `gorm:"column:session_title"`
	HarnessKind  string `gorm:"column:harness_kind"`
	Prompt       string `gorm:"column:prompt"`
	Status       string `gorm:"column:status"`
	Detail       string `gorm:"column:detail"`
	CreatedAt    string `gorm:"column:created_at"`
	UpdatedAt    string `gorm:"column:updated_at"`
}

func (m *Service) TaskBoard(ctx context.Context, owner uuid.UUID) (TaskBoard, error) {
	var b TaskBoard
	var settings taskSettingsRecord
	err := m.db.WithContext(ctx).
		Select("mode").
		Where("owner_id = ?", owner.String()).
		Take(&settings).Error
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		b.Mode = "auto"
	case err != nil:
		return b, err
	default:
		b.Mode = settings.Mode
	}

	var rows []taskBoardRow
	if err := m.db.WithContext(ctx).
		Table("agent_tasks t").
		Select("t.id, t.session_id, p.name AS project_name, s.title AS session_title, s.harness_kind, t.prompt, t.status, t.detail, t.created_at, t.updated_at").
		Joins("JOIN project_sessions s ON t.session_id = s.id").
		Joins("JOIN projects p ON p.id = s.project_id").
		Where("t.owner_id = ? AND s.owner_id = t.owner_id AND p.deleted_at IS NULL", owner.String()).
		Order("CASE t.status WHEN 'running' THEN 0 WHEN 'queued' THEN 1 ELSE 2 END, CASE WHEN t.status = 'queued' THEN t.position END, t.updated_at DESC, t.position DESC").
		Limit(158).
		Scan(&rows).Error; err != nil {
		return b, err
	}

	running, history := 0, 0
	for _, r := range rows {
		t := Task{
			ID:           r.ID,
			SessionID:    r.SessionID,
			ProjectName:  r.ProjectName,
			SessionTitle: r.SessionTitle,
			Harness:      r.HarnessKind,
			Prompt:       r.Prompt,
			Status:       r.Status,
			Detail:       r.Detail,
		}
		if t.CreatedAt, err = database.ParseTimestamp(r.CreatedAt); err != nil {
			return b, err
		}
		if t.UpdatedAt, err = database.ParseTimestamp(r.UpdatedAt); err != nil {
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

// Page uses insertion order so state changes do not reorder pending work.
func (m *Service) Page(ctx context.Context, owner uuid.UUID, sid, status string, before int64, limit int) ([]Task, int64, error) {
	q := m.db.WithContext(ctx).Table("agent_tasks t").
		Select("t.position,t.id,t.session_id,p.name AS project_name,s.title AS session_title,s.harness_kind,t.prompt,t.status,t.detail,t.created_at,t.updated_at").
		Joins("JOIN project_sessions s ON s.id=t.session_id AND s.owner_id=t.owner_id").
		Joins("JOIN projects p ON p.id=s.project_id AND p.deleted_at IS NULL").
		Where("t.owner_id=?", owner.String())
	if sid != "" {
		q = q.Where("t.session_id=?", sid)
	}
	if before > 0 {
		q = q.Where("t.position < ?", before)
	}
	if status == "approval" || status == "running" {
		q = q.Where("t.status='running'")
	} else {
		if status != "" {
			q = q.Where("t.status=?", status)
		}
		q = q.Limit(limit + 1)
	}
	var rows []taskBoardRow
	if err := q.Order("t.position DESC").Scan(&rows).Error; err != nil {
		return nil, 0, err
	}
	var last int64
	out := make([]Task, 0, limit)
	for _, r := range rows {
		t, err := m.view(r)
		if err != nil {
			return nil, 0, err
		}
		if status != "" && status != t.Status {
			continue
		}
		if len(out) == limit {
			return out, last, nil
		}
		out = append(out, t)
		last = r.Position
	}
	return out, 0, nil
}

// QueueStatus reads capacity without loading task prompts and completed history.
func (m *Service) QueueStatus(ctx context.Context, owner uuid.UUID) (TaskBoard, error) {
	mode, err := m.TaskMode(ctx, owner)
	if err != nil {
		return TaskBoard{}, err
	}
	var running int64
	if err := m.db.WithContext(ctx).Model(&agentTaskRecord{}).Where("owner_id = ? AND status = 'running'", owner.String()).Count(&running).Error; err != nil {
		return TaskBoard{}, err
	}
	load := m.taskHost.load(time.Now())
	m.mu.Lock()
	defer m.mu.Unlock()
	return TaskBoard{Mode: mode, Capacity: min(load.capacity, taskModes[mode]), Hold: m.taskHold(load, mode, int(running), "")}, nil
}

// Prune deletes terminal tasks (done, failed, cancelled) last updated before
// cutoff while keeping queued and running work intact.
func (m *Service) Prune(ctx context.Context, before time.Time) (int64, error) {
	res := m.db.WithContext(ctx).
		Where("status IN ? AND updated_at < ?", []string{"done", "failed", "cancelled"}, formatTime(before)).
		Delete(&agentTaskRecord{})
	return res.RowsAffected, res.Error
}
