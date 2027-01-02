package editorproxy_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session/editorproxy"
)

type stubSessions struct {
	item *session.Session
}

func (s stubSessions) Get(_ context.Context, id string) (*session.Session, error) {
	if s.item == nil || s.item.ID != id {
		return nil, session.ErrNotFound
	}
	return s.item, nil
}

type stubOpener struct {
	err error
}

func (o stubOpener) OpenEditor(context.Context, string, string) (*session.EditorTunnel, error) {
	return nil, o.err
}

func TestLaunchTicketRedemptionAndSingleUse(t *testing.T) {
	owner := uuid.New()
	sessID := "abc123def456"
	h := editorproxy.New(
		stubSessions{item: &session.Session{ID: sessID, OwnerID: owner, Status: session.Ready}},
		stubOpener{err: session.ErrNotReady},
		nil,
	)
	r := chi.NewRouter()
	h.Routes(r)

	launchURL := h.LaunchURL(sessID, owner)
	if !strings.HasPrefix(launchURL, "/editor/"+sessID+"?ticket=") {
		t.Fatalf("unexpected launch URL: %s", launchURL)
	}

	// Unauthenticated request without ticket or cookie must return 401.
	unauthRec := httptest.NewRecorder()
	r.ServeHTTP(unauthRec, httptest.NewRequest(http.MethodGet, "/editor/"+sessID+"/", nil))
	if unauthRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without cookie, got %d", unauthRec.Code)
	}

	// First redemption sets scoped HttpOnly cookie and redirects to workspace.
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, launchURL, nil))
	if rec.Code != http.StatusFound {
		t.Fatalf("expected 302 on ticket redemption, got %d", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != editorproxy.WorkspaceURL(sessID) {
		t.Fatalf("expected Location %q, got %q", editorproxy.WorkspaceURL(sessID), loc)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != "mobius_editor" || !cookies[0].HttpOnly || cookies[0].Path != "/editor/"+sessID {
		t.Fatalf("unexpected cookies: %+v", cookies)
	}

	// Reusing the same single-use ticket must be rejected with 401.
	replayRec := httptest.NewRecorder()
	r.ServeHTTP(replayRec, httptest.NewRequest(http.MethodGet, launchURL, nil))
	if replayRec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 on replayed ticket, got %d", replayRec.Code)
	}

	// Request with the granted cookie passes auth and reaches OpenEditor (409 from ErrNotReady stub).
	req := httptest.NewRequest(http.MethodGet, "/editor/"+sessID+"/", nil)
	req.AddCookie(cookies[0])
	authedRec := httptest.NewRecorder()
	r.ServeHTTP(authedRec, req)
	if authedRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 from stub OpenEditor after cookie auth, got %d", authedRec.Code)
	}
}
