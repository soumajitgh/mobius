package runner

import (
	"log/slog"
	"testing"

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
