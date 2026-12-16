package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/modules/session"
	"github.com/soumajitgh/mobius/server/internal/transport/middleware"
)

type taskQueue interface {
	TaskBoard(context.Context, uuid.UUID) (session.TaskBoard, error)
	EnqueueTask(context.Context, uuid.UUID, string, string, string) error
	CancelTask(context.Context, uuid.UUID, string) error
	SetTaskMode(context.Context, uuid.UUID, string) error
}

func (h sessionHandlers) taskRoutes(reads, writes chi.Router, q taskQueue) {
	const path = "/api/v1/tasks"
	reads.Get(path, func(w http.ResponseWriter, r *http.Request) {
		b, err := q.TaskBoard(r.Context(), middleware.Principal(r).User.ID)
		if err != nil {
			h.fail(w, "get task board", err)
			return
		}
		out := TaskBoard{Mode: TaskMode(b.Mode), Capacity: b.Capacity, Hold: b.Hold, Tasks: make([]AgentTask, 0, len(b.Tasks))}
		for _, t := range b.Tasks {
			out.Tasks = append(out.Tasks, AgentTask{
				Id: t.ID, SessionId: t.SessionID, ProjectName: t.ProjectName, SessionTitle: t.SessionTitle,
				Harness: t.Harness, Prompt: t.Prompt, Status: AgentTaskStatus(t.Status), Detail: t.Detail,
				CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt,
			})
		}
		writeJSON(w, out)
	})
	writes.Post(path, func(w http.ResponseWriter, r *http.Request) {
		input, err := decodeLimit[TaskInput](w, r, 32<<10)
		if err != nil {
			failure(w, err)
			return
		}
		err = q.EnqueueTask(r.Context(), middleware.Principal(r).User.ID, input.SessionId, input.Prompt, input.RequestId)
		switch {
		case errors.Is(err, session.ErrQueueFull):
			WriteProblem(w, http.StatusConflict, "task_queue_full")
		case errors.Is(err, session.ErrProfileRequired):
			WriteProblem(w, http.StatusConflict, "profile_required")
		case err != nil:
			h.fail(w, "enqueue task", err)
		default:
			w.WriteHeader(http.StatusAccepted)
		}
	})
	writes.Put(path+"/mode", func(w http.ResponseWriter, r *http.Request) {
		input, err := decode[TaskSettings](w, r)
		if err != nil {
			failure(w, err)
			return
		}
		if err := q.SetTaskMode(r.Context(), middleware.Principal(r).User.ID, string(input.Mode)); err != nil {
			h.fail(w, "set task mode", err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	writes.Post(path+"/{taskId}/cancel", func(w http.ResponseWriter, r *http.Request) {
		if err := q.CancelTask(r.Context(), middleware.Principal(r).User.ID, chi.URLParam(r, "taskId")); err != nil {
			h.fail(w, "cancel task", err)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	})
}
