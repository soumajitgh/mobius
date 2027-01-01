package harnessapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/harness"
	"github.com/soumajitgh/mobius/apps/server/internal/session"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/middleware"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/rest"
	"go.uber.org/zap"
)

// HarnessManager is the version-management surface of harness.Service.
type HarnessManager interface {
	Statuses() map[string]harness.Status
	Update(kind string) error
	UsePrevious(ctx context.Context, kind string) error
	SetAutoUpdate(ctx context.Context, kind string, on bool) error
}

// Routes mounts harness version listing, update, revert, and auto-update
// endpoints under /api/v1/harnesses.
func Routes(reads, writes rest.Group, manager HarnessManager, prefs SessionHarnessPrefs, logger *zap.SugaredLogger) {
	h := harnessHandlers{manager: manager, prefs: prefs, logger: logger}
	rest.Register(reads, rest.Operation{
		ID: "listHarnesses", Method: http.MethodGet, Path: "/api/v1/harnesses", Tag: "Harnesses",
		Summary:     "List coding harnesses and version statuses",
		Description: "Returns the account's default harness and version/update status for every supported harness.",
		Returns:     "Harness version statuses.",
	}, h.list)
	rest.Register(writes, rest.Operation{
		ID: "updateHarnessSettings", Method: http.MethodPatch, Path: "/api/v1/harnesses/{kind}", Tag: "Harnesses",
		Summary:     "Update harness settings",
		Description: "Enables or disables automatic updates for a coding harness.",
		Returns:     "Updated harness status.",
		Errors:      []int{http.StatusBadRequest, http.StatusNotFound},
	}, h.updateSettings)
	rest.Register(writes, rest.Operation{
		ID: "triggerHarnessUpdate", Method: http.MethodPost, Path: "/api/v1/harnesses/{kind}/update", Tag: "Harnesses",
		Summary:     "Start a harness version update",
		Description: "Starts an asynchronous update for the harness and returns its current status.",
		Status:      http.StatusAccepted,
		Returns:     "Harness update started.",
		Errors:      []int{http.StatusNotFound, http.StatusConflict},
	}, h.triggerUpdate)
	rest.Register(writes, rest.Operation{
		ID: "revertHarnessVersion", Method: http.MethodPost, Path: "/api/v1/harnesses/{kind}/revert", Tag: "Harnesses",
		Summary:     "Revert harness to previous version",
		Description: "Switches the harness back to its previously installed version.",
		Returns:     "Updated harness status.",
		Errors:      []int{http.StatusNotFound, http.StatusConflict},
	}, h.revert)
}

type harnessHandlers struct {
	manager HarnessManager
	prefs   SessionHarnessPrefs
	logger  *zap.SugaredLogger
}

func (h harnessHandlers) list(ctx context.Context, _ *rest.NoInput) (*rest.Response[HarnessList], error) {
	defaultHarness := SessionHarness(session.DefaultHarness)
	if h.prefs != nil {
		if kind, err := h.prefs.DefaultHarness(ctx, middleware.PrincipalFrom(ctx).User.ID); err == nil && kind != "" {
			defaultHarness = SessionHarness(kind)
		}
	}
	if h.manager == nil {
		return rest.Respond(HarnessList{
			DefaultHarness: defaultHarness,
			Harnesses:      []HarnessStatus{},
		}), nil
	}
	statuses := h.manager.Statuses()
	out := make([]HarnessStatus, 0, len(session.HarnessKinds))
	for _, kind := range session.HarnessKinds {
		if st, ok := statuses[kind]; ok {
			out = append(out, buildHarnessStatusView(kind, st))
		}
	}
	return rest.Respond(HarnessList{
		DefaultHarness: defaultHarness,
		Harnesses:      out,
	}), nil
}

type updateHarnessSettingsRequest struct {
	HarnessPath
	Body UpdateHarnessSettingsInput
}

func (h harnessHandlers) updateSettings(ctx context.Context, in *updateHarnessSettingsRequest) (*rest.Response[HarnessStatus], error) {
	if h.manager == nil {
		return nil, rest.NewProblem(http.StatusServiceUnavailable, "unavailable")
	}
	kind := string(in.Kind)
	if !session.ValidHarness(kind) {
		return nil, rest.NewProblem(http.StatusNotFound, "not_found")
	}
	input := in.Body
	if err := h.manager.SetAutoUpdate(ctx, kind, input.AutoUpdate); err != nil {
		return nil, h.fail("set harness auto-update", err)
	}
	return h.current(kind)
}

func (h harnessHandlers) triggerUpdate(_ context.Context, in *HarnessPath) (*rest.Response[HarnessStatus], error) {
	if h.manager == nil {
		return nil, rest.NewProblem(http.StatusServiceUnavailable, "unavailable")
	}
	kind := string(in.Kind)
	if !session.ValidHarness(kind) {
		return nil, rest.NewProblem(http.StatusNotFound, "not_found")
	}
	if err := h.manager.Update(kind); err != nil {
		return nil, h.fail("trigger harness update", err)
	}
	return h.current(kind)
}

func (h harnessHandlers) revert(ctx context.Context, in *HarnessPath) (*rest.Response[HarnessStatus], error) {
	if h.manager == nil {
		return nil, rest.NewProblem(http.StatusServiceUnavailable, "unavailable")
	}
	kind := string(in.Kind)
	if !session.ValidHarness(kind) {
		return nil, rest.NewProblem(http.StatusNotFound, "not_found")
	}
	if err := h.manager.UsePrevious(ctx, kind); err != nil {
		return nil, h.fail("revert harness version", err)
	}
	return h.current(kind)
}

func (h harnessHandlers) current(kind string) (*rest.Response[HarnessStatus], error) {
	st, ok := h.manager.Statuses()[kind]
	if !ok {
		return nil, rest.NewProblem(http.StatusNotFound, "not_found")
	}
	return rest.Respond(buildHarnessStatusView(kind, st)), nil
}

func (h harnessHandlers) fail(action string, err error) error {
	switch {
	case errors.Is(err, harness.ErrUnknown):
		return rest.NewProblem(http.StatusNotFound, "not_found")
	case errors.Is(err, harness.ErrBusy):
		return rest.NewProblem(http.StatusConflict, "harness_update_in_progress")
	case errors.Is(err, harness.ErrNoPrevious):
		return rest.NewProblem(http.StatusConflict, "harness_no_previous_version")
	default:
		if h.logger != nil {
			h.logger.Errorw(action, "error", err)
		}
		return rest.NewProblem(http.StatusInternalServerError, "internal_error")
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

// SessionHarnessPrefs reads and writes the account's default session harness.
type SessionHarnessPrefs interface {
	DefaultHarness(ctx context.Context, owner uuid.UUID) (string, error)
	SetDefaultHarness(ctx context.Context, owner uuid.UUID, kind string) error
}

type HarnessPath struct {
	Kind SessionHarness `path:"kind" doc:"Harness identifier."`
}
