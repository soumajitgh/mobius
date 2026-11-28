package api

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"

	"github.com/soumajitgh/mobius/server/internal/event"
	"github.com/soumajitgh/mobius/server/internal/system"
)

type HandlerSet struct {
	healthHandler
	system  *system.Service
	journal *event.Journal
}

func New(service *system.Service, journal *event.Journal) HandlerSet {
	return HandlerSet{system: service, journal: journal}
}

func WriteProblem(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(Problem{Type: "about:blank", Title: http.StatusText(status), Status: status, Code: code})
}

func InvalidParams(w http.ResponseWriter, _ *http.Request, _ error) {
	WriteProblem(w, http.StatusBadRequest, "invalid_cursor")
}

func (h HandlerSet) GetSystemStatus(w http.ResponseWriter, _ *http.Request) {
	writeStatus(w, h.system.Status())
}

func (h HandlerSet) GetReadiness(w http.ResponseWriter, _ *http.Request) {
	status := h.system.Status()
	if !status.Ready {
		WriteProblem(w, http.StatusServiceUnavailable, "not_ready")
		return
	}
	writeStatus(w, status)
}

func writeStatus(w http.ResponseWriter, status system.Status) {
	state := SystemStatusStatusUnavailable
	if status.Ready {
		state = SystemStatusStatusOk
	}
	writeJSON(w, SystemStatus{
		Status: state, Ready: status.Ready, Version: status.Version,
		StartedAt: status.StartedAt, UptimeSeconds: status.UptimeSeconds,
	})
}

func (h HandlerSet) GetSystemEvents(w http.ResponseWriter, r *http.Request, params GetSystemEventsParams) {
	query, queryErr := url.ParseQuery(r.URL.RawQuery)
	id, after, err := event.ParseCursor(query)
	limit := 100
	if params.Limit != nil {
		limit = *params.Limit
	}
	if queryErr != nil || err != nil || len(query["limit"]) > 1 || (query.Has("limit") && params.Limit == nil) {
		WriteProblem(w, http.StatusBadRequest, "invalid_cursor")
		return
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
			Id: e.ID, StreamId: e.StreamID, Sequence: e.Sequence, Type: e.Type, Version: e.Version,
			Timestamp: e.Timestamp, Payload: map[string]any{"version": e.Payload.Version},
		})
	}
	writeJSON(w, EventPage{
		StreamId: page.StreamID, OldestSequence: page.OldestSequence,
		LatestSequence: page.LatestSequence, Events: events, HasMore: page.HasMore,
	})
}

func writeJSON(w http.ResponseWriter, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(body)
}
