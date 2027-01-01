package harnessapi_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/harness"
	"github.com/soumajitgh/mobius/apps/server/internal/harness/harnessapi"
	"github.com/soumajitgh/mobius/apps/server/internal/identity"
	"github.com/soumajitgh/mobius/apps/server/internal/session"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/apitest"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/middleware"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/rest"
	"go.uber.org/zap"
)

type stubHarnessManager struct {
	statuses map[string]harness.Status
}

func (s *stubHarnessManager) Statuses() map[string]harness.Status { return s.statuses }
func (s *stubHarnessManager) Update(kind string) error {
	st, ok := s.statuses[kind]
	if !ok {
		return harness.ErrUnknown
	}
	st.Updating = true
	s.statuses[kind] = st
	return nil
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
	group := rest.NewSpec().Authenticated(r)
	harnessapi.Routes(group, group, mgr, nil, zap.NewNop().Sugar())

	listRec := apitest.DoJSON(t, r, http.MethodGet, "/api/v1/harnesses", "", nil)
	if listRec.Code != http.StatusOK {
		t.Fatalf("GET /api/v1/harnesses got %d: %s", listRec.Code, listRec.Body.String())
	}
	var listed harnessapi.HarnessList
	if err := json.NewDecoder(listRec.Body).Decode(&listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Harnesses) != 1 || listed.Harnesses[0].Version != "1.2.0" {
		t.Fatalf("unexpected harnesses: %+v", listed)
	}

	patchRec := apitest.DoJSON(t, r, http.MethodPatch, "/api/v1/harnesses/codex", "", map[string]bool{"auto_update": false})
	if patchRec.Code != http.StatusOK {
		t.Fatalf("PATCH harness got %d: %s", patchRec.Code, patchRec.Body.String())
	}
	if mgr.statuses[session.HarnessCodex].AutoUpdate {
		t.Fatal("expected auto_update=false")
	}

	updRec := apitest.DoJSON(t, r, http.MethodPost, "/api/v1/harnesses/codex/update", "", nil)
	if updRec.Code != http.StatusAccepted {
		t.Fatalf("POST harness update got %d: %s", updRec.Code, updRec.Body.String())
	}

	revRec := apitest.DoJSON(t, r, http.MethodPost, "/api/v1/harnesses/codex/revert", "", nil)
	if revRec.Code != http.StatusOK {
		t.Fatalf("POST harness revert got %d: %s", revRec.Code, revRec.Body.String())
	}
	if mgr.statuses[session.HarnessCodex].Version != "1.1.0" {
		t.Fatalf("expected reverted version 1.1.0, got %s", mgr.statuses[session.HarnessCodex].Version)
	}
}
