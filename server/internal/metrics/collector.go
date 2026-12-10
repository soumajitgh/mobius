package metrics

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.uber.org/zap"
	"golang.org/x/sync/errgroup"
)

const (
	// liveInterval applies while someone watches the dashboard.
	liveInterval = 2 * time.Second
	idleInterval = 10 * time.Second
	viewerTTL    = 30 * time.Second
	statsTimeout = 1500 * time.Millisecond
	statsLimit   = 4
	eventLimit   = 256
)

// Series keys. Sandbox series are "session/<session ID>/cpu" and ".../mem":
// each session runs in its own sandbox.
const (
	HostCPU      = "host.cpu"
	HostUser     = "host.user"
	HostSystem   = "host.system"
	HostOther    = "host.other"
	HostMemUsed  = "host.mem_used"
	HostMemCache = "host.mem_cache"
)

// sandboxPrefix starts sandbox series keys. History saved before sandboxes
// were per session used "sandbox/<project ID>/..."; queries skip it and it
// ages out of the Store.
const sandboxPrefix = "session/"

func SandboxCPU(sessionID string) string { return sandboxPrefix + sessionID + "/cpu" }
func SandboxMem(sessionID string) string { return sandboxPrefix + sessionID + "/mem" }

// isHost reports whether a series key is one of the host series.
func isHost(key string) bool { return strings.HasPrefix(key, "host.") }

// Options configure a Collector. Containers and Store are optional.
type Options struct {
	DataDir    string
	Containers Containers
	// CPULimit is the CPU limit of each sandbox in cores.
	CPULimit float64
	Store    *Store
	Logger   *zap.SugaredLogger
	Clock    func() time.Time
}

// Collector samples the host and running sandboxes on a timer and keeps the
// results in tiered in-memory history, with minute rollups in the Store.
type Collector struct {
	opts Options
	// readHost reads the host; tests replace it.
	readHost func(context.Context) (*Host, error)
	viewed   atomic.Int64
	wake     chan struct{}
	prev     map[string]Counters
	errored  bool

	mu     sync.RWMutex
	latest Snapshot
	series map[string]*history
	// limits holds each sandbox's latest memory and CPU limits.
	limits  map[string]sandboxLimit
	running map[string]bool
	events  []Event
}

func New(opts Options) *Collector {
	if opts.Logger == nil {
		opts.Logger = zap.NewNop().Sugar()
	}
	if opts.Clock == nil {
		opts.Clock = time.Now
	}
	return &Collector{
		opts: opts, readHost: newHostReader(opts.DataDir).read, wake: make(chan struct{}, 1),
		prev: map[string]Counters{}, series: map[string]*history{}, limits: map[string]sandboxLimit{},
	}
}

// Restore reloads persisted rollups. Call it before Run.
func (c *Collector) Restore(ctx context.Context) error {
	if c.opts.Store == nil {
		return nil
	}
	rows, err := c.opts.Store.load(ctx, c.opts.Clock().Add(-Retention).UnixMilli())
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for key, points := range rows {
		h := c.history(key)
		for _, p := range points {
			h.restore(p)
		}
	}
	return nil
}

// Touch records that someone is watching, which speeds sampling up.
func (c *Collector) Touch() {
	now := c.opts.Clock().UnixNano()
	if now-c.viewed.Swap(now) > int64(viewerTTL) {
		select {
		case c.wake <- struct{}{}:
		default:
		}
	}
}

func (c *Collector) interval() time.Duration {
	if c.opts.Clock().UnixNano()-c.viewed.Load() < int64(viewerTTL) {
		return liveInterval
	}
	return idleInterval
}

// Run samples until ctx ends, then saves the open minute buckets.
func (c *Collector) Run(ctx context.Context) {
	timer := time.NewTimer(0)
	defer timer.Stop()
	prune := time.NewTicker(time.Hour)
	defer prune.Stop()
	var last time.Time
	for {
		select {
		case <-ctx.Done():
			c.flush()
			return
		case <-prune.C:
			c.prune(ctx)
			continue
		case <-c.wake:
			if time.Since(last) < time.Second {
				continue
			}
		case <-timer.C:
		}
		last = time.Now()
		c.tick(ctx)
		timer.Reset(c.interval())
	}
}

func (c *Collector) tick(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, statsTimeout+time.Second)
	defer cancel()
	snap := Snapshot{At: c.opts.Clock()}
	host, err := c.readHost(ctx)
	switch {
	case err == nil:
		snap.Host = host
	case !errors.Is(err, errWarming):
		c.opts.Logger.Debugw("sample host metrics", "error", err)
	}
	if c.opts.Containers != nil {
		snap.Sandboxes, snap.DockerErr = c.sampleSandboxes(ctx)
		if snap.DockerErr != c.errored {
			c.errored = snap.DockerErr
			if snap.DockerErr {
				c.opts.Logger.Warn("sandbox metrics paused: Docker did not respond")
			} else {
				c.opts.Logger.Info("sandbox metrics resumed")
			}
		}
	}
	rollups := c.record(snap)
	if c.opts.Store != nil && len(rollups) > 0 {
		if err := c.opts.Store.save(ctx, rollups); err != nil {
			c.opts.Logger.Warnw("save metric rollups", "error", err)
		}
	}
}

func (c *Collector) sampleSandboxes(ctx context.Context) ([]Sandbox, bool) {
	runtimes, err := c.opts.Containers.Running(ctx)
	if err != nil {
		return nil, true
	}
	counters := make([]Counters, len(runtimes))
	read := make([]bool, len(runtimes))
	var g errgroup.Group
	g.SetLimit(statsLimit)
	for i, rt := range runtimes {
		g.Go(func() error {
			ctx, cancel := context.WithTimeout(ctx, statsTimeout)
			defer cancel()
			cur, err := c.opts.Containers.Stats(ctx, rt.ContainerID)
			if err != nil {
				// The container may have stopped since it was listed.
				return nil
			}
			if cur.Read.IsZero() {
				cur.Read = time.Now()
			}
			counters[i], read[i] = cur, true
			return nil
		})
	}
	_ = g.Wait()
	next := make(map[string]Counters, len(runtimes))
	out := make([]Sandbox, 0, len(runtimes))
	for i, rt := range runtimes {
		if !read[i] {
			continue
		}
		var prev *Counters
		if p, ok := c.prev[rt.ContainerID]; ok {
			prev = &p
		}
		out = append(out, rates(rt, counters[i], prev, c.opts.CPULimit))
		next[rt.ContainerID] = counters[i]
	}
	c.prev = next
	return out, false
}

func (c *Collector) history(key string) *history {
	h := c.series[key]
	if h == nil {
		h = newHistory()
		c.series[key] = h
	}
	return h
}

func (c *Collector) record(snap Snapshot) []rollup {
	ts := snap.At.UnixMilli()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.latest = snap
	var rollups []rollup
	put := func(key string, v float64) {
		if p, closed := c.history(key).record(ts, v); closed {
			rollups = append(rollups, rollup{key: key, Point: p})
		}
	}
	if h := snap.Host; h != nil {
		put(HostCPU, h.CPU)
		put(HostUser, h.User)
		put(HostSystem, h.System)
		put(HostOther, h.Other)
		put(HostMemUsed, float64(h.MemUsed))
		put(HostMemCache, float64(h.MemCache))
	}
	if snap.DockerErr {
		return rollups
	}
	running := make(map[string]bool, len(snap.Sandboxes))
	for _, s := range snap.Sandboxes {
		running[s.SessionID] = true
		c.limits[s.SessionID] = sandboxLimit{mem: s.MemLimit, cpu: s.CPULimit}
		put(SandboxMem(s.SessionID), float64(s.MemUsed))
		if s.Warm {
			put(SandboxCPU(s.SessionID), s.CPU)
		}
	}
	if c.running != nil {
		for id := range running {
			if !c.running[id] {
				c.event(Event{At: snap.At, SessionID: id, Kind: EventStarted})
			}
		}
		for id := range c.running {
			if !running[id] {
				c.event(Event{At: snap.At, SessionID: id, Kind: EventStopped})
			}
		}
	}
	c.running = running
	return rollups
}

func (c *Collector) event(e Event) {
	if len(c.events) == eventLimit {
		c.events = slices.Delete(c.events, 0, 1)
	}
	c.events = append(c.events, e)
}

// flush saves the open minute buckets so a restart loses no history.
func (c *Collector) flush() {
	if c.opts.Store == nil {
		return
	}
	c.mu.RLock()
	var rows []rollup
	for key, h := range c.series {
		if t := h[rollupTier]; t.open {
			rows = append(rows, rollup{key: key, Point: t.current()})
		}
	}
	c.mu.RUnlock()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := c.opts.Store.save(ctx, rows); err != nil {
		c.opts.Logger.Warnw("save metric rollups on shutdown", "error", err)
	}
}

func (c *Collector) prune(ctx context.Context) {
	cutoff := c.opts.Clock().Add(-Retention).UnixMilli()
	if c.opts.Store != nil {
		if err := c.opts.Store.prune(ctx, cutoff); err != nil {
			c.opts.Logger.Warnw("prune metric rollups", "error", err)
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for key, h := range c.series {
		if h[fiveMinuteTier].newest() < cutoff && h[rawTier].newest() < cutoff {
			delete(c.series, key)
		}
	}
	for id := range c.limits {
		if c.series[SandboxMem(id)] == nil {
			delete(c.limits, id)
		}
	}
	c.events = slices.DeleteFunc(c.events, func(e Event) bool { return e.At.UnixMilli() < cutoff })
}

// Latest returns the most recent snapshot.
func (c *Collector) Latest() Snapshot {
	c.mu.RLock()
	defer c.mu.RUnlock()
	snap := c.latest
	if snap.Host != nil {
		host := *snap.Host
		host.Cores = slices.Clone(host.Cores)
		snap.Host = &host
	}
	snap.Sandboxes = slices.Clone(snap.Sandboxes)
	return snap
}

// Series is the history a chart needs for one range.
type Series struct {
	Range Range
	Now   time.Time
	Table Table
	// Sandboxes lists sessions whose sandbox has data in the window, sorted
	// by ID.
	Sandboxes []string
	MemTotal  uint64
	MemLimits map[string]uint64
	Events    []Event
}

// Query returns every series with data in the range. With after set, only
// points at or after it are returned, so viewers can append new points.
func (c *Collector) Query(r Range, after int64) Series {
	c.mu.RLock()
	defer c.mu.RUnlock()
	now := c.opts.Clock()
	from := now.Add(-r.Span).UnixMilli()
	start := max(from, after)
	out := Series{Range: r, Now: now, MemLimits: map[string]uint64{}}
	points := map[string][]Point{}
	for key, h := range c.series {
		t := h[r.tier]
		id, sandbox := strings.CutPrefix(key, sandboxPrefix)
		if t.newest() < from || !sandbox && !isHost(key) {
			continue
		}
		if id, ok := strings.CutSuffix(id, "/mem"); sandbox && ok {
			out.Sandboxes = append(out.Sandboxes, id)
			out.MemLimits[id] = c.limits[id].mem
		}
		points[key] = t.since(start)
	}
	slices.Sort(out.Sandboxes)
	out.Table = align(points)
	if c.latest.Host != nil {
		out.MemTotal = c.latest.Host.MemTotal
	}
	for _, e := range c.events {
		if e.At.UnixMilli() >= from {
			out.Events = append(out.Events, e)
		}
	}
	return out
}

type sandboxLimit struct {
	mem uint64
	cpu float64
}

// SessionSeries is one session sandbox's recent raw samples, aligned on T.
// Its columns are named by SandboxCPU and SandboxMem.
type SessionSeries struct {
	Now      time.Time
	Table    Table
	MemLimit uint64
	CPULimit float64
}

// Session returns the raw samples of one session's sandbox from the last
// span. With after set, only points at or after it are returned.
func (c *Collector) Session(id string, span time.Duration, after int64) SessionSeries {
	c.mu.RLock()
	defer c.mu.RUnlock()
	now := c.opts.Clock()
	start := max(now.Add(-span).UnixMilli(), after)
	points := map[string][]Point{}
	for _, key := range []string{SandboxCPU(id), SandboxMem(id)} {
		if h := c.series[key]; h != nil {
			points[key] = h[rawTier].since(start)
		}
	}
	limit := c.limits[id]
	return SessionSeries{Now: now, Table: align(points), MemLimit: limit.mem, CPULimit: limit.cpu}
}
