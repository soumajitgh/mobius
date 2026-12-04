package docker

import (
	"context"
	"errors"

	"github.com/containerd/errdefs"
	"github.com/soumajitgh/mobius/server/internal/sandbox"
)

// Keep Engine details available to internal diagnostics without including
// Docker paths and identifiers in the formatted error.
type dockerError struct {
	op    string
	kind  error
	cause error
}

func (e dockerError) Error() string { return "docker " + e.op + ": " + e.kind.Error() }

func (e dockerError) Unwrap() []error { return []error{e.kind, e.cause} }

func engineError(ctx context.Context, op string, err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return dockerError{op, errContext(err), err}
	case errdefs.IsNotFound(err):
		return dockerError{op, sandbox.ErrNotFound, err}
	case errdefs.IsConflict(err):
		return dockerError{op, sandbox.ErrConflict, err}
	case errdefs.IsFailedPrecondition(err):
		return dockerError{op, sandbox.ErrInvalidState, err}
	case errdefs.IsInvalidArgument(err):
		return dockerError{op, sandbox.ErrInvalidSpec, err}
	case errdefs.IsPermissionDenied(err), errdefs.IsUnauthorized(err):
		return dockerError{op, sandbox.ErrPolicyViolation, err}
	case errdefs.IsNotImplemented(err):
		return dockerError{op, sandbox.ErrUnsupported, err}
	}
	if cause := ctx.Err(); cause != nil {
		return dockerError{op, cause, err}
	}
	return dockerError{op, sandbox.ErrUnavailable, err}
}

func errContext(err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return context.DeadlineExceeded
	}
	return context.Canceled
}
