package monitoringapi

import (
	"slices"
	"time"

	"github.com/danielgtaylor/huma/v2"
	metrics "github.com/soumajitgh/mobius/apps/server/internal/monitoring"
	"github.com/soumajitgh/mobius/apps/server/internal/system/systemapi"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/rest"
)

// MonitoringRange names one of the time ranges in monitoring.Ranges.
type MonitoringRange string

func (MonitoringRange) Schema(r huma.Registry) *huma.Schema {
	var names []MonitoringRange
	for _, option := range metrics.Ranges {
		names = append(names, MonitoringRange(option.Name))
	}
	s := rest.EnumSchema(names)
	s.Default = metrics.Ranges[0].Name
	return rest.NamedSchema(r, "MonitoringRange", s)
}

type MonitoringRangeOption struct {
	Label  string          `json:"label"`
	Live   bool            `json:"live"`
	Name   MonitoringRange `json:"name"`
	PollMs int64           `json:"poll_ms"`
	SpanMs int64           `json:"span_ms"`
}

type MonitoringHost struct {
	CpuPercent     float32 `json:"cpu_percent"`
	DiskTotalBytes int64   `json:"disk_total_bytes"`
	DiskUsedBytes  int64   `json:"disk_used_bytes"`
	Load1          float32 `json:"load_1"`
	Load15         float32 `json:"load_15"`
	Load5          float32 `json:"load_5"`
	MemCacheBytes  int64   `json:"mem_cache_bytes"`
	MemTotalBytes  int64   `json:"mem_total_bytes"`
	MemUsedBytes   int64   `json:"mem_used_bytes"`
	OtherPercent   float32 `json:"other_percent"`
	Source         string  `json:"source"`
	SwapTotalBytes int64   `json:"swap_total_bytes"`
	SwapUsedBytes  int64   `json:"swap_used_bytes"`
	SystemPercent  float32 `json:"system_percent"`
	UserPercent    float32 `json:"user_percent"`
}

type MonitoringSandbox struct {
	Cores                float32 `json:"cores"`
	CpuLimit             float32 `json:"cpu_limit"`
	CpuPercent           float32 `json:"cpu_percent"`
	DiskReadBytesPerSec  float32 `json:"disk_read_bytes_per_sec"`
	DiskWriteBytesPerSec float32 `json:"disk_write_bytes_per_sec"`
	MemLimitBytes        int64   `json:"mem_limit_bytes"`
	MemUsedBytes         int64   `json:"mem_used_bytes"`
	Name                 string  `json:"name"`
	NetRxBytesPerSec     float32 `json:"net_rx_bytes_per_sec"`
	NetTxBytesPerSec     float32 `json:"net_tx_bytes_per_sec"`
	PidLimit             int64   `json:"pid_limit"`
	Pids                 int64   `json:"pids"`
	ProjectId            *string `json:"project_id,omitempty"`
	ProjectName          *string `json:"project_name,omitempty"`
	Running              bool    `json:"running"`
	SessionId            string  `json:"session_id"`
	Slot                 int     `json:"slot"`
	Status               string  `json:"status"`
	Warm                 bool    `json:"warm"`
}

type MonitoringSummary struct {
	Available           bool                    `json:"available"`
	DockerError         bool                    `json:"docker_error"`
	Host                *MonitoringHost         `json:"host,omitempty"`
	Ranges              []MonitoringRangeOption `json:"ranges"`
	RunningSandboxes    int                     `json:"running_sandboxes"`
	Sampled             bool                    `json:"sampled"`
	SampledAt           *time.Time              `json:"sampled_at,omitempty"`
	SandboxCoresUsed    float32                 `json:"sandbox_cores_used"`
	SandboxMemUsedBytes int64                   `json:"sandbox_mem_used_bytes"`
	Sandboxes           []MonitoringSandbox     `json:"sandboxes"`
	Server              systemapi.SystemStatus  `json:"server"`
	TotalSandboxes      int                     `json:"total_sandboxes"`
}

// MonitoringSeriesColumn holds one value per timestamp, null where no sample exists.
type MonitoringSeriesColumn []*float32

func (MonitoringSeriesColumn) Schema(r huma.Registry) *huma.Schema {
	return rest.NamedSchema(r, "MonitoringSeriesColumn", &huma.Schema{
		Type:  huma.TypeArray,
		Items: &huma.Schema{Type: huma.TypeNumber, Nullable: true},
	})
}

type MonitoringHostSeries struct {
	Cpu      MonitoringSeriesColumn  `json:"cpu"`
	MemCache MonitoringSeriesColumn  `json:"mem_cache"`
	MemUsed  MonitoringSeriesColumn  `json:"mem_used"`
	Other    MonitoringSeriesColumn  `json:"other"`
	Peak     *MonitoringSeriesColumn `json:"peak,omitempty"`
	System   MonitoringSeriesColumn  `json:"system"`
	User     MonitoringSeriesColumn  `json:"user"`
}

type MonitoringSandboxSeries struct {
	Cpu           MonitoringSeriesColumn `json:"cpu"`
	Mem           MonitoringSeriesColumn `json:"mem"`
	MemLimitBytes int64                  `json:"mem_limit_bytes"`
	Name          string                 `json:"name"`
	SessionId     string                 `json:"session_id"`
	Slot          int                    `json:"slot"`
}

type MonitoringEvent struct {
	Kind        MonitoringEventKind `json:"kind"`
	SessionId   string              `json:"session_id"`
	TimestampMs int64               `json:"timestamp_ms"`
}

type MonitoringEventKind string

const (
	MonitoringEventKindStarted MonitoringEventKind = "started"
	MonitoringEventKindStopped MonitoringEventKind = "stopped"
)

var monitoringEventKindValues = []MonitoringEventKind{MonitoringEventKindStarted, MonitoringEventKindStopped}

// Valid reports whether the value is a known MonitoringEventKind.
func (v MonitoringEventKind) Valid() bool { return slices.Contains(monitoringEventKindValues, v) }

func (MonitoringEventKind) Schema(huma.Registry) *huma.Schema {
	return rest.EnumSchema(monitoringEventKindValues)
}

type MonitoringSeries struct {
	Events        []MonitoringEvent         `json:"events"`
	GapMs         int64                     `json:"gap_ms"`
	Host          MonitoringHostSeries      `json:"host"`
	Live          bool                      `json:"live"`
	MemTotalBytes int64                     `json:"mem_total_bytes"`
	NowMs         int64                     `json:"now_ms"`
	PollMs        int64                     `json:"poll_ms"`
	Range         MonitoringRange           `json:"range"`
	Sandboxes     []MonitoringSandboxSeries `json:"sandboxes"`
	SpanMs        int64                     `json:"span_ms"`
	Timestamps    []int64                   `json:"timestamps"`
}
