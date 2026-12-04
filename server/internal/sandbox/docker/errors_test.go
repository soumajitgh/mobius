package docker

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/containerd/errdefs"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
	"github.com/stretchr/testify/require"
)

func TestEngineErrorTranslation(t *testing.T) {
	for _, tc := range []struct {
		name        string
		cause, want error
	}{
		{"resource missing", errdefs.ErrNotFound, sandbox.ErrNotFound},
		{"name conflict", errdefs.ErrConflict, sandbox.ErrConflict},
		{"state precondition", errdefs.ErrFailedPrecondition, sandbox.ErrInvalidState},
		{"connection failure", errors.New("connection refused"), sandbox.ErrUnavailable},
		{"invalid configuration", errdefs.ErrInvalidArgument, sandbox.ErrInvalidSpec},
		{"ownership mismatch", errdefs.ErrPermissionDenied, sandbox.ErrPolicyViolation},
		{"unauthorized", errdefs.ErrUnauthenticated, sandbox.ErrPolicyViolation},
		{"unsupported operation", errdefs.ErrNotImplemented, sandbox.ErrUnsupported},
		{"context canceled", context.Canceled, context.Canceled},
		{"deadline exceeded", context.DeadlineExceeded, context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cause := fmt.Errorf("private engine detail: %w", tc.cause)
			err := engineError(t.Context(), "inspect", cause)
			require.ErrorIs(t, err, tc.want)
			require.ErrorIs(t, err, cause)
			require.EqualError(t, err, "docker inspect: "+tc.want.Error())
		})
	}
	require.NoError(t, engineError(t.Context(), "inspect", nil))
}

func TestEngineErrorPreservesContextOnTransportFailure(t *testing.T) {
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	expired, cancelExpired := context.WithDeadline(t.Context(), time.Unix(1, 0))
	defer cancelExpired()
	transport := errors.New("failed to communicate with daemon")

	for _, ctx := range []context.Context{canceled, expired} {
		require.ErrorIs(t, engineError(ctx, "inspect", transport), ctx.Err())
		require.ErrorIs(t, engineError(ctx, "inspect", transport), transport)
	}
}
