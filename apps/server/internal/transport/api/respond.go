package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/identity"
)

const defaultBodyLimit int64 = 16 << 10

// fieldErrors maps request field or query parameter names to machine-readable
// validation failure reasons ("required", "invalid", "max", etc.).
type fieldErrors map[string]string

func (fieldErrors) Error() string { return "invalid_input" }

// WriteProblem writes an RFC 9457 Problem Details JSON response.
func WriteProblem(w http.ResponseWriter, status int, code string) {
	writeProblem(w, Problem{
		Type:   "about:blank",
		Title:  http.StatusText(status),
		Status: status,
		Code:   code,
	})
}

func writeFieldErrors(w http.ResponseWriter, fields fieldErrors) {
	m := map[string]string(fields)
	writeProblem(w, Problem{
		Type:   "about:blank",
		Title:  "Invalid input",
		Status: http.StatusBadRequest,
		Code:   "invalid_input",
		Fields: &m,
	})
}

func writeProblem(w http.ResponseWriter, p Problem) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(p.Status)
	_ = json.NewEncoder(w).Encode(p)
}

func writeJSON(w http.ResponseWriter, body any) {
	writeJSONStatus(w, http.StatusOK, body)
}

func writeJSONStatus(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeCacheableJSON(w http.ResponseWriter, status int, cacheControl string, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", cacheControl)
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func writeNoContent(w http.ResponseWriter) {
	w.WriteHeader(http.StatusNoContent)
}

func decodeJSON[T any](w http.ResponseWriter, r *http.Request) (T, bool) {
	return decodeJSONLimit[T](w, r, defaultBodyLimit)
}

func decodeJSONLimit[T any](w http.ResponseWriter, r *http.Request, maxBytes int64) (T, bool) {
	var v *T
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBytes))
	d.DisallowUnknownFields()
	err := d.Decode(&v)
	if err != nil || v == nil || d.Decode(new(any)) != io.EOF {
		var zero T
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			WriteProblem(w, http.StatusRequestEntityTooLarge, "body_too_large")
			return zero, false
		}
		writeFieldErrors(w, fieldErrors{"body": "invalid"})
		return zero, false
	}
	return *v, true
}

// decodeOptionalJSON decodes an optional JSON object body, treating an empty
// body (including chunked transfer encoding with ContentLength == -1) as zero T.
func decodeOptionalJSON[T any](w http.ResponseWriter, r *http.Request, maxBytes int64) (T, bool) {
	var zero T
	if r.Body == nil || r.ContentLength == 0 {
		return zero, true
	}
	var v *T
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBytes))
	d.DisallowUnknownFields()
	err := d.Decode(&v)
	if errors.Is(err, io.EOF) {
		return zero, true
	}
	if err != nil || v == nil || d.Decode(new(any)) != io.EOF {
		writeFieldErrors(w, fieldErrors{"body": "invalid"})
		return zero, false
	}
	return *v, true
}

func queryValues(w http.ResponseWriter, r *http.Request) (url.Values, bool) {
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeFieldErrors(w, fieldErrors{"query": "invalid"})
		return nil, false
	}
	return values, true
}

func writeIdentityError(w http.ResponseWriter, err error, conflictCode string) {
	var fields identity.Fields
	switch {
	case errors.As(err, &fields):
		writeFieldErrors(w, fieldErrors(fields))
	case errors.Is(err, identity.ErrMissing):
		WriteProblem(w, http.StatusNotFound, "not_found")
	case errors.Is(err, identity.ErrConflict):
		if conflictCode == "" {
			conflictCode = "conflict"
		}
		WriteProblem(w, http.StatusConflict, conflictCode)
	case errors.Is(err, identity.ErrDenied):
		WriteProblem(w, http.StatusUnauthorized, "invalid_credentials")
	default:
		WriteProblem(w, http.StatusInternalServerError, "internal_error")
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
