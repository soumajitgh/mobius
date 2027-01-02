package httpapi

import (
	"context"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
)

type TurnPath struct {
	SessionPath
	TurnID string `path:"turnId" pattern:"^[0-9a-z]{12}$"`
}
type SessionTurn struct {
	ID        string    `json:"id"`
	SessionID string    `json:"session_id"`
	Status    string    `json:"status" enum:"running,completed,cancelled,failed"`
	CreatedAt time.Time `json:"created_at"`
}
type turnReader interface {
	Turn(context.Context, string, string) (session.TurnInfo, error)
}

func (h sessionHandlers) turn(ctx context.Context, in *TurnPath) (*httpkit.Response[SessionTurn], error) {
	if _, err := h.loadOwnedSession(ctx, in.SessionID); err != nil {
		return nil, err
	}
	reader, ok := h.Conversations.(turnReader)
	if !ok {
		return nil, httpkit.FailureUnavailable.Problem()
	}
	info, err := reader.Turn(ctx, in.SessionID, in.TurnID)
	if err != nil {
		return nil, h.fail("read turn", err)
	}
	return httpkit.Respond(SessionTurn{ID: info.ID, SessionID: in.SessionID, Status: info.Status, CreatedAt: info.CreatedAt}), nil
}
func (h sessionHandlers) accepted(ctx context.Context, id, turnID string) (*httpkit.Created[SessionTurn], error) {
	item := SessionTurn{ID: turnID, SessionID: id, Status: "running", CreatedAt: time.Now().UTC()}
	if reader, ok := h.Conversations.(turnReader); ok {
		if info, err := reader.Turn(ctx, id, turnID); err == nil {
			item.CreatedAt = info.CreatedAt
			item.Status = info.Status
		}
	}
	return httpkit.NewResource(sessionsPath+"/"+id+"/turns/"+turnID, item), nil
}
func (h sessionHandlers) stopRuntime(ctx context.Context, in *SessionPath) (*httpkit.NoContent, error) {
	if _, err := h.loadOwnedSession(ctx, in.SessionID); err != nil {
		return nil, err
	}
	runtime, ok := h.Sessions.(interface {
		StopRuntime(context.Context, string) error
	})
	if !ok {
		return nil, httpkit.FailureUnavailable.Problem()
	}
	if err := runtime.StopRuntime(ctx, in.SessionID); err != nil {
		return nil, h.fail("stop runtime", err)
	}
	return nil, nil
}
