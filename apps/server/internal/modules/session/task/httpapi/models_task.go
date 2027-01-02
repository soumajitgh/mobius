package httpapi

import (
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

type TaskPath struct {
	TaskID string `path:"taskId" pattern:"^[0-9a-z]{12}$" doc:"12-character task ID."`
}

type TaskInput struct {
	Prompt string `json:"prompt" minLength:"1" maxLength:"4000" example:"Add a test for the login redirect."`

	SessionId string `json:"session_id" pattern:"^[0-9a-z]{12}$" example:"k3v9x1m7q2ab"`
}

type TaskList struct {
	Items      []AgentTask `json:"items"`
	NextCursor *string     `json:"next_cursor"`
}
type TaskBoard struct {
	Capacity int              `json:"capacity" doc:"Parallelism ceiling for this account based on host size, sandbox limits and queue setting."`
	Hold     string           `json:"hold" doc:"Why dispatch is waiting, or empty when capacity is available."`
	Mode     httpkit.TaskMode `json:"mode"`
}

type AgentTask struct {
	CreatedAt    time.Time              `json:"created_at"`
	Detail       string                 `json:"detail"`
	Harness      httpkit.SessionHarness `json:"harness"`
	Id           string                 `json:"id"`
	ProjectName  string                 `json:"project_name"`
	Prompt       string                 `json:"prompt"`
	SessionId    string                 `json:"session_id"`
	SessionTitle string                 `json:"session_title"`
	Status       AgentTaskStatus        `json:"status"`
	UpdatedAt    time.Time              `json:"updated_at"`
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

func (AgentTaskStatus) Schema(huma.Registry) *huma.Schema {
	return httpkit.EnumSchema(agentTaskStatusValues)
}
