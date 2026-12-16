package api

import (
	"context"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/integrations/gitprovider"
	"github.com/soumajitgh/mobius/server/internal/integrations/llm"
	"github.com/soumajitgh/mobius/server/internal/modules/identity"
	"github.com/soumajitgh/mobius/server/internal/modules/monitoring"
	"github.com/soumajitgh/mobius/server/internal/modules/session"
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
	Profile func(ctx context.Context, owner uuid.UUID, harness string) (string, error)
	Git     *gitprovider.Service
	Monitor interface {
		Touch()
		Session(string, time.Duration, int64) metrics.SessionSeries
	}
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
