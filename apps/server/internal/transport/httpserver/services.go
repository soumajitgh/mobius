package httpserver

import (
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/harness/harnessapi"
	metrics "github.com/soumajitgh/mobius/apps/server/internal/monitoring"
	"github.com/soumajitgh/mobius/apps/server/internal/project/projectapi"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/sandbox"
	"github.com/soumajitgh/mobius/apps/server/internal/session/sessionapi"
)

// Monitor is the subset of metrics.Collector used by monitoring and session
// metrics endpoints.
type Monitor interface {
	Latest() metrics.Snapshot
	Query(r metrics.Range, after int64) metrics.Series
	Session(id string, span time.Duration, after int64) metrics.SessionSeries
	Touch()
}

// Projects groups the optional project, session, sandbox image, and harness
// services mounted by the HTTP router.
type Projects struct {
	Manager       projectapi.ProjectManager
	Sessions      projectapi.ProjectSessions
	Conversations sessionapi.SessionConversation
	Images        sandbox.Catalog
	Harnesses     harnessapi.HarnessManager
}
