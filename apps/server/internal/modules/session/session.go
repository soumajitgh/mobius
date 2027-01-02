// Package session manages harness sessions for a Mobius project. Each
// session owns an isolated Git clone on its own branch, a dedicated sandbox
// container, and a harness conversation that runs inside it. Starting a
// session prepares its workspace and container and starts the harness through
// the sandbox runner.
package session

import (
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session/sessionerr"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/nanoid"
)

var (
	ErrNotFound = sessionerr.ErrNotFound
	ErrInvalid  = sessionerr.ErrInvalid
	// ErrBusy reports a session that is starting or running a turn.
	ErrBusy = sessionerr.ErrBusy
	// ErrNotReady reports a session whose harness has not started.
	ErrNotReady        = sessionerr.ErrNotReady
	ErrProfileRequired = sessionerr.ErrProfileRequired
)

type Status string

const (
	Starting Status = "starting"
	Ready    Status = "ready"
	Failed   Status = "failed"
)

type Session struct {
	// Snapshotted at creation so project edits cannot switch this workspace's credentials.
	GitConnectionID string
	RepositoryURL   string
	ID              string
	ProjectID       string
	OwnerID         uuid.UUID
	ProfileID       string
	Title           string
	Status          Status
	// LastError explains why the latest start failed.
	LastError string
	// HarnessKind is the harness the session runs, such as HarnessCodex. It
	// is set when the session is created and never changes.
	HarnessKind string
	// Harness names the harness that last started, such as "OpenCode 2.4.5".
	Harness string
	// HarnessSessionID is the harness's own ID for this session's conversation.
	HarnessSessionID string
	// ContainerID is the Docker container ID backing this session, if created.
	ContainerID string
	// Approval says when the harness asks before acting.
	Approval Approval
	// StartedAt is when the harness last started; zero if it never has.
	StartedAt time.Time
	// StarredAt is when the session was starred (pinned under its project);
	// zero when not starred.
	StarredAt time.Time
	// PR holds the pull request associated with this session's branch, if any.
	PR *PullRequest
	// Commands holds the latest ACP slash commands advertised by the harness.
	Commands []AvailableCommand
	// PromptCapabilities reports the multimodal prompt capabilities the
	// harness advertised during ACP initialization.
	PromptCapabilities PromptCapabilities
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

// AvailableCommand is a slash command advertised by the session's ACP harness.
type AvailableCommand struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	InputHint   string `json:"input_hint,omitempty"`
}

// PromptCapabilities reports which non-text content blocks the harness accepts
// in prompts.
type PromptCapabilities struct {
	Image           bool `json:"image,omitempty"`
	Audio           bool `json:"audio,omitempty"`
	EmbeddedContext bool `json:"embedded_context,omitempty"`
}

// FileReference identifies a workspace file or directory attached to a user
// message.
type FileReference struct {
	Path string `json:"path"`
	Kind string `json:"kind"`
}

// ImageAttachment describes an image stored for a session and optionally
// attached to a user message.
type ImageAttachment struct {
	ID        string    `json:"id"`
	MimeType  string    `json:"mime_type"`
	Filename  string    `json:"filename,omitempty"`
	Name      string    `json:"name,omitempty"`
	Size      int64     `json:"size,omitempty"`
	Width     int       `json:"width,omitempty"`
	Height    int       `json:"height,omitempty"`
	CreatedAt time.Time `json:"created_at,omitempty"`
}

// MessageInput is the payload for sending a user message with optional file
// references and uploaded image attachments.
type MessageInput struct {
	Text          string
	References    []FileReference
	AttachmentIDs []string
}

// PullRequest tracks the pull request opened for a session's branch.
type PullRequest struct {
	Number   int
	URL      string
	State    string
	Title    string
	Base     string
	SyncedAt time.Time
}

// Starred reports whether the session is pinned in the sidebar.
func (s Session) Starred() bool { return !s.StarredAt.IsZero() }

// Approval is a session's approval policy, after OpenHands' confirmation
// policy: when the harness must ask before it acts.
type Approval string

const (
	// ApprovalAuto runs the session's allowed tools without asking.
	ApprovalAuto Approval = "auto"
	// ApprovalAsk asks before shell commands and edits; reads run freely.
	ApprovalAsk Approval = "ask"
)

func (a Approval) valid() bool { return a == ApprovalAuto || a == ApprovalAsk }

type CreateRequest struct {
	ProjectID string
	OwnerID   uuid.UUID
	ProfileID string
	Approval  Approval
	// Harness is the harness kind the session runs; empty means the owner's
	// default harness.
	Harness string
}

func validID(id string) bool { return nanoid.Valid(id) }
