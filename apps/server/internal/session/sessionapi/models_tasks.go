package sessionapi

import (
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/soumajitgh/mobius/apps/server/internal/harness/harnessapi"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/rest"
)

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
	s := rest.EnumSchema(taskModeValues)
	return rest.NamedSchema(r, "TaskMode", s)
}

type TaskBoard struct {
	Capacity int         `json:"capacity" doc:"Parallelism ceiling for this account based on host size, sandbox limits and queue setting."`
	Hold     string      `json:"hold" doc:"Why dispatch is waiting, or empty when capacity is available."`
	Mode     TaskMode    `json:"mode"`
	Tasks    []AgentTask `json:"tasks"`
}

type AgentTask struct {
	CreatedAt    time.Time                 `json:"created_at"`
	Detail       string                    `json:"detail"`
	Harness      harnessapi.SessionHarness `json:"harness"`
	Id           string                    `json:"id"`
	ProjectName  string                    `json:"project_name"`
	Prompt       string                    `json:"prompt"`
	SessionId    string                    `json:"session_id"`
	SessionTitle string                    `json:"session_title"`
	Status       AgentTaskStatus           `json:"status"`
	UpdatedAt    time.Time                 `json:"updated_at"`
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
	return rest.EnumSchema(agentTaskStatusValues)
}
