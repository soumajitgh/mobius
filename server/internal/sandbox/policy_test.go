package sandbox_test

import (
	"testing"

	"github.com/soumajitgh/mobius/server/internal/sandbox"
	"github.com/stretchr/testify/require"
)

const approvedImage = "mobius-sandbox:test"

func validSpec() sandbox.SandboxSpec {
	return sandbox.SandboxSpec{
		ID:          "sandbox-1",
		WorkspaceID: "workspace.1",
		SessionID:   "session_1",
		Generation:  1,
		Image:       approvedImage,
		Storage: sandbox.StorageConfig{
			WorkspaceRef:    "Workspace.1",
			SessionStateRef: "Session_1",
		},
	}
}

func sandboxPolicy() sandbox.Policy {
	return sandbox.Policy{
		ApprovedImages: []string{approvedImage},
		Limits:         sandbox.ResourceLimits{CPUMillicores: 500, MemoryBytes: 64 << 20, PIDsLimit: 32},
	}
}

func TestPolicyAppliesDefaults(t *testing.T) {
	policy := sandboxPolicy()
	spec := validSpec()
	applied, err := policy.Apply(spec)
	require.NoError(t, err)
	want := spec
	want.Resources = policy.Limits
	want.Network = sandbox.NetworkDisabled
	require.Equal(t, want, applied)

	spec.Resources = sandbox.ResourceLimits{CPUMillicores: 250, PIDsLimit: policy.Limits.PIDsLimit}
	spec.Network = sandbox.NetworkRestricted
	applied, err = policy.Apply(spec)
	require.NoError(t, err)
	want = spec
	want.Resources.MemoryBytes = policy.Limits.MemoryBytes
	require.Equal(t, want, applied)
}

func TestPolicyAllowsUnspecifiedLimits(t *testing.T) {
	policy := sandbox.Policy{ApprovedImages: []string{approvedImage}}
	spec := validSpec()
	spec.Network = sandbox.NetworkDisabled
	result, err := policy.Apply(spec)
	require.NoError(t, err)
	require.Equal(t, spec, result)

	spec.Resources = sandbox.ResourceLimits{CPUMillicores: 1000, MemoryBytes: 128 << 20, PIDsLimit: 64}
	result, err = policy.Apply(spec)
	require.NoError(t, err)
	require.Equal(t, spec, result)
}

type rejectedSpec struct {
	name   string
	change func(*sandbox.SandboxSpec)
	err    error
}

func rejectedSpecs() []rejectedSpec {
	return []rejectedSpec{
		{"missing ID", func(s *sandbox.SandboxSpec) { s.ID = "" }, sandbox.ErrInvalidSpec},
		{"malformed ID", func(s *sandbox.SandboxSpec) { s.ID = "a/b" }, sandbox.ErrInvalidSpec},
		{"missing workspace", func(s *sandbox.SandboxSpec) { s.WorkspaceID = "" }, sandbox.ErrInvalidSpec},
		{"malformed workspace", func(s *sandbox.SandboxSpec) { s.WorkspaceID = "a b" }, sandbox.ErrInvalidSpec},
		{"missing session", func(s *sandbox.SandboxSpec) { s.SessionID = "" }, sandbox.ErrInvalidSpec},
		{"malformed session", func(s *sandbox.SandboxSpec) { s.SessionID = "-session" }, sandbox.ErrInvalidSpec},
		{"missing generation", func(s *sandbox.SandboxSpec) { s.Generation = 0 }, sandbox.ErrInvalidSpec},
		{"negative generation", func(s *sandbox.SandboxSpec) { s.Generation = -1 }, sandbox.ErrInvalidSpec},
		{"missing image", func(s *sandbox.SandboxSpec) { s.Image = "" }, sandbox.ErrInvalidSpec},
		{"image with whitespace", func(s *sandbox.SandboxSpec) { s.Image += "\u00a0" }, sandbox.ErrInvalidSpec},
		{"image with control character", func(s *sandbox.SandboxSpec) { s.Image += "\x00" }, sandbox.ErrInvalidSpec},
		{"unapproved image tag", func(s *sandbox.SandboxSpec) { s.Image = "mobius-sandbox:other" }, sandbox.ErrPolicyViolation},
		{"missing workspace storage", func(s *sandbox.SandboxSpec) { s.Storage.WorkspaceRef = "" }, sandbox.ErrInvalidSpec},
		{"workspace storage path", func(s *sandbox.SandboxSpec) { s.Storage.WorkspaceRef = "/host/workspace" }, sandbox.ErrInvalidSpec},
		{"missing session storage", func(s *sandbox.SandboxSpec) { s.Storage.SessionStateRef = "" }, sandbox.ErrInvalidSpec},
		{"session storage traversal", func(s *sandbox.SandboxSpec) { s.Storage.SessionStateRef = "../session" }, sandbox.ErrInvalidSpec},
		{"negative CPU", func(s *sandbox.SandboxSpec) { s.Resources.CPUMillicores = -1 }, sandbox.ErrInvalidSpec},
		{"negative memory", func(s *sandbox.SandboxSpec) { s.Resources.MemoryBytes = -1 }, sandbox.ErrInvalidSpec},
		{"negative PIDs", func(s *sandbox.SandboxSpec) { s.Resources.PIDsLimit = -1 }, sandbox.ErrInvalidSpec},
		{"excess CPU", func(s *sandbox.SandboxSpec) { s.Resources.CPUMillicores = 501 }, sandbox.ErrPolicyViolation},
		{"excess memory", func(s *sandbox.SandboxSpec) { s.Resources.MemoryBytes = (64 << 20) + 1 }, sandbox.ErrPolicyViolation},
		{"excess PIDs", func(s *sandbox.SandboxSpec) { s.Resources.PIDsLimit = 33 }, sandbox.ErrPolicyViolation},
		{"unknown network", func(s *sandbox.SandboxSpec) { s.Network = "public" }, sandbox.ErrInvalidSpec},
	}
}

func TestPolicyRejectsInvalidSpecs(t *testing.T) {
	policy := sandboxPolicy()
	for _, test := range rejectedSpecs() {
		t.Run(test.name, func(t *testing.T) {
			spec := validSpec()
			test.change(&spec)
			result, err := policy.Apply(spec)
			require.ErrorIs(t, err, test.err)
			require.Zero(t, result)
		})
	}
}
