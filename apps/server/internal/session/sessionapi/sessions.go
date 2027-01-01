package sessionapi

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/gitprovider"
	"github.com/soumajitgh/mobius/apps/server/internal/harness/harnessapi"
	"github.com/soumajitgh/mobius/apps/server/internal/identity"
	"github.com/soumajitgh/mobius/apps/server/internal/llm"
	metrics "github.com/soumajitgh/mobius/apps/server/internal/monitoring"
	"github.com/soumajitgh/mobius/apps/server/internal/project"
	"github.com/soumajitgh/mobius/apps/server/internal/session"
	"go.uber.org/zap"
)

const (
	sessionsPath      = "/api/v1/sessions"
	maxMessageBytes   = 16 << 10
	maxEventTextBytes = 64 << 10
)

// SessionManager creates, reads and deletes sessions.
type SessionManager interface {
	Create(context.Context, session.CreateRequest) (*session.Session, error)
	Get(context.Context, string) (*session.Session, error)
	List(ctx context.Context, projectID string) ([]session.Session, error)
	Delete(ctx context.Context, id string) error
}

// ProjectReader looks up the projects that sessions belong to.
type ProjectReader interface {
	Get(context.Context, string) (*project.Project, error)
	List(context.Context) ([]project.Project, error)
}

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
	Projects      ProjectReader
	Sessions      SessionManager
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
	harness     harnessapi.SessionHarnessPrefs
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
		h.harness, _ = deps.Sessions.(harnessapi.SessionHarnessPrefs)
		h.tasks, _ = deps.Sessions.(SessionTaskQueue)
		h.editor, _ = deps.Sessions.(sessionEditorLauncher)
	}
	if deps.Conversations != nil {
		h.msgSender, _ = deps.Conversations.(sessionMessageSender)
		h.cmdsRead, _ = deps.Conversations.(sessionCommandsReader)
	}
	return h
}

// The path types hold path parameters. Huma only reads embedded structs whose
// type is exported.
type SessionPath struct {
	SessionID string `path:"sessionId" pattern:"^[0-9a-z]{12}$" doc:"12-character session ID."`
}

type AttachmentPath struct {
	SessionID    string `path:"sessionId" pattern:"^[0-9a-z]{12}$" doc:"12-character session ID."`
	AttachmentID string `path:"attachmentId" pattern:"^[0-9a-z]{12}$" doc:"12-character attachment ID."`
}

type PermissionPath struct {
	SessionID string `path:"sessionId" pattern:"^[0-9a-z]{12}$" doc:"12-character session ID."`
	ItemID    string `path:"itemId" minLength:"1" maxLength:"200" doc:"Item ID of the pending permission request event."`
}

type TaskPath struct {
	TaskID string `path:"taskId" pattern:"^[0-9a-z]{12}$" doc:"12-character task ID."`
}
