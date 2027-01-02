package restapi

import (
	"testing"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/monitoring"
)

func TestWindow(t *testing.T) {
	from, to, err := (MetricsWindow{From: "1970-01-01T00:00:00.002Z", To: "1970-01-01T00:00:00.003Z"}).bounds()
	if err != nil {
		t.Fatal(err)
	}
	table := trimSeries(monitoring.Table{Times: []int64{1, 2, 3}, Avg: map[string][]*float64{"cpu": {nil, nil, nil}}}, from, to)
	if len(table.Times) != 1 || table.Times[0] != 2 || len(table.Avg["cpu"]) != 1 {
		t.Fatal(table)
	}
}
