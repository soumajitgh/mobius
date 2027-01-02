package httpapi

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit/middleware"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/nanoid"
	"go.uber.org/zap"
)

const (
	tasksPath          = "/api/v1/tasks"
	maxTaskPromptRunes = 4000
	minTaskRequestID   = 8
	maxTaskRequestID   = 80
)

// TaskQueue is the follow-up task queue surface backed by session.Manager.
type TaskQueue interface {
	GetTask(ctx context.Context, owner uuid.UUID, id string) (session.Task, error)
	TaskPage(ctx context.Context, owner uuid.UUID, sessionID, status string, before int64, limit int) ([]session.Task, int64, error)
	QueueStatus(ctx context.Context, owner uuid.UUID) (session.TaskBoard, error)
	TaskMode(ctx context.Context, owner uuid.UUID) (string, error)
	EnqueueTask(ctx context.Context, owner uuid.UUID, sessionID, prompt, requestID string) (session.Task, error)
	CancelTask(ctx context.Context, owner uuid.UUID, taskID string) error
	SetTaskMode(ctx context.Context, owner uuid.UUID, mode string) error
}

// TaskRoutes mounts the authenticated follow-up task endpoints under /api/v1/tasks.
func TaskRoutes(reads, writes httpkit.Group, queue TaskQueue, logger *zap.SugaredLogger) {
	if queue == nil {
		return
	}
	h := taskHandlers{tasks: queue, logger: logger}
	httpkit.Register(reads, httpkit.Operation{
		ID: "listTasks", Method: http.MethodGet, Path: tasksPath, Tag: "Tasks",
		Summary:     "List tasks",
		Description: "Lists tasks in reverse creation order.", Returns: "Task page.", Errors: []int{400},
	}, h.listTasks)
	httpkit.Register(reads, httpkit.Operation{
		ID: "getTask", Method: http.MethodGet, Path: tasksPath + "/{taskId}", Tag: "Tasks",
		Summary: "Get task",
		Returns: "Current task state.",
		Errors:  []int{404},
	}, h.getTask)
	httpkit.Register(reads, httpkit.Operation{
		ID: "getTaskQueue", Method: http.MethodGet, Path: tasksPath + "/queue", Tag: "Tasks",
		Summary: "Get queue capacity and mode",
		Returns: "Task queue.",
	}, h.queue)
	httpkit.Register(writes, httpkit.Operation{
		ID: "enqueueTask", Method: http.MethodPost, Path: tasksPath, Tag: "Tasks",
		Summary: "Queue a follow-up task",
		Description: "Queues a follow-up prompt in an existing ready session using its model and approval policy at " +
			"dispatch. Reuse Idempotency-Key with the same session_id and prompt to retry idempotently. Each " +
			"account can have up to 100 queued tasks.",
		Status:    http.StatusAccepted,
		Returns:   "Follow-up task accepted.",
		Errors:    []int{http.StatusBadRequest, http.StatusNotFound, http.StatusConflict, http.StatusServiceUnavailable},
		BodyLimit: 32 << 10,
	}, h.enqueueTask)
	httpkit.Register(writes, httpkit.Operation{
		ID: "cancelTask", Method: http.MethodPost, Path: tasksPath + "/{taskId}/cancel", Tag: "Tasks",
		Summary:     "Cancel task",
		Description: "Cancels a queued follow-up or requests cancellation of its running turn.",
		Status:      http.StatusAccepted,
		Returns:     "Cancelled, cancellation requested or already finished.",
		Errors:      []int{http.StatusNotFound},
	}, h.cancelTask)
}

type taskHandlers struct {
	tasks  TaskQueue
	logger *zap.SugaredLogger
}

func (h taskHandlers) fail(action string, err error) *httpkit.Problem {
	switch {
	case errors.Is(err, session.ErrNotFound):
		return httpkit.FailureNotFound.Problem()
	case errors.Is(err, session.ErrInvalid):
		return httpkit.FailureInvalidInput.Problem()
	case errors.Is(err, session.ErrBusy):
		return httpkit.FailureSessionBusy.Problem()
	case errors.Is(err, session.ErrNotReady):
		return httpkit.FailureSessionNotReady.Problem()
	case errors.Is(err, session.ErrProfileRequired):
		return httpkit.FailureProfileRequired.Problem()
	default:
		if h.logger != nil {
			h.logger.Errorw(action, "error", err)
		}
		return httpkit.FailureInternalError.Problem()
	}
}

func agentTaskView(t session.Task) AgentTask {
	harness := t.Harness
	if harness == "" {
		harness = session.DefaultHarness
	}
	return AgentTask{
		Id:           t.ID,
		SessionId:    t.SessionID,
		ProjectName:  t.ProjectName,
		SessionTitle: t.SessionTitle,
		Harness:      httpkit.SessionHarness(harness),
		Prompt:       t.Prompt,
		Status:       AgentTaskStatus(t.Status),
		Detail:       t.Detail,
		CreatedAt:    t.CreatedAt.UTC(),
		UpdatedAt:    t.UpdatedAt.UTC(),
	}
}

func (h taskHandlers) queue(ctx context.Context, _ *httpkit.NoInput) (*httpkit.Response[TaskBoard], error) {
	b, err := h.tasks.QueueStatus(ctx, middleware.PrincipalFrom(ctx).User.ID)
	if err != nil {
		return nil, h.fail("get task board", err)
	}
	out := TaskBoard{
		Mode:     httpkit.TaskMode(b.Mode),
		Capacity: b.Capacity,
		Hold:     b.Hold,
	}
	return httpkit.Respond(out), nil
}

type taskRequest struct {
	Key  string `header:"Idempotency-Key" required:"true" minLength:"8" maxLength:"80"`
	Body TaskInput
}

func (h taskHandlers) enqueueTask(ctx context.Context, in *taskRequest) (*httpkit.Created[AgentTask], error) {
	input := in.Body
	fields := httpkit.FieldErrors{}
	sessionID := strings.TrimSpace(input.SessionId)
	if !nanoid.Valid(sessionID) {
		fields["session_id"] = "invalid"
	}
	prompt := strings.TrimSpace(input.Prompt)
	if prompt == "" {
		fields["prompt"] = "required"
	} else if utf8.RuneCountInString(prompt) > maxTaskPromptRunes {
		fields["prompt"] = "max"
	}
	reqID := in.Key
	if len(httpkit.HTTPRequest(ctx).Header.Values("Idempotency-Key")) != 1 || len(reqID) < minTaskRequestID || len(reqID) > maxTaskRequestID {
		fields["Idempotency-Key"] = "invalid"
	}
	if len(fields) > 0 {
		return nil, httpkit.Invalid(fields)
	}

	task, err := h.tasks.EnqueueTask(ctx, middleware.PrincipalFrom(ctx).User.ID, sessionID, prompt, reqID)
	switch {
	case errors.Is(err, session.ErrQueueFull):
		return nil, httpkit.FailureTaskQueueFull.Problem()
	case errors.Is(err, session.ErrProfileRequired):
		return nil, httpkit.FailureProfileRequired.Problem()
	case errors.Is(err, session.ErrInvalid):
		return nil, httpkit.FailureIdempotencyConflict.Problem()
	case err != nil:
		return nil, h.fail("enqueue task", err)
	default:
		return httpkit.NewResource(tasksPath+"/"+task.ID, agentTaskView(task)), nil
	}
}

func (h taskHandlers) cancelTask(ctx context.Context, in *TaskPath) (*httpkit.Created[AgentTask], error) {
	taskID := in.TaskID
	if !nanoid.Valid(taskID) {
		return nil, httpkit.FailureNotFound.Problem()
	}
	if err := h.tasks.CancelTask(ctx, middleware.PrincipalFrom(ctx).User.ID, taskID); err != nil {
		return nil, h.fail("cancel task", err)
	}
	item, err := h.getTask(ctx, in)
	if err != nil {
		return nil, err
	}
	return httpkit.NewResource(tasksPath+"/"+taskID, item.Body.Data), nil
}

type taskQuery struct {
	Cursor    string `query:"cursor" maxLength:"32"`
	Limit     int    `query:"limit" minimum:"1" maximum:"100" default:"30"`
	SessionID string `query:"session_id" pattern:"^[0-9a-z]{12}$"`
	Status    string `query:"status" enum:"queued,running,approval,done,failed,cancelled"`
}

func (h taskHandlers) getTask(ctx context.Context, in *TaskPath) (*httpkit.Response[AgentTask], error) {
	item, err := h.tasks.GetTask(ctx, middleware.PrincipalFrom(ctx).User.ID, in.TaskID)
	if err != nil {
		return nil, h.fail("get task", err)
	}
	return httpkit.Respond(agentTaskView(item)), nil
}

func (h taskHandlers) listTasks(ctx context.Context, in *taskQuery) (*httpkit.Response[TaskList], error) {
	if in.SessionID != "" && !nanoid.Valid(in.SessionID) {
		return nil, httpkit.Invalid(httpkit.FieldErrors{"session_id": "invalid"})
	}
	var pos int64
	if in.Cursor != "" {
		raw, err := base64.RawURLEncoding.DecodeString(in.Cursor)
		n, e := strconv.ParseInt(string(raw), 10, 64)
		if err != nil || e != nil || n <= 0 {
			return nil, httpkit.FailureInvalidCursor.Problem()
		}
		pos = n
	}
	items, next, err := h.tasks.TaskPage(ctx, middleware.PrincipalFrom(ctx).User.ID, in.SessionID, in.Status, pos, in.Limit)
	if err != nil {
		return nil, h.fail("list tasks", err)
	}
	out := TaskList{Items: make([]AgentTask, 0, len(items))}
	for _, item := range items {
		out.Items = append(out.Items, agentTaskView(item))
	}
	if next > 0 {
		cursor := base64.RawURLEncoding.EncodeToString([]byte(strconv.FormatInt(next, 10)))
		out.NextCursor = &cursor
	}
	return httpkit.Respond(out), nil
}
