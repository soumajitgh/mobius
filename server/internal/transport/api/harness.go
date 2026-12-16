package api

import (
	"context"
	"net/http"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/modules/identity"
	"github.com/soumajitgh/mobius/server/internal/modules/session"
	"github.com/soumajitgh/mobius/server/internal/transport/middleware"
)

const harnessDefaultPath = "/api/v1/harness/default"

// harnessPreferences reads and saves the harness an owner's new sessions run.
// The session manager implements it.
type harnessPreferences interface {
	harnessDefaults
	SetDefaultHarness(ctx context.Context, owner uuid.UUID, kind string) error
}

func (h sessionHandlers) getDefaultHarness(w http.ResponseWriter, r *http.Request) {
	prefs := h.Sessions.(harnessPreferences)
	kind, err := prefs.DefaultHarness(r.Context(), middleware.Principal(r).User.ID)
	if err != nil {
		h.fail(w, "read default harness", err)
		return
	}
	writeJSON(w, DefaultHarness{HarnessKind: SessionHarness(kind)})
}

func (h sessionHandlers) setDefaultHarness(w http.ResponseWriter, r *http.Request) {
	input, err := decode[DefaultHarness](w, r)
	if err != nil {
		failure(w, err)
		return
	}
	kind := string(input.HarnessKind)
	if !session.ValidHarness(kind) {
		failure(w, identity.Fields{"harness_kind": "invalid"})
		return
	}
	prefs := h.Sessions.(harnessPreferences)
	if err := prefs.SetDefaultHarness(r.Context(), middleware.Principal(r).User.ID, kind); err != nil {
		h.fail(w, "save default harness", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
