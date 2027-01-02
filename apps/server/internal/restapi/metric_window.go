package restapi

import (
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

func trimSeries(t monitoring.Table, from, to int64) monitoring.Table {
	return monitoring.TrimTable(t, from, to)
}
