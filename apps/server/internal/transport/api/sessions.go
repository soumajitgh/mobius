package api

import (
	"context"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/gitprovider"
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/identity"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/monitoring"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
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

// SessionTaskQueue is the follow-up task queue surface of session.Manager.
type SessionTaskQueue interface {
	TaskBoard(ctx context.Context, owner uuid.UUID) (session.TaskBoard, error)
	TaskMode(ctx context.Context, owner uuid.UUID) (string, error)
	EnqueueTask(ctx context.Context, owner uuid.UUID, sessionID, prompt, requestID string) (session.Task, error)
	CancelTask(ctx context.Context, owner uuid.UUID, taskID string) error
	SetTaskMode(ctx context.Context, owner uuid.UUID, mode string) error
}

// SessionHarnessPrefs reads and writes the account's default session harness.
type SessionHarnessPrefs interface {
	DefaultHarness(ctx context.Context, owner uuid.UUID) (string, error)
	SetDefaultHarness(ctx context.Context, owner uuid.UUID, kind string) error
}

type sessionActivity interface {
	Running(id string) bool
	Live(id string) bool
}

type turnTracker interface {
	Running(id string) bool
}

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

type sessionEditorLauncher interface {
	OpenEditor(ctx context.Context, sessionID, basePath string) (*session.EditorTunnel, error)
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

// SessionDependencies bundles the services used by the Sessions and Tasks APIs.
type SessionDependencies struct {
	Projects      ProjectManager
	Sessions      ProjectSessions
	Conversations SessionConversation
	LLM           *llm.Service
	Git           *gitprovider.Service
	Monitor       interface {
		Touch()
		Session(string, time.Duration, int64) metrics.SessionSeries
	}
	Identity      *identity.Service
	EditorLaunch  func(sessionID string, ownerID uuid.UUID) string
	OriginAllowed func(*http.Request) bool
	Stopping      context.Context
	Logger        *zap.SugaredLogger
}

// SessionRoutes mounts all authenticated Sessions and Tasks REST routes onto
// the caller's pre-authenticated fast and slow read/write router groups.
func SessionRoutes(reads, writes, slowReads, slowWrites chi.Router, deps SessionDependencies) {
	if deps.Sessions == nil {
		return
	}
	h := newSessionHandlers(deps)

	// Fast reads (10s timeout + ReadLimit)
	reads.Get(sessionsPath, h.list)
	reads.Get(sessionsPath+"/{sessionId}", h.get)
	reads.Get(sessionsPath+"/{sessionId}/events", h.listEvents)
	reads.Get(sessionsPath+"/{sessionId}/commands", h.listCommands)
	reads.Get(sessionsPath+"/{sessionId}/attachments/{attachmentId}", h.getAttachment)
	reads.Get(sessionsPath+"/{sessionId}/metrics", h.metrics)

	// Fast writes (10s timeout + WriteLimit)
	writes.Post(sessionsPath, h.create)
	writes.Patch(sessionsPath+"/{sessionId}", h.update)
	writes.Delete(sessionsPath+"/{sessionId}", h.delete)
	writes.Post(sessionsPath+"/{sessionId}/start", h.start)
	writes.Post(sessionsPath+"/{sessionId}/messages", h.sendMessage)
	writes.Post(sessionsPath+"/{sessionId}/cancel", h.cancelTurn)
	writes.Post(sessionsPath+"/{sessionId}/permissions/{itemId}", h.replyPermission)
	writes.Post(sessionsPath+"/{sessionId}/pull-request", h.submitPR)
	writes.Post(sessionsPath+"/{sessionId}/push", h.pushBranch)

	// Slow reads (30s timeout + ReadLimit)
	slowReads.Get(sessionsPath+"/{sessionId}/changes", h.changes)
	slowReads.Get(sessionsPath+"/{sessionId}/files", h.listFiles)
	slowReads.Get(sessionsPath+"/{sessionId}/pull-request", h.getPR)

	// Slow writes (30s timeout + WriteLimit)
	slowWrites.Post(sessionsPath+"/{sessionId}/attachments", h.uploadAttachment)
	slowWrites.Post(sessionsPath+"/{sessionId}/pull-request/draft", h.draftPR)
	slowWrites.Post(sessionsPath+"/{sessionId}/pull-request/sync", h.syncPR)
	slowWrites.Post(sessionsPath+"/{sessionId}/editor", h.openEditor)

	// Tasks (10s timeout + ReadLimit/WriteLimit)
	h.taskRoutes(reads, writes)
}

// SessionStreamRoutes mounts the long-lived WebSocket session and browser
// streams outside HTTP timeout and compression middleware.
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
	activity    sessionActivity
	turns       turnTracker
	browser     sessionBrowser
	starter     sessionStarter
	renamer     sessionRenamer
	starrer     sessionStarrer
	changesRead sessionChangesReader
	msgSender   sessionMessageSender
	cmdsRead    sessionCommandsReader
	filesRead   sessionFilesReader
	attachments sessionAttachmentStore
	pr          sessionPRService
	gitHistory  sessionGitHistoryReader
	harness     SessionHarnessPrefs
	tasks       SessionTaskQueue
	editor      sessionEditorLauncher
}

func newSessionHandlers(deps SessionDependencies) sessionHandlers {
	h := sessionHandlers{SessionDependencies: deps}
	if deps.Sessions != nil {
		h.activity, _ = deps.Sessions.(sessionActivity)
		h.turns, _ = deps.Sessions.(turnTracker)
		h.browser, _ = deps.Sessions.(sessionBrowser)
		h.starter, _ = deps.Sessions.(sessionStarter)
		h.renamer, _ = deps.Sessions.(sessionRenamer)
		h.starrer, _ = deps.Sessions.(sessionStarrer)
		h.changesRead, _ = deps.Sessions.(sessionChangesReader)
		h.filesRead, _ = deps.Sessions.(sessionFilesReader)
		h.attachments, _ = deps.Sessions.(sessionAttachmentStore)
		h.pr, _ = deps.Sessions.(sessionPRService)
		h.gitHistory, _ = deps.Sessions.(sessionGitHistoryReader)
		h.harness, _ = deps.Sessions.(SessionHarnessPrefs)
		h.tasks, _ = deps.Sessions.(SessionTaskQueue)
		h.editor, _ = deps.Sessions.(sessionEditorLauncher)
	}
	if deps.Conversations != nil {
		h.msgSender, _ = deps.Conversations.(sessionMessageSender)
		h.cmdsRead, _ = deps.Conversations.(sessionCommandsReader)
	}
	return h
}
