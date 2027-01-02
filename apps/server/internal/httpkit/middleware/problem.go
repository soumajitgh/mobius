package middleware

import (
	"encoding/json"
	"net/http"
)

type Problem struct {
	Code   string             `json:"code"`
	Fields *map[string]string `json:"fields,omitempty"`
	Status int                `json:"status"`
	Title  string             `json:"title"`
	Type   string             `json:"type"`
}

// Error makes a Problem the error that typed handlers return.
func (p *Problem) Error() string { return p.Code }

// GetStatus is the HTTP status of the response.
func (p *Problem) GetStatus() int { return p.Status }

// ContentType names the RFC 9457 media type.
func (p *Problem) ContentType(string) string { return "application/problem+json" }

// NewProblem constructs the error a typed handler returns to answer status with code.
func NewProblem(status int, code string) *Problem {
	return &Problem{Type: "about:blank", Title: http.StatusText(status), Status: status, Code: code}
}

func (p *Problem) Write(w http.ResponseWriter) {
	w.Header().Set("Content-Type", p.ContentType(""))
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(p.Status)
	_ = json.NewEncoder(w).Encode(p)
}

func writeProblem(w http.ResponseWriter, status int, code string) {
	NewProblem(status, code).Write(w)
}
