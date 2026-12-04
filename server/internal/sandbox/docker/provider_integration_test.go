//go:build integration

package docker

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/containerd/errdefs"
	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
	"github.com/soumajitgh/mobius/server/tests/contract"
	"github.com/soumajitgh/mobius/server/tests/testutil"
	"github.com/stretchr/testify/require"
)

func dockerFixture(t *testing.T) *testutil.DockerFixture {
	t.Helper()
	return testutil.NewDockerFixture(t, New)
}

func TestDockerContract(t *testing.T) {
	contract.RunSandbox(t, func(t *testing.T, count int) (sandbox.Provider, []sandbox.SandboxSpec) {
		f := dockerFixture(t)
		specs := make([]sandbox.SandboxSpec, count)
		for i := range specs {
			specs[i] = f.NewSpec(t)
		}
		return f.Provider, specs
	})
}

func TestDockerLifecycle(t *testing.T) {
	f := dockerFixture(t)
	spec := f.NewSpec(t)
	runtime := createDockerSandbox(t, f, spec, false)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()

	created := inspectDocker(t, f, runtime.ExternalID)
	require.Equal(t, container.StateCreated, created.State.Status)
	require.Equal(t, "10001:10001", created.Config.User)
	require.Equal(t, "/workspace", created.Config.WorkingDir)
	require.Equal(t, "true", created.Config.Labels[labelManaged])
	require.Equal(t, f.DeploymentID, created.Config.Labels[labelDeployment])
	require.Equal(t, spec.ID, created.Config.Labels[labelSandbox])
	require.Equal(t, spec.WorkspaceID, created.Config.Labels[labelWorkspace])
	require.Equal(t, spec.SessionID, created.Config.Labels[labelSession])
	require.Equal(t, "1", created.Config.Labels[labelGeneration])
	require.Regexp(t, "^[a-f0-9]{64}$", created.Config.Labels[labelSpec])

	host := created.HostConfig
	require.Zero(t, host.NanoCPUs)
	require.Zero(t, host.Memory)
	// Docker may normalize an omitted PID limit to a non-positive value.
	if host.PidsLimit != nil {
		require.LessOrEqual(t, *host.PidsLimit, int64(0))
	}
	require.Contains(t, host.Ulimits, &container.Ulimit{Name: "nofile", Soft: 65_536, Hard: 65_536})
	require.NoError(t, checkIsolation(created))
	require.Empty(t, host.PortBindings)
	require.NoError(t, f.Provider.Start(ctx, spec.ID))
	require.Equal(t, container.StateRunning, inspectDocker(t, f, runtime.ExternalID).State.Status)
	require.NoError(t, f.Provider.Stop(ctx, spec.ID))
	require.Equal(t, container.StateExited, inspectDocker(t, f, runtime.ExternalID).State.Status)
	require.NoError(t, f.Provider.Start(ctx, spec.ID))
	require.Equal(t, container.StateRunning, inspectDocker(t, f, runtime.ExternalID).State.Status)
	require.NoError(t, f.Provider.Destroy(ctx, spec.ID))
	_, err := f.Engine.ContainerInspect(ctx, runtime.ExternalID, client.ContainerInspectOptions{})
	require.True(t, errdefs.IsNotFound(err), "expected Docker container to be removed, got %v", err)
}

func createDockerSandbox(t *testing.T, f *testutil.DockerFixture, spec sandbox.SandboxSpec, start bool) *sandbox.Runtime {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	runtime, err := f.Provider.Create(ctx, spec)
	require.NoError(t, err)
	require.NotNil(t, runtime)
	if start {
		require.NoError(t, f.Provider.Start(ctx, spec.ID))
	}
	return runtime
}

func inspectDocker(t *testing.T, f *testutil.DockerFixture, id string) container.InspectResponse {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	result, err := f.Engine.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	require.NoError(t, err)
	return result.Container
}

func execDocker(t *testing.T, f *testutil.DockerFixture, id string, args ...string) (int, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	command, err := f.Engine.ExecCreate(ctx, id, client.ExecCreateOptions{
		Cmd: args, AttachStdout: true, AttachStderr: true,
	})
	require.NoError(t, err)
	output, err := f.Engine.ExecAttach(ctx, command.ID, client.ExecAttachOptions{})
	require.NoError(t, err)
	defer output.Close()
	stop := context.AfterFunc(ctx, output.Close)
	defer stop()
	var logs bytes.Buffer
	_, err = stdcopy.StdCopy(&logs, &logs, output.Reader)
	require.NoError(t, err)
	result, err := f.Engine.ExecInspect(ctx, command.ID, client.ExecInspectOptions{})
	require.NoError(t, err)
	require.False(t, result.Running)
	return result.ExitCode, logs.String()
}

func runDocker(t *testing.T, f *testutil.DockerFixture, id string, cmd ...string) string {
	t.Helper()
	code, output := execDocker(t, f, id, cmd...)
	require.Zero(t, code, "%v: %s", cmd, output)
	return output
}

func requireDockerInventory(t *testing.T, f *testutil.DockerFixture, expected ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	filter := make(client.Filters).Add("label", labelDeployment+"="+f.DeploymentID)
	inventory, err := f.Engine.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: filter})
	require.NoError(t, err)
	var ids []string
	for _, item := range inventory.Items {
		ids = append(ids, item.ID)
	}
	require.ElementsMatch(t, expected, ids)
}
