package systemapi

import (
	"context"
	"errors"
	"net/http"
	"reflect"

	"github.com/danielgtaylor/huma/v2"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/event"
	"github.com/soumajitgh/mobius/apps/server/internal/system"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/rest"
)

// Routes mounts liveness, readiness, system status and journal replay.
func Routes(r rest.Group, service *system.Service, journal *event.Journal) {
	h := systemHandlers{system: service, journal: journal}
	rest.Register(r, rest.Operation{
		ID: "getHealth", Method: http.MethodGet, Path: "/healthz", Tag: "System",
		Summary:     "Check liveness",
		Description: "Liveness probe. Returns 200 while the HTTP server accepts connections, even during initialization.",
		Returns:     "The HTTP server is alive.",
	}, h.health)
	rest.Register(r, rest.Operation{
		ID: "getReadiness", Method: http.MethodGet, Path: "/readyz", Tag: "System",
		Summary: "Check readiness",
		Description: "Returns 200 once initialization has completed and 503 during initialization or shutdown. Use it " +
			"for load balancer and orchestrator health checks.",
		Returns: "Initialization has completed.",
		Errors:  []int{http.StatusServiceUnavailable},
	}, h.readiness)
	rest.Register(r, rest.Operation{
		ID: "getSystemStatus", Method: http.MethodGet, Path: "/api/v1/system/status", Tag: "System",
		Summary: "Get system status",
		Description: "Reports readiness, version and uptime. Clients call it to check that the server is reachable " +
			"before they sign in.",
		Returns: "Current process status, including readiness.",
	}, h.status)
	rest.Register(r, rest.Operation{
		ID: "getSystemEvents", Method: http.MethodGet, Path: "/api/v1/system/events", Tag: "System",
		Summary: "List system events",
		Description: "Returns retained system events in ascending sequence, after an exclusive cursor. Pass the " +
			"stream_id of a previous page with after; if the server restarted, the stream_id changed and the " +
			"request fails with 409 stream_reset, so start again without a cursor. Follow live events on the " +
			"system WebSocket at /api/v1/system/stream.",
		Returns: "Replay page in ascending sequence.",
		Errors:  []int{http.StatusBadRequest, http.StatusConflict},
		Cursors: []string{"stream_id", "after"},
	}, h.events)
}

type systemHandlers struct {
	system  *system.Service
	journal *event.Journal
}

func (systemHandlers) health(_ context.Context, _ *rest.NoInput) (*rest.Response[Health], error) {
	return rest.Respond(Health{Status: HealthStatusOk}), nil
}

func (h systemHandlers) status(_ context.Context, _ *rest.NoInput) (*rest.Response[SystemStatus], error) {
	return rest.Respond(systemStatusView(h.system.Status())), nil
}

func (h systemHandlers) readiness(_ context.Context, _ *rest.NoInput) (*rest.Response[SystemStatus], error) {
	status := h.system.Status()
	if !status.Ready {
		return nil, rest.NewProblem(http.StatusServiceUnavailable, "not_ready")
	}
	return rest.Respond(systemStatusView(status)), nil
}

func systemStatusView(status system.Status) SystemStatus {
	state := SystemStatusStatusUnavailable
	if status.Ready {
		state = SystemStatusStatusOk
	}
	return SystemStatus{
		Status:        state,
		Ready:         status.Ready,
		Version:       status.Version,
		StartedAt:     status.StartedAt,
		UptimeSeconds: status.UptimeSeconds,
	}
}

// eventSequence is the cursor of a system event. It stays text so that one that
// cannot be read answers invalid_cursor.
type eventSequence string

func (eventSequence) Schema(huma.Registry) *huma.Schema {
	first, last := 0.0, float64(event.MaxSequence)
	return &huma.Schema{Type: huma.TypeInteger, Format: "int64", Minimum: &first, Maximum: &last}
}

type getSystemEventsRequest struct {
	StreamID string        `query:"stream_id" pattern:"^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$" doc:"Process epoch returned by a previous replay."`
	After    eventSequence `query:"after" doc:"Exclusive cursor. Omit to start at the oldest retained event."`
	Limit    int           `query:"limit" minimum:"1" maximum:"256" default:"100" doc:"Maximum number of events to return."`
}

func (h systemHandlers) events(ctx context.Context, in *getSystemEventsRequest) (*rest.Response[EventPage], error) {
	id, after, err := event.ParseCursor(rest.HTTPRequest(ctx).URL.Query())
	if err != nil {
		return nil, rest.NewProblem(http.StatusBadRequest, "invalid_cursor")
	}
	page, err := h.journal.Replay(id, after, in.Limit)
	switch {
	case errors.Is(err, event.ErrReset):
		return nil, rest.NewProblem(http.StatusConflict, "stream_reset")
	case err != nil:
		return nil, rest.NewProblem(http.StatusBadRequest, "invalid_cursor")
	}
	events := make([]SystemEvent, 0, len(page.Events))
	for _, e := range page.Events {
		events = append(events, SystemEvent{
			Id:        e.ID,
			StreamId:  e.StreamID,
			Sequence:  e.Sequence,
			Type:      e.Type,
			Version:   e.Version,
			Timestamp: e.Timestamp,
			Payload:   map[string]any{"version": e.Payload.Version},
		})
	}
	return rest.Respond(EventPage{
		StreamId:       page.StreamID,
		OldestSequence: page.OldestSequence,
		LatestSequence: page.LatestSequence,
		Events:         events,
		HasMore:        page.HasMore,
	}), nil
}

// DescribeStream documents the system event WebSocket in spec.
func DescribeStream(spec *rest.Spec) {
	spec.Stream("/api/v1/system/stream",
		[]reflect.Type{reflect.TypeFor[SystemEvent](), reflect.TypeFor[SystemStartedEvent]()}, nil)
}
