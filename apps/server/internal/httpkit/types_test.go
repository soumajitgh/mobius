package httpkit

import (
	"testing"
)

func TestMetricsWindowBounds(t *testing.T) {
	from, to, err := (MetricsWindow{From: "1970-01-01T00:00:00.002Z", To: "1970-01-01T00:00:00.003Z"}).Bounds()
	if err != nil {
		t.Fatal(err)
	}
	if from != 2 || to != 3 {
		t.Fatalf("got (%d, %d), want (2, 3)", from, to)
	}
}
