package restapi

import (
	"errors"
	"net/http"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/identity"
)

func identityError(err error, conflictCode string) error {
	var fields identity.Fields
	switch {
	case errors.As(err, &fields):
		return invalid(fieldErrors(fields))
	case errors.Is(err, identity.ErrMissing):
		return failureNotFound.problem()
	case errors.Is(err, identity.ErrConflict):
		if conflictCode == "" {
			conflictCode = "conflict"
		}
		return problem(http.StatusConflict, conflictCode)
	case errors.Is(err, identity.ErrDenied):
		return failureInvalidCredentials.problem()
	default:
		return failureInternalError.problem()
	}
}
