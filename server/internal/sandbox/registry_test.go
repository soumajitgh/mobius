package sandbox_test

import (
	"testing"

	"github.com/soumajitgh/mobius/server/internal/sandbox"
	"github.com/soumajitgh/mobius/server/tests/testutil"
	"github.com/stretchr/testify/require"
)

func TestRegistry(t *testing.T) {
	var registry sandbox.Registry
	require.Empty(t, registry.List())

	provider, err := registry.Get("missing")
	require.ErrorIs(t, err, sandbox.ErrUnsupported)
	require.Nil(t, provider)

	first := testutil.NewFakeProvider("second")
	require.NoError(t, registry.Register(first))
	require.NoError(t, registry.Register(testutil.NewFakeProvider("first")))
	require.Equal(t, []string{"first", "second"}, registry.List())

	require.ErrorIs(t, registry.Register(testutil.NewFakeProvider("second")), sandbox.ErrAlreadyExists)
	provider, err = registry.Get("second")
	require.NoError(t, err)
	require.Same(t, first, provider)
}

func TestRegistryRejectsInvalidProviders(t *testing.T) {
	var registry sandbox.Registry
	require.ErrorContains(t, registry.Register(nil), "provider is required")
	for _, name := range []string{"", "has a space", "../path"} {
		require.ErrorContains(t, registry.Register(testutil.NewFakeProvider(name)), "invalid sandbox provider name")
	}
	require.Empty(t, registry.List())
}
