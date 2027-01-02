package restapi

import (
	"context"
	"encoding/base64"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/soumajitgh/mobius/apps/server/internal/platform/nanoid"
	"github.com/soumajitgh/mobius/apps/server/internal/restapi/middleware"
	"github.com/soumajitgh/mobius/apps/server/internal/session"
)

const (
	tasksPath          = "/api/v1/tasks"
	maxTaskPromptRunes = 4000
	minTaskRequestID   = 8
	maxTaskRequestID   = 80
)

func (h sessionHandlers) taskRoutes(reads, writes Group) {
	if h.tasks == nil {
		return
	}
	register(reads, operation{
		ID: "listTasks", Method: http.MethodGet, Path: tasksPath, Tag: "Tasks",
		Summary:     "List tasks",
		Description: "Lists tasks in reverse creation order.", Returns: "Task page.", Errors: []int{400},
	}, h.listTasks)
	register(reads, operation{ID: "getTask", Method: http.MethodGet, Path: tasksPath + "/{taskId}", Tag: "Tasks", Summary: "Get task", Returns: "Current task state.", Errors: []int{404}}, h.getTask)
	register(reads, operation{ID: "getTaskQueue", Method: http.MethodGet, Path: tasksPath + "/queue", Tag: "Tasks", Summary: "Get queue capacity and mode", Returns: "Task queue."}, h.queue)
	register(writes, operation{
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
	register(writes, operation{
		ID: "cancelTask", Method: http.MethodPost, Path: tasksPath + "/{taskId}/cancel", Tag: "Tasks",
		Summary:     "Cancel task",
		Description: "Cancels a queued follow-up or requests cancellation of its running turn.",
		Status:      http.StatusAccepted,
		Returns:     "Cancelled, cancellation requested or already finished.",
		Errors:      []int{http.StatusNotFound},
	}, h.cancelTask)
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
		Harness:      SessionHarness(harness),
		Prompt:       t.Prompt,
		Status:       AgentTaskStatus(t.Status),
		Detail:       t.Detail,
		CreatedAt:    t.CreatedAt.UTC(),
		UpdatedAt:    t.UpdatedAt.UTC(),
	}
}

func (h sessionHandlers) queue(ctx context.Context, _ *noInput) (*response[TaskBoard], error) {
	b, err := h.tasks.TaskBoard(ctx, middleware.PrincipalFrom(ctx).User.ID)
	if err != nil {
		return nil, h.fail("get task board", err)
	}
	out := TaskBoard{
		Mode:     TaskMode(b.Mode),
		Capacity: b.Capacity,
		Hold:     b.Hold,
	}
	return respond(out), nil
}

type taskRequest struct {
	Key  string `header:"Idempotency-Key" required:"true" minLength:"8" maxLength:"80"`
	Body TaskInput
}

func (h sessionHandlers) enqueueTask(ctx context.Context, in *taskRequest) (*created[AgentTask], error) {
	input := in.Body
	fields := fieldErrors{}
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
	if len(httpRequest(ctx).Header.Values("Idempotency-Key")) != 1 || len(reqID) < minTaskRequestID || len(reqID) > maxTaskRequestID {
		fields["Idempotency-Key"] = "invalid"
	}
	if len(fields) > 0 {
		return nil, invalid(fields)
	}

	task, err := h.tasks.EnqueueTask(ctx, middleware.PrincipalFrom(ctx).User.ID, sessionID, prompt, reqID)
	switch {
	case errors.Is(err, session.ErrQueueFull):
		return nil, problem(http.StatusConflict, "task_queue_full")
	case errors.Is(err, session.ErrProfileRequired):
		return nil, problem(http.StatusConflict, "profile_required")
	case errors.Is(err, session.ErrInvalid):
		return nil, problem(409, "idempotency_conflict")
	case err != nil:
		return nil, h.fail("enqueue task", err)
	default:
		return newResource(tasksPath+"/"+task.ID, agentTaskView(task)), nil
	}
}

func (h sessionHandlers) cancelTask(ctx context.Context, in *TaskPath) (*response[AgentTask], error) {
	taskID := in.TaskID
	if !nanoid.Valid(taskID) {
		return nil, problem(http.StatusNotFound, "not_found")
	}
	if err := h.tasks.CancelTask(ctx, middleware.PrincipalFrom(ctx).User.ID, taskID); err != nil {
		return nil, h.fail("cancel task", err)
	}
	return h.getTask(ctx, in)
}

type taskReader interface {
	GetTask(context.Context, uuid.UUID, string) (session.Task, error)
	TaskPage(context.Context, uuid.UUID, string, string, int64, int) ([]session.Task, int64, error)
}
type taskQuery struct {
	Cursor    string `query:"cursor" maxLength:"32"`
	Limit     int    `query:"limit" minimum:"1" maximum:"100" default:"30"`
	SessionID string `query:"session_id" pattern:"^[0-9a-z]{12}$"`
	Status    string `query:"status" enum:"queued,running,approval,done,failed,cancelled"`
}

func (h sessionHandlers) getTask(ctx context.Context, in *TaskPath) (*response[AgentTask], error) {
	reader, ok := h.tasks.(taskReader)
	if !ok {
		return nil, problem(503, "unavailable")
	}
	item, err := reader.GetTask(ctx, middleware.PrincipalFrom(ctx).User.ID, in.TaskID)
	if err != nil {
		return nil, h.fail("get task", err)
	}
	return respond(agentTaskView(item)), nil
}
func (h sessionHandlers) listTasks(ctx context.Context, in *taskQuery) (*response[TaskList], error) {
	reader, ok := h.tasks.(taskReader)
	if !ok {
		return nil, problem(503, "unavailable")
	}
	if in.SessionID != "" && !nanoid.Valid(in.SessionID) {
		return nil, invalid(fieldErrors{"session_id": "invalid"})
	}
	var pos int64
	if in.Cursor != "" {
		raw, err := base64.RawURLEncoding.DecodeString(in.Cursor)
		n, e := strconv.ParseInt(string(raw), 10, 64)
		if err != nil || e != nil || n <= 0 {
			return nil, problem(400, "invalid_cursor")
		}
		pos = n
	}
	items, next, err := reader.TaskPage(ctx, middleware.PrincipalFrom(ctx).User.ID, in.SessionID, in.Status, pos, in.Limit)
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
	return respond(out), nil
}
