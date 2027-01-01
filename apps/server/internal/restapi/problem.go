package restapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/soumajitgh/mobius/apps/server/internal/identity"
)

// fieldErrors maps request field or query parameter names to machine-readable
// validation failure reasons ("required", "invalid", "max", etc.).
type fieldErrors map[string]string

func (fieldErrors) Error() string { return "invalid_input" }

// Error makes a Problem the error that typed handlers return.
func (p *Problem) Error() string { return p.Code }

// GetStatus is the HTTP status of the response.
func (p *Problem) GetStatus() int { return p.Status }

// ContentType names the RFC 9457 media type.
func (p *Problem) ContentType(string) string { return "application/problem+json" }

// problem is the error a typed handler returns to answer status with code.
func problem(status int, code string) *Problem {
	return &Problem{Type: "about:blank", Title: http.StatusText(status), Status: status, Code: code}
}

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

func writeProblem(w http.ResponseWriter, p *Problem) {
	w.Header().Set("Content-Type", p.ContentType(""))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(p.Status)
	_ = json.NewEncoder(w).Encode(p)
}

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

type Problem struct {
	Code   string             `json:"code"`
	Fields *map[string]string `json:"fields,omitempty"`
	Status int                `json:"status"`
	Title  string             `json:"title"`
	Type   string             `json:"type"`
}
