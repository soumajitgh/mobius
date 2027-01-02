package httpkit

import (
	"math"
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

// SessionHarness names one coding agent harness exposed by the API.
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
	s := EnumSchema(sessionHarnessValues)
	s.Description = "Harness a session runs. A session keeps the harness it was created with. codex runs only on " +
		"OpenAI API key profiles without a temperature or output limit, and only with the auto " +
		"approval policy. claude runs only on Anthropic API key and Claude subscription profiles " +
		"without a temperature or output limit, and supports both auto and ask approval policies. " +
		"antigravity runs only on Antigravity subscription profiles, and on Gemini API key profiles " +
		"for the models Antigravity offers, without a temperature or output limit, and supports both " +
		"approval policies."
	return NamedSchema(r, "SessionHarness", s)
}

// TaskMode configures queued task dispatch parallelism.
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
	s := EnumSchema(taskModeValues)
	return NamedSchema(r, "TaskMode", s)
}

// SystemStatus describes server readiness, version, and uptime.
type SystemStatus struct {
	Ready         bool               `json:"ready"`
	StartedAt     time.Time          `json:"started_at" doc:"UTC RFC 3339 process start time."`
	Status        SystemStatusStatus `json:"status" doc:"ok when ready, unavailable during initialization or shutdown."`
	UptimeSeconds int64              `json:"uptime_seconds" minimum:"0"`
	Version       string             `json:"version"`
}

// SystemStatusStatus is the readiness enum of SystemStatus.
type SystemStatusStatus string

const (
	SystemStatusStatusOk          SystemStatusStatus = "ok"
	SystemStatusStatusUnavailable SystemStatusStatus = "unavailable"
)

var systemStatusStatusValues = []SystemStatusStatus{SystemStatusStatusOk, SystemStatusStatusUnavailable}

// Valid reports whether the value is a known SystemStatusStatus.
func (v SystemStatusStatus) Valid() bool { return slices.Contains(systemStatusStatusValues, v) }

func (SystemStatusStatus) Schema(huma.Registry) *huma.Schema {
	return EnumSchema(systemStatusStatusValues)
}

// MetricsWindow selects retained samples at millisecond precision.
type MetricsWindow struct {
	From string `query:"from" format:"date-time" doc:"Inclusive RFC 3339 start."`
	To   string `query:"to" format:"date-time" doc:"Exclusive RFC 3339 end."`
}

// Bounds parses the optional from/to timestamps into Unix milliseconds.
func (w MetricsWindow) Bounds() (int64, int64, error) {
	var from, to int64
	for _, v := range []struct {
		name, raw string
		dest      *int64
	}{{"from", w.From, &from}, {"to", w.To, &to}} {
		if v.raw == "" {
			continue
		}
		t, err := time.Parse(time.RFC3339Nano, v.raw)
		if err != nil || t.UnixMilli() < 0 {
			return 0, 0, Invalid(FieldErrors{v.name: "invalid"})
		}
		*v.dest = t.UnixMilli()
	}
	if w.To != "" && to <= from {
		return 0, 0, Invalid(FieldErrors{"to": "invalid"})
	}
	return from, to, nil
}

// MonitoringSeriesColumn holds one value per timestamp, null where no sample exists.
type MonitoringSeriesColumn []*float32

func (MonitoringSeriesColumn) Schema(r huma.Registry) *huma.Schema {
	return NamedSchema(r, "MonitoringSeriesColumn", &huma.Schema{
		Type:  huma.TypeArray,
		Items: &huma.Schema{Type: huma.TypeNumber, Nullable: true},
	})
}

// ToSeriesColumn converts float64 series values into rounded float32 pointers.
func ToSeriesColumn(values []*float64) MonitoringSeriesColumn {
	out := make(MonitoringSeriesColumn, len(values))
	for i, v := range values {
		if v == nil || math.IsNaN(*v) || math.IsInf(*v, 0) {
			continue
		}
		rounded := Round2(*v)
		out[i] = &rounded
	}
	return out
}

// Round2 rounds v to two decimal places, returning 0 for NaN or Inf.
func Round2(v float64) float32 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return float32(math.Round(v*100) / 100)
}
