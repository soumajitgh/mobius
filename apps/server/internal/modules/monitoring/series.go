package monitoring

import (
	"slices"
	"time"
)

// Point is one value, or one bucket of values. T is the bucket start in Unix
// milliseconds. Max keeps short spikes visible after averaging.
type Point struct {
	T   int64
	Avg float64
	Max float64
	N   int
}

// tier is a ring of points at one resolution. A zero step stores raw samples.
type tier struct {
	step int64
	ring []Point
	head int
	size int
	cur  Point
	sum  float64
	open bool
}

func newTier(step time.Duration, capacity int) *tier {
	return &tier{step: step.Milliseconds(), ring: make([]Point, capacity)}
}

func (t *tier) push(p Point) {
	t.ring[(t.head+t.size)%len(t.ring)] = p
	if t.size < len(t.ring) {
		t.size++
	} else {
		t.head = (t.head + 1) % len(t.ring)
	}
}

// add merges n samples whose sum and maximum are given. It returns the bucket
// it closed, if any. Samples older than the open bucket are ignored.
func (t *tier) add(ts int64, sum, peak float64, n int) (Point, bool) {
	if n <= 0 {
		return Point{}, false
	}
	if t.step == 0 {
		if t.size > 0 && t.last().T >= ts {
			return Point{}, false
		}
		t.push(Point{T: ts, Avg: sum / float64(n), Max: peak, N: n})
		return Point{}, false
	}
	bucket := ts - ts%t.step
	var closed Point
	var ok bool
	switch {
	case t.open && bucket < t.cur.T:
		return Point{}, false
	case t.open && bucket > t.cur.T:
		closed, ok = t.current(), true
		t.push(closed)
		t.open = false
	}
	if !t.open {
		t.cur, t.sum, t.open = Point{T: bucket, Max: peak}, 0, true
	}
	t.sum += sum
	t.cur.N += n
	t.cur.Max = max(t.cur.Max, peak)
	return closed, ok
}

func (t *tier) last() Point { return t.ring[(t.head+t.size-1)%len(t.ring)] }

func (t *tier) current() Point {
	p := t.cur
	p.Avg = t.sum / float64(p.N)
	return p
}

// since returns points with T >= from in time order, including the open bucket.
func (t *tier) since(from int64) []Point {
	var out []Point
	for i := range t.size {
		if p := t.ring[(t.head+i)%len(t.ring)]; p.T >= from {
			out = append(out, p)
		}
	}
	if t.open && t.cur.T >= from {
		out = append(out, t.current())
	}
	return out
}

func (t *tier) newest() int64 {
	if t.open {
		return t.cur.T
	}
	if t.size > 0 {
		return t.last().T
	}
	return 0
}

// Tier resolutions. rollupTier is persisted so long ranges survive restarts.
const (
	rawTier = iota
	quarterTier
	minuteTier
	fiveMinuteTier
	tierCount
)

const rollupTier = minuteTier

var tierSpecs = [tierCount]struct {
	step     time.Duration
	capacity int
}{
	rawTier:        {0, 450},                // 15 minutes at 2 s
	quarterTier:    {15 * time.Second, 480}, // 2 hours
	minuteTier:     {time.Minute, 1440},     // 24 hours
	fiveMinuteTier: {5 * time.Minute, 2016}, // 7 days
}

// Retention is how long rollups are kept.
const Retention = 7 * 24 * time.Hour

type history [tierCount]*tier

func newHistory() *history {
	var h history
	for i, spec := range tierSpecs {
		h[i] = newTier(spec.step, spec.capacity)
	}
	return &h
}

// record adds a raw sample to every tier and returns the minute bucket it closed.
func (h *history) record(ts int64, v float64) (Point, bool) {
	var rollup Point
	var ok bool
	for i, t := range h {
		if p, closed := t.add(ts, v, v, 1); closed && i == rollupTier {
			rollup, ok = p, true
		}
	}
	return rollup, ok
}

// restore replays a persisted minute bucket into the minute and five-minute tiers.
func (h *history) restore(p Point) {
	h[minuteTier].add(p.T, p.Avg*float64(p.N), p.Max, p.N)
	h[fiveMinuteTier].add(p.T, p.Avg*float64(p.N), p.Max, p.N)
}

// Range is a dashboard time window and the resolution it reads.
type Range struct {
	Name  string
	Label string
	Span  time.Duration
	// Poll is how often a viewer should ask for new points.
	Poll time.Duration
	tier int
}

// Ranges lists the windows the dashboard offers, shortest first.
var Ranges = []Range{
	{Name: "15m", Label: "15m", Span: 15 * time.Minute, Poll: 2 * time.Second, tier: rawTier},
	{Name: "1h", Label: "1h", Span: time.Hour, Poll: 15 * time.Second, tier: quarterTier},
	{Name: "6h", Label: "6h", Span: 6 * time.Hour, Poll: time.Minute, tier: minuteTier},
	{Name: "24h", Label: "24h", Span: 24 * time.Hour, Poll: time.Minute, tier: minuteTier},
	{Name: "7d", Label: "7d", Span: 7 * 24 * time.Hour, Poll: 5 * time.Minute, tier: fiveMinuteTier},
}

// LookupRange finds a range by name, falling back to the shortest.
func LookupRange(name string) Range {
	for _, r := range Ranges {
		if r.Name == name {
			return r
		}
	}
	return Ranges[0]
}

// Live reports whether the range streams raw samples.
func (r Range) Live() bool { return r.tier == rawTier }

// Step is the bucket width, or zero for raw samples.
func (r Range) Step() time.Duration { return tierSpecs[r.tier].step }

// Gap is the spacing beyond which a chart should break its line.
func (r Range) Gap() time.Duration {
	if r.tier == rawTier {
		return 5 * idleInterval / 2
	}
	return 5 * r.Step() / 2
}

// Table is a set of series aligned on shared timestamps. A nil value is a gap.
type Table struct {
	Times []int64
	Avg   map[string][]*float64
	Max   map[string][]*float64
}

// align joins the named series on the union of their timestamps.
func align(series map[string][]Point) Table {
	var times []int64
	for _, points := range series {
		for _, p := range points {
			times = append(times, p.T)
		}
	}
	slices.Sort(times)
	times = slices.Compact(times)
	index := make(map[int64]int, len(times))
	for i, t := range times {
		index[t] = i
	}
	out := Table{Times: times, Avg: map[string][]*float64{}, Max: map[string][]*float64{}}
	for key, points := range series {
		avg := make([]*float64, len(times))
		peak := make([]*float64, len(times))
		for _, p := range points {
			i := index[p.T]
			avg[i], peak[i] = &p.Avg, &p.Max
		}
		out.Avg[key], out.Max[key] = avg, peak
	}
	return out
}

// TrimTable slices t to timestamps in [from, to) (or [from, +inf) when to == 0)
// before downsampling so every column uses the same buckets.
func TrimTable(t Table, from, to int64) Table {
	start, _ := slices.BinarySearch(t.Times, from)
	end := len(t.Times)
	if to != 0 {
		end, _ = slices.BinarySearch(t.Times, to)
	}
	trim := func(cols map[string][]*float64) map[string][]*float64 {
		out := make(map[string][]*float64, len(cols))
		for key, values := range cols {
			if len(values) == len(t.Times) {
				out[key] = values[start:end]
			}
		}
		return out
	}
	return Table{Times: t.Times[start:end], Avg: trim(t.Avg), Max: trim(t.Max)}
}
