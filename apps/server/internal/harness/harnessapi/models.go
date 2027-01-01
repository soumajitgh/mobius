package harnessapi

import (
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/rest"
)

type HarnessStatus struct {
	AutoUpdate bool           `json:"auto_update"`
	Bundled    bool           `json:"bundled"`
	CanRevert  bool           `json:"can_revert"`
	CheckedAt  *time.Time     `json:"checked_at,omitempty"`
	Error      *string        `json:"error,omitempty"`
	Id         SessionHarness `json:"id"`
	Latest     *string        `json:"latest,omitempty"`
	Name       string         `json:"name"`
	Newer      bool           `json:"newer"`
	Previous   *string        `json:"previous,omitempty"`
	Rejected   *string        `json:"rejected,omitempty"`
	Updating   bool           `json:"updating"`
	Version    string         `json:"version"`
}

type HarnessList struct {
	DefaultHarness SessionHarness  `json:"default_harness"`
	Harnesses      []HarnessStatus `json:"harnesses"`
}

type UpdateHarnessSettingsInput struct {
	AutoUpdate bool `json:"auto_update" example:"true"`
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
	s := rest.EnumSchema(sessionHarnessValues)
	s.Description = "Harness a session runs. A session keeps the harness it was created with. codex runs only on " +
		"OpenAI API key profiles without a temperature or output limit, and only with the auto " +
		"approval policy. claude runs only on Anthropic API key and Claude subscription profiles " +
		"without a temperature or output limit, and supports both auto and ask approval policies. " +
		"antigravity runs only on Antigravity subscription profiles, and on Gemini API key profiles " +
		"for the models Antigravity offers, without a temperature or output limit, and supports both " +
		"approval policies."
	return rest.NamedSchema(r, "SessionHarness", s)
}
