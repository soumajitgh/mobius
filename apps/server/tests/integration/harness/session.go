package harness

import (
	"net/http"
	"sync"
	"testing"

	sessionhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/session/httpapi"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
)

// SendTurn posts text as a turn of a session and returns the accepted turn.
func (a *App) SendTurn(t *testing.T, client *Client, sessionID, text string) sessionhttp.SessionTurn {
	t.Helper()
	return Decode[sessionhttp.SessionTurn](t,
		client.Post(t, "/api/v1/sessions/"+sessionID+"/turns", sessionhttp.SendMessageInput{Text: &text}), http.StatusAccepted)
}

// FinishTurn waits until a session is idle and returns the status the API
// reports for the turn.
func (a *App) FinishTurn(t *testing.T, client *Client, turn sessionhttp.SessionTurn) string {
	t.Helper()
	a.WaitSessionIdle(t, turn.SessionID)
	return Decode[sessionhttp.SessionTurn](t,
		client.Get(t, "/api/v1/sessions/"+turn.SessionID+"/turns/"+turn.ID), http.StatusOK).Status
}

// HoldStarts keeps hosts that start from now on from reporting ready until
// release is called. held receives the session ID of each host that waits. It
// replaces SetReady.
func (f *FakeRunner) HoldStarts(t *testing.T) (held <-chan string, release func()) {
	t.Helper()
	waiting, proceed := make(chan string, 16), make(chan struct{})
	f.SetReady(func(req protocol.StartRequest, _ *protocol.Event) {
		waiting <- req.Session
		<-proceed
	})
	release = sync.OnceFunc(func() { close(proceed) })
	// The app cannot shut down while a host ignores its context.
	t.Cleanup(release)
	return waiting, release
}
