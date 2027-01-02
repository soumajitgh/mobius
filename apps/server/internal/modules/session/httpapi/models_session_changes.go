package httpapi

import (
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

type SessionPullRequest struct {
	Base     *string    `json:"base,omitempty" doc:"Target base branch of the pull request."`
	Number   int        `json:"number"`
	State    string     `json:"state" doc:"Provider state, such as open, closed, merged or draft."`
	SyncedAt *time.Time `json:"synced_at" required:"false" nullable:"true" doc:"When pull request metadata was last synced from the provider."`
	Title    string     `json:"title"`
	Url      string     `json:"url"`
}

type SessionChangeLine struct {
	NewLine   *int                `json:"new_line" required:"false" nullable:"true"`
	NoNewline *bool               `json:"no_newline,omitempty"`
	OldLine   *int                `json:"old_line" required:"false" nullable:"true"`
	Op        SessionChangeLineOp `json:"op"`
	Text      string              `json:"text"`
}

type SessionChangeLineOp string

const (
	Context SessionChangeLineOp = "context"
	Add     SessionChangeLineOp = "add"
	Remove  SessionChangeLineOp = "remove"
)

var sessionChangeLineOpValues = []SessionChangeLineOp{Context, Add, Remove}

// Valid reports whether the value is a known SessionChangeLineOp.
func (v SessionChangeLineOp) Valid() bool { return slices.Contains(sessionChangeLineOpValues, v) }

func (SessionChangeLineOp) Schema(huma.Registry) *huma.Schema {
	return httpkit.EnumSchema(sessionChangeLineOpValues)
}

type SessionChangeHunk struct {
	Header  string              `json:"header"`
	Lines   []SessionChangeLine `json:"lines"`
	Section *string             `json:"section,omitempty"`
}

type SessionChangeFile struct {
	Additions    int                     `json:"additions"`
	Binary       bool                    `json:"binary"`
	Deletions    int                     `json:"deletions"`
	Dir          string                  `json:"dir"`
	Fingerprint  string                  `json:"fingerprint"`
	HiddenReason *string                 `json:"hidden_reason,omitempty"`
	Hunks        *[]SessionChangeHunk    `json:"hunks,omitempty"`
	ModeChange   string                  `json:"mode_change"`
	Name         string                  `json:"name"`
	OldPath      *string                 `json:"old_path,omitempty"`
	Path         string                  `json:"path"`
	Status       SessionChangeFileStatus `json:"status"`
	Truncated    bool                    `json:"truncated"`
}

type SessionChangeFileStatus string

const (
	SessionChangeFileStatusAdded    SessionChangeFileStatus = "added"
	SessionChangeFileStatusModified SessionChangeFileStatus = "modified"
	SessionChangeFileStatusDeleted  SessionChangeFileStatus = "deleted"
	SessionChangeFileStatusRenamed  SessionChangeFileStatus = "renamed"
	SessionChangeFileStatusCopied   SessionChangeFileStatus = "copied"
)

var sessionChangeFileStatusValues = []SessionChangeFileStatus{SessionChangeFileStatusAdded, SessionChangeFileStatusModified, SessionChangeFileStatusDeleted, SessionChangeFileStatusRenamed, SessionChangeFileStatusCopied}

// Valid reports whether the value is a known SessionChangeFileStatus.
func (v SessionChangeFileStatus) Valid() bool {
	return slices.Contains(sessionChangeFileStatusValues, v)
}

func (SessionChangeFileStatus) Schema(huma.Registry) *huma.Schema {
	return httpkit.EnumSchema(sessionChangeFileStatusValues)
}

type SessionChanges struct {
	Additions int                 `json:"additions"`
	Base      string              `json:"base"`
	Deletions int                 `json:"deletions"`
	FileCount int                 `json:"file_count"`
	Files     []SessionChangeFile `json:"files"`
	Truncated bool                `json:"truncated"`
}

type SessionGitCommit struct {
	Base         bool   `json:"base"`
	Hash         string `json:"hash"`
	RelativeTime string `json:"relative_time"`
	Subject      string `json:"subject"`
}

type SessionPullRequestView struct {
	Base           string              `json:"base"`
	Branch         string              `json:"branch"`
	Busy           bool                `json:"busy"`
	Commits        []SessionGitCommit  `json:"commits"`
	GitConnected   bool                `json:"git_connected"`
	HasUncommitted bool                `json:"has_uncommitted"`
	PullRequest    *SessionPullRequest `json:"pull_request"`
}

func (SessionPullRequestView) TransformSchema(_ huma.Registry, s *huma.Schema) *huma.Schema {
	return httpkit.NullableRef(s, "pull_request")
}

type SessionPRDraft struct {
	Additions      int                `json:"additions"`
	Base           string             `json:"base"`
	Body           string             `json:"body"`
	Branch         string             `json:"branch"`
	CommitMessage  string             `json:"commit_message"`
	Commits        []SessionGitCommit `json:"commits"`
	Deletions      int                `json:"deletions"`
	Files          int                `json:"files"`
	Generated      bool               `json:"generated"`
	HasUncommitted bool               `json:"has_uncommitted"`
	Title          string             `json:"title"`
}

type SubmitPullRequestInput struct {
	Base          *string `json:"base,omitempty" maxLength:"255" example:"main"`
	Body          *string `json:"body,omitempty" maxLength:"16384" example:"Redirects to the dashboard after sign-in."`
	CommitMessage *string `json:"commit_message,omitempty" maxLength:"500" example:"fix: redirect after sign-in"`
	Draft         *bool   `json:"draft,omitempty" example:"true"`
	Title         string  `json:"title" minLength:"1" maxLength:"200" example:"Fix the login page"`
}

type SessionPullRequestSync struct {
	PullRequest *SessionPullRequest `json:"pull_request"`
}

func (SessionPullRequestSync) TransformSchema(_ huma.Registry, s *huma.Schema) *huma.Schema {
	return httpkit.NullableRef(s, "pull_request")
}

type PushBranchInput struct {
	CommitMessage *string `json:"commit_message,omitempty" maxLength:"500" example:"fix: redirect after sign-in"`
}
