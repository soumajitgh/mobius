package agent

import (
	"testing"
	"time"

	"github.com/soumajitgh/mobius/server/internal/config"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
	"github.com/stretchr/testify/require"
)

func TestResolveApprovedAgentImage(t *testing.T) {
	settings := map[string]string{
		"MOBIUS_OPENCODE_SANDBOX_IMAGE": "mobius-sandbox-opencode:fixture",
		"MOBIUS_AGENT_MODEL_API_KEY":    "fixture-only",
		"MOBIUS_SECRET_TOKEN":           "control-plane-only",
	}
	lookup := func(key string) (string, bool) { value, ok := settings[key]; return value, ok }
	images := LoadImages(lookup)
	spec, err := images.Resolve("opencode", sandbox.SandboxSpec{Image: "from-a-request", Network: sandbox.NetworkPrivate})
	require.NoError(t, err)
	require.Equal(t, settings["MOBIUS_OPENCODE_SANDBOX_IMAGE"], spec.Image)
	require.Equal(t, sandbox.NetworkPrivate, spec.Network)
	_, err = images.Resolve("codex", spec)
	require.Error(t, err)

	cfg, err := images.ConfigureDocker(config.DockerSandbox{
		DeploymentID: "mobius-test", Host: "unix:///var/run/docker.sock", Platform: "linux/amd64",
		Image: "base:dev", Nofile: 1024, Timeout: time.Minute, StopGrace: time.Second,
	}, lookup)
	require.NoError(t, err)
	require.ElementsMatch(t, []string{"base:dev", spec.Image}, cfg.Policy().ApprovedImages)
	require.Empty(t, cfg.RunnerEnvironment["base:dev"])
	require.Equal(t, []string{"MOBIUS_AGENT_MODEL_API_KEY=fixture-only"}, cfg.RunnerEnvironment[spec.Image])
}
