package contract_test

import (
	"strconv"
	"testing"

	"github.com/soumajitgh/mobius/server/internal/sandbox"
	"github.com/soumajitgh/mobius/server/tests/contract"
	"github.com/soumajitgh/mobius/server/tests/testutil"
)

func TestFakeSandboxContract(t *testing.T) {
	contract.RunSandbox(t, func(_ *testing.T, count int) (sandbox.Provider, []sandbox.SandboxSpec) {
		specs := make([]sandbox.SandboxSpec, count)
		for i := range specs {
			suffix := strconv.Itoa(i + 1)
			specs[i] = sandbox.SandboxSpec{
				ID:          "sandbox-" + suffix,
				WorkspaceID: "workspace-" + suffix,
				SessionID:   "session-" + suffix,
				Generation:  1,
				Image:       "mobius-sandbox:test",
				Resources:   sandbox.ResourceLimits{CPUMillicores: 500, MemoryBytes: 64 << 20, PIDsLimit: 32},
				Storage: sandbox.StorageConfig{
					WorkspaceRef:    "workspace-storage-" + suffix,
					SessionStateRef: "session-storage-" + suffix,
				},
				Network: sandbox.NetworkDisabled,
			}
		}
		return testutil.NewFakeProvider("fake"), specs
	})
}
