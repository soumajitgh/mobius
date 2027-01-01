package api

import (
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/google/uuid"
)

type Health struct {
	Status HealthStatus `json:"status"`
}

type HealthStatus string

const (
	HealthStatusOk HealthStatus = "ok"
)

var healthStatusValues = []HealthStatus{HealthStatusOk}

// Valid reports whether the value is a known HealthStatus.
func (v HealthStatus) Valid() bool { return slices.Contains(healthStatusValues, v) }

func (HealthStatus) Schema(huma.Registry) *huma.Schema { return enumSchema(healthStatusValues) }

type SystemStatus struct {
	Ready         bool               `json:"ready"`
	StartedAt     time.Time          `json:"started_at" doc:"UTC RFC 3339 process start time."`
	Status        SystemStatusStatus `json:"status" doc:"ok when ready, unavailable during initialization or shutdown."`
	UptimeSeconds int64              `json:"uptime_seconds" minimum:"0"`
	Version       string             `json:"version"`
}

type SystemStatusStatus string

const (
	SystemStatusStatusOk          SystemStatusStatus = "ok"
	SystemStatusStatusUnavailable SystemStatusStatus = "unavailable"
)

var systemStatusStatusValues = []SystemStatusStatus{SystemStatusStatusOk, SystemStatusStatusUnavailable}

// Valid reports whether the value is a known SystemStatusStatus.
func (v SystemStatusStatus) Valid() bool { return slices.Contains(systemStatusStatusValues, v) }

func (SystemStatusStatus) Schema(huma.Registry) *huma.Schema {
	return enumSchema(systemStatusStatusValues)
}

type Problem struct {
	Code   string             `json:"code"`
	Fields *map[string]string `json:"fields,omitempty"`
	Status int                `json:"status"`
	Title  string             `json:"title"`
	Type   string             `json:"type"`
}

type EventPage struct {
	Events         []SystemEvent `json:"events" maxItems:"256"`
	HasMore        bool          `json:"has_more"`
	LatestSequence int64         `json:"latest_sequence" doc:"Zero when the journal is empty."`
	OldestSequence int64         `json:"oldest_sequence" doc:"Zero when the journal is empty."`
	StreamId       string        `json:"stream_id"`
}

type SystemEvent struct {
	_ struct{} `doc:"Skip unknown types and versions. SystemStartedEvent describes system.started version 1."`

	Id        string         `json:"id"`
	Payload   map[string]any `json:"payload"`
	Sequence  int64          `json:"sequence" minimum:"1" maximum:"9007199254740991"`
	StreamId  string         `json:"stream_id"`
	Timestamp time.Time      `json:"timestamp"`
	Type      string         `json:"type"`
	Version   int            `json:"version" minimum:"1"`
}

type SystemStartedEvent struct {
	Id        uuid.UUID            `json:"id" format:"uuid" example:"5fbd9172-bf5f-4fc5-a424-ac74a2993ea3"`
	Payload   SystemStartedPayload `json:"payload"`
	Sequence  int                  `json:"sequence" minimum:"1" maximum:"9007199254740991" example:"1"`
	StreamId  uuid.UUID            `json:"stream_id" format:"uuid" example:"f6048800-520f-4a52-9be8-108910784f58"`
	Timestamp time.Time            `json:"timestamp" pattern:"Z$" example:"2026-11-28T08:00:00Z"`
	Type      string               `json:"type" enum:"system.started"`
	Version   int                  `json:"version" enum:"1"`
}

// SystemStartedPayload is the payload of a system.started version 1 event.
type SystemStartedPayload struct {
	Version string `json:"version" minLength:"1" maxLength:"128" example:"dev"`
}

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
