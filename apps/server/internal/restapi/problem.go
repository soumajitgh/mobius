package restapi

import (
	"errors"
	"net/http"
	"strings"

	"github.com/soumajitgh/mobius/apps/server/internal/identity"
	"github.com/soumajitgh/mobius/apps/server/internal/restapi/middleware"
)

// fieldErrors maps request field or query parameter names to machine-readable
// validation failure reasons ("required", "invalid", "max", etc.).
type fieldErrors map[string]string

func (fieldErrors) Error() string { return "invalid_input" }

type Problem = middleware.Problem

func problem(status int, code string) *Problem { return middleware.NewProblem(status, code) }

// invalid is the error a typed handler returns to answer 400 invalid_input.
func invalid(fields fieldErrors) *Problem {
	m := map[string]string(fields)
	p := problem(http.StatusBadRequest, "invalid_input")
	p.Title = "Invalid input"
	p.Fields = &m
	return p
}

// WriteProblem writes an RFC 9457 Problem Details JSON response.
func WriteProblem(w http.ResponseWriter, status int, code string) {
	writeProblem(w, problem(status, code))
}

func writeProblem(w http.ResponseWriter, p *Problem) { p.Write(w) }

func identityError(err error, conflictCode string) error {
	var fields identity.Fields
	switch {
	case errors.As(err, &fields):
		return invalid(fieldErrors(fields))
	case errors.Is(err, identity.ErrMissing):
		return problem(http.StatusNotFound, "not_found")
	case errors.Is(err, identity.ErrConflict):
		if conflictCode == "" {
			conflictCode = "conflict"
		}
		return problem(http.StatusConflict, conflictCode)
	case errors.Is(err, identity.ErrDenied):
		return problem(http.StatusUnauthorized, "invalid_credentials")
	default:
		return problem(http.StatusInternalServerError, "internal_error")
	}
}

func trimmed(s *string) string {
	if s == nil {
		return ""
	}
	return strings.TrimSpace(*s)
}

func trimmedPtr(s *string) *string {
	if s == nil {
		return nil
	}
	v := strings.TrimSpace(*s)
	return &v
}
