package docker

import (
	"maps"
	"testing"
	"time"

	"github.com/soumajitgh/mobius/server/internal/config"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
	"github.com/stretchr/testify/require"
)

func loadSandboxConfig(settings map[string]string) (config.DockerSandbox, error) {
	values := map[string]string{"MOBIUS_SANDBOX_DEPLOYMENT_ID": "unit-deployment"}
	maps.Copy(values, settings)
	return config.LoadDockerSandbox(func(key string) (string, bool) {
		value, ok := values[key]
		return value, ok
	})
}

func TestDockerSandboxConfigDefaults(t *testing.T) {
	cfg, err := loadSandboxConfig(nil)
	require.NoError(t, err)
	require.Equal(t, config.DockerSandbox{
		DeploymentID: "unit-deployment",
		Host:         "unix:///var/run/docker.sock",
		Image:        "mobius-sandbox:dev",
		Platform:     "linux/amd64",
		Nofile:       65_536,
		Timeout:      120 * time.Second,
		StopGrace:    30 * time.Second,
	}, cfg)
	require.Equal(t, sandbox.Policy{ApprovedImages: []string{cfg.Image}}, cfg.Policy())
}

func TestDockerSandboxConfigCustomSettings(t *testing.T) {
	cfg, err := loadSandboxConfig(map[string]string{
		"MOBIUS_DOCKER_HOST":               "unix:///tmp/unit-engine.sock",
		"MOBIUS_SANDBOX_IMAGE":             "sandbox:test",
		"MOBIUS_SANDBOX_PLATFORM":          "linux/arm64",
		"MOBIUS_SANDBOX_CPU_MILLICORES":    "2000",
		"MOBIUS_SANDBOX_MEMORY_BYTES":      "268435456",
		"MOBIUS_SANDBOX_PIDS_LIMIT":        "128",
		"MOBIUS_SANDBOX_NOFILE_LIMIT":      "8192",
		"MOBIUS_SANDBOX_OPERATION_TIMEOUT": "45s",
		"MOBIUS_SANDBOX_STOP_TIMEOUT":      "5s",
	})
	require.NoError(t, err)
	limits := sandbox.ResourceLimits{CPUMillicores: 2_000, MemoryBytes: 256 << 20, PIDsLimit: 128}
	require.Equal(t, config.DockerSandbox{
		DeploymentID: "unit-deployment", Host: "unix:///tmp/unit-engine.sock", Image: "sandbox:test",
		Platform: "linux/arm64", Limits: limits, Nofile: 8_192, Timeout: 45 * time.Second, StopGrace: 5 * time.Second,
	}, cfg)
	require.Equal(t, sandbox.Policy{ApprovedImages: []string{"sandbox:test"}, Limits: limits}, cfg.Policy())
}

func TestDockerSandboxConfigRejectsInvalidSettings(t *testing.T) {
	for _, tc := range []struct {
		name, key, value, want string
	}{
		{"empty deployment", "MOBIUS_SANDBOX_DEPLOYMENT_ID", "", "MOBIUS_SANDBOX_DEPLOYMENT_ID"},
		{"malformed deployment", "MOBIUS_SANDBOX_DEPLOYMENT_ID", "bad/deployment", "MOBIUS_SANDBOX_DEPLOYMENT_ID"},
		{"remote daemon", "MOBIUS_DOCKER_HOST", "tcp://example.invalid:2375", "local Unix socket"},
		{"socket at root", "MOBIUS_DOCKER_HOST", "unix:///", "local Unix socket"},
		{"socket query", "MOBIUS_DOCKER_HOST", "unix:///tmp/engine.sock?", "local Unix socket"},
		{"empty image", "MOBIUS_SANDBOX_IMAGE", "", "image reference"},
		{"unsupported platform", "MOBIUS_SANDBOX_PLATFORM", "windows/amd64", "linux/amd64 or linux/arm64"},
		{"negative CPU", "MOBIUS_SANDBOX_CPU_MILLICORES", "-1", "nonnegative integer"},
		{"negative memory", "MOBIUS_SANDBOX_MEMORY_BYTES", "-1", "nonnegative integer"},
		{"negative PIDs", "MOBIUS_SANDBOX_PIDS_LIMIT", "-1", "nonnegative integer"},
		{"overflowing memory", "MOBIUS_SANDBOX_MEMORY_BYTES", "9223372036854775808", "nonnegative integer"},
		{"zero open file limit", "MOBIUS_SANDBOX_NOFILE_LIMIT", "0", "open file limit must be positive"},
		{"malformed timeout", "MOBIUS_SANDBOX_OPERATION_TIMEOUT", "120", "must be a duration"},
		{"malformed stop timeout", "MOBIUS_SANDBOX_STOP_TIMEOUT", "soon", "must be a duration"},
		{"zero timeout", "MOBIUS_SANDBOX_OPERATION_TIMEOUT", "0s", "less than the operation timeout"},
		{"negative timeout", "MOBIUS_SANDBOX_OPERATION_TIMEOUT", "-1s", "less than the operation timeout"},
		{"equal timeouts", "MOBIUS_SANDBOX_OPERATION_TIMEOUT", "30s", "less than the operation timeout"},
		{"zero stop timeout", "MOBIUS_SANDBOX_STOP_TIMEOUT", "0s", "positive whole number of seconds"},
		{"fractional stop timeout", "MOBIUS_SANDBOX_STOP_TIMEOUT", "1500ms", "positive whole number of seconds"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := loadSandboxConfig(map[string]string{tc.key: tc.value})
			require.ErrorContains(t, err, tc.want)
		})
	}
}

func TestNewRejectsDirectlyConfiguredNegativeResources(t *testing.T) {
	for _, limits := range []sandbox.ResourceLimits{{CPUMillicores: -1}, {MemoryBytes: -1}, {PIDsLimit: -1}} {
		cfg, err := loadSandboxConfig(nil)
		require.NoError(t, err)
		cfg.Limits = limits
		provider, err := New(t.Context(), cfg)
		require.ErrorContains(t, err, "resource limits must be nonnegative")
		require.Nil(t, provider)
	}
}
