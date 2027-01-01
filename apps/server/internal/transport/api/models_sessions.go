package api

import (
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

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
	s := enumSchema(sessionLifecycleValues)
	s.Description = "Authoritative session lifecycle state: starting while provisioning, working while an agent " +
		"turn runs, live when the harness is warm and ready, idle when ready with a stopped " +
		"container, failed when the last start failed."
	return namedSchema(r, "SessionLifecycle", s)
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
	s := enumSchema(sessionApprovalValues)
	s.Description = "auto runs allowed tools without asking; ask requests user confirmation before shell commands " +
		"and edits."
	return namedSchema(r, "SessionApproval", s)
}

type SessionHarness string

const (
	Opencode    SessionHarness = "opencode"
	Codex       SessionHarness = "codex"
	Claude      SessionHarness = "claude"
	Antigravity SessionHarness = "antigravity"
)

var sessionHarnessValues = []SessionHarness{Opencode, Codex, Claude, Antigravity}

// Valid reports whether the value is a known SessionHarness.
func (v SessionHarness) Valid() bool { return slices.Contains(sessionHarnessValues, v) }

func (SessionHarness) Schema(r huma.Registry) *huma.Schema {
	s := enumSchema(sessionHarnessValues)
	s.Description = "Harness a session runs. A session keeps the harness it was created with. codex runs only on " +
		"OpenAI API key profiles without a temperature or output limit, and only with the auto " +
		"approval policy. claude runs only on Anthropic API key and Claude subscription profiles " +
		"without a temperature or output limit, and supports both auto and ask approval policies. " +
		"antigravity runs only on Antigravity subscription profiles, and on Gemini API key profiles " +
		"for the models Antigravity offers, without a temperature or output limit, and supports both " +
		"approval policies."
	return namedSchema(r, "SessionHarness", s)
}

type Session struct {
	Approval           SessionApproval            `json:"approval"`
	Branch             string                     `json:"branch" doc:"Git branch name dedicated to this session."`
	BrowserRunning     bool                       `json:"browser_running" doc:"True while the session's web browser runs. Watch it live on the WebSocket at /api/v1/sessions/{sessionId}/browser/stream; a transient browser_changed event reports each change."`
	CreatedAt          time.Time                  `json:"created_at"`
	Harness            SessionHarness             `json:"harness"`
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
	return nullableRef(s, "pull_request")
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
	Sessions   []Session               `json:"sessions"`
	Total      *int                    `json:"total,omitempty" minimum:"0" doc:"Total number of sessions matching the current query and filter."`
}

type CreateSessionInput struct {
	Approval  *SessionApproval `json:"approval,omitempty"`
	Harness   *SessionHarness  `json:"harness,omitempty" doc:"Optional harness; defaults to the account's default harness. It cannot change later."`
	ProfileId *string          `json:"profile_id,omitempty" maxLength:"128" example:"my-model" doc:"Optional LLM profile ID; defaults to the account default or first profile the harness can run."`
	ProjectId string           `json:"project_id" pattern:"^[0-9a-z]{12}$" example:"k3v9x1m7q2ab"`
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
	Cpu           MonitoringSeriesColumn `json:"cpu"`
	CpuLimit      float32                `json:"cpu_limit"`
	GapMs         int64                  `json:"gap_ms"`
	Mem           MonitoringSeriesColumn `json:"mem"`
	MemLimitBytes int64                  `json:"mem_limit_bytes"`
	NowMs         int64                  `json:"now_ms"`
	PollMs        int64                  `json:"poll_ms"`
	SpanMs        int64                  `json:"span_ms"`
	Timestamps    []int64                `json:"timestamps"`
}

type TaskInput struct {
	Prompt    string `json:"prompt" minLength:"1" maxLength:"4000" example:"Add a test for the login redirect."`
	RequestId string `json:"request_id" minLength:"8" maxLength:"80" example:"login-redirect-1"`
	SessionId string `json:"session_id" pattern:"^[0-9a-z]{12}$" example:"k3v9x1m7q2ab"`
}

type TaskMode string

const (
	TaskModeAuto   TaskMode = "auto"
	TaskModePaused TaskMode = "paused"
	TaskModeOne    TaskMode = "one"
	TaskModeTwo    TaskMode = "two"
	TaskModeFour   TaskMode = "four"
)

var taskModeValues = []TaskMode{TaskModeAuto, TaskModePaused, TaskModeOne, TaskModeTwo, TaskModeFour}

// Valid reports whether the value is a known TaskMode.
func (v TaskMode) Valid() bool { return slices.Contains(taskModeValues, v) }

func (TaskMode) Schema(r huma.Registry) *huma.Schema {
	s := enumSchema(taskModeValues)
	return namedSchema(r, "TaskMode", s)
}

type TaskBoard struct {
	Capacity int         `json:"capacity" doc:"Parallelism ceiling for this account based on host size, sandbox limits and queue setting."`
	Hold     string      `json:"hold" doc:"Why dispatch is waiting, or empty when capacity is available."`
	Mode     TaskMode    `json:"mode"`
	Tasks    []AgentTask `json:"tasks"`
}

type AgentTask struct {
	CreatedAt    time.Time       `json:"created_at"`
	Detail       string          `json:"detail"`
	Harness      SessionHarness  `json:"harness"`
	Id           string          `json:"id"`
	ProjectName  string          `json:"project_name"`
	Prompt       string          `json:"prompt"`
	SessionId    string          `json:"session_id"`
	SessionTitle string          `json:"session_title"`
	Status       AgentTaskStatus `json:"status"`
	UpdatedAt    time.Time       `json:"updated_at"`
}

type AgentTaskStatus string

const (
	AgentTaskStatusQueued    AgentTaskStatus = "queued"
	AgentTaskStatusRunning   AgentTaskStatus = "running"
	AgentTaskStatusApproval  AgentTaskStatus = "approval"
	AgentTaskStatusDone      AgentTaskStatus = "done"
	AgentTaskStatusFailed    AgentTaskStatus = "failed"
	AgentTaskStatusCancelled AgentTaskStatus = "cancelled"
)

var agentTaskStatusValues = []AgentTaskStatus{AgentTaskStatusQueued, AgentTaskStatusRunning, AgentTaskStatusApproval, AgentTaskStatusDone, AgentTaskStatusFailed, AgentTaskStatusCancelled}

// Valid reports whether the value is a known AgentTaskStatus.
func (v AgentTaskStatus) Valid() bool { return slices.Contains(agentTaskStatusValues, v) }

func (AgentTaskStatus) Schema(huma.Registry) *huma.Schema { return enumSchema(agentTaskStatusValues) }

type SessionEditorLaunch struct {
	Url string `json:"url"`
}
