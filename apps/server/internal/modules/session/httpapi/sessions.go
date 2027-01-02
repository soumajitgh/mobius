package httpapi

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/identity"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/monitoring"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/project"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	"go.uber.org/zap"
)

// ProjectReader looks up projects for session listing and creation.
type ProjectReader interface {
	Get(context.Context, string) (*project.Project, error)
	List(context.Context) ([]project.Project, error)
}

// SessionStore is the core session CRUD interface served by the sessions API.
type SessionStore interface {
	Create(context.Context, session.CreateRequest) (*session.Session, error)
	Get(context.Context, string) (*session.Session, error)
	List(ctx context.Context, projectID string) ([]session.Session, error)
	Delete(ctx context.Context, id string) error
}

// Monitor reads session sandbox metrics.
type Monitor interface {
	Session(id string, span time.Duration, after int64) monitoring.SessionSeries
	Touch()
}

const (
	sessionsPath      = "/api/v1/sessions"
	maxMessageBytes   = 16 << 10
	maxEventTextBytes = 64 << 10
)

// SessionConversation is the transcript and live-turn surface of session.Manager.
type SessionConversation interface {
	Transcript(ctx context.Context, id string) (session.Transcript, error)
	Subscribe(ctx context.Context, id string, after int64) (<-chan session.Event, error)
	Send(ctx context.Context, id, text string) error

	ReplyPermission(ctx context.Context, id, item, option string) error
}

// SessionTaskQueue is the follow-up task queue surface of session.Manager.
type SessionTaskQueue interface {
	GetTask(ctx context.Context, owner uuid.UUID, id string) (session.Task, error)
	TaskPage(ctx context.Context, owner uuid.UUID, sessionID, status string, before int64, limit int) ([]session.Task, int64, error)
	QueueStatus(ctx context.Context, owner uuid.UUID) (session.TaskBoard, error)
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
	Projects      ProjectReader
	Sessions      SessionStore
	Conversations SessionConversation
	LLM           *llm.Service
	Git           *gitprovider.Service
	Monitor       Monitor
	Identity      *identity.Service
	EditorLaunch  func(sessionID string, ownerID uuid.UUID) string
	OriginAllowed func(*http.Request) bool
	Stopping      context.Context
	Logger        *zap.SugaredLogger
}

type sessionHandlers struct {
	SessionDependencies
	activity sessionActivity
	turns    turnTracker
	browser  sessionBrowser
	starter  sessionStarter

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
