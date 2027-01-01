package rest

import (
	"encoding/json"
	"net/http"
	"strings"
)

// FieldErrors maps request field or query parameter names to machine-readable
// validation failure reasons ("required", "invalid", "max", etc.).
type FieldErrors map[string]string

func (FieldErrors) Error() string { return "invalid_input" }

// Error makes a Problem the error that typed handlers return.
func (p *Problem) Error() string { return p.Code }

// GetStatus is the HTTP status of the response.
func (p *Problem) GetStatus() int { return p.Status }

// ContentType names the RFC 9457 media type.
func (p *Problem) ContentType(string) string { return "application/problem+json" }

// NewProblem is the error a typed handler returns to answer status with code.
func NewProblem(status int, code string) *Problem {
	return &Problem{Type: "about:blank", Title: http.StatusText(status), Status: status, Code: code}
}

// Invalid is the error a typed handler returns to answer 400 invalid_input.
func Invalid(fields FieldErrors) *Problem {
	m := map[string]string(fields)
	p := NewProblem(http.StatusBadRequest, "invalid_input")
	p.Title = "Invalid input"
	p.Fields = &m
	return p
}

// WriteProblem writes an RFC 9457 Problem Details JSON response.
func WriteProblem(w http.ResponseWriter, status int, code string) {
	SendProblem(w, NewProblem(status, code))
}

// SendProblem writes p as a response.
func SendProblem(w http.ResponseWriter, p *Problem) {
	w.Header().Set("Content-Type", p.ContentType(""))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(p.Status)
	_ = json.NewEncoder(w).Encode(p)
}

// Trimmed returns s without surrounding space, or "" when s is nil.
func Trimmed(s *string) string {
	if s == nil {
		return ""
	}
	return strings.TrimSpace(*s)
}

// TrimmedPtr returns s without surrounding space, or nil when s is nil.
func TrimmedPtr(s *string) *string {
	if s == nil {
		return nil
	}
	v := strings.TrimSpace(*s)
	return &v
}

// Problem is an RFC 9457 error response.
type Problem struct {
	Code   string             `json:"code"`
	Fields *map[string]string `json:"fields,omitempty"`
	Status int                `json:"status"`
	Title  string             `json:"title"`
	Type   string             `json:"type"`
}
