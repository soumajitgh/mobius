//go:build integration

package docker

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
	"github.com/soumajitgh/mobius/server/tests/testutil"
	"github.com/stretchr/testify/require"
)

const integrationMemoryLimit = 256 << 20

func limitedDockerSpec(t *testing.T, f *testutil.DockerFixture) sandbox.SandboxSpec {
	t.Helper()
	spec := f.NewSpec(t)
	spec.Resources = sandbox.ResourceLimits{CPUMillicores: 500, MemoryBytes: integrationMemoryLimit, PIDsLimit: 64}
	return spec
}

func TestDockerResourceLimits(t *testing.T) {
	f := dockerFixture(t)
	runtime := createDockerSandbox(t, f, limitedDockerSpec(t, f), false)
	resources := inspectDocker(t, f, runtime.ExternalID).HostConfig.Resources
	require.Equal(t, int64(500_000_000), resources.NanoCPUs)
	require.Equal(t, int64(integrationMemoryLimit), resources.Memory)
	require.NotNil(t, resources.PidsLimit)
	require.Equal(t, int64(64), *resources.PidsLimit)
	require.Contains(t, resources.Ulimits, &container.Ulimit{Name: "nofile", Soft: 65_536, Hard: 65_536})
}

func TestDockerResourceEnforcement(t *testing.T) {
	f := dockerFixture(t)
	spec := limitedDockerSpec(t, f)
	runtime := createDockerSandbox(t, f, spec, false)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	// Disable swap for this disposable runtime so the memory probe can check
	// the requested RAM limit with a small, fixed allocation above it.
	_, err := f.Engine.ContainerUpdate(ctx, runtime.ExternalID, client.ContainerUpdateOptions{
		Resources: &container.Resources{Memory: integrationMemoryLimit, MemorySwap: integrationMemoryLimit},
	})
	require.NoError(t, err)
	require.NoError(t, f.Provider.Start(ctx, spec.ID))

	runDocker(t, f, runtime.ExternalID, "sh", "-ec", `
		if [ -f /sys/fs/cgroup/cpu.max ]; then
			read quota period < /sys/fs/cgroup/cpu.max
			memory=$(cat /sys/fs/cgroup/memory.max)
			pids=$(cat /sys/fs/cgroup/pids.max)
		else
			quota=$(cat /sys/fs/cgroup/cpu/cpu.cfs_quota_us)
			period=$(cat /sys/fs/cgroup/cpu/cpu.cfs_period_us)
			memory=$(cat /sys/fs/cgroup/memory/memory.limit_in_bytes)
			pids=$(cat /sys/fs/cgroup/pids/pids.max)
		fi
		test "$((quota * 2))" -eq "$period"
		test "$memory" -eq 268435456
		test "$pids" -eq 64
		test "$(ulimit -Sn)" -eq 65536
		test "$(ulimit -Hn)" -eq 65536
	`)

	// Keep the process probe below 70 children, and terminate them even when
	// an assertion fails. The sandbox and its test-owned storage are disposable.
	runDocker(t, f, runtime.ExternalID, "python3", "-c", `
import errno, pathlib, signal, subprocess

signal.alarm(12)
root = pathlib.Path("/sys/fs/cgroup")
group = root if (root / "pids.events").is_file() else root / "pids"
events = group / "pids.events"
assert (group / "pids.max").read_text().strip() == "64"
before = int(dict(line.split() for line in events.read_text().splitlines())["max"])
children = []
try:
    for _ in range(65):
        try:
            children.append(subprocess.Popen(["sleep", "10"]))
        except OSError as error:
            assert error.errno == errno.EAGAIN, error
            break
    else:
        raise AssertionError("no PID limit rejection")
    assert len(children) > 0
    after = int(dict(line.split() for line in events.read_text().splitlines())["max"])
    assert after > before, (before, after)
finally:
    for child in children:
        child.terminate()
    for child in children:
        child.wait(timeout=2)
`)

	before := memoryLimitEvents(t, f, runtime.ExternalID)
	code, output := execDocker(t, f, runtime.ExternalID, "python3", "-c", `
import pathlib, signal

signal.alarm(12)
root = pathlib.Path("/sys/fs/cgroup")
if (root / "memory.max").is_file():
    assert (root / "memory.max").read_text().strip() == "268435456"
    swap = root / "memory.swap.max"
    assert not swap.exists() or swap.read_text().strip() == "0"
else:
    group = root / "memory"
    assert (group / "memory.limit_in_bytes").read_text().strip() == "268435456"
    memsw = group / "memory.memsw.limit_in_bytes"
    assert not memsw.exists() or memsw.read_text().strip() == "268435456"
blocks = []
try:
    for _ in range(18):
        block = bytearray(16 * 1024 * 1024)
        for offset in range(0, len(block), 4096):
            block[offset] = 1
        blocks.append(block)
except MemoryError:
    raise SystemExit(42)
raise AssertionError("the bounded allocation exceeded the memory limit")
`)
	require.Contains(t, []int{137, 42}, code, "expected a cgroup memory failure: %s", output)
	require.Greater(t, memoryLimitEvents(t, f, runtime.ExternalID), before)
}

func memoryLimitEvents(t *testing.T, f *testutil.DockerFixture, id string) int64 {
	t.Helper()
	raw := runDocker(t, f, id, "sh", "-ec", `
		if [ -f /sys/fs/cgroup/memory.events ]; then
			awk '$1 == "oom_kill" || $1 == "oom" { events += $2 } END { print events + 0 }' /sys/fs/cgroup/memory.events
		else
			cat /sys/fs/cgroup/memory/memory.failcnt
		fi
	`)
	count, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	require.NoError(t, err)
	return count
}
