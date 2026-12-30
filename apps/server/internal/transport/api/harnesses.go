package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/harness"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/middleware"
	"go.uber.org/zap"
)

// HarnessManager is the version-management surface of harness.Service.
type HarnessManager interface {
	Statuses() map[string]harness.Status
	Update(kind string) error
	UsePrevious(ctx context.Context, kind string) error
	SetAutoUpdate(ctx context.Context, kind string, on bool) error
}

// HarnessRoutes mounts harness version listing, update, revert, and auto-update
// endpoints under /api/v1/harnesses.
func HarnessRoutes(reads, writes chi.Router, manager HarnessManager, prefs SessionHarnessPrefs, logger *zap.SugaredLogger) {
	h := harnessHandlers{manager: manager, prefs: prefs, logger: logger}
	reads.Get("/api/v1/harnesses", h.list)
	writes.Patch("/api/v1/harnesses/{kind}", h.updateSettings)
	writes.Post("/api/v1/harnesses/{kind}/update", h.triggerUpdate)
	writes.Post("/api/v1/harnesses/{kind}/revert", h.revert)
}

type harnessHandlers struct {
	manager HarnessManager
	prefs   SessionHarnessPrefs
	logger  *zap.SugaredLogger
}

func (h harnessHandlers) list(w http.ResponseWriter, r *http.Request) {
	defaultHarness := SessionHarness(session.DefaultHarness)
	if h.prefs != nil {
		if kind, err := h.prefs.DefaultHarness(r.Context(), middleware.Principal(r).User.ID); err == nil && kind != "" {
			defaultHarness = SessionHarness(kind)
		}
	}
	if h.manager == nil {
		writeJSON(w, HarnessList{
			DefaultHarness: defaultHarness,
			Harnesses:      []HarnessStatus{},
		})
		return
	}
	statuses := h.manager.Statuses()
	out := make([]HarnessStatus, 0, len(session.HarnessKinds))
	for _, kind := range session.HarnessKinds {
		if st, ok := statuses[kind]; ok {
			out = append(out, buildHarnessStatusView(kind, st))
		}
	}
	writeJSON(w, HarnessList{
		DefaultHarness: defaultHarness,
		Harnesses:      out,
	})
}

func (h harnessHandlers) updateSettings(w http.ResponseWriter, r *http.Request) {
	if h.manager == nil {
		WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	kind := chi.URLParam(r, "kind")
	if !session.ValidHarness(kind) {
		WriteProblem(w, http.StatusNotFound, "not_found")
		return
	}
	input, ok := decodeJSON[UpdateHarnessSettingsInput](w, r)
	if !ok {
		return
	}
	if err := h.manager.SetAutoUpdate(r.Context(), kind, input.AutoUpdate); err != nil {
		h.fail(w, "set harness auto-update", err)
		return
	}
	h.writeCurrent(w, http.StatusOK, kind)
}

func (h harnessHandlers) triggerUpdate(w http.ResponseWriter, r *http.Request) {
	if h.manager == nil {
		WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	kind := chi.URLParam(r, "kind")
	if !session.ValidHarness(kind) {
		WriteProblem(w, http.StatusNotFound, "not_found")
		return
	}
	if err := h.manager.Update(kind); err != nil {
		h.fail(w, "trigger harness update", err)
		return
	}
	h.writeCurrent(w, http.StatusAccepted, kind)
}

func (h harnessHandlers) revert(w http.ResponseWriter, r *http.Request) {
	if h.manager == nil {
		WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	kind := chi.URLParam(r, "kind")
	if !session.ValidHarness(kind) {
		WriteProblem(w, http.StatusNotFound, "not_found")
		return
	}
	if err := h.manager.UsePrevious(r.Context(), kind); err != nil {
		h.fail(w, "revert harness version", err)
		return
	}
	h.writeCurrent(w, http.StatusOK, kind)
}

func (h harnessHandlers) writeCurrent(w http.ResponseWriter, status int, kind string) {
	statuses := h.manager.Statuses()
	st, ok := statuses[kind]
	if !ok {
		WriteProblem(w, http.StatusNotFound, "not_found")
		return
	}
	writeJSONStatus(w, status, buildHarnessStatusView(kind, st))
}

func (h harnessHandlers) fail(w http.ResponseWriter, action string, err error) {
	switch {
	case errors.Is(err, harness.ErrUnknown):
		WriteProblem(w, http.StatusNotFound, "not_found")
	case errors.Is(err, harness.ErrBusy):
		WriteProblem(w, http.StatusConflict, "harness_update_in_progress")
	case errors.Is(err, harness.ErrNoPrevious):
		WriteProblem(w, http.StatusConflict, "harness_no_previous_version")
	default:
		if h.logger != nil {
			h.logger.Errorw(action, "error", err)
		}
		WriteProblem(w, http.StatusInternalServerError, "internal_error")
	}
}

func buildHarnessStatusView(kind string, st harness.Status) HarnessStatus {
	out := HarnessStatus{
		Id:         SessionHarness(kind),
		Name:       session.HarnessLabel(kind),
		Version:    st.Version,
		Bundled:    st.Bundled,
		Newer:      st.Newer,
		Updating:   st.Updating,
		AutoUpdate: st.AutoUpdate,
		CanRevert:  st.CanRevert,
	}
	if st.Latest != "" {
		v := st.Latest
		out.Latest = &v
	}
	if st.Previous != "" {
		v := st.Previous
		out.Previous = &v
	}
	if st.Rejected != "" {
		v := st.Rejected
		out.Rejected = &v
	}
	if st.Error != "" {
		v := st.Error
		out.Error = &v
	}
	if !st.CheckedAt.IsZero() {
		t := st.CheckedAt.UTC()
		out.CheckedAt = &t
	}
	return out
}
