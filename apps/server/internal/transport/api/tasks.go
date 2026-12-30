package api

import (
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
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

func (h sessionHandlers) taskRoutes(reads, writes chi.Router) {
	if h.tasks == nil {
		return
	}
	reads.Get(tasksPath, h.listTasks)
	writes.Post(tasksPath, h.enqueueTask)
	writes.Post(tasksPath+"/{taskId}/cancel", h.cancelTask)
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

func (h sessionHandlers) listTasks(w http.ResponseWriter, r *http.Request) {
	b, err := h.tasks.TaskBoard(r.Context(), middleware.Principal(r).User.ID)
	if err != nil {
		h.fail(w, "get task board", err)
		return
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
	writeJSON(w, out)
}

func (h sessionHandlers) enqueueTask(w http.ResponseWriter, r *http.Request) {
	input, ok := decodeJSONLimit[TaskInput](w, r, 32<<10)
	if !ok {
		return
	}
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
		writeFieldErrors(w, fields)
		return
	}

	task, err := h.tasks.EnqueueTask(r.Context(), middleware.Principal(r).User.ID, sessionID, prompt, reqID)
	switch {
	case errors.Is(err, session.ErrQueueFull):
		WriteProblem(w, http.StatusConflict, "task_queue_full")
	case errors.Is(err, session.ErrProfileRequired):
		WriteProblem(w, http.StatusConflict, "profile_required")
	case errors.Is(err, session.ErrInvalid):
		writeFieldErrors(w, fieldErrors{"request_id": "invalid"})
	case err != nil:
		h.fail(w, "enqueue task", err)
	default:
		writeJSONStatus(w, http.StatusAccepted, agentTaskView(task))
	}
}

func (h sessionHandlers) cancelTask(w http.ResponseWriter, r *http.Request) {
	taskID := chi.URLParam(r, "taskId")
	if !nanoid.Valid(taskID) {
		WriteProblem(w, http.StatusNotFound, "not_found")
		return
	}
	if err := h.tasks.CancelTask(r.Context(), middleware.Principal(r).User.ID, taskID); err != nil {
		h.fail(w, "cancel task", err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}
