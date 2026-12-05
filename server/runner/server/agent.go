package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"time"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/soumajitgh/mobius/server/runner/agent"
	"github.com/soumajitgh/mobius/server/runner/event"
	"github.com/soumajitgh/mobius/server/runner/protocol"
)

type AgentAPI struct {
	Agent                       *agent.Service
	Events                      *event.Service
	StreamContext               context.Context
	InitTimeout, SessionTimeout time.Duration
}

func (a AgentAPI) mount(router chi.Router) {
	router.Post(protocol.AgentInitializePath, a.initialize)
	router.Get(protocol.AgentStatusPath, a.status)
	router.Get(protocol.CapabilitiesPath, a.capabilities)
	router.Post(protocol.SessionPath, a.create)
	router.Post(protocol.ResumePath, a.resume)
	router.Post(protocol.TurnsPath, a.startTurn)
	router.Get(protocol.TurnsPath+"/{turn_id}", a.turn)
	router.Post(protocol.InterruptPath, a.interrupt)
	router.Get(protocol.EventsPath, a.streamEvents)
	router.Post(protocol.EventAckPath, a.ackEvents)
}

func (a AgentAPI) initialize(w http.ResponseWriter, r *http.Request) {
	if !readEmpty(w, r) || !a.available(w) {
		return
	}
	extendResponseDeadline(w, a.InitTimeout)
	value, err := a.Agent.Initialize(r.Context())
	writeResult(w, http.StatusOK, value, err)
}

func (a AgentAPI) status(w http.ResponseWriter, _ *http.Request) {
	if !a.available(w) {
		return
	}
	writeJSON(w, http.StatusOK, a.Agent.Status())
}

func (a AgentAPI) capabilities(w http.ResponseWriter, _ *http.Request) {
	if !a.available(w) {
		return
	}
	writeJSON(w, http.StatusOK, a.Agent.Capabilities())
}

func (a AgentAPI) create(w http.ResponseWriter, r *http.Request) {
	if readEmpty(w, r) {
		a.session(w, r, "")
	}
}

func (a AgentAPI) resume(w http.ResponseWriter, r *http.Request) {
	var input protocol.Session
	if !readRequest(w, r, &input) {
		return
	}
	if !protocol.ValidID(input.NativeID) {
		writeAgentError(w, agent.ErrInvalid)
		return
	}
	a.session(w, r, input.NativeID)
}

func (a AgentAPI) session(w http.ResponseWriter, r *http.Request, id string) {
	if !a.available(w) {
		return
	}
	extendResponseDeadline(w, a.SessionTimeout)
	value, err := a.Agent.Session(r.Context(), id)
	writeResult(w, http.StatusOK, value, err)
}

func (a AgentAPI) startTurn(w http.ResponseWriter, r *http.Request) {
	var input protocol.TurnRequest
	if !readRequest(w, r, &input) || !a.available(w) {
		return
	}
	value, err := a.Agent.StartTurn(input)
	writeResult(w, http.StatusAccepted, value, err)
}

func (a AgentAPI) turn(w http.ResponseWriter, r *http.Request) {
	if !a.available(w) {
		return
	}
	value, err := a.Agent.Turn(chi.URLParam(r, "turn_id"))
	writeResult(w, http.StatusOK, value, err)
}

func (a AgentAPI) interrupt(w http.ResponseWriter, r *http.Request) {
	var input protocol.InterruptRequest
	if !readRequest(w, r, &input) || !a.available(w) {
		return
	}
	err := a.Agent.Interrupt(input.TurnID)
	writeResult(w, http.StatusAccepted, protocol.Status{Status: "interrupt_requested"}, err)
}

func (a AgentAPI) available(w http.ResponseWriter) bool {
	if a.Agent == nil {
		writeAgentError(w, agent.ErrUnavailable)
		return false
	}
	return true
}

func extendResponseDeadline(w http.ResponseWriter, timeout time.Duration) {
	if timeout > 0 {
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(timeout + 3*time.Second))
	}
}

func readEmpty(w http.ResponseWriter, r *http.Request) bool {
	if r.Body == nil || r.Body == http.NoBody {
		return true
	}
	var input struct{}
	return readRequest(w, r, &input)
}

func readRequest(w http.ResponseWriter, r *http.Request, target any) bool {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" || r.Body == nil {
		writeAgentError(w, agent.ErrInvalid)
		return false
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, protocol.MaxAgentRequestBytes))
	raw = bytes.TrimSpace(raw)
	if err != nil || len(raw) == 0 || raw[0] != '{' || !utf8.Valid(raw) {
		writeAgentError(w, agent.ErrInvalid)
		return false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(target) != nil || d.Decode(new(any)) != io.EOF {
		writeAgentError(w, agent.ErrInvalid)
		return false
	}
	return true
}

func writeResult(w http.ResponseWriter, status int, value any, err error) {
	if err != nil {
		writeAgentError(w, err)
		return
	}
	writeJSON(w, status, value)
}

func writeAgentError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, agent.ErrInvalid):
		writeError(w, http.StatusBadRequest, protocol.BadRequest, "Invalid agent request")
	case errors.Is(err, agent.ErrNotFound):
		writeError(w, http.StatusNotFound, protocol.NotFound, "Turn not found")
	case errors.Is(err, agent.ErrConflict), errors.Is(err, event.ErrConflict), errors.Is(err, event.ErrSubscriber):
		writeError(w, http.StatusConflict, protocol.Conflict, "Conflicting agent or event operation")
	case errors.Is(err, event.ErrCursor):
		writeError(w, http.StatusConflict, protocol.CursorExpired, "Event cursor is unavailable for this stream")
	case errors.Is(err, agent.ErrRejected):
		writeError(w, http.StatusUnprocessableEntity, "AGENT_REJECTED", "The agent rejected the operation")
	default:
		writeError(w, http.StatusServiceUnavailable, protocol.Unavailable, "Agent or event spool unavailable")
	}
}
