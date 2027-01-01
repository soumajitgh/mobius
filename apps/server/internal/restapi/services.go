package restapi

import (
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/monitoring"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/sandbox"
)

// Monitor is the part of metrics.Collector that the monitoring and session
// metrics endpoints use.
type Monitor interface {
	Latest() metrics.Snapshot
	Query(r metrics.Range, after int64) metrics.Series
	Session(id string, span time.Duration, after int64) metrics.SessionSeries
	Touch()
}

// Projects groups the optional project, session, sandbox image, and harness
// services mounted by the HTTP router.
type Projects struct {
	Manager       ProjectManager
	Sessions      ProjectSessions
	Conversations SessionConversation
	Images        sandbox.Catalog
	Harnesses     HarnessManager
}
