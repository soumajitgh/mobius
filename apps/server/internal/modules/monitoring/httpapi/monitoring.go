package httpapi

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
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit/middleware"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/monitoring"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/project"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/system"
	"go.uber.org/zap"
)

// Monitor is the part of monitoring.Collector that the monitoring endpoints use.
type Monitor interface {
	Latest() monitoring.Snapshot
	Query(r monitoring.Range, after int64) monitoring.Series
	Session(id string, span time.Duration, after int64) monitoring.SessionSeries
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

// MonitoringRoutes mounts the authenticated monitoring REST API endpoints onto
// the caller's pre-authenticated read router group.
func MonitoringRoutes(
	reads httpkit.Group,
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
	httpkit.Register(reads, httpkit.Operation{
		ID: "getMonitoringSummary", Method: http.MethodGet, Path: monitoringSummaryPath, Tag: "Monitoring",
		Summary: "Get monitoring summary",
		Description: "Returns the latest collected host and sandbox metrics along with server status and available " +
			"time ranges. Supports conditional requests via weak ETag / If-None-Match to avoid transferring " +
			"unchanged payloads.",
		Returns:     "Latest monitoring snapshot.",
		NotModified: "Snapshot unchanged since the client's ETag.",
	}, h.summary)
	httpkit.Register(reads, httpkit.Operation{
		ID: "getMonitoringSeries", Method: http.MethodGet, Path: monitoringSeriesPath, Tag: "Monitoring",
		Summary: "Get monitoring series",
		Description: "Returns aligned time-series columns for the selected window. Pass from (RFC 3339) to fetch only " +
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
	Body         *httpkit.Envelope[MonitoringSummary]
}

func (h monitoringHandlers) summary(ctx context.Context, _ *httpkit.NoInput) (*monitoringSummaryOutput, error) {
	status := h.service.Status()
	state := httpkit.SystemStatusStatusUnavailable
	if status.Ready {
		state = httpkit.SystemStatusStatusOk
	}
	ranges := make([]MonitoringRangeOption, 0, len(monitoring.Ranges))
	for _, rng := range monitoring.Ranges {
		ranges = append(ranges, MonitoringRangeOption{
			Name:   MonitoringRange(rng.Name),
			Label:  rng.Label,
			SpanMs: rng.Span.Milliseconds(),
			PollMs: rng.Poll.Milliseconds(),
			Live:   rng.Live(),
		})
	}

	out := MonitoringSummary{
		Server: httpkit.SystemStatus{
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
				CpuPercent:     httpkit.Round2(host.CPU),
				UserPercent:    httpkit.Round2(host.User),
				SystemPercent:  httpkit.Round2(host.System),
				OtherPercent:   httpkit.Round2(host.Other),
				Load1:          httpkit.Round2(host.Load1),
				Load5:          httpkit.Round2(host.Load5),
				Load15:         httpkit.Round2(host.Load15),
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
		samples := make(map[string]monitoring.Sandbox, len(snap.Sandboxes))
		var totalCores float64
		var totalMem uint64
		for _, sample := range snap.Sandboxes {
			samples[sample.SessionID] = sample
			totalCores += sample.Cores
			totalMem += sample.MemUsed
		}
		out.RunningSandboxes = len(samples)
		out.SandboxCoresUsed = httpkit.Round2(totalCores)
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
		Body:         &httpkit.Envelope[MonitoringSummary]{Data: out},
	}
	if matchETag(httpkit.HTTPRequest(ctx).Header.Get("If-None-Match"), etag) {
		result.Status, result.Body = http.StatusNotModified, nil
	}
	return result, nil
}

func buildMonitoringSandbox(id string, meta *sandboxMeta, sample monitoring.Sandbox, running bool) MonitoringSandbox {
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
	row.CpuPercent = httpkit.Round2(sample.CPU)
	row.Cores = httpkit.Round2(sample.Cores)
	row.CpuLimit = httpkit.Round2(sample.CPULimit)
	row.MemUsedBytes = int64(sample.MemUsed)
	row.MemLimitBytes = int64(sample.MemLimit)
	row.Pids = int64(sample.PIDs)
	row.PidLimit = int64(sample.PIDLimit)
	row.NetRxBytesPerSec = httpkit.Round2(sample.NetRx)
	row.NetTxBytesPerSec = httpkit.Round2(sample.NetTx)
	row.DiskReadBytesPerSec = httpkit.Round2(sample.DiskRead)
	row.DiskWriteBytesPerSec = httpkit.Round2(sample.DiskWrite)
	return row
}

func summaryETag(s MonitoringSummary) string {
	h := sha256.New()
	var sampledAt int64
	if s.SampledAt != nil {
		sampledAt = s.SampledAt.UnixMilli()
	}
	fmt.Fprintf(h, "data|%t|%s|%t|%t|%d|%t|%d|%d",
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
	Range MonitoringRange `query:"range"`
	httpkit.MetricsWindow
	MaxPoints int `query:"max_points" minimum:"16" maximum:"500" doc:"Optional maximum number of points to return; server downsamples when exceeded."`
}

func (h monitoringHandlers) series(ctx context.Context, in *getMonitoringSeriesRequest) (*httpkit.Response[MonitoringSeries], error) {
	if h.monitor == nil {
		return nil, httpkit.FailureMetricsUnavailable.Problem()
	}
	rng := monitoring.Ranges[0]
	if in.Range != "" {
		rng = monitoring.LookupRange(string(in.Range))
	}

	var owner uuid.UUID
	if p, ok := middleware.Optional(ctx); ok {
		owner = p.User.ID
	}

	h.monitor.Touch()
	from, to, err := in.Bounds()
	if err != nil {
		return nil, err
	}
	data := h.monitor.Query(rng, from)
	table := monitoring.TrimTable(data.Table, from, to)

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

	hostCPU := rawCol(monitoring.HostCPU)
	hostUser := rawCol(monitoring.HostUser)
	hostSystem := rawCol(monitoring.HostSystem)
	hostOther := rawCol(monitoring.HostOther)
	hostMemUsed := rawCol(monitoring.HostMemUsed)
	hostMemCache := rawCol(monitoring.HostMemCache)

	var hostPeak []*float64
	if !rng.Live() {
		if p := table.Max[monitoring.HostCPU]; p != nil {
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
			cpu:      rawCol(monitoring.SandboxCPU(id)),
			mem:      rawCol(monitoring.SandboxMem(id)),
		}
		if meta := index[id]; meta != nil {
			rs.name = meta.name
			rs.slot = meta.slot
		}
		rawSandboxes = append(rawSandboxes, rs)
	}

	if in.MaxPoints > 0 && len(times) > in.MaxPoints {
		buckets := monitoring.PartitionBuckets(len(times), in.MaxPoints)
		times = monitoring.DownsampleTimes(times, buckets)
		hostCPU = monitoring.DownsampleAvg(hostCPU, buckets)
		hostUser = monitoring.DownsampleAvg(hostUser, buckets)
		hostSystem = monitoring.DownsampleAvg(hostSystem, buckets)
		hostOther = monitoring.DownsampleAvg(hostOther, buckets)
		hostMemUsed = monitoring.DownsampleAvg(hostMemUsed, buckets)
		hostMemCache = monitoring.DownsampleAvg(hostMemCache, buckets)
		if hostPeak != nil {
			hostPeak = monitoring.DownsampleMax(hostPeak, buckets)
		}
		for i := range rawSandboxes {
			rawSandboxes[i].cpu = monitoring.DownsampleAvg(rawSandboxes[i].cpu, buckets)
			rawSandboxes[i].mem = monitoring.DownsampleAvg(rawSandboxes[i].mem, buckets)
		}
	}

	hostSeries := MonitoringHostSeries{
		Cpu:      httpkit.ToSeriesColumn(hostCPU),
		User:     httpkit.ToSeriesColumn(hostUser),
		System:   httpkit.ToSeriesColumn(hostSystem),
		Other:    httpkit.ToSeriesColumn(hostOther),
		MemUsed:  httpkit.ToSeriesColumn(hostMemUsed),
		MemCache: httpkit.ToSeriesColumn(hostMemCache),
	}
	if hostPeak != nil {
		peakCol := httpkit.ToSeriesColumn(hostPeak)
		hostSeries.Peak = &peakCol
	}

	sandboxes := make([]MonitoringSandboxSeries, 0, len(rawSandboxes))
	for _, rs := range rawSandboxes {
		sandboxes = append(sandboxes, MonitoringSandboxSeries{
			SessionId:     rs.id,
			Name:          rs.name,
			Slot:          rs.slot,
			Cpu:           httpkit.ToSeriesColumn(rs.cpu),
			Mem:           httpkit.ToSeriesColumn(rs.mem),
			MemLimitBytes: rs.memLimit,
		})
	}

	events := make([]MonitoringEvent, 0, len(data.Events))
	for _, e := range data.Events {
		if at := e.At.UnixMilli(); at < from || to != 0 && at >= to {
			continue
		}
		events = append(events, MonitoringEvent{
			TimestampMs: e.At.UnixMilli(),
			SessionId:   e.SessionID,
			Kind:        MonitoringEventKind(e.Kind),
		})
	}

	return httpkit.Respond(MonitoringSeries{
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
