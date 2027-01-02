package httpkit

import (
	"net/http"
	"strings"

	"github.com/soumajitgh/mobius/apps/server/internal/httpkit/middleware"
)

// FieldErrors maps request field or query parameter names to machine-readable
// validation failure reasons ("required", "invalid", "max", etc.).
type FieldErrors map[string]string

func (FieldErrors) Error() string { return "invalid_input" }

// Problem is an RFC 9457 Problem Details response.
type Problem = middleware.Problem

// NewProblem constructs a Problem with the given status and machine-readable code.
func NewProblem(status int, code string) *Problem { return middleware.NewProblem(status, code) }

// Invalid is the error a typed handler returns to answer 400 invalid_input.
func Invalid(fields FieldErrors) *Problem {
	m := map[string]string(fields)
	p := FailureInvalidInput.Problem()
	p.Title = "Invalid input"
	p.Fields = &m
	return p
}

// WriteProblem writes an RFC 9457 Problem Details JSON response.
func WriteProblem(w http.ResponseWriter, status int, code string) {
	NewProblem(status, code).Write(w)
}

// Trimmed returns the trimmed string or "" if s is nil.
func Trimmed(s *string) string {
	if s == nil {
		return ""
	}
	return strings.TrimSpace(*s)
}

// TrimmedPtr returns a pointer to the trimmed string or nil if s is nil.
func TrimmedPtr(s *string) *string {
	if s == nil {
		return nil
	}
	v := strings.TrimSpace(*s)
	return &v
}
