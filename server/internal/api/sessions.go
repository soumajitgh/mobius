package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/coder/websocket"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/httpserver/middleware"
	"github.com/soumajitgh/mobius/server/internal/push"
	"github.com/soumajitgh/mobius/server/internal/runner/protocol"
	"github.com/soumajitgh/mobius/server/internal/session"
)

// Sessions is the part of session.Manager the API uses: the same core the
// web dashboard drives, so every client sees the same conversations.
type Sessions interface {
	Create(context.Context, session.CreateRequest) (*session.Session, error)
	Start(ctx context.Context, id string) error
	Get(ctx context.Context, id string) (*session.Session, error)
	List(ctx context.Context, projectID string) ([]session.Session, error)
	Delete(ctx context.Context, id string) error
	Running(id string) bool
	Transcript(ctx context.Context, id string) (session.Transcript, error)
	Subscribe(ctx context.Context, id string, after int64) (<-chan session.Event, error)
	Send(ctx context.Context, id, text string) error
	Cancel(ctx context.Context, id string) error
	SetProfile(ctx context.Context, id, profileID string) error
	SetApproval(ctx context.Context, id string, approval session.Approval) error
	ReplyPermission(ctx context.Context, id, item, option string) error
}

// PushDevices registers the devices that receive an account's session
// notifications.
type PushDevices interface {
	Register(ctx context.Context, owner uuid.UUID, token, platform string) error
	Unregister(ctx context.Context, owner uuid.UUID, token string) error
}

const (
	sessionsPath = "/api/v1/projects/{projectId}/sessions"
	sessionPath  = sessionsPath + "/{sessionId}"

	streamPing         = 20 * time.Second
	streamWriteTimeout = 10 * time.Second
	// maxMessageBytes bounds one message, as the dashboard does.
	maxMessageBytes = 16 << 10
)

// SessionRoutes mounts the session REST routes. auth authenticates the
// request; limit rate-limits the routes that start work.
func SessionRoutes(r chi.Router, sessions Sessions, auth, limit func(http.Handler) http.Handler) {
	h := sessionHandlers{sessions: sessions}
	r = r.With(auth)
	r.Get(sessionsPath, h.list)
	r.With(limit).Post(sessionsPath, h.create)
	r.Get(sessionPath, h.get)
	r.Delete(sessionPath, h.remove)
	r.With(limit).Post(sessionPath+"/start", h.start)
	r.With(limit).Post(sessionPath+"/messages", h.send)
	r.Post(sessionPath+"/cancel", h.cancel)
	r.Put(sessionPath+"/profile", h.profile)
	r.Put(sessionPath+"/approval", h.approval)
	r.Post(sessionPath+"/permissions/{itemId}", h.answer)
	r.Get(sessionPath+"/events", h.events)
}

// PushRoutes mounts device registration for push notifications.
func PushRoutes(r chi.Router, devices PushDevices, auth func(http.Handler) http.Handler) {
	r = r.With(auth)
	r.Put("/api/v1/push-devices", func(w http.ResponseWriter, r *http.Request) {
		input, err := decode[PushDeviceInput](w, r)
		if err != nil {
			failure(w, err)
			return
		}
		err = devices.Register(r.Context(), middleware.Principal(r).User.ID, input.Token, string(input.Platform))
		if err != nil {
			if errors.Is(err, push.ErrInvalid) {
				WriteProblem(w, http.StatusUnprocessableEntity, "invalid_push_device")
				return
			}
			WriteProblem(w, http.StatusInternalServerError, "internal_error")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	r.Delete("/api/v1/push-devices", func(w http.ResponseWriter, r *http.Request) {
		token := r.URL.Query().Get("token")
		if token == "" {
			WriteProblem(w, http.StatusUnprocessableEntity, "invalid_push_device")
			return
		}
		if err := devices.Unregister(r.Context(), middleware.Principal(r).User.ID, token); err != nil {
			WriteProblem(w, http.StatusInternalServerError, "internal_error")
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

// SessionStream mounts the session WebSocket, which outlives the API's
// request timeout. Streams close when stopping ends, as the server shuts
// down; clients reconnect with their last seq.
func SessionStream(stopping context.Context, r chi.Router, sessions Sessions, auth func(http.Handler) http.Handler) {
	r.With(auth).Get(sessionPath+"/stream", sessionHandlers{sessions: sessions, stopping: stopping}.stream)
}

type sessionHandlers struct {
	sessions Sessions
	stopping context.Context
}

func (h sessionHandlers) list(w http.ResponseWriter, r *http.Request) {
	projectID, ok := pathUUID(w, r, "projectId")
	if !ok {
		return
	}
	all, err := h.sessions.List(r.Context(), projectID)
	if err != nil {
		failSession(w, err)
		return
	}
	owner := middleware.Principal(r).User.ID
	out := make([]Session, 0, len(all))
	for _, s := range all {
		if s.OwnerID == owner {
			out = append(out, h.view(s))
		}
	}
	writeJSON(w, out)
}

func (h sessionHandlers) create(w http.ResponseWriter, r *http.Request) {
	projectID, ok := pathUUID(w, r, "projectId")
	if !ok {
		return
	}
	input, err := decode[CreateSessionInput](w, r)
	if err != nil {
		failure(w, err)
		return
	}
	s, err := h.sessions.Create(r.Context(), session.CreateRequest{
		ProjectID: projectID, OwnerID: middleware.Principal(r).User.ID, ProfileID: input.ProfileId,
	})
	if err != nil {
		failSession(w, err)
		return
	}
	w.Header().Set("Location", "/api/v1/projects/"+s.ProjectID+"/sessions/"+s.ID)
	writeJSONStatus(w, http.StatusAccepted, h.view(*s))
}

func (h sessionHandlers) get(w http.ResponseWriter, r *http.Request) {
	if s, ok := h.load(w, r); ok {
		writeJSON(w, h.view(*s))
	}
}

func (h sessionHandlers) remove(w http.ResponseWriter, r *http.Request) {
	s, ok := h.load(w, r)
	if !ok {
		return
	}
	if err := h.sessions.Delete(r.Context(), s.ID); err != nil {
		failSession(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h sessionHandlers) start(w http.ResponseWriter, r *http.Request) {
	s, ok := h.load(w, r)
	if !ok {
		return
	}
	if err := h.sessions.Start(r.Context(), s.ID); err != nil {
		failSession(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (h sessionHandlers) send(w http.ResponseWriter, r *http.Request) {
	s, ok := h.load(w, r)
	if !ok {
		return
	}
	input, err := decode[SendMessageInput](w, r)
	if err != nil {
		failure(w, err)
		return
	}
	if len(input.Text) > maxMessageBytes {
		WriteProblem(w, http.StatusRequestEntityTooLarge, "message_too_large")
		return
	}
	if err := h.sessions.Send(r.Context(), s.ID, input.Text); err != nil {
		failSession(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (h sessionHandlers) cancel(w http.ResponseWriter, r *http.Request) {
	s, ok := h.load(w, r)
	if !ok {
		return
	}
	if err := h.sessions.Cancel(r.Context(), s.ID); err != nil {
		failSession(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h sessionHandlers) profile(w http.ResponseWriter, r *http.Request) {
	s, ok := h.load(w, r)
	if !ok {
		return
	}
	input, err := decode[SetSessionProfileInput](w, r)
	if err != nil {
		failure(w, err)
		return
	}
	err = h.sessions.SetProfile(r.Context(), s.ID, input.ProfileId)
	if errors.Is(err, session.ErrInvalid) {
		WriteProblem(w, http.StatusUnprocessableEntity, "invalid_profile")
		return
	}
	if err != nil {
		failSession(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h sessionHandlers) approval(w http.ResponseWriter, r *http.Request) {
	s, ok := h.load(w, r)
	if !ok {
		return
	}
	input, err := decode[SetSessionApprovalInput](w, r)
	if err != nil {
		failure(w, err)
		return
	}
	err = h.sessions.SetApproval(r.Context(), s.ID, session.Approval(input.Approval))
	if errors.Is(err, session.ErrInvalid) {
		WriteProblem(w, http.StatusUnprocessableEntity, "invalid_approval")
		return
	}
	if err != nil {
		failSession(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h sessionHandlers) answer(w http.ResponseWriter, r *http.Request) {
	s, ok := h.load(w, r)
	if !ok {
		return
	}
	input, err := decode[AnswerPermissionInput](w, r)
	if err != nil {
		failure(w, err)
		return
	}
	err = h.sessions.ReplyPermission(r.Context(), s.ID, chi.URLParam(r, "itemId"), input.OptionId)
	if errors.Is(err, session.ErrInvalid) {
		WriteProblem(w, http.StatusConflict, "permission_not_pending")
		return
	}
	if err != nil {
		failSession(w, err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func (h sessionHandlers) events(w http.ResponseWriter, r *http.Request) {
	s, ok := h.load(w, r)
	if !ok {
		return
	}
	after, ok := cursor(w, r)
	if !ok {
		return
	}
	tr, err := h.sessions.Transcript(r.Context(), s.ID)
	if err != nil {
		failSession(w, err)
		return
	}
	page := SessionEventPage{Events: []SessionEvent{}, Running: tr.Running}
	for _, e := range tr.Events {
		if e.Seq > after {
			page.Events = append(page.Events, sessionEventView(e))
		}
	}
	writeJSON(w, page)
}

// stream follows the session's events over WebSocket: a sync frame, then the
// stored events after the cursor, then live frames.
func (h sessionHandlers) stream(w http.ResponseWriter, r *http.Request) {
	s, ok := h.load(w, r)
	if !ok {
		return
	}
	after, ok := cursor(w, r)
	if !ok {
		return
	}
	// stopping is nil only in tests that never shut down.
	stopping := h.stopping
	if stopping == nil {
		stopping = context.Background()
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	events, err := h.sessions.Subscribe(ctx, s.ID, after)
	if err != nil {
		failSession(w, err)
		return
	}
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer conn.CloseNow()
	conn.SetReadLimit(1024)
	// The socket takes no messages; reading handles pings and the close.
	// It ends with the connection, not with shutdown, so a shutdown can still
	// send its close frame.
	ctx = conn.CloseRead(ctx)

	send := func(frame SessionFrame) bool {
		data, err := json.Marshal(frame)
		if err != nil {
			return false
		}
		write, cancel := context.WithTimeout(ctx, streamWriteTimeout)
		defer cancel()
		return conn.Write(write, websocket.MessageText, data) == nil
	}
	running := h.sessions.Running(s.ID)
	if !send(SessionFrame{Type: "sync", After: &after, Running: &running}) {
		return
	}
	ping := time.NewTicker(streamPing)
	defer ping.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-stopping.Done():
			// Shutdown waits for open requests; clients resume from their last seq.
			_ = conn.Close(websocket.StatusGoingAway, "the server is restarting")
			return
		case <-ping.C:
			pinging, cancel := context.WithTimeout(ctx, streamWriteTimeout)
			err := conn.Ping(pinging)
			cancel()
			if err != nil {
				return
			}
		case e, open := <-events:
			if !open {
				// The client fell behind; it resumes from its last seq.
				_ = conn.Close(websocket.StatusTryAgainLater, "reconnect with your last seq")
				return
			}
			if !send(sessionFrame(e)) {
				return
			}
		}
	}
}

// load returns the request's session if the signed-in account owns it and it
// belongs to the request's project.
func (h sessionHandlers) load(w http.ResponseWriter, r *http.Request) (*session.Session, bool) {
	projectID, ok := pathUUID(w, r, "projectId")
	if !ok {
		return nil, false
	}
	id, ok := pathUUID(w, r, "sessionId")
	if !ok {
		return nil, false
	}
	s, err := h.sessions.Get(r.Context(), id)
	switch {
	case errors.Is(err, session.ErrNotFound):
		WriteProblem(w, http.StatusNotFound, "not_found")
	case err != nil:
		failSession(w, err)
	case s.OwnerID != middleware.Principal(r).User.ID || s.ProjectID != projectID:
		WriteProblem(w, http.StatusNotFound, "not_found")
	default:
		return s, true
	}
	return nil, false
}

func (h sessionHandlers) view(s session.Session) Session {
	out := Session{
		Id: uuid.MustParse(s.ID), ProjectId: uuid.MustParse(s.ProjectID), Title: s.Title,
		Status: SessionStatus(s.Status), ProfileId: s.ProfileID, Approval: SessionApproval(s.Approval), Branch: protocol.Branch(s.ID),
		Running: h.sessions.Running(s.ID), CreatedAt: s.CreatedAt,
	}
	if s.LastError != "" {
		out.LastError = &s.LastError
	}
	if s.Harness != "" {
		out.Harness = &s.Harness
	}
	if s.HarnessSessionID != "" {
		out.HarnessSessionId = &s.HarnessSessionID
	}
	if !s.StartedAt.IsZero() {
		out.StartedAt = &s.StartedAt
	}
	return out
}

func sessionFrame(e session.Event) SessionFrame {
	if e.Delta {
		kind := SessionFrameKind(protocol.ChunkMessage)
		if e.Type == session.EventAgentThought {
			kind = SessionFrameKind(protocol.ChunkThought)
		}
		return SessionFrame{Type: "delta", ItemId: &e.ItemID, Kind: &kind, Text: &e.Text}
	}
	view := sessionEventView(e)
	if e.Transient {
		return SessionFrame{Type: "transient", Event: &view}
	}
	return SessionFrame{Type: "event", Event: &view}
}

func sessionEventView(e session.Event) SessionEvent {
	out := SessionEvent{Type: SessionEventType(e.Type), Time: e.Time}
	if e.Seq > 0 {
		out.Seq = &e.Seq
	}
	if e.ItemID != "" {
		out.ItemId = &e.ItemID
	}
	if e.Text != "" {
		out.Text = &e.Text
	}
	if e.StopReason != "" {
		out.StopReason = &e.StopReason
	}
	if e.Profile != nil {
		p := SessionProfileRef{Id: e.Profile.ID}
		if e.Profile.Name != "" {
			p.Name = &e.Profile.Name
		}
		if e.Profile.Model != "" {
			p.Model = &e.Profile.Model
		}
		out.Profile = &p
	}
	if p := e.Permission; p != nil {
		permission := SessionPermission{Options: make([]SessionPermissionOption, 0, len(p.Options)), Selected: optional(p.Selected)}
		for _, o := range p.Options {
			permission.Options = append(permission.Options, SessionPermissionOption{Id: o.ID, Name: o.Name, Kind: o.Kind})
		}
		if p.Cancelled {
			permission.Cancelled = &p.Cancelled
		}
		out.Permission = &permission
	}
	if len(e.Plan) > 0 {
		plan := make([]SessionPlanEntry, 0, len(e.Plan))
		for _, p := range e.Plan {
			entry := SessionPlanEntry{Content: p.Content}
			if p.Status != "" {
				status := SessionPlanEntryStatus(p.Status)
				entry.Status = &status
			}
			if p.Priority != "" {
				priority := p.Priority
				entry.Priority = &priority
			}
			plan = append(plan, entry)
		}
		out.Plan = &plan
	}
	if t := e.Tool; t != nil {
		tool := SessionToolCall{Kind: t.Kind, Status: SessionToolCallStatus(t.Status)}
		if t.Title != "" {
			tool.Title = &t.Title
		}
		if len(t.Locations) > 0 {
			locations := append([]string(nil), t.Locations...)
			tool.Locations = &locations
		}
		if len(t.Content) > 0 {
			content := make([]SessionToolContent, 0, len(t.Content))
			for _, c := range t.Content {
				content = append(content, SessionToolContent{
					Type: SessionToolContentType(c.Type), Text: optional(c.Text), Path: optional(c.Path),
					OldText: optional(c.OldText), NewText: optional(c.NewText),
				})
			}
			tool.Content = &content
		}
		out.Tool = &tool
	}
	return out
}

// optional returns nil for an empty string, so it is left out of JSON.
func optional(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func failSession(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, session.ErrNotFound):
		WriteProblem(w, http.StatusNotFound, "not_found")
	case errors.Is(err, session.ErrBusy):
		WriteProblem(w, http.StatusConflict, "session_busy")
	case errors.Is(err, session.ErrNotReady):
		WriteProblem(w, http.StatusConflict, "session_not_ready")
	case errors.Is(err, session.ErrInvalid):
		WriteProblem(w, http.StatusUnprocessableEntity, "invalid_request")
	default:
		WriteProblem(w, http.StatusInternalServerError, "internal_error")
	}
}

// pathUUID reads a canonical UUID path parameter.
func pathUUID(w http.ResponseWriter, r *http.Request, name string) (string, bool) {
	value := chi.URLParam(r, name)
	parsed, err := uuid.Parse(value)
	if err != nil || parsed.String() != value {
		WriteProblem(w, http.StatusNotFound, "not_found")
		return "", false
	}
	return value, true
}

// cursor reads ?after, the last seq the client holds.
func cursor(w http.ResponseWriter, r *http.Request) (int64, bool) {
	value := r.URL.Query().Get("after")
	if value == "" {
		return 0, true
	}
	after, err := strconv.ParseInt(value, 10, 64)
	if err != nil || after < 0 {
		WriteProblem(w, http.StatusBadRequest, "invalid_cursor")
		return 0, false
	}
	return after, true
}

func writeJSONStatus(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
