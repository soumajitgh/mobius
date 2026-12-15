package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/gitprovider"
	"github.com/soumajitgh/mobius/server/internal/httpserver/middleware"
	"github.com/soumajitgh/mobius/server/internal/identity"
	"github.com/soumajitgh/mobius/server/internal/llm"
	"github.com/soumajitgh/mobius/server/internal/nanoid"
	"github.com/soumajitgh/mobius/server/internal/runner/protocol"
	"github.com/soumajitgh/mobius/server/internal/session"
	"github.com/soumajitgh/mobius/server/internal/web"
	"go.uber.org/zap"
)

const (
	sessionsPath       = "/api/v1/sessions"
	defaultEventsLimit = 200
	maxEventsLimit     = 500
	maxMessageBytes    = 16 << 10
	maxEventTextBytes  = 64 << 10
)

// SessionConversation is the transcript and live-turn surface of session.Manager.
type SessionConversation interface {
	Transcript(ctx context.Context, id string) (session.Transcript, error)
	Subscribe(ctx context.Context, id string, after int64) (<-chan session.Event, error)
	Send(ctx context.Context, id, text string) error
	Cancel(ctx context.Context, id string) error
	SetProfile(ctx context.Context, id, profileID string) error
	SetApproval(ctx context.Context, id string, approval session.Approval) error
	ReplyPermission(ctx context.Context, id, item, option string) error
}

// sessionActivity reports live sandbox and turn state.
type sessionActivity interface {
	Running(id string) bool
	Live(id string) bool
}

// sessionBrowser reports whether a session's browser runs and shows it to
// viewers.
type sessionBrowser interface {
	BrowserRunning(id string) bool
	AttachBrowser(ctx context.Context, id string, mode session.BrowserMode) (session.BrowserViewer, error)
}

type sessionStarter interface {
	Start(ctx context.Context, id string) error
}

type sessionRenamer interface {
	Rename(ctx context.Context, id, title string) error
}

type sessionStarrer interface {
	SetStarred(ctx context.Context, id string, starred bool) error
}

type sessionChangesReader interface {
	Changes(ctx context.Context, id string) (session.Changes, error)
}

type sessionMessageSender interface {
	SendMessage(ctx context.Context, id string, input session.MessageInput) error
}

type sessionCommandsReader interface {
	Commands(ctx context.Context, id string) ([]session.AvailableCommand, error)
}

type sessionFilesReader interface {
	Files(ctx context.Context, id string) (session.WorkspaceFiles, error)
}

type sessionAttachmentStore interface {
	SaveImageAttachment(ctx context.Context, sessionID, name string, data []byte) (*session.ImageAttachment, error)
	OpenImageAttachment(ctx context.Context, sessionID, attachmentID string) (*session.ImageAttachment, string, error)
}

type sessionPRService interface {
	DraftPR(ctx context.Context, id string) (session.PRDraft, error)
	PushBranch(ctx context.Context, id, commitMessage string) error
	CreateOrUpdatePR(ctx context.Context, id string, req session.PRRequest) error
	SyncPR(ctx context.Context, id string) (*session.PullRequest, error)
}

type sessionGitHistoryReader interface {
	GitHistory(ctx context.Context, id string) (dirty bool, commits []session.GitCommit, err error)
}

// SessionDependencies bundles the services used by the first-class Sessions API.
type SessionDependencies struct {
	Projects      ProjectManager
	Sessions      ProjectSessions
	Conversations SessionConversation
	LLM           *llm.Service
	// Profile picks the LLM profile of a new session on the harness kind
	// when the server has no LLM service.
	Profile  func(ctx context.Context, owner uuid.UUID, harness string) (string, error)
	Git      *gitprovider.Service
	Monitor  web.Monitor
	Identity *identity.Service
	Stopping context.Context
	Logger   *zap.SugaredLogger
}

// SessionRoutes mounts the standard-timeout Sessions REST routes.
func SessionRoutes(
	r chi.Router,
	deps SessionDependencies,
	auth, limit, readLimit func(http.Handler) http.Handler,
) {
	if deps.Sessions == nil {
		return
	}
	h := newSessionHandlers(deps)
	protected := r.With(auth)
	reads, writes := protected, protected
	if readLimit != nil {
		reads = reads.With(readLimit)
	}
	if limit != nil {
		writes = writes.With(limit)
	}

	if q, ok := deps.Sessions.(taskQueue); ok {
		h.taskRoutes(reads, writes, q)
	}
	reads.Get(sessionsPath, h.list)
	writes.Post(sessionsPath, h.create)
	reads.Get(sessionsPath+"/{sessionId}", h.get)
	protected.Patch(sessionsPath+"/{sessionId}", h.update)
	protected.Delete(sessionsPath+"/{sessionId}", h.delete)
	writes.Post(sessionsPath+"/{sessionId}/start", h.start)
	reads.Get(sessionsPath+"/{sessionId}/events", h.listEvents)
	reads.Get(sessionsPath+"/{sessionId}/commands", h.listCommands)
	reads.Get(sessionsPath+"/{sessionId}/attachments/{attachmentId}", h.getAttachment)
	writes.Post(sessionsPath+"/{sessionId}/messages", h.sendMessage)
	protected.Post(sessionsPath+"/{sessionId}/cancel", h.cancelTurn)
	protected.Post(sessionsPath+"/{sessionId}/permissions/{itemId}", h.replyPermission)
	writes.Post(sessionsPath+"/{sessionId}/pull-request", h.submitPR)
	writes.Post(sessionsPath+"/{sessionId}/push", h.pushBranch)
	reads.Get(sessionsPath+"/{sessionId}/metrics", h.metrics)
	if _, ok := deps.Sessions.(harnessPreferences); ok {
		reads.Get(harnessDefaultPath, h.getDefaultHarness)
		protected.Put(harnessDefaultPath, h.setDefaultHarness)
	}
}

// SessionLongRoutes mounts session endpoints that run Git diffs, GitHub calls,
// or LLM draft generation and need a longer request timeout (e.g. 30s).
func SessionLongRoutes(
	r chi.Router,
	deps SessionDependencies,
	auth, limit, readLimit func(http.Handler) http.Handler,
) {
	if deps.Sessions == nil {
		return
	}
	h := newSessionHandlers(deps)
	protected := r.With(auth)
	reads, writes := protected, protected
	if readLimit != nil {
		reads = reads.With(readLimit)
	}
	if limit != nil {
		writes = writes.With(limit)
	}

	reads.Get(sessionsPath+"/{sessionId}/changes", h.changes)
	reads.Get(sessionsPath+"/{sessionId}/files", h.listFiles)
	writes.Post(sessionsPath+"/{sessionId}/attachments", h.uploadAttachment)
	reads.Get(sessionsPath+"/{sessionId}/pull-request", h.getPR)
	writes.Post(sessionsPath+"/{sessionId}/pull-request/draft", h.draftPR)
	writes.Post(sessionsPath+"/{sessionId}/pull-request/sync", h.syncPR)
}

// SessionStreamRoutes mounts the long-lived WebSocket session stream outside
// HTTP timeout and compression middleware.
func SessionStreamRoutes(r chi.Router, deps SessionDependencies) {
	if deps.Sessions == nil {
		return
	}
	h := newSessionHandlers(deps)
	r.Get(sessionsPath+"/{sessionId}/stream", h.stream)
	r.Get(sessionsPath+"/{sessionId}/browser/stream", h.browserStream)
}

type sessionHandlers struct {
	SessionDependencies
}

func newSessionHandlers(deps SessionDependencies) sessionHandlers {
	return sessionHandlers{SessionDependencies: deps}
}

// harnessDefaults reports the harness kind an owner's new sessions run when
// the request names none. The session manager implements it.
type harnessDefaults interface {
	DefaultHarness(ctx context.Context, owner uuid.UUID) (string, error)
}

// newSessionHarness returns the requested harness kind, else the owner's
// default.
func newSessionHarness(ctx context.Context, sessions any, owner uuid.UUID, requested *SessionHarness) (string, error) {
	if requested != nil {
		return string(*requested), nil
	}
	if d, ok := sessions.(harnessDefaults); ok && d != nil {
		return d.DefaultHarness(ctx, owner)
	}
	return session.DefaultHarness, nil
}

// sessionViewFor builds the first-class Session API representation.
func sessionViewFor(s session.Session, sessions any, projectName string) Session {
	var busy, live bool
	if act, ok := sessions.(sessionActivity); ok && act != nil {
		busy = act.Running(s.ID)
		live = act.Live(s.ID)
	} else if turns, ok := sessions.(turnTracker); ok && turns != nil {
		busy = turns.Running(s.ID)
	}
	var browserRunning bool
	if b, ok := sessions.(sessionBrowser); ok && b != nil {
		browserRunning = b.BrowserRunning(s.ID)
	}
	approval := SessionApproval(s.Approval)
	if approval == "" {
		approval = SessionApprovalAuto
	}
	view := Session{
		HarnessKind:    SessionHarness(sessionHarnessKind(s)),
		Id:             s.ID,
		ProjectId:      s.ProjectID,
		Title:          s.Title,
		Status:         SessionStatus(s.Status),
		Busy:           busy,
		Live:           live,
		BrowserRunning: browserRunning,
		Lifecycle:      computeSessionLifecycle(s, busy, live, sessions != nil),
		Starred:        s.Starred(),
		Branch:         protocol.Branch(s.ID),
		Harness:        s.Harness,
		Approval:       approval,
		LastError:      s.LastError,
		CreatedAt:      s.CreatedAt.UTC(),
		UpdatedAt:      s.UpdatedAt.UTC(),
	}
	if s.ProfileID != "" {
		view.ProfileId = &s.ProfileID
	}
	if projectName != "" {
		name := projectName
		view.ProjectName = &name
	}
	if !s.StartedAt.IsZero() {
		started := s.StartedAt.UTC()
		view.StartedAt = &started
	}
	if s.PR != nil {
		view.PullRequest = pullRequestView(s.PR)
	}
	view.PromptCapabilities = &SessionPromptCapabilities{
		Image:           s.PromptCapabilities.Image,
		Audio:           s.PromptCapabilities.Audio,
		EmbeddedContext: s.PromptCapabilities.EmbeddedContext,
	}
	return view
}

func pullRequestView(pr *session.PullRequest) *SessionPullRequest {
	if pr == nil || pr.Number <= 0 {
		return nil
	}
	out := &SessionPullRequest{
		Number: pr.Number,
		Url:    pr.URL,
		State:  pr.State,
		Title:  pr.Title,
	}
	if pr.Base != "" {
		base := pr.Base
		out.Base = &base
	}
	if !pr.SyncedAt.IsZero() {
		synced := pr.SyncedAt.UTC()
		out.SyncedAt = &synced
	}
	return out
}

func computeSessionLifecycle(s session.Session, busy, live, hasTracker bool) SessionLifecycle {
	switch {
	case s.Status == session.Starting:
		return SessionLifecycleStarting
	case s.Status != session.Ready:
		return SessionLifecycleFailed
	case busy:
		return SessionLifecycleWorking
	case live || !hasTracker:
		return SessionLifecycleLive
	default:
		return SessionLifecycleIdle
	}
}

func (h sessionHandlers) projectName(ctx context.Context, projectID string) string {
	if h.Projects == nil || projectID == "" {
		return ""
	}
	p, err := h.Projects.Get(ctx, projectID)
	if err != nil || p == nil {
		return ""
	}
	return p.Name
}

// loadOwnedSession fetches a session by path sessionId and verifies ownership.
func (h sessionHandlers) loadOwnedSession(w http.ResponseWriter, r *http.Request) (*session.Session, bool) {
	id := chi.URLParam(r, "sessionId")
	if !nanoid.Valid(id) {
		WriteProblem(w, http.StatusNotFound, "not_found")
		return nil, false
	}
	s, err := h.Sessions.Get(r.Context(), id)
	if err != nil {
		h.fail(w, "get session", err)
		return nil, false
	}
	if s == nil || s.OwnerID != middleware.Principal(r).User.ID {
		WriteProblem(w, http.StatusNotFound, "not_found")
		return nil, false
	}
	return s, true
}

func (h sessionHandlers) list(w http.ResponseWriter, r *http.Request) {
	values, ok := queryValues(w, r)
	if !ok {
		return
	}
	params, ok := readSessionParams(w, values)
	if !ok {
		return
	}
	projectID := ""
	if values.Has("project_id") {
		if len(values["project_id"]) > 1 || !nanoid.Valid(values.Get("project_id")) {
			failure(w, identity.Fields{"project_id": "invalid"})
			return
		}
		projectID = values.Get("project_id")
	}
	page, ok := readPage(w, values, params.order, defaultSessionPage, maxPage)
	if !ok {
		return
	}
	names := map[string]string{}
	if h.Projects != nil {
		if projectID == "" {
			projects, err := h.Projects.List(r.Context())
			if err != nil {
				h.fail(w, "list session projects", err)
				return
			}
			for _, p := range projects {
				names[p.ID] = p.Name
			}
		} else {
			p, err := h.Projects.Get(r.Context(), projectID)
			if err != nil {
				h.fail(w, "get project for sessions", err)
				return
			}
			names[p.ID] = p.Name
		}
	}
	list, err := h.Sessions.List(r.Context(), projectID)
	if err != nil {
		h.fail(w, "list sessions", err)
		return
	}
	turns, _ := h.Sessions.(turnTracker)
	busy := func(s session.Session) bool { return turns != nil && turns.Running(s.ID) }
	owner := middleware.Principal(r).User.ID
	list = slices.DeleteFunc(list, func(s session.Session) bool {
		if s.OwnerID != owner {
			return true
		}
		if projectID == "" && h.Projects != nil {
			if _, ok := names[s.ProjectID]; !ok {
				return true
			}
		}
		return !params.keep(s, busy(s))
	})
	items, next := paginate(list, func(s session.Session) pageKey {
		if params.order.name == sessionOrders["recent"].name {
			return pageKey{at: s.UpdatedAt, id: s.ID}
		}
		return pageKey{at: s.CreatedAt, id: s.ID}
	}, page)
	out := SessionList{Sessions: make([]Session, 0, len(items)), NextCursor: next}
	for _, s := range items {
		out.Sessions = append(out.Sessions, sessionViewFor(s, h.Sessions, names[s.ProjectID]))
	}
	writeJSON(w, out)
}

func (h sessionHandlers) create(w http.ResponseWriter, r *http.Request) {
	input, err := decode[CreateSessionInput](w, r)
	if err != nil {
		failure(w, err)
		return
	}
	fields := identity.Fields{}
	projectID := strings.TrimSpace(input.ProjectId)
	if !nanoid.Valid(projectID) {
		fields["project_id"] = "invalid"
	}
	var approval session.Approval
	if input.Approval != nil {
		if !input.Approval.Valid() {
			fields["approval"] = "invalid"
		} else {
			approval = session.Approval(*input.Approval)
		}
	}
	if input.HarnessKind != nil && !input.HarnessKind.Valid() {
		fields["harness_kind"] = "invalid"
	}
	requestedProfile := trimmed(input.ProfileId)
	if len(fields) > 0 {
		failure(w, fields)
		return
	}
	ctx := r.Context()
	var projectName string
	if h.Projects != nil {
		p, err := h.Projects.Get(ctx, projectID)
		if err != nil {
			h.fail(w, "get session project", err)
			return
		}
		projectName = p.Name
	}
	owner := middleware.Principal(r).User.ID
	harness, err := newSessionHarness(ctx, h.Sessions, owner, input.HarnessKind)
	if err != nil {
		h.fail(w, "resolve session harness", err)
		return
	}
	if approval != "" {
		if hn, ok := session.Harnesses()[harness]; ok && hn.Approves(approval) != nil {
			failure(w, identity.Fields{"approval": "invalid"})
			return
		}
	}
	var profileID string
	if h.LLM != nil {
		resolved, ok, err := resolveSessionProfile(ctx, h.LLM, owner, requestedProfile, harness)
		if err != nil {
			h.fail(w, "resolve session profile", err)
			return
		}
		if !ok {
			if requestedProfile != "" {
				failure(w, identity.Fields{"profile_id": "invalid"})
				return
			}
			WriteProblem(w, http.StatusConflict, "profile_required")
			return
		}
		profileID = resolved
	} else if h.Profile != nil {
		if requestedProfile != "" {
			profileID = requestedProfile
		} else {
			resolved, err := h.Profile(ctx, owner, harness)
			if err != nil {
				h.fail(w, "resolve session profile", err)
				return
			}
			if resolved == "" {
				WriteProblem(w, http.StatusConflict, "profile_required")
				return
			}
			profileID = resolved
		}
	} else {
		WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	item, err := h.Sessions.Create(ctx, session.CreateRequest{
		ProjectID: projectID,
		OwnerID:   owner,
		ProfileID: profileID,
		Approval:  approval,
		Harness:   harness,
	})
	if err != nil {
		h.fail(w, "create session", err)
		return
	}
	w.Header().Set("Location", sessionsPath+"/"+item.ID)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(sessionViewFor(*item, h.Sessions, projectName))
}

func (h sessionHandlers) get(w http.ResponseWriter, r *http.Request) {
	s, ok := h.loadOwnedSession(w, r)
	if !ok {
		return
	}
	writeJSON(w, sessionViewFor(*s, h.Sessions, h.projectName(r.Context(), s.ProjectID)))
}

func (h sessionHandlers) update(w http.ResponseWriter, r *http.Request) {
	s, ok := h.loadOwnedSession(w, r)
	if !ok {
		return
	}
	input, err := decode[UpdateSessionInput](w, r)
	if err != nil {
		failure(w, err)
		return
	}
	fields := identity.Fields{}
	if input.Title != nil {
		title := strings.TrimSpace(*input.Title)
		if title == "" {
			fields["title"] = "required"
		} else if utf8.RuneCountInString(title) > session.MaxTitleLength {
			fields["title"] = "max"
		}
	}
	if input.Approval != nil && !input.Approval.Valid() {
		fields["approval"] = "invalid"
	} else if input.Approval != nil {
		if hn, ok := session.Harnesses()[sessionHarnessKind(*s)]; ok && hn.Approves(session.Approval(*input.Approval)) != nil {
			fields["approval"] = "invalid"
		}
	}
	if input.ProfileId != nil {
		pid := strings.TrimSpace(*input.ProfileId)
		if pid == "" {
			fields["profile_id"] = "required"
		} else if h.LLM != nil {
			_, usable, err := resolveSessionProfile(r.Context(), h.LLM, s.OwnerID, pid, sessionHarnessKind(*s))
			if err != nil {
				h.fail(w, "validate session profile", err)
				return
			}
			if !usable {
				fields["profile_id"] = "invalid"
			}
		}
	}
	if len(fields) > 0 {
		failure(w, fields)
		return
	}

	ctx := r.Context()
	if input.Title != nil {
		renamer, ok := h.Sessions.(sessionRenamer)
		if !ok {
			WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
			return
		}
		if err := renamer.Rename(ctx, s.ID, *input.Title); err != nil {
			if errors.Is(err, session.ErrInvalid) {
				failure(w, identity.Fields{"title": "invalid"})
				return
			}
			h.fail(w, "rename session", err)
			return
		}
	}
	if input.Starred != nil {
		starrer, ok := h.Sessions.(sessionStarrer)
		if !ok {
			WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
			return
		}
		if err := starrer.SetStarred(ctx, s.ID, *input.Starred); err != nil {
			h.fail(w, "star session", err)
			return
		}
	}
	if input.ProfileId != nil {
		if h.Conversations == nil {
			WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
			return
		}
		if err := h.Conversations.SetProfile(ctx, s.ID, strings.TrimSpace(*input.ProfileId)); err != nil {
			if errors.Is(err, session.ErrBusy) {
				WriteProblem(w, http.StatusConflict, "session_busy")
				return
			}
			if errors.Is(err, session.ErrInvalid) {
				failure(w, identity.Fields{"profile_id": "invalid"})
				return
			}
			h.fail(w, "switch session profile", err)
			return
		}
	}
	if input.Approval != nil {
		if h.Conversations == nil {
			WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
			return
		}
		if err := h.Conversations.SetApproval(ctx, s.ID, session.Approval(*input.Approval)); err != nil {
			if errors.Is(err, session.ErrBusy) {
				WriteProblem(w, http.StatusConflict, "session_busy")
				return
			}
			if errors.Is(err, session.ErrInvalid) {
				failure(w, identity.Fields{"approval": "invalid"})
				return
			}
			h.fail(w, "set session approval", err)
			return
		}
	}

	updated, err := h.Sessions.Get(ctx, s.ID)
	if err != nil {
		h.fail(w, "reload updated session", err)
		return
	}
	writeJSON(w, sessionViewFor(*updated, h.Sessions, h.projectName(ctx, updated.ProjectID)))
}

func (h sessionHandlers) delete(w http.ResponseWriter, r *http.Request) {
	s, ok := h.loadOwnedSession(w, r)
	if !ok {
		return
	}
	if err := h.Sessions.Delete(r.Context(), s.ID); err != nil && !errors.Is(err, session.ErrNotFound) {
		h.fail(w, "delete session", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h sessionHandlers) start(w http.ResponseWriter, r *http.Request) {
	s, ok := h.loadOwnedSession(w, r)
	if !ok {
		return
	}
	starter, ok := h.Sessions.(sessionStarter)
	if !ok {
		WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	if err := starter.Start(r.Context(), s.ID); err != nil {
		if errors.Is(err, session.ErrBusy) {
			WriteProblem(w, http.StatusConflict, "session_busy")
			return
		}
		h.fail(w, "start session", err)
		return
	}
	updated, err := h.Sessions.Get(r.Context(), s.ID)
	if err != nil {
		h.fail(w, "reload started session", err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(sessionViewFor(*updated, h.Sessions, h.projectName(r.Context(), updated.ProjectID)))
}

func (h sessionHandlers) listEvents(w http.ResponseWriter, r *http.Request) {
	s, ok := h.loadOwnedSession(w, r)
	if !ok {
		return
	}
	if h.Conversations == nil {
		WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	values, ok := queryValues(w, r)
	if !ok {
		return
	}
	fields := identity.Fields{}
	var after int64
	if values.Has("after") {
		parsed, err := strconv.ParseInt(values.Get("after"), 10, 64)
		if err != nil || parsed < 0 || len(values["after"]) > 1 {
			fields["after"] = "invalid"
		} else {
			after = parsed
		}
	}
	limit := defaultEventsLimit
	if values.Has("limit") {
		parsed, err := strconv.Atoi(values.Get("limit"))
		if err != nil || parsed < 1 || parsed > maxEventsLimit || len(values["limit"]) > 1 {
			fields["limit"] = "invalid"
		} else {
			limit = parsed
		}
	}
	if len(fields) > 0 {
		failure(w, fields)
		return
	}
	transcript, err := h.Conversations.Transcript(r.Context(), s.ID)
	if err != nil {
		h.fail(w, "load session transcript", err)
		return
	}
	var latestSeq int64
	filtered := make([]session.Event, 0, len(transcript.Events))
	for _, e := range transcript.Events {
		if e.Seq > latestSeq {
			latestSeq = e.Seq
		}
		if e.Seq > after {
			filtered = append(filtered, e)
		}
	}
	hasMore := false
	if len(filtered) > limit {
		filtered = filtered[:limit]
		hasMore = true
	}
	out := make([]SessionEvent, 0, len(filtered))
	for _, e := range filtered {
		out = append(out, sessionEventView(s.ID, e))
	}
	writeJSON(w, SessionEventPage{
		Events:    out,
		LatestSeq: latestSeq,
		HasMore:   hasMore,
		Running:   transcript.Running,
		Status:    SessionStatus(s.Status),
	})
}

func (h sessionHandlers) sendMessage(w http.ResponseWriter, r *http.Request) {
	s, ok := h.loadOwnedSession(w, r)
	if !ok {
		return
	}
	if h.Conversations == nil || s.Status != session.Ready {
		WriteProblem(w, http.StatusServiceUnavailable, "session_not_ready")
		return
	}
	if s.ProfileID == "" {
		WriteProblem(w, http.StatusConflict, "profile_required")
		return
	}
	input, err := decodeLimit[SendMessageInput](w, r, 64<<10)
	if err != nil {
		failure(w, err)
		return
	}
	text := ""
	if input.Text != nil {
		text = strings.TrimSpace(*input.Text)
	}
	if len(text) > maxMessageBytes {
		WriteProblem(w, http.StatusRequestEntityTooLarge, "message_too_large")
		return
	}
	var refs []session.FileReference
	if input.References != nil {
		if len(*input.References) > session.MaxMessageReferences {
			failure(w, identity.Fields{"references": "max"})
			return
		}
		refs = make([]session.FileReference, 0, len(*input.References))
		for _, ref := range *input.References {
			refs = append(refs, session.FileReference{
				Path: ref.Path,
				Kind: string(ref.Kind),
			})
		}
	}
	var attachmentIDs []string
	if input.AttachmentIds != nil {
		if len(*input.AttachmentIds) > session.MaxMessageImages {
			failure(w, identity.Fields{"attachment_ids": "max"})
			return
		}
		attachmentIDs = *input.AttachmentIds
	}
	if text == "" && len(refs) == 0 && len(attachmentIDs) == 0 {
		failure(w, identity.Fields{"text": "required"})
		return
	}
	if sender, ok := h.Conversations.(sessionMessageSender); ok {
		err = sender.SendMessage(r.Context(), s.ID, session.MessageInput{
			Text:          text,
			References:    refs,
			AttachmentIDs: attachmentIDs,
		})
	} else {
		if text == "" {
			failure(w, identity.Fields{"text": "required"})
			return
		}
		err = h.Conversations.Send(r.Context(), s.ID, text)
	}
	switch {
	case errors.Is(err, session.ErrProfileRequired):
		WriteProblem(w, http.StatusConflict, "profile_required")
	case errors.Is(err, session.ErrBusy):
		WriteProblem(w, http.StatusConflict, "session_busy")
	case errors.Is(err, session.ErrNotReady):
		WriteProblem(w, http.StatusServiceUnavailable, "session_not_ready")
	case errors.Is(err, session.ErrUnsupportedCapability):
		WriteProblem(w, http.StatusUnprocessableEntity, "unsupported_capability")
	case errors.Is(err, session.ErrInvalid):
		failure(w, identity.Fields{"text": "invalid"})
	case err != nil:
		h.fail(w, "send session message", err)
	default:
		w.WriteHeader(http.StatusAccepted)
	}
}

func (h sessionHandlers) cancelTurn(w http.ResponseWriter, r *http.Request) {
	s, ok := h.loadOwnedSession(w, r)
	if !ok {
		return
	}
	if h.Conversations == nil {
		WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	if err := h.Conversations.Cancel(r.Context(), s.ID); err != nil {
		h.fail(w, "cancel session turn", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h sessionHandlers) replyPermission(w http.ResponseWriter, r *http.Request) {
	s, ok := h.loadOwnedSession(w, r)
	if !ok {
		return
	}
	if h.Conversations == nil {
		WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	itemID := strings.TrimSpace(chi.URLParam(r, "itemId"))
	if itemID == "" {
		WriteProblem(w, http.StatusBadRequest, "invalid_input")
		return
	}
	input, err := decode[ReplyPermissionInput](w, r)
	if err != nil {
		failure(w, err)
		return
	}
	optionID := strings.TrimSpace(input.OptionId)
	if optionID == "" {
		failure(w, identity.Fields{"option_id": "required"})
		return
	}
	err = h.Conversations.ReplyPermission(r.Context(), s.ID, itemID, optionID)
	switch {
	case errors.Is(err, session.ErrInvalid):
		WriteProblem(w, http.StatusConflict, "permission_already_resolved")
	case err != nil:
		h.fail(w, "reply session permission", err)
	default:
		w.WriteHeader(http.StatusAccepted)
	}
}

func (h sessionHandlers) fail(w http.ResponseWriter, action string, err error) {
	switch {
	case errors.Is(err, session.ErrNotFound):
		WriteProblem(w, http.StatusNotFound, "not_found")
	case errors.Is(err, session.ErrBusy):
		WriteProblem(w, http.StatusConflict, "session_busy")
	case errors.Is(err, session.ErrNotReady):
		WriteProblem(w, http.StatusServiceUnavailable, "session_not_ready")
	case errors.Is(err, session.ErrInvalid):
		WriteProblem(w, http.StatusBadRequest, "invalid_input")
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
	default:
		if h.Logger != nil {
			h.Logger.Errorw(action, "error", err)
		}
		WriteProblem(w, http.StatusInternalServerError, "internal_error")
	}
}

// sessionEventView converts a domain session.Event into the JSON API model,
// clipping oversized outputs to keep mobile payloads bounded.
func sessionEventView(sessionID string, e session.Event) SessionEvent {
	out := SessionEvent{
		Seq:  e.Seq,
		Type: string(e.Type),
		Time: e.Time.UTC(),
	}
	if e.ItemID != "" {
		id := e.ItemID
		out.ItemId = &id
	}
	if e.Text != "" {
		text, truncated := clipEventText(e.Text)
		out.Text = &text
		if truncated {
			t := true
			out.Truncated = &t
		}
	}
	if e.Delta {
		d := true
		out.Delta = &d
	}
	if e.Transient {
		tr := true
		out.Transient = &tr
	}
	if e.StopReason != "" {
		sr := e.StopReason
		out.StopReason = &sr
	}
	if e.Profile != nil {
		ref := &SessionProfileRef{Id: e.Profile.ID}
		if e.Profile.Name != "" {
			name := e.Profile.Name
			ref.Name = &name
		}
		if e.Profile.Model != "" {
			model := e.Profile.Model
			ref.Model = &model
		}
		out.Profile = ref
	}
	if len(e.Plan) > 0 {
		plan := make([]SessionPlanEntry, 0, len(e.Plan))
		for _, entry := range e.Plan {
			item := SessionPlanEntry{Content: entry.Content}
			if entry.Status != "" {
				st := entry.Status
				item.Status = &st
			}
			if entry.Priority != "" {
				pr := entry.Priority
				item.Priority = &pr
			}
			plan = append(plan, item)
		}
		out.Plan = &plan
	}
	if len(e.References) > 0 {
		refs := make([]SessionFileReference, 0, len(e.References))
		for _, r := range e.References {
			refs = append(refs, SessionFileReference{
				Path: r.Path,
				Kind: SessionFileReferenceKind(r.Kind),
			})
		}
		out.References = &refs
	}
	if len(e.Images) > 0 {
		imgs := make([]SessionAttachment, 0, len(e.Images))
		for _, img := range e.Images {
			imgs = append(imgs, sessionAttachmentView(sessionID, img))
		}
		out.Images = &imgs
	}
	if len(e.Commands) > 0 {
		cmds := sessionCommandViews(e.Commands)
		out.Commands = &cmds
	}
	if e.Browser != nil {
		out.Browser = &SessionBrowserStatus{Running: e.Browser.Running}
	}
	if e.Permission != nil {
		opts := make([]SessionPermissionOption, 0, len(e.Permission.Options))
		for _, o := range e.Permission.Options {
			opts = append(opts, SessionPermissionOption{
				Id:     o.ID,
				Name:   o.Name,
				Kind:   o.Kind,
				Allows: o.Allows(),
			})
		}
		perm := &SessionPermission{Options: opts}
		if e.Permission.Selected != "" {
			sel := e.Permission.Selected
			perm.Selected = &sel
		}
		if e.Permission.Cancelled {
			c := true
			perm.Cancelled = &c
		}
		out.Permission = perm
	}
	if e.Tool != nil {
		tc := &SessionToolCall{}
		if e.Tool.Title != "" {
			title := e.Tool.Title
			tc.Title = &title
		}
		if e.Tool.Kind != "" {
			kind := e.Tool.Kind
			tc.Kind = &kind
		}
		if e.Tool.Status != "" {
			status := e.Tool.Status
			tc.Status = &status
		}
		if len(e.Tool.Locations) > 0 {
			locs := slices.Clone(e.Tool.Locations)
			tc.Locations = &locs
		}
		if len(e.Tool.Content) > 0 {
			content := make([]SessionToolContent, 0, len(e.Tool.Content))
			for _, c := range e.Tool.Content {
				item := SessionToolContent{Type: SessionToolContentType(c.Type)}
				if c.Text != "" {
					text, truncated := clipEventText(c.Text)
					item.Text = &text
					if truncated {
						t := true
						item.Truncated = &t
					}
				}
				if c.Path != "" {
					p := c.Path
					item.Path = &p
				}
				if c.OldText != "" {
					old, _ := clipEventText(c.OldText)
					item.OldText = &old
				}
				if c.NewText != "" {
					nw, _ := clipEventText(c.NewText)
					item.NewText = &nw
				}
				content = append(content, item)
			}
			tc.Content = &content
		}
		out.Tool = tc
	}
	return out
}

func clipEventText(s string) (string, bool) {
	s = strings.ToValidUTF8(s, "")
	if len(s) <= maxEventTextBytes {
		return s, false
	}
	cut := maxEventTextBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut], true
}

// sessionHarnessKind returns the session's harness kind; sessions created
// before harness kinds existed run OpenCode.
func sessionHarnessKind(s session.Session) string {
	if s.HarnessKind == "" {
		return session.DefaultHarness
	}
	return s.HarnessKind
}
