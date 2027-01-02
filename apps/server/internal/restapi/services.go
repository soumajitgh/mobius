package restapi

import (
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/config"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider"
	harnesshttp "github.com/soumajitgh/mobius/apps/server/internal/modules/harness/httpapi"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/identity"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/monitoring"
	projecthttp "github.com/soumajitgh/mobius/apps/server/internal/modules/project/httpapi"
	sessionhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/session/httpapi"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/system"
	systemhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/system/httpapi"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/event"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/sandbox"
	"go.uber.org/zap"
)

// Monitor is the part of monitoring.Collector that the monitoring and session
// metrics endpoints use.
type Monitor interface {
	Latest() monitoring.Snapshot
	Query(r monitoring.Range, after int64) monitoring.Series
	Session(id string, span time.Duration, after int64) monitoring.SessionSeries
	Touch()
}

// SystemStream is the live system event WebSocket handler.
type SystemStream = systemhttp.SystemStream

// NewSystemStream creates a SystemStream backed by journal.
func NewSystemStream(journal *event.Journal) *SystemStream {
	return systemhttp.NewSystemStream(journal)
}

// Services are what the router needs to serve the API. Config, Logger, System,
// Journal and SystemStream are required. Any other service can be nil, and the API
// then leaves out or limits what depends on it. Without Identity, no route that
// needs an account exists.
type Services struct {
	Config config.Config
	Logger *zap.SugaredLogger

	System       *system.Service
	Journal      *event.Journal
	SystemStream *SystemStream

	Identity      *identity.Service
	LLM           *llm.Service
	Git           *gitprovider.Service
	Projects      projecthttp.ProjectManager
	Sessions      projecthttp.ProjectSessions
	Conversations sessionhttp.SessionConversation
	SandboxImages sandbox.Catalog
	Harnesses     harnesshttp.HarnessManager
	Monitor       Monitor
}
