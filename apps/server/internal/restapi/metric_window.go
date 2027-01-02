package restapi

import (
	"slices"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/monitoring"
)

// MetricsWindow selects retained samples at millisecond precision.
type MetricsWindow struct {
	From string `query:"from" format:"date-time" doc:"Inclusive RFC 3339 start."`
	To   string `query:"to" format:"date-time" doc:"Exclusive RFC 3339 end."`
}

func (w MetricsWindow) bounds() (int64, int64, error) {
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
			return 0, 0, invalid(fieldErrors{v.name: "invalid"})
		}
		*v.dest = t.UnixMilli()
	}
	if w.To != "" && to <= from {
		return 0, 0, invalid(fieldErrors{"to": "invalid"})
	}
	return from, to, nil
}

// Trim before downsampling so every column uses the same buckets.
func trimSeries(t monitoring.Table, from, to int64) monitoring.Table {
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
	return monitoring.Table{Times: t.Times[start:end], Avg: trim(t.Avg), Max: trim(t.Max)}
}
