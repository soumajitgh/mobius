package restapi_test

import (
	"context"
	harnesshttp "github.com/soumajitgh/mobius/apps/server/internal/modules/harness/httpapi"
	"net/http"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit/middleware"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/harness"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/identity"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	"github.com/soumajitgh/mobius/apps/server/internal/restapi"
	"go.uber.org/zap"
)

type stubHarnessManager struct {
	statuses map[string]harness.Status
}

func (s *stubHarnessManager) Statuses() map[string]harness.Status { return s.statuses }
func (s *stubHarnessManager) UpdateInfo(kind, id string) (harness.UpdateInfo, bool) {
	return harness.UpdateInfo{ID: id, Status: "running"}, id == "test"
}
func (s *stubHarnessManager) StartUpdate(kind string) (harness.UpdateInfo, error) {
	st, ok := s.statuses[kind]
	if !ok {
		return harness.UpdateInfo{}, harness.ErrUnknown
	}
	st.Updating = true
	s.statuses[kind] = st
	return harness.UpdateInfo{ID: "test", Status: "running"}, nil
}
func (s *stubHarnessManager) UsePrevious(_ context.Context, kind string) error {
	st, ok := s.statuses[kind]
	if !ok {
		return harness.ErrUnknown
	}
	if !st.CanRevert {
		return harness.ErrNoPrevious
	}
	st.Version = st.Previous
	st.CanRevert = false
	s.statuses[kind] = st
	return nil
}
func (s *stubHarnessManager) SetAutoUpdate(_ context.Context, kind string, on bool) error {
	st, ok := s.statuses[kind]
	if !ok {
		return harness.ErrUnknown
	}
	st.AutoUpdate = on
	s.statuses[kind] = st
	return nil
}

func TestHarnessRoutes(t *testing.T) {
	mgr := &stubHarnessManager{
		statuses: map[string]harness.Status{
			session.HarnessCodex: {
				Version:    "1.2.0",
				Previous:   "1.1.0",
				CanRevert:  true,
				AutoUpdate: true,
			},
		},
	}
	r := chi.NewRouter()
	owner := uuid.New()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			p := identity.Principal{User: identity.Account{ID: owner, Role: "admin", IsActive: true}, Session: uuid.New()}
			next.ServeHTTP(w, middleware.With(req, p))
		})
	})
	group := restapi.NewSpec().Authenticated(r)
	harnesshttp.HarnessRoutes(group, group, mgr, nil, zap.NewNop().Sugar())

	listRec := doAuthedJSON(t, r, http.MethodGet, "/api/v1/harnesses", "", nil)
	if listRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/harnesses got %d: %s", listRec.Code, listRec.Body.String())
	}
	var listed harnesshttp.HarnessList
	if err := decodeData(listRec.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Harnesses) != 1 || listed.Harnesses[0].Version != "1.2.0" {
		t.Fatalf("unexpected harnesses: %+v", listed)
	}

	patchRec := doAuthedJSON(t, r, http.MethodPatch, "/api/v1/harnesses/codex", "", map[string]bool{"auto_update": false})
	if patchRec.Code != http.StatusOK {
		t.Fatalf("PATCH harness got %d: %s", patchRec.Code, patchRec.Body.String())
	}
	if mgr.statuses[session.HarnessCodex].AutoUpdate {
		t.Fatal("expected auto_update=false")
	}

	updRec := doAuthedJSON(t, r, http.MethodPost, "/api/v1/harnesses/codex/updates", "", nil)
	if updRec.Code != http.StatusAccepted {
		t.Fatalf("POST harness update got %d: %s", updRec.Code, updRec.Body.String())
	}

	if poll := doAuthedJSON(t, r, http.MethodGet, updRec.Header().Get("Location"), "", nil); poll.Code != 200 {
		t.Fatal(poll.Body)
	}
	revRec := doAuthedJSON(t, r, http.MethodPost, "/api/v1/harnesses/codex/rollback", "", nil)
	if revRec.Code != http.StatusOK {
		t.Fatalf("POST harness revert got %d: %s", revRec.Code, revRec.Body.String())
	}
	if mgr.statuses[session.HarnessCodex].Version != "1.1.0" {
		t.Fatalf("expected reverted version 1.1.0, got %s", mgr.statuses[session.HarnessCodex].Version)
	}
}
