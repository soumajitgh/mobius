package monitoringapi

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/monitoring"
	"github.com/soumajitgh/mobius/apps/server/internal/project"
	"github.com/soumajitgh/mobius/apps/server/internal/session"
	"github.com/soumajitgh/mobius/apps/server/internal/system"
	"github.com/soumajitgh/mobius/apps/server/internal/system/systemapi"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/middleware"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/rest"
	"go.uber.org/zap"
)

// Monitor is the subset of metrics.Collector needed by the monitoring REST API.
type Monitor interface {
	Latest() metrics.Snapshot
	Query(r metrics.Range, after int64) metrics.Series
	Touch()
}

// ProjectLister lists projects to resolve sandbox project names.
type ProjectLister interface {
	List(context.Context) ([]project.Project, error)
}

// SessionLister lists sessions to resolve sandbox names and chart color slots.
type SessionLister interface {
	List(ctx context.Context, projectID string) ([]session.Session, error)
}

const (
	monitoringSummaryPath = "/api/v1/monitoring/summary"
	monitoringSeriesPath  = "/api/v1/monitoring/series"
	monitoringSeriesSlots = 8
)

// Routes mounts the authenticated monitoring REST API endpoints onto
// the caller's pre-authenticated read router group.
func Routes(
	reads rest.Group,
	service *system.Service,
	monitor Monitor,
	projects ProjectLister,
	sessions SessionLister,
	logger *zap.SugaredLogger,
) {
	h := monitoringHandlers{
		service:  service,
		monitor:  monitor,
		projects: projects,
		sessions: sessions,
		logger:   logger,
	}
	rest.Register(reads, rest.Operation{
		ID: "getMonitoringSummary", Method: http.MethodGet, Path: monitoringSummaryPath, Tag: "Monitoring",
		Summary: "Get monitoring summary",
		Description: "Returns the latest collected host and sandbox metrics along with server status and available " +
			"time ranges. Supports conditional requests via weak ETag / If-None-Match to avoid transferring " +
			"unchanged payloads.",
		Returns:     "Latest monitoring snapshot.",
		NotModified: "Snapshot unchanged since the client's ETag.",
	}, h.summary)
	rest.Register(reads, rest.Operation{
		ID: "getMonitoringSeries", Method: http.MethodGet, Path: monitoringSeriesPath, Tag: "Monitoring",
		Summary: "Get monitoring series",
		Description: "Returns aligned time-series columns for the selected window. Pass after (Unix ms) to fetch only " +
			"new points incrementally, and max_points to downsample large windows for bandwidth- and " +
			"battery-constrained mobile clients.",
		Returns: "Aligned time-series metrics.",
		Errors:  []int{http.StatusBadRequest, http.StatusServiceUnavailable},
	}, h.series)
}

type monitoringHandlers struct {
	service  *system.Service
	monitor  Monitor
	projects ProjectLister
	sessions SessionLister
	logger   *zap.SugaredLogger
}

type sandboxMeta struct {
	name        string
	projectID   string
	projectName string
	slot        int
	order       int
}

func (h monitoringHandlers) sandboxIndex(ctx context.Context, owner uuid.UUID) map[string]*sandboxMeta {
	out := map[string]*sandboxMeta{}
	if h.projects == nil || h.sessions == nil {
		return out
	}
	projects, err := h.projects.List(ctx)
	if err != nil {
		if h.logger != nil {
			h.logger.Warnw("list projects for monitoring api", "error", err)
		}
		return out
	}
	sessions, err := h.sessions.List(ctx, "")
	if err != nil {
		if h.logger != nil {
			h.logger.Warnw("list sessions for monitoring api", "error", err)
		}
		return out
	}
	projectNames := make(map[string]string, len(projects))
	for _, p := range projects {
		projectNames[p.ID] = p.Name
	}
	order := 0
	for _, s := range sessions {
		if owner != uuid.Nil && s.OwnerID != owner {
			continue
		}
		slot := 0
		if order < monitoringSeriesSlots {
			slot = order + 1
		}
		out[s.ID] = &sandboxMeta{
			name:        s.Title,
			projectID:   s.ProjectID,
			projectName: projectNames[s.ProjectID],
			slot:        slot,
			order:       order,
		}
		order++
	}
	return out
}

// monitoringSummaryOutput has no body when it answers 304 Not Modified.
type monitoringSummaryOutput struct {
	Status       int
	ETag         string `header:"ETag" doc:"Weak entity tag representing the current snapshot state."`
	CacheControl string `header:"Cache-Control" hidden:"true"`
	Body         *MonitoringSummary
}

func (h monitoringHandlers) summary(ctx context.Context, _ *rest.NoInput) (*monitoringSummaryOutput, error) {
	status := h.service.Status()
	state := systemapi.SystemStatusStatusUnavailable
	if status.Ready {
		state = systemapi.SystemStatusStatusOk
	}
	ranges := make([]MonitoringRangeOption, 0, len(metrics.Ranges))
	for _, rng := range metrics.Ranges {
		ranges = append(ranges, MonitoringRangeOption{
			Name:   MonitoringRange(rng.Name),
			Label:  rng.Label,
			SpanMs: rng.Span.Milliseconds(),
			PollMs: rng.Poll.Milliseconds(),
			Live:   rng.Live(),
		})
	}

	out := MonitoringSummary{
		Server: systemapi.SystemStatus{
			Status:        state,
			Ready:         status.Ready,
			Version:       status.Version,
			StartedAt:     status.StartedAt,
			UptimeSeconds: status.UptimeSeconds,
		},
		Available: h.monitor != nil,
		Sandboxes: []MonitoringSandbox{},
		Ranges:    ranges,
	}

	var owner uuid.UUID
	if p, ok := middleware.Optional(ctx); ok {
		owner = p.User.ID
	}

	if h.monitor != nil {
		h.monitor.Touch()
		snap := h.monitor.Latest()
		out.DockerError = snap.DockerErr
		if !snap.At.IsZero() {
			at := snap.At.UTC()
			out.SampledAt = &at
		}
		if host := snap.Host; host != nil {
			out.Sampled = true
			out.Host = &MonitoringHost{
				Source:         host.Source,
				CpuPercent:     round2(host.CPU),
				UserPercent:    round2(host.User),
				SystemPercent:  round2(host.System),
				OtherPercent:   round2(host.Other),
				Load1:          round2(host.Load1),
				Load5:          round2(host.Load5),
				Load15:         round2(host.Load15),
				MemTotalBytes:  int64(host.MemTotal),
				MemUsedBytes:   int64(host.MemUsed),
				MemCacheBytes:  int64(host.MemCache),
				SwapTotalBytes: int64(host.SwapTotal),
				SwapUsedBytes:  int64(host.SwapUsed),
				DiskTotalBytes: int64(host.DiskTotal),
				DiskUsedBytes:  int64(host.DiskUsed),
			}
		}

		index := h.sandboxIndex(ctx, owner)
		samples := make(map[string]metrics.Sandbox, len(snap.Sandboxes))
		var totalCores float64
		var totalMem uint64
		for _, sample := range snap.Sandboxes {
			samples[sample.SessionID] = sample
			totalCores += sample.Cores
			totalMem += sample.MemUsed
		}
		out.RunningSandboxes = len(samples)
		out.SandboxCoresUsed = round2(totalCores)
		out.SandboxMemUsedBytes = int64(totalMem)

		for id, meta := range index {
			sample, running := samples[id]
			out.TotalSandboxes++
			out.Sandboxes = append(out.Sandboxes, buildMonitoringSandbox(id, meta, sample, running))
		}
		for id, sample := range samples {
			if index[id] == nil {
				out.TotalSandboxes++
				out.Sandboxes = append(out.Sandboxes, buildMonitoringSandbox(id, nil, sample, true))
			}
		}
		slices.SortFunc(out.Sandboxes, func(a, b MonitoringSandbox) int {
			if a.Running != b.Running {
				if a.Running {
					return -1
				}
				return 1
			}
			aOrder, bOrder := math.MaxInt, math.MaxInt
			if m := index[a.SessionId]; m != nil {
				aOrder = m.order
			}
			if m := index[b.SessionId]; m != nil {
				bOrder = m.order
			}
			return cmp.Compare(aOrder, bOrder)
		})
	}

	etag := summaryETag(out)
	result := &monitoringSummaryOutput{
		Status:       http.StatusOK,
		ETag:         etag,
		CacheControl: "private, no-cache",
		Body:         &out,
	}
	if matchETag(rest.HTTPRequest(ctx).Header.Get("If-None-Match"), etag) {
		result.Status, result.Body = http.StatusNotModified, nil
	}
	return result, nil
}

func buildMonitoringSandbox(id string, meta *sandboxMeta, sample metrics.Sandbox, running bool) MonitoringSandbox {
	name := "Deleted session"
	slot := 0
	var projectID, projectName *string
	if meta != nil {
		name = meta.name
		slot = meta.slot
		if meta.projectID != "" {
			pid := meta.projectID
			projectID = &pid
		}
		if meta.projectName != "" {
			pname := meta.projectName
			projectName = &pname
		}
	}
	row := MonitoringSandbox{
		SessionId:   id,
		ProjectId:   projectID,
		Name:        name,
		ProjectName: projectName,
		Slot:        slot,
		Running:     running,
		Status:      "Stopped",
	}
	if !running {
		return row
	}
	row.Status = sample.Status
	if row.Status == "" {
		row.Status = "Running"
	}
	row.Warm = sample.Warm
	row.CpuPercent = round2(sample.CPU)
	row.Cores = round2(sample.Cores)
	row.CpuLimit = round2(sample.CPULimit)
	row.MemUsedBytes = int64(sample.MemUsed)
	row.MemLimitBytes = int64(sample.MemLimit)
	row.Pids = int64(sample.PIDs)
	row.PidLimit = int64(sample.PIDLimit)
	row.NetRxBytesPerSec = round2(sample.NetRx)
	row.NetTxBytesPerSec = round2(sample.NetTx)
	row.DiskReadBytesPerSec = round2(sample.DiskRead)
	row.DiskWriteBytesPerSec = round2(sample.DiskWrite)
	return row
}

func summaryETag(s MonitoringSummary) string {
	h := sha256.New()
	var sampledAt int64
	if s.SampledAt != nil {
		sampledAt = s.SampledAt.UnixMilli()
	}
	fmt.Fprintf(h, "%t|%s|%t|%t|%d|%t|%d|%d",
		s.Server.Ready, s.Server.Version, s.Available, s.Sampled, sampledAt, s.DockerError, s.RunningSandboxes, s.TotalSandboxes)
	for _, sb := range s.Sandboxes {
		fmt.Fprintf(h, "|%s:%t:%s", sb.SessionId, sb.Running, sb.Status)
	}
	return `W/"` + hex.EncodeToString(h.Sum(nil)[:12]) + `"`
}

func matchETag(ifNoneMatch, etag string) bool {
	if ifNoneMatch == "" {
		return false
	}
	target := strings.TrimPrefix(etag, "W/")
	for _, candidate := range strings.Split(ifNoneMatch, ",") {
		trimmed := strings.TrimSpace(candidate)
		trimmed = strings.TrimPrefix(trimmed, "W/")
		if trimmed == "*" || trimmed == target {
			return true
		}
	}
	return false
}

type getMonitoringSeriesRequest struct {
	Range     MonitoringRange `query:"range"`
	After     int64           `query:"after" minimum:"0" doc:"Inclusive lower timestamp bound in Unix milliseconds for incremental updates."`
	MaxPoints int             `query:"max_points" minimum:"16" maximum:"500" doc:"Optional maximum number of points to return; server downsamples when exceeded."`
}

func (h monitoringHandlers) series(ctx context.Context, in *getMonitoringSeriesRequest) (*rest.Response[MonitoringSeries], error) {
	if h.monitor == nil {
		return nil, rest.NewProblem(http.StatusServiceUnavailable, "metrics_unavailable")
	}
	rng := metrics.Ranges[0]
	if in.Range != "" {
		rng = metrics.LookupRange(string(in.Range))
	}

	var owner uuid.UUID
	if p, ok := middleware.Optional(ctx); ok {
		owner = p.User.ID
	}

	h.monitor.Touch()
	data := h.monitor.Query(rng, in.After)
	table := data.Table

	times := table.Times
	if times == nil {
		times = []int64{}
	}

	rawCol := func(key string) []*float64 {
		if values, ok := table.Avg[key]; ok {
			return values
		}
		return make([]*float64, len(times))
	}

	hostCPU := rawCol(metrics.HostCPU)
	hostUser := rawCol(metrics.HostUser)
	hostSystem := rawCol(metrics.HostSystem)
	hostOther := rawCol(metrics.HostOther)
	hostMemUsed := rawCol(metrics.HostMemUsed)
	hostMemCache := rawCol(metrics.HostMemCache)

	var hostPeak []*float64
	if !rng.Live() {
		if p := table.Max[metrics.HostCPU]; p != nil {
			hostPeak = p
		} else {
			hostPeak = make([]*float64, len(times))
		}
	}

	index := h.sandboxIndex(ctx, owner)
	type rawSandbox struct {
		id       string
		name     string
		slot     int
		memLimit int64
		cpu      []*float64
		mem      []*float64
	}
	rawSandboxes := make([]rawSandbox, 0, len(data.Sandboxes))
	for _, id := range data.Sandboxes {
		rs := rawSandbox{
			id:       id,
			name:     "Deleted session",
			memLimit: int64(data.MemLimits[id]),
			cpu:      rawCol(metrics.SandboxCPU(id)),
			mem:      rawCol(metrics.SandboxMem(id)),
		}
		if meta := index[id]; meta != nil {
			rs.name = meta.name
			rs.slot = meta.slot
		}
		rawSandboxes = append(rawSandboxes, rs)
	}

	if in.MaxPoints > 0 && len(times) > in.MaxPoints {
		buckets := metrics.PartitionBuckets(len(times), in.MaxPoints)
		times = metrics.DownsampleTimes(times, buckets)
		hostCPU = metrics.DownsampleAvg(hostCPU, buckets)
		hostUser = metrics.DownsampleAvg(hostUser, buckets)
		hostSystem = metrics.DownsampleAvg(hostSystem, buckets)
		hostOther = metrics.DownsampleAvg(hostOther, buckets)
		hostMemUsed = metrics.DownsampleAvg(hostMemUsed, buckets)
		hostMemCache = metrics.DownsampleAvg(hostMemCache, buckets)
		if hostPeak != nil {
			hostPeak = metrics.DownsampleMax(hostPeak, buckets)
		}
		for i := range rawSandboxes {
			rawSandboxes[i].cpu = metrics.DownsampleAvg(rawSandboxes[i].cpu, buckets)
			rawSandboxes[i].mem = metrics.DownsampleAvg(rawSandboxes[i].mem, buckets)
		}
	}

	hostSeries := MonitoringHostSeries{
		Cpu:      ToSeriesColumn(hostCPU),
		User:     ToSeriesColumn(hostUser),
		System:   ToSeriesColumn(hostSystem),
		Other:    ToSeriesColumn(hostOther),
		MemUsed:  ToSeriesColumn(hostMemUsed),
		MemCache: ToSeriesColumn(hostMemCache),
	}
	if hostPeak != nil {
		peakCol := ToSeriesColumn(hostPeak)
		hostSeries.Peak = &peakCol
	}

	sandboxes := make([]MonitoringSandboxSeries, 0, len(rawSandboxes))
	for _, rs := range rawSandboxes {
		sandboxes = append(sandboxes, MonitoringSandboxSeries{
			SessionId:     rs.id,
			Name:          rs.name,
			Slot:          rs.slot,
			Cpu:           ToSeriesColumn(rs.cpu),
			Mem:           ToSeriesColumn(rs.mem),
			MemLimitBytes: rs.memLimit,
		})
	}

	events := make([]MonitoringEvent, 0, len(data.Events))
	for _, e := range data.Events {
		events = append(events, MonitoringEvent{
			TimestampMs: e.At.UnixMilli(),
			SessionId:   e.SessionID,
			Kind:        MonitoringEventKind(e.Kind),
		})
	}

	return rest.Respond(MonitoringSeries{
		Range:         MonitoringRange(rng.Name),
		Live:          rng.Live(),
		PollMs:        rng.Poll.Milliseconds(),
		GapMs:         rng.Gap().Milliseconds(),
		SpanMs:        rng.Span.Milliseconds(),
		NowMs:         data.Now.UnixMilli(),
		Timestamps:    times,
		MemTotalBytes: int64(data.MemTotal),
		Host:          hostSeries,
		Sandboxes:     sandboxes,
		Events:        events,
	}), nil
}

func ToSeriesColumn(values []*float64) MonitoringSeriesColumn {
	out := make(MonitoringSeriesColumn, len(values))
	for i, v := range values {
		if v == nil || math.IsNaN(*v) || math.IsInf(*v, 0) {
			continue
		}
		rounded := round2(*v)
		out[i] = &rounded
	}
	return out
}

func round2(v float64) float32 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return float32(math.Round(v*100) / 100)
}
