package api

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/system"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/event"
)

const (
	defaultSystemEventsLimit = 100
	maxSystemEventsLimit     = 256
)

// SystemRoutes mounts liveness, readiness, system status and journal replay.
func SystemRoutes(r chi.Router, service *system.Service, journal *event.Journal) {
	h := systemHandlers{system: service, journal: journal}
	r.Get("/healthz", h.health)
	r.Get("/readyz", h.readiness)
	r.Get("/api/v1/system/status", h.status)
	r.Get("/api/v1/system/events", h.events)
}

type systemHandlers struct {
	system  *system.Service
	journal *event.Journal
}

func (systemHandlers) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, Health{Status: HealthStatusOk})
}

func (h systemHandlers) status(w http.ResponseWriter, _ *http.Request) {
	writeSystemStatus(w, h.system.Status())
}

func (h systemHandlers) readiness(w http.ResponseWriter, _ *http.Request) {
	status := h.system.Status()
	if !status.Ready {
		WriteProblem(w, http.StatusServiceUnavailable, "not_ready")
		return
	}
	writeSystemStatus(w, status)
}

func writeSystemStatus(w http.ResponseWriter, status system.Status) {
	state := SystemStatusStatusUnavailable
	if status.Ready {
		state = SystemStatusStatusOk
	}
	writeJSON(w, SystemStatus{
		Status:        state,
		Ready:         status.Ready,
		Version:       status.Version,
		StartedAt:     status.StartedAt,
		UptimeSeconds: status.UptimeSeconds,
	})
}

func (h systemHandlers) events(w http.ResponseWriter, r *http.Request) {
	query, queryErr := url.ParseQuery(r.URL.RawQuery)
	if queryErr != nil {
		WriteProblem(w, http.StatusBadRequest, "invalid_cursor")
		return
	}
	id, after, err := event.ParseCursor(query)
	if err != nil {
		WriteProblem(w, http.StatusBadRequest, "invalid_cursor")
		return
	}
	limit := defaultSystemEventsLimit
	if query.Has("limit") {
		parsed, parseErr := strconv.Atoi(query.Get("limit"))
		if parseErr != nil || len(query["limit"]) > 1 || parsed < 1 || parsed > maxSystemEventsLimit {
			writeFieldErrors(w, fieldErrors{"limit": "invalid"})
			return
		}
		limit = parsed
	}
	page, err := h.journal.Replay(id, after, limit)
	if err != nil {
		if errors.Is(err, event.ErrReset) {
			WriteProblem(w, http.StatusConflict, "stream_reset")
		} else {
			WriteProblem(w, http.StatusBadRequest, "invalid_cursor")
		}
		return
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
	writeJSON(w, EventPage{
		StreamId:       page.StreamID,
		OldestSequence: page.OldestSequence,
		LatestSequence: page.LatestSequence,
		Events:         events,
		HasMore:        page.HasMore,
	})
}
