package httpapi

import (
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

type SessionCommand struct {
	Description *string `json:"description,omitempty"`
	InputHint   *string `json:"input_hint,omitempty" doc:"Optional argument hint advertised by the ACP harness."`
	Name        string  `json:"name" doc:"Command name without leading slash, such as compact or review."`
}

type SessionCommandList struct {
	Commands []SessionCommand `json:"items"`
}

type SessionWorkspaceFile struct {
	GitStatus  *SessionWorkspaceFileGitStatus `json:"git_status,omitempty"`
	ModifiedAt *time.Time                     `json:"modified_at,omitempty"`
	Path       string                         `json:"path"`
	RecentRank *int                           `json:"recent_rank,omitempty" doc:"1-based recency rank from recent commits when present."`
	Size       *int64                         `json:"size,omitempty"`
}

type SessionWorkspaceFileGitStatus string

const (
	SessionWorkspaceFileGitStatusModified  SessionWorkspaceFileGitStatus = "modified"
	SessionWorkspaceFileGitStatusAdded     SessionWorkspaceFileGitStatus = "added"
	SessionWorkspaceFileGitStatusUntracked SessionWorkspaceFileGitStatus = "untracked"
	SessionWorkspaceFileGitStatusRenamed   SessionWorkspaceFileGitStatus = "renamed"
	SessionWorkspaceFileGitStatusDeleted   SessionWorkspaceFileGitStatus = "deleted"
)

var sessionWorkspaceFileGitStatusValues = []SessionWorkspaceFileGitStatus{SessionWorkspaceFileGitStatusModified, SessionWorkspaceFileGitStatusAdded, SessionWorkspaceFileGitStatusUntracked, SessionWorkspaceFileGitStatusRenamed, SessionWorkspaceFileGitStatusDeleted}

// Valid reports whether the value is a known SessionWorkspaceFileGitStatus.
func (v SessionWorkspaceFileGitStatus) Valid() bool {
	return slices.Contains(sessionWorkspaceFileGitStatusValues, v)
}

func (SessionWorkspaceFileGitStatus) Schema(huma.Registry) *huma.Schema {
	return httpkit.EnumSchema(sessionWorkspaceFileGitStatusValues)
}

type SessionFileList struct {
	Files     []SessionWorkspaceFile `json:"items"`
	Truncated bool                   `json:"truncated"`
}

type SessionFileReference struct {
	Kind SessionFileReferenceKind `json:"kind" example:"file"`
	Path string                   `json:"path" minLength:"1" maxLength:"1024" example:"README.md"`
}

type SessionFileReferenceKind string

const (
	File      SessionFileReferenceKind = "file"
	Directory SessionFileReferenceKind = "directory"
)

var sessionFileReferenceKindValues = []SessionFileReferenceKind{File, Directory}

// Valid reports whether the value is a known SessionFileReferenceKind.
func (v SessionFileReferenceKind) Valid() bool {
	return slices.Contains(sessionFileReferenceKindValues, v)
}

func (SessionFileReferenceKind) Schema(huma.Registry) *huma.Schema {
	return httpkit.EnumSchema(sessionFileReferenceKindValues)
}

type SessionAttachment struct {
	CreatedAt *time.Time `json:"created_at,omitempty"`
	Height    int        `json:"height"`
	Id        string     `json:"id"`
	MimeType  string     `json:"mime_type"`
	Name      string     `json:"name"`
	Size      int64      `json:"size"`
	Url       string     `json:"url"`
	Width     int        `json:"width"`
}

type SessionProfileRef struct {
	Id    string  `json:"id"`
	Model *string `json:"model,omitempty"`
	Name  *string `json:"name,omitempty"`
}

type SessionPermissionOption struct {
	Allows bool   `json:"allows"`
	Id     string `json:"id"`
	Kind   string `json:"kind" doc:"ACP permission option kind, such as allow_once, allow_always, reject_once, reject_always."`
	Name   string `json:"name"`
}

type SessionPermission struct {
	Cancelled *bool                     `json:"cancelled,omitempty"`
	Options   []SessionPermissionOption `json:"options"`
	Selected  *string                   `json:"selected,omitempty"`
}

type SessionToolContent struct {
	NewText   *string                `json:"new_text,omitempty"`
	OldText   *string                `json:"old_text,omitempty"`
	Path      *string                `json:"path,omitempty"`
	Text      *string                `json:"text,omitempty"`
	Truncated *bool                  `json:"truncated,omitempty"`
	Type      SessionToolContentType `json:"type"`
}

type SessionToolContentType string

const (
	Text     SessionToolContentType = "text"
	Diff     SessionToolContentType = "diff"
	Terminal SessionToolContentType = "terminal"
)

var sessionToolContentTypeValues = []SessionToolContentType{Text, Diff, Terminal}

// Valid reports whether the value is a known SessionToolContentType.
func (v SessionToolContentType) Valid() bool { return slices.Contains(sessionToolContentTypeValues, v) }

func (SessionToolContentType) Schema(huma.Registry) *huma.Schema {
	return httpkit.EnumSchema(sessionToolContentTypeValues)
}

type SessionToolCall struct {
	Content   *[]SessionToolContent `json:"content,omitempty"`
	Kind      *string               `json:"kind,omitempty"`
	Locations *[]string             `json:"locations,omitempty"`
	Status    *string               `json:"status,omitempty"`
	Title     *string               `json:"title,omitempty"`
}

type SessionPlanEntry struct {
	Content  string  `json:"content"`
	Priority *string `json:"priority,omitempty"`
	Status   *string `json:"status,omitempty"`
}

type SessionBrowserStatus struct {
	_ struct{} `doc:"Whether the session's browser runs, on a transient browser_changed event."`

	Running bool `json:"running"`
}

type SessionEvent struct {
	Browser    *SessionBrowserStatus   `json:"browser,omitempty"`
	Commands   *[]SessionCommand       `json:"commands,omitempty"`
	Delta      *bool                   `json:"delta,omitempty"`
	Images     *[]SessionAttachment    `json:"images,omitempty"`
	ItemId     *string                 `json:"item_id,omitempty"`
	Permission *SessionPermission      `json:"permission,omitempty"`
	Plan       *[]SessionPlanEntry     `json:"plan,omitempty"`
	Profile    *SessionProfileRef      `json:"profile,omitempty"`
	References *[]SessionFileReference `json:"references,omitempty"`
	Seq        int64                   `json:"sequence" minimum:"0" doc:"Monotonically increasing sequence number for persisted events; 0 for ephemeral deltas and transients."`
	StopReason *string                 `json:"stop_reason,omitempty"`
	Text       *string                 `json:"text,omitempty"`
	Time       time.Time               `json:"time"`
	Tool       *SessionToolCall        `json:"tool,omitempty"`
	Transient  *bool                   `json:"transient,omitempty"`
	Truncated  *bool                   `json:"truncated,omitempty"`
	Type       string                  `json:"type" doc:"Event type such as user_message, agent_message, agent_thought, tool_call, plan, turn_started, turn_ended, error, profile_changed, approval_changed, permission_requested, permission_resolved, title_changed, commands_updated, browser_changed."`
}

type SessionEventPage struct {
	Events    []SessionEvent   `json:"events"`
	HasMore   bool             `json:"has_more"`
	LatestSeq int64            `json:"latest_sequence" minimum:"0"`
	Lifecycle SessionLifecycle `json:"lifecycle"`
}

type SendMessageInput struct {
	AttachmentIds *[]string               `json:"attachment_ids,omitempty" maxItems:"4" pattern:"^[0-9a-z]{12}$"`
	References    *[]SessionFileReference `json:"references,omitempty" maxItems:"20"`
	Text          *string                 `json:"text,omitempty" maxLength:"16384" example:"Explain how the tests are organized."`
}

type ReplyPermissionInput struct {
	OptionId string `json:"option_id" minLength:"1" maxLength:"200" example:"allow_once"`
}
