package restapi

import (
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/config"
	"github.com/soumajitgh/mobius/apps/server/internal/gitprovider"
	"github.com/soumajitgh/mobius/apps/server/internal/identity"
	"github.com/soumajitgh/mobius/apps/server/internal/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/monitoring"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/event"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/sandbox"
	"github.com/soumajitgh/mobius/apps/server/internal/system"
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
	Projects      ProjectManager
	Sessions      ProjectSessions
	Conversations SessionConversation
	SandboxImages sandbox.Catalog
	Harnesses     HarnessManager
	Monitor       Monitor
}
