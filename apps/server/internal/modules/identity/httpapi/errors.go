package httpapi

import (
	"errors"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	"net/http"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/identity"
)

func identityError(err error, conflictCode string) error {
	var fields identity.Fields
	switch {
	case errors.As(err, &fields):
		return httpkit.Invalid(httpkit.FieldErrors(fields))
	case errors.Is(err, identity.ErrMissing):
		return httpkit.FailureNotFound.Problem()
	case errors.Is(err, identity.ErrConflict):
		if conflictCode == "" {
			conflictCode = "conflict"
		}
		return httpkit.NewProblem(http.StatusConflict, conflictCode)
	case errors.Is(err, identity.ErrDenied):
		return httpkit.FailureInvalidCredentials.Problem()
	default:
		return httpkit.FailureInternalError.Problem()
	}
}
