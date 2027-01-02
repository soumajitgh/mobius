package httpapi

import (
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
)

type SessionPath struct {
	SessionID string `path:"sessionId" pattern:"^[0-9a-z]{12}$" doc:"12-character session ID."`
}

type AttachmentPath struct {
	SessionID    string `path:"sessionId" pattern:"^[0-9a-z]{12}$" doc:"12-character session ID."`
	AttachmentID string `path:"attachmentId" pattern:"^[0-9a-z]{12}$" doc:"12-character attachment ID."`
}

type PermissionPath struct {
	SessionID string `path:"sessionId" pattern:"^[0-9a-z]{12}$" doc:"12-character session ID."`
	ItemID    string `path:"permissionId" minLength:"1" maxLength:"200" doc:"Item ID of the pending permission request event."`
}

type SessionLifecycle string

const (
	SessionLifecycleStarting SessionLifecycle = "starting"
	SessionLifecycleWorking  SessionLifecycle = "working"
	SessionLifecycleLive     SessionLifecycle = "live"
	SessionLifecycleIdle     SessionLifecycle = "idle"
	SessionLifecycleFailed   SessionLifecycle = "failed"
)

var sessionLifecycleValues = []SessionLifecycle{SessionLifecycleStarting, SessionLifecycleWorking, SessionLifecycleLive, SessionLifecycleIdle, SessionLifecycleFailed}

// Valid reports whether the value is a known SessionLifecycle.
func (v SessionLifecycle) Valid() bool { return slices.Contains(sessionLifecycleValues, v) }

func (SessionLifecycle) Schema(r huma.Registry) *huma.Schema {
	s := httpkit.EnumSchema(sessionLifecycleValues)
	s.Description = "Authoritative session lifecycle state: starting while provisioning, working while an agent " +
		"turn runs, live when the harness is warm and ready, idle when ready with a stopped " +
		"container, failed when the last start failed."
	return httpkit.NamedSchema(r, "SessionLifecycle", s)
}

type SessionApproval string

const (
	SessionApprovalAuto SessionApproval = "auto"
	SessionApprovalAsk  SessionApproval = "ask"
)

var sessionApprovalValues = []SessionApproval{SessionApprovalAuto, SessionApprovalAsk}

// Valid reports whether the value is a known SessionApproval.
func (v SessionApproval) Valid() bool { return slices.Contains(sessionApprovalValues, v) }

func (SessionApproval) Schema(r huma.Registry) *huma.Schema {
	s := httpkit.EnumSchema(sessionApprovalValues)
	s.Description = "auto runs allowed tools without asking; ask requests user confirmation before shell commands " +
		"and edits."
	return httpkit.NamedSchema(r, "SessionApproval", s)
}

type Session struct {
	GitConnectionID    *string                    `json:"git_connection_id" doc:"Pinned Git connection, or null for anonymous access."`
	RepositoryURL      string                     `json:"repository_url" doc:"Repository URL at session creation."`
	Approval           SessionApproval            `json:"approval"`
	Branch             string                     `json:"branch" doc:"Git branch name dedicated to this session."`
	BrowserRunning     bool                       `json:"browser_running" doc:"True while the session's web browser runs. Watch it live on the WebSocket at /api/v1/sessions/{sessionId}/browser/stream; a transient browser_changed event reports each change."`
	CreatedAt          time.Time                  `json:"created_at"`
	Harness            httpkit.SessionHarness     `json:"harness"`
	HarnessVersion     string                     `json:"harness_version" doc:"Harness build that last started, such as \"OpenCode 2.4.5\"; empty if none has."`
	Id                 string                     `json:"id" doc:"12-character session ID."`
	LastError          string                     `json:"last_error" doc:"Why the latest start failed; empty otherwise."`
	Lifecycle          SessionLifecycle           `json:"lifecycle"`
	ProfileId          *string                    `json:"profile_id" doc:"Selected model ID, or null after removal. Choose another model before sending a message."`
	ProjectId          string                     `json:"project_id"`
	ProjectName        *string                    `json:"project_name,omitempty" doc:"Name of the project this session belongs to, when available."`
	PromptCapabilities *SessionPromptCapabilities `json:"prompt_capabilities,omitempty"`
	PullRequest        *SessionPullRequest        `json:"pull_request" doc:"Pull request opened from the session's branch, if any."`
	Starred            bool                       `json:"starred" doc:"True when the session is pinned under its project."`
	StartedAt          *time.Time                 `json:"started_at" doc:"When the harness last started; null if it never has."`
	Title              string                     `json:"title" doc:"Session title; empty until the session is named."`
	UpdatedAt          time.Time                  `json:"updated_at"`
}

func (Session) TransformSchema(_ huma.Registry, s *huma.Schema) *huma.Schema {
	return httpkit.NullableRef(s, "pull_request")
}

type SessionLifecycleCounts struct {
	All      int `json:"all" minimum:"0"`
	Failed   int `json:"failed" minimum:"0"`
	Idle     int `json:"idle" minimum:"0"`
	Running  int `json:"running" minimum:"0"`
	Starting int `json:"starting" minimum:"0"`
}

type SessionList struct {
	Counts     *SessionLifecycleCounts `json:"counts,omitempty" doc:"Per-lifecycle session counts matching project_id and query before applying filter."`
	NextCursor *string                 `json:"next_cursor" doc:"Cursor for the next page; null on the last page."`
	Sessions   []Session               `json:"items"`
	Total      *int                    `json:"total,omitempty" minimum:"0" doc:"Total number of sessions matching the current query and filter."`
}

type CreateSessionInput struct {
	Approval  *SessionApproval        `json:"approval,omitempty"`
	Harness   *httpkit.SessionHarness `json:"harness,omitempty" doc:"Optional harness; defaults to the account's default harness. It cannot change later."`
	ProfileId *string                 `json:"profile_id,omitempty" maxLength:"128" example:"my-model" doc:"Optional LLM profile ID; defaults to the account default or first profile the harness can run."`
	ProjectId string                  `json:"project_id" pattern:"^[0-9a-z]{12}$" example:"k3v9x1m7q2ab"`
}

type UpdateSessionInput struct {
	Approval  *SessionApproval `json:"approval,omitempty"`
	ProfileId *string          `json:"profile_id,omitempty" minLength:"1" maxLength:"128" example:"my-model"`
	Starred   *bool            `json:"starred,omitempty" example:"true"`
	Title     *string          `json:"title,omitempty" minLength:"1" maxLength:"80" example:"Fix the login page"`
}

type SessionPromptCapabilities struct {
	Audio           bool `json:"audio"`
	EmbeddedContext bool `json:"embedded_context"`
	Image           bool `json:"image"`
}

type SessionMetrics struct {
	Cpu           httpkit.MonitoringSeriesColumn `json:"cpu"`
	CpuLimit      float32                        `json:"cpu_limit"`
	GapMs         int64                          `json:"gap_ms"`
	Mem           httpkit.MonitoringSeriesColumn `json:"mem"`
	MemLimitBytes int64                          `json:"mem_limit_bytes"`
	NowMs         int64                          `json:"now_ms"`
	PollMs        int64                          `json:"poll_ms"`
	SpanMs        int64                          `json:"span_ms"`
	Timestamps    []int64                        `json:"timestamps"`
}

type SessionEditorLaunch struct {
	Url string `json:"url"`
}
