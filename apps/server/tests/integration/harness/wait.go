package harness

import (
	"net/http"
	"slices"
	"testing"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	sessionhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/session/httpapi"
)

// WaitTimeout bounds how long tests wait for background work. It is generous,
// because the race detector and a busy machine slow everything down.
const WaitTimeout = 10 * time.Second

// Eventually waits until ok returns true. Poll services or fakes rather than the
// HTTP API, whose read limit allows a burst of 30 requests per account.
func Eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(WaitTimeout)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// Receive returns the next value of ch, or the zero value once ch is closed. It
// fails the test after WaitTimeout.
func Receive[T any](t *testing.T, what string, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(WaitTimeout):
		t.Fatalf("timed out waiting for %s", what)
		panic("unreachable")
	}
}

// Decode checks the status of r and returns its data.
func Decode[T any](t *testing.T, r *Response, status int) T {
	t.Helper()
	var out T
	r.ExpectStatus(t, status).DecodeData(t, &out)
	return out
}

// CreateSession creates a session through the API and waits until its start
// finished, successfully or not.
func (a *App) CreateSession(t *testing.T, client *Client, in sessionhttp.CreateSessionInput) sessionhttp.Session {
	t.Helper()
	created := Decode[sessionhttp.Session](t, client.Post(t, "/api/v1/sessions", in), http.StatusCreated)
	a.WaitSessionSettled(t, created.Id)
	return Decode[sessionhttp.Session](t, client.Get(t, "/api/v1/sessions/"+created.Id), http.StatusOK)
}

// WaitSessionSettled waits until a session is no longer starting.
func (a *App) WaitSessionSettled(t *testing.T, sessionID string) {
	t.Helper()
	Eventually(t, "session "+sessionID+" to settle", func() bool {
		s, err := a.Sessions.Get(t.Context(), sessionID)
		if err != nil {
			t.Fatalf("read session %s: %v", sessionID, err)
		}
		return s.Status != "starting"
	})
}

// WaitSessionIdle waits until a session runs no turn.
func (a *App) WaitSessionIdle(t *testing.T, sessionID string) {
	t.Helper()
	Eventually(t, "session "+sessionID+" to become idle", func() bool { return !a.Sessions.Running(sessionID) })
}

// WaitEvent waits until a session's stored transcript contains an event of type
// typ after sequence number after, and returns the first one. The ItemID of a
// permission request is what the permissions endpoint takes.
func (a *App) WaitEvent(t *testing.T, sessionID string, typ session.EventType, after int64) session.Event {
	t.Helper()
	var found session.Event
	Eventually(t, string(typ)+" in session "+sessionID, func() bool {
		transcript, err := a.Sessions.Transcript(t.Context(), sessionID)
		if err != nil {
			t.Fatalf("read transcript of session %s: %v", sessionID, err)
		}
		i := slices.IndexFunc(transcript.Events, func(e session.Event) bool { return e.Type == typ && e.Seq > after })
		if i >= 0 {
			found = transcript.Events[i]
		}
		return i >= 0
	})
	return found
}
