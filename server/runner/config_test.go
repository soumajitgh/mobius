package runner

import (
	"log/slog"
	"testing"
	"time"

	"github.com/soumajitgh/mobius/server/runner/protocol"
	"github.com/stretchr/testify/require"
)

func TestLoadConfig(t *testing.T) {
	values := map[string]string{
		"MOBIUS_RUNNER_TOKEN":       "test_runner_token",
		"MOBIUS_SANDBOX_ID":         "sandbox-1",
		"MOBIUS_SANDBOX_GENERATION": "3",
	}
	lookup := func(key string) (string, bool) {
		value, ok := values[key]
		return value, ok
	}
	cfg, err := LoadConfig(lookup)
	require.NoError(t, err)
	require.Equal(t, uint16(protocol.DefaultPort), cfg.Port)
	require.Equal(t, DefaultShutdownTimeout, cfg.ShutdownTimeout)
	require.Equal(t, 5*time.Second, cfg.ProcessStopTimeout)
	require.Equal(t, 2*time.Second, cfg.ProcessKillTimeout)
	require.Equal(t, slog.LevelInfo, cfg.LogLevel)
	require.Equal(t, "sandbox-1", cfg.SandboxID)
	require.EqualValues(t, 3, cfg.Generation)

	for _, tc := range []struct{ key, value string }{
		{"MOBIUS_RUNNER_TOKEN", ""},
		{"MOBIUS_RUNNER_TOKEN", "token with whitespace"},
		{"MOBIUS_SANDBOX_ID", ""},
		{"MOBIUS_SANDBOX_ID", "../sandbox"},
		{"MOBIUS_SANDBOX_GENERATION", ""},
		{"MOBIUS_SANDBOX_GENERATION", "0"},
		{"MOBIUS_SANDBOX_GENERATION", "-1"},
		{"MOBIUS_SANDBOX_GENERATION", "9223372036854775808"},
		{"MOBIUS_RUNNER_PORT", "0"},
		{"MOBIUS_RUNNER_PORT", "65536"},
		{"MOBIUS_RUNNER_SHUTDOWN_TIMEOUT", "0s"},
		{"MOBIUS_RUNNER_SHUTDOWN_TIMEOUT", "none"},
		{processStopTimeoutEnv, "0s"},
		{processKillTimeoutEnv, "soon"},
		{"MOBIUS_LOG_LEVEL", "trace"},
	} {
		t.Run(tc.key+"="+tc.value, func(t *testing.T) {
			_, err := LoadConfig(func(key string) (string, bool) {
				if key == tc.key {
					return tc.value, true
				}
				return lookup(key)
			})
			require.ErrorContains(t, err, tc.key)
			require.NotContains(t, err.Error(), values["MOBIUS_RUNNER_TOKEN"])
		})
	}
}

func TestProcessTimeoutBudget(t *testing.T) {
	for _, tc := range []struct {
		name        string
		stop, kill  string
		wantStop    time.Duration
		wantKill    time.Duration
		wantInvalid bool
	}{
		{name: "existing short Docker grace", wantStop: 3_053_571_428 * time.Nanosecond, wantKill: 1_221_428_572 * time.Nanosecond},
		{name: "explicit stop with capped default kill", stop: "3s", wantStop: 3 * time.Second, wantKill: 1275 * time.Millisecond},
		{name: "explicit kill with capped default stop", kill: "2s", wantStop: 2275 * time.Millisecond, wantKill: 2 * time.Second},
		{name: "explicit stop and kill", stop: "2s", kill: "1s", wantStop: 2 * time.Second, wantKill: time.Second},
		{name: "explicit over budget", stop: "3s", kill: "2s", wantInvalid: true},
		{name: "explicit with no room for other default", kill: "5s", wantInvalid: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			values := map[string]string{processStopTimeoutEnv: tc.stop, processKillTimeoutEnv: tc.kill}
			stop, kill, err := processTimeouts(func(key string) (string, bool) {
				value := values[key]
				return value, value != ""
			}, 4750*time.Millisecond)
			if tc.wantInvalid {
				require.ErrorContains(t, err, "MOBIUS_RUNNER_SHUTDOWN_TIMEOUT")
				return
			}
			require.NoError(t, err)
			require.Equal(t, tc.wantStop, stop)
			require.Equal(t, tc.wantKill, kill)
		})
	}
}
