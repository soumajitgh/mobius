package api

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/nanoid"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/middleware"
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
		Summary: "List tasks",
		Description: "Returns pending and running follow-ups and the latest 50 finished tasks in active projects, " +
			"along with current queue capacity.",
		Returns: "Task board and queue capacity.",
	}, h.listTasks)
	register(writes, operation{
		ID: "enqueueTask", Method: http.MethodPost, Path: tasksPath, Tag: "Tasks",
		Summary: "Queue a follow-up task",
		Description: "Queues a follow-up prompt in an existing ready session using its model and approval policy at " +
			"dispatch. Reuse request_id with the same session_id and prompt to retry idempotently. Each " +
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

func (h sessionHandlers) listTasks(ctx context.Context, _ *noInput) (*response[TaskBoard], error) {
	b, err := h.tasks.TaskBoard(ctx, middleware.PrincipalFrom(ctx).User.ID)
	if err != nil {
		return nil, h.fail("get task board", err)
	}
	out := TaskBoard{
		Mode:     TaskMode(b.Mode),
		Capacity: b.Capacity,
		Hold:     b.Hold,
		Tasks:    make([]AgentTask, 0, len(b.Tasks)),
	}
	for _, t := range b.Tasks {
		out.Tasks = append(out.Tasks, agentTaskView(t))
	}
	return respond(out), nil
}

func (h sessionHandlers) enqueueTask(ctx context.Context, in *bodyInput[TaskInput]) (*response[AgentTask], error) {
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
	reqID := input.RequestId
	if len(reqID) < minTaskRequestID || len(reqID) > maxTaskRequestID {
		fields["request_id"] = "invalid"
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
		return nil, invalid(fieldErrors{"request_id": "invalid"})
	case err != nil:
		return nil, h.fail("enqueue task", err)
	default:
		return respond(agentTaskView(task)), nil
	}
}

func (h sessionHandlers) cancelTask(ctx context.Context, in *TaskPath) (*noContent, error) {
	taskID := in.TaskID
	if !nanoid.Valid(taskID) {
		return nil, problem(http.StatusNotFound, "not_found")
	}
	if err := h.tasks.CancelTask(ctx, middleware.PrincipalFrom(ctx).User.ID, taskID); err != nil {
		return nil, h.fail("cancel task", err)
	}
	return nil, nil
}
