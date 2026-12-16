package docker

import (
	"encoding/json"
	"testing"

	"github.com/moby/moby/api/types/container"
)

func TestUsageMatchesDockerStats(t *testing.T) {
	for name, tc := range map[string]struct {
		raw  string
		want Usage
	}{
		"cgroup v2": {
			raw: `{"read":"2026-12-09T10:00:00Z","cpu_stats":{"cpu_usage":{"total_usage":5000},"online_cpus":4},
				"memory_stats":{"usage":1000,"limit":4000,"stats":{"inactive_file":300}},
				"pids_stats":{"current":7,"limit":512},
				"networks":{"eth0":{"rx_bytes":10,"tx_bytes":20},"eth1":{"rx_bytes":1,"tx_bytes":2}},
				"blkio_stats":{"io_service_bytes_recursive":[{"op":"read","value":64},{"op":"write","value":128}]}}`,
			want: Usage{CPUNanos: 5000, OnlineCPUs: 4, MemUsed: 700, MemLimit: 4000, PIDs: 7, PIDLimit: 512, NetRx: 11, NetTx: 22, DiskRead: 64, DiskWrite: 128},
		},
		"cgroup v1": {
			raw: `{"memory_stats":{"usage":1000,"limit":4000,"stats":{"total_inactive_file":200}},
				"pids_stats":{"current":3,"limit":18446744073709551615},
				"blkio_stats":{"io_service_bytes_recursive":[{"op":"Read","value":5},{"op":"Write","value":6},{"op":"Total","value":11}]}}`,
			want: Usage{MemUsed: 800, MemLimit: 4000, PIDs: 3, DiskRead: 5, DiskWrite: 6},
		},
		"cache above usage": {
			raw:  `{"memory_stats":{"usage":100,"stats":{"inactive_file":500}}}`,
			want: Usage{MemUsed: 100},
		},
	} {
		t.Run(name, func(t *testing.T) {
			var stats container.StatsResponse
			if err := json.Unmarshal([]byte(tc.raw), &stats); err != nil {
				t.Fatal(err)
			}
			got := usage(stats)
			got.Read = tc.want.Read
			if got != tc.want {
				t.Fatalf("usage = %+v, want %+v", got, tc.want)
			}
		})
	}
}
