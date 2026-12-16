package web

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/a-h/templ"
	"github.com/go-chi/chi/v5"
	"github.com/soumajitgh/mobius/server/internal/modules/monitoring"
	"github.com/soumajitgh/mobius/server/internal/modules/system"
	monitoringview "github.com/soumajitgh/mobius/server/internal/transport/web/templates/monitoring"
	sessionsview "github.com/soumajitgh/mobius/server/internal/transport/web/templates/sessions"
	"go.uber.org/zap"
)

// Monitor is the part of metrics.Collector the monitoring page reads.
type Monitor interface {
	Latest() metrics.Snapshot
	Query(r metrics.Range, after int64) metrics.Series
	// Session returns one session sandbox's raw samples from the last span.
	Session(id string, span time.Duration, after int64) metrics.SessionSeries
	Touch()
}

// seriesSlots is how many sandboxes get their own chart color. Later ones
// share the neutral "other" color rather than reusing a hue.
const seriesSlots = 8

type monitoring struct {
	service  *system.Service
	monitor  Monitor
	projects Projects
	logger   *zap.SugaredLogger
}

func (m monitoring) routes(r chi.Router) {
	r.Get("/monitoring", m.page)
	r.Get("/partials/monitoring", m.summary)
	if m.monitor != nil {
		r.Get("/monitoring/series", m.series)
	}
}

func (m monitoring) page(w http.ResponseWriter, r *http.Request) {
	rng := metrics.LookupRange(r.URL.Query().Get("range"))
	if m.monitor != nil {
		m.monitor.Touch()
	}
	view := monitoringview.Monitoring{
		SeriesURL: "/web/monitoring/series?range=" + rng.Name,
		Poll:      rng.Poll.Milliseconds(),
		Live:      rng.Live(),
		Summary:   m.summaryView(r.Context()),
	}
	for _, option := range metrics.Ranges {
		href := "/web/monitoring"
		if option.Name != metrics.Ranges[0].Name {
			href += "?range=" + option.Name
		}
		view.Ranges = append(view.Ranges, monitoringview.RangeOption{Label: option.Label, Href: href, Current: option.Name == rng.Name})
	}
	m.render(w, r, monitoringview.MonitoringPage(view))
}

func (m monitoring) summary(w http.ResponseWriter, r *http.Request) {
	s := m.summaryView(r.Context())
	m.render(w, r, templ.Join(monitoringview.MonitorSummaryRegion(s), monitoringview.SandboxTable(s, true)))
}

func (m monitoring) render(w http.ResponseWriter, r *http.Request, view templ.Component) {
	var body bytes.Buffer
	if err := view.Render(r.Context(), &body); err != nil {
		m.logger.Errorw("render monitoring page", "error", err)
		Error(w, r, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = body.WriteTo(w)
}

// sandboxInfo is what the page shows about each session's sandbox.
type sandboxInfo struct {
	name    string
	project string
	href    string
	slot    int
	order   int
}

// deletedSandbox describes a sandbox whose session no longer exists.
var deletedSandbox = &sandboxInfo{name: "Deleted session", order: math.MaxInt}

// sandboxIndex maps session IDs to their sandbox's labels and chart color.
// Colors follow session creation order so a sandbox keeps its color across
// pages.
func (m monitoring) sandboxIndex(ctx context.Context) map[string]*sandboxInfo {
	out := map[string]*sandboxInfo{}
	if m.projects.Manager == nil || m.projects.Sessions == nil {
		return out
	}
	projects, err := m.projects.Manager.List(ctx)
	if err != nil {
		m.logger.Warnw("list projects for monitoring", "error", err)
		return out
	}
	sessions, err := m.projects.Sessions.List(ctx, "")
	if err != nil {
		m.logger.Warnw("list sessions for monitoring", "error", err)
		return out
	}
	names := make(map[string]string, len(projects))
	for _, p := range projects {
		names[p.ID] = p.Name
	}
	for i, s := range sessions {
		slot := 0
		if i < seriesSlots {
			slot = i + 1
		}
		out[s.ID] = &sandboxInfo{name: s.Title, project: names[s.ProjectID], href: sessionURL(s.ProjectID, s.ID), slot: slot, order: i}
	}
	return out
}

func (m monitoring) summaryView(ctx context.Context) monitoringview.MonitorSummary {
	status := m.service.Status()
	s := monitoringview.MonitorSummary{Status: monitoringview.Status{
		Ready: status.Ready, Version: status.Version, Uptime: formatUptime(time.Duration(status.UptimeSeconds) * time.Second),
	}}
	if m.monitor == nil {
		return s
	}
	s.Available = true
	snap := m.monitor.Latest()
	if !snap.At.IsZero() {
		s.Updated = snap.At.Local().Format("15:04:05")
	}
	if h := snap.Host; h != nil {
		s.Sampled = true
		s.Source = fmt.Sprintf("%s · %s", h.Source, formatBytes(h.MemTotal))
		s.CPU = formatNumber(h.CPU)
		s.CPUMeter = meter(h.CPU)
		s.CPUDetail = fmt.Sprintf("Load %.2f · %.2f · %.2f", h.Load1, h.Load5, h.Load15)
		memShare := share(h.MemUsed, h.MemTotal)
		s.Memory, s.MemoryUnit = splitBytes(h.MemUsed)
		s.MemoryMeter = meter(memShare)
		s.MemoryDetail = fmt.Sprintf("%s%% of %s", formatNumber(memShare), formatBytes(h.MemTotal))
		if h.MemCache > 0 {
			s.MemoryDetail += " · " + formatBytes(h.MemCache) + " cache"
		}
		if h.SwapTotal > 0 {
			s.MemoryDetail += " · " + formatBytes(h.SwapUsed) + " swap"
		}
		if h.DiskTotal > 0 {
			diskShare := share(h.DiskUsed, h.DiskTotal)
			s.Disk = formatNumber(diskShare)
			s.DiskMeter = meter(diskShare)
			s.DiskDetail = fmt.Sprintf("%s free of %s", formatBytes(h.DiskTotal-min(h.DiskUsed, h.DiskTotal)), formatBytes(h.DiskTotal))
		}
	}
	s.DockerErr = snap.DockerErr

	index := m.sandboxIndex(ctx)
	samples := map[string]metrics.Sandbox{}
	var cores float64
	var memory uint64
	for _, sample := range snap.Sandboxes {
		samples[sample.SessionID] = sample
		cores += sample.Cores
		memory += sample.MemUsed
	}
	s.Running = len(samples)
	s.SandboxDetail = fmt.Sprintf("%s cores · %s in use", formatNumber(cores), formatBytes(memory))
	if s.Running == 0 {
		s.SandboxDetail = "None running"
	}
	for id, info := range index {
		sample, running := samples[id]
		s.Total++
		s.Sandboxes = append(s.Sandboxes, sandboxRow(id, info, sample, running))
	}
	// Sandboxes still running for a deleted session keep a row.
	for id, sample := range samples {
		if index[id] == nil {
			s.Total++
			s.Sandboxes = append(s.Sandboxes, sandboxRow(id, deletedSandbox, sample, true))
		}
	}
	slices.SortFunc(s.Sandboxes, func(a, b monitoringview.SandboxRow) int {
		if a.Running != b.Running {
			if a.Running {
				return -1
			}
			return 1
		}
		return cmp.Compare(index[a.ID].orderOr(), index[b.ID].orderOr())
	})
	return s
}

func (p *sandboxInfo) orderOr() int {
	if p == nil {
		return math.MaxInt
	}
	return p.order
}

func sandboxRow(id string, info *sandboxInfo, sample metrics.Sandbox, running bool) monitoringview.SandboxRow {
	row := monitoringview.SandboxRow{ID: id, Name: info.name, Project: info.project, Href: info.href, Slot: info.slot, Running: running}
	if !running {
		row.StatusLabel = "Stopped"
		return row
	}
	row.Status, row.StatusLabel, row.Uptime = sessionsview.StatusReady, "Running", sample.Status
	if sample.Warm {
		row.CPU = formatNumber(sample.CPU)
		row.CPUMeter = meter(sample.CPU)
		row.Cores = fmt.Sprintf("%s of %s cores", formatNumber(sample.Cores), formatNumber(sample.CPULimit))
	} else {
		row.CPU, row.Cores = "—", "Measuring"
	}
	memShare := share(sample.MemUsed, sample.MemLimit)
	row.Memory = formatBytes(sample.MemUsed)
	row.MemoryMeter = meter(memShare)
	row.MemoryLimit = formatBytes(sample.MemLimit)
	row.NearLimit = row.MemoryMeter.Level != monitoringview.LevelOK
	row.PIDs = strconv.FormatUint(sample.PIDs, 10)
	if sample.PIDLimit > 0 {
		row.PIDs += " / " + strconv.FormatUint(sample.PIDLimit, 10)
	}
	row.NetIn, row.NetOut = formatRate(sample.NetRx), formatRate(sample.NetTx)
	row.DiskRead, row.DiskWrite = formatRate(sample.DiskRead), formatRate(sample.DiskWrite)
	return row
}

// seriesResponse is the chart data, columns aligned on T. Null is a gap.
type seriesResponse struct {
	Range     string            `json:"range"`
	Live      bool              `json:"live"`
	Poll      int64             `json:"poll"`
	Gap       int64             `json:"gap"`
	Span      int64             `json:"span"`
	Now       int64             `json:"now"`
	T         []int64           `json:"t"`
	Host      map[string]column `json:"host"`
	MemTotal  uint64            `json:"memTotal"`
	Sandboxes []sandboxSeries   `json:"sandboxes"`
	Events    []seriesEvent     `json:"events"`
}

type sandboxSeries struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Slot     int    `json:"slot"`
	CPU      column `json:"cpu"`
	Mem      column `json:"mem"`
	MemLimit uint64 `json:"memLimit"`
}

type seriesEvent struct {
	T    int64  `json:"t"`
	ID   string `json:"id"`
	Kind string `json:"kind"`
}

// column rounds values to two decimals to keep responses small.
type column []*float64

func (c column) MarshalJSON() ([]byte, error) {
	out := make([]byte, 0, len(c)*6+2)
	out = append(out, '[')
	for i, v := range c {
		if i > 0 {
			out = append(out, ',')
		}
		if v == nil || math.IsNaN(*v) || math.IsInf(*v, 0) {
			out = append(out, "null"...)
			continue
		}
		out = strconv.AppendFloat(out, math.Round(*v*100)/100, 'f', -1, 64)
	}
	return append(out, ']'), nil
}

func (m monitoring) series(w http.ResponseWriter, r *http.Request) {
	rng := metrics.LookupRange(r.URL.Query().Get("range"))
	var after int64
	if raw := r.URL.Query().Get("after"); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || parsed < 0 {
			http.Error(w, "invalid after", http.StatusBadRequest)
			return
		}
		after = parsed
	}
	m.monitor.Touch()
	data := m.monitor.Query(rng, after)
	table := data.Table
	col := func(key string) column {
		if values, ok := table.Avg[key]; ok {
			return values
		}
		return make(column, len(table.Times))
	}
	out := seriesResponse{
		Range: rng.Name, Live: rng.Live(), Poll: rng.Poll.Milliseconds(), Gap: rng.Gap().Milliseconds(),
		Span: rng.Span.Milliseconds(), Now: data.Now.UnixMilli(), T: table.Times, MemTotal: data.MemTotal,
		Host: map[string]column{
			"cpu": col(metrics.HostCPU), "user": col(metrics.HostUser), "system": col(metrics.HostSystem),
			"other": col(metrics.HostOther), "memUsed": col(metrics.HostMemUsed), "memCache": col(metrics.HostMemCache),
		},
		Sandboxes: []sandboxSeries{}, Events: []seriesEvent{},
	}
	if out.T == nil {
		out.T = []int64{}
	}
	if !rng.Live() {
		peak := table.Max[metrics.HostCPU]
		if peak == nil {
			peak = make([]*float64, len(table.Times))
		}
		out.Host["peak"] = peak
	}
	index := m.sandboxIndex(r.Context())
	for _, id := range data.Sandboxes {
		s := sandboxSeries{ID: id, Name: deletedSandbox.name, CPU: col(metrics.SandboxCPU(id)), Mem: col(metrics.SandboxMem(id)), MemLimit: data.MemLimits[id]}
		if info := index[id]; info != nil {
			s.Name, s.Slot = info.name, info.slot
		}
		out.Sandboxes = append(out.Sandboxes, s)
	}
	for _, e := range data.Events {
		out.Events = append(out.Events, seriesEvent{T: e.At.UnixMilli(), ID: e.SessionID, Kind: e.Kind})
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if err := json.NewEncoder(w).Encode(out); err != nil {
		m.logger.Debugw("write monitoring series", "error", err)
	}
}

func meter(percent float64) monitoringview.Meter {
	percent = min(100, max(0, percent))
	level := monitoringview.LevelOK
	switch {
	case percent >= 95:
		level = monitoringview.LevelCritical
	case percent >= 80:
		level = monitoringview.LevelWarning
	}
	return monitoringview.Meter{Percent: percent, Level: level}
}

func share(part, whole uint64) float64 {
	if whole == 0 {
		return 0
	}
	return 100 * float64(part) / float64(whole)
}

// formatNumber shows one decimal below ten and none above.
func formatNumber(v float64) string {
	if v < 10 {
		return strconv.FormatFloat(math.Round(v*10)/10, 'f', 1, 64)
	}
	return strconv.FormatFloat(math.Round(v), 'f', 0, 64)
}

var byteUnits = []string{"B", "KiB", "MiB", "GiB", "TiB", "PiB"}

// splitBytes formats a size as a number and an IEC unit.
func splitBytes(n uint64) (string, string) {
	v := float64(n)
	unit := 0
	for v >= 1024 && unit < len(byteUnits)-1 {
		v /= 1024
		unit++
	}
	if unit == 0 {
		return strconv.FormatUint(n, 10), byteUnits[0]
	}
	return formatNumber(v), byteUnits[unit]
}

func formatBytes(n uint64) string {
	value, unit := splitBytes(n)
	return value + " " + unit
}

func formatRate(perSecond float64) string {
	return formatBytes(uint64(max(0, perSecond))) + "/s"
}

// formatUptime shows the two largest units, such as "3h 12m".
func formatUptime(d time.Duration) string {
	d = d.Truncate(time.Second)
	days := int64(d / (24 * time.Hour))
	hours := int64(d/time.Hour) % 24
	minutes := int64(d/time.Minute) % 60
	seconds := int64(d/time.Second) % 60
	switch {
	case days > 0:
		return fmt.Sprintf("%dd %dh", days, hours)
	case hours > 0:
		return fmt.Sprintf("%dh %dm", hours, minutes)
	case minutes > 0:
		return fmt.Sprintf("%dm %ds", minutes, seconds)
	default:
		return fmt.Sprintf("%ds", seconds)
	}
}
