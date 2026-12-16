package web

import (
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/soumajitgh/mobius/server/internal/modules/monitoring"
)

// sessionMetricsSpan is how far back the session header's graphs reach.
const sessionMetricsSpan = 5 * time.Minute

// sessionMetricsResponse is one session sandbox's recent usage, columns
// aligned on T. CPU is the share of the sandbox CPU limit, Mem is in bytes,
// and null is a gap.
type sessionMetricsResponse struct {
	Now      int64   `json:"now"`
	Span     int64   `json:"span"`
	Poll     int64   `json:"poll"`
	Gap      int64   `json:"gap"`
	T        []int64 `json:"t"`
	CPU      column  `json:"cpu"`
	Mem      column  `json:"mem"`
	MemLimit uint64  `json:"memLimit"`
	CPULimit float64 `json:"cpuLimit"`
}

// sessionMetrics serves the data behind the session header's CPU and memory
// graphs. With ?after, only newer points are sent.
func (a projectAdmin) sessionMetrics(w http.ResponseWriter, r *http.Request) {
	s, ok := a.loadSession(w, r)
	if !ok {
		return
	}
	var after int64
	if raw := r.URL.Query().Get("after"); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || parsed < 0 {
			http.Error(w, "invalid after", http.StatusBadRequest)
			return
		}
		after = parsed
	}
	// Someone is watching: sample at the live rate.
	a.monitor.Touch()
	live := metrics.Ranges[0]
	data := a.monitor.Session(s.ID, sessionMetricsSpan, after)
	col := func(key string) column {
		if values, ok := data.Table.Avg[key]; ok {
			return values
		}
		return make(column, len(data.Table.Times))
	}
	out := sessionMetricsResponse{
		Now: data.Now.UnixMilli(), Span: sessionMetricsSpan.Milliseconds(), Poll: live.Poll.Milliseconds(),
		Gap: live.Gap().Milliseconds(), T: data.Table.Times,
		CPU: col(metrics.SandboxCPU(s.ID)), Mem: col(metrics.SandboxMem(s.ID)),
		MemLimit: data.MemLimit, CPULimit: data.CPULimit,
	}
	if out.T == nil {
		out.T = []int64{}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if err := json.NewEncoder(w).Encode(out); err != nil {
		a.logger.Debugw("write session metrics", "error", err)
	}
}
