package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit/middleware"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/harness"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	"go.uber.org/zap"
)

// SessionHarnessPrefs reads and writes the account's default session harness.
type SessionHarnessPrefs interface {
	DefaultHarness(ctx context.Context, owner uuid.UUID) (string, error)
	SetDefaultHarness(ctx context.Context, owner uuid.UUID, kind string) error
}

// HarnessManager is the version-management surface of harness.Service.
type HarnessManager interface {
	Statuses() map[string]harness.Status
	StartUpdate(kind string) (harness.UpdateInfo, error)
	UpdateInfo(kind, id string) (harness.UpdateInfo, bool)
	UsePrevious(ctx context.Context, kind string) error
	SetAutoUpdate(ctx context.Context, kind string, on bool) error
}

// HarnessRoutes mounts harness version listing, update, revert, and auto-update
// endpoints under /api/v1/harnesses.
func HarnessRoutes(reads, writes httpkit.Group, manager HarnessManager, prefs SessionHarnessPrefs, logger *zap.SugaredLogger) {
	h := harnessHandlers{manager: manager, prefs: prefs, logger: logger}
	httpkit.Register(reads, httpkit.Operation{
		ID: "listHarnesses", Method: http.MethodGet, Path: "/api/v1/harnesses", Tag: "Harnesses",
		Summary:     "List coding harnesses and version statuses",
		Description: "Returns the account's default harness and version/update status for every supported harness.",
		Returns:     "Harness version statuses.",
	}, h.list)
	httpkit.Register(reads, httpkit.Operation{
		ID: "getHarness", Method: http.MethodGet, Path: "/api/v1/harnesses/{harnessId}", Tag: "Harnesses",
		Summary: "Get harness status",
		Returns: "Harness.",
		Errors:  []int{404},
	}, h.get)
	httpkit.Register(reads, httpkit.Operation{
		ID: "getHarnessUpdate", Method: http.MethodGet, Path: "/api/v1/harnesses/{harnessId}/updates/{updateId}", Tag: "Harnesses",
		Summary:     "Get a manual update",
		Description: "Retains the last 32 manual updates per harness until restart.",
		Returns:     "Update status.",
		Errors:      []int{404},
	}, h.getUpdate)
	httpkit.Register(writes, httpkit.Operation{
		ID: "updateHarnessSettings", Method: http.MethodPatch, Path: "/api/v1/harnesses/{harnessId}", Tag: "Harnesses",
		Summary:     "Update harness settings",
		Description: "Enables or disables automatic updates for a coding harness.",
		Returns:     "Updated harness status.",
		Errors:      []int{http.StatusBadRequest, http.StatusNotFound},
	}, h.updateSettings)
	httpkit.Register(writes, httpkit.Operation{
		ID: "triggerHarnessUpdate", Method: http.MethodPost, Path: "/api/v1/harnesses/{harnessId}/updates", Tag: "Harnesses",
		Summary:     "Start a harness version update",
		Description: "Starts an asynchronous update for the harness and returns its current status.",
		Status:      http.StatusAccepted,
		Returns:     "Harness update started.",
		Errors:      []int{http.StatusNotFound, http.StatusConflict},
	}, h.triggerUpdate)
	httpkit.Register(writes, httpkit.Operation{
		ID: "revertHarnessVersion", Method: http.MethodPost, Path: "/api/v1/harnesses/{harnessId}/rollback", Tag: "Harnesses",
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

func (h harnessHandlers) list(ctx context.Context, _ *httpkit.NoInput) (*httpkit.Response[HarnessList], error) {
	defaultHarness := httpkit.SessionHarness(session.DefaultHarness)
	if h.prefs != nil {
		if kind, err := h.prefs.DefaultHarness(ctx, middleware.PrincipalFrom(ctx).User.ID); err == nil && kind != "" {
			defaultHarness = httpkit.SessionHarness(kind)
		}
	}
	if h.manager == nil {
		return httpkit.Respond(HarnessList{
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
	return httpkit.Respond(HarnessList{
		DefaultHarness: defaultHarness,
		Harnesses:      out,
	}), nil
}

type updateHarnessSettingsRequest struct {
	HarnessPath
	Body UpdateHarnessSettingsInput
}

func (h harnessHandlers) updateSettings(ctx context.Context, in *updateHarnessSettingsRequest) (*httpkit.Response[HarnessStatus], error) {
	if h.manager == nil {
		return nil, httpkit.FailureUnavailable.Problem()
	}
	kind := string(in.Kind)
	if !session.ValidHarness(kind) {
		return nil, httpkit.FailureNotFound.Problem()
	}
	input := in.Body
	if err := h.manager.SetAutoUpdate(ctx, kind, input.AutoUpdate); err != nil {
		return nil, h.fail("set harness auto-update", err)
	}
	return h.current(kind)
}

type HarnessUpdate struct {
	ID        string    `json:"id"`
	HarnessID string    `json:"harness_id"`
	Status    string    `json:"status" enum:"running,completed,failed"`
	CreatedAt time.Time `json:"created_at"`
}
type harnessUpdatePath struct {
	HarnessPath
	UpdateID string `path:"updateId"`
}

func (h harnessHandlers) get(_ context.Context, in *HarnessPath) (*httpkit.Response[HarnessStatus], error) {
	if h.manager == nil {
		return nil, httpkit.FailureUnavailable.Problem()
	}
	return h.current(string(in.Kind))
}
func (h harnessHandlers) getUpdate(_ context.Context, in *harnessUpdatePath) (*httpkit.Response[HarnessUpdate], error) {
	if h.manager == nil {
		return nil, httpkit.FailureUnavailable.Problem()
	}
	kind := string(in.Kind)
	item, ok := h.manager.UpdateInfo(kind, in.UpdateID)
	if !ok {
		return nil, httpkit.FailureNotFound.Problem()
	}
	return httpkit.Respond(HarnessUpdate{ID: item.ID, HarnessID: kind, Status: item.Status, CreatedAt: item.CreatedAt}), nil
}
func (h harnessHandlers) triggerUpdate(_ context.Context, in *HarnessPath) (*httpkit.Created[HarnessUpdate], error) {
	if h.manager == nil {
		return nil, httpkit.FailureUnavailable.Problem()
	}
	kind := string(in.Kind)
	item, err := h.manager.StartUpdate(kind)
	if err != nil {
		return nil, h.fail("start harness update", err)
	}
	return httpkit.NewResource("/api/v1/harnesses/"+kind+"/updates/"+item.ID, HarnessUpdate{ID: item.ID, HarnessID: kind, Status: item.Status, CreatedAt: item.CreatedAt}), nil
}

func (h harnessHandlers) revert(ctx context.Context, in *HarnessPath) (*httpkit.Response[HarnessStatus], error) {
	if h.manager == nil {
		return nil, httpkit.FailureUnavailable.Problem()
	}
	kind := string(in.Kind)
	if !session.ValidHarness(kind) {
		return nil, httpkit.FailureNotFound.Problem()
	}
	if err := h.manager.UsePrevious(ctx, kind); err != nil {
		return nil, h.fail("revert harness version", err)
	}
	return h.current(kind)
}

func (h harnessHandlers) current(kind string) (*httpkit.Response[HarnessStatus], error) {
	st, ok := h.manager.Statuses()[kind]
	if !ok {
		return nil, httpkit.FailureNotFound.Problem()
	}
	return httpkit.Respond(buildHarnessStatusView(kind, st)), nil
}

func (h harnessHandlers) fail(action string, err error) error {
	switch {
	case errors.Is(err, harness.ErrUnknown):
		return httpkit.FailureNotFound.Problem()
	case errors.Is(err, harness.ErrBusy):
		return httpkit.FailureHarnessUpdateInProgress.Problem()
	case errors.Is(err, harness.ErrNoPrevious):
		return httpkit.FailureHarnessNoPreviousVersion.Problem()
	default:
		if h.logger != nil {
			h.logger.Errorw(action, "error", err)
		}
		return httpkit.FailureInternalError.Problem()
	}
}

func buildHarnessStatusView(kind string, st harness.Status) HarnessStatus {
	out := HarnessStatus{
		Id:         httpkit.SessionHarness(kind),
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
