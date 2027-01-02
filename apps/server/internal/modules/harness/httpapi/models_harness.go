package httpapi

import (
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
)

type HarnessPath struct {
	Kind httpkit.SessionHarness `path:"harnessId" doc:"Harness identifier."`
}

type HarnessStatus struct {
	AutoUpdate bool                   `json:"auto_update"`
	Bundled    bool                   `json:"bundled"`
	CanRevert  bool                   `json:"can_revert"`
	CheckedAt  *time.Time             `json:"checked_at,omitempty"`
	Error      *string                `json:"error,omitempty"`
	Id         httpkit.SessionHarness `json:"id"`
	Latest     *string                `json:"latest,omitempty"`
	Name       string                 `json:"name"`
	Newer      bool                   `json:"newer"`
	Previous   *string                `json:"previous,omitempty"`
	Rejected   *string                `json:"rejected,omitempty"`
	Updating   bool                   `json:"updating"`
	Version    string                 `json:"version"`
}

type HarnessList struct {
	DefaultHarness httpkit.SessionHarness `json:"default_harness"`
	Harnesses      []HarnessStatus        `json:"items"`
}

type UpdateHarnessSettingsInput struct {
	AutoUpdate bool `json:"auto_update" example:"true"`
}
