package httpkit

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"go.uber.org/zap"
)

// AllowedMethods lists the HTTP methods checked for Allow headers on 405 responses.
var AllowedMethods = []string{
	http.MethodGet,
	http.MethodHead,
	http.MethodPost,
	http.MethodPut,
	http.MethodPatch,
	http.MethodDelete,
	http.MethodOptions,
}

// NewServer returns an HTTP server with the timeouts and limits Mobius uses.
func NewServer(handler http.Handler, logger *zap.SugaredLogger) *http.Server {
	errorLog, _ := zap.NewStdLogAt(logger.Desugar(), zap.ErrorLevel) // ErrorLevel is supported by Zap.
	return &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 * 1024,
		ErrorLog:          errorLog,
	}
}

// RequestRoute returns the matched chi route pattern or falls back to the URL path.
func RequestRoute(req *http.Request) string {
	var route string
	if rctx := chi.RouteContext(req.Context()); rctx != nil {
		route = rctx.RoutePattern()
	}
	if route == "" || strings.HasSuffix(route, "/*") {
		return req.URL.Path
	}
	return route
}

func formatDuration(d time.Duration) time.Duration {
	switch {
	case d >= time.Second:
		return d.Round(time.Millisecond)
	case d >= time.Millisecond:
		return d.Round(100 * time.Microsecond)
	default:
		return d.Round(time.Microsecond)
	}
}

// LogHTTPRequest logs one completed HTTP request in dev or production format.
func LogHTTPRequest(logger *zap.SugaredLogger, production bool, requestID, method, route string, status int, elapsed time.Duration) {
	logf := logger.Infof
	if status >= http.StatusInternalServerError {
		logf = logger.Errorf
	} else if status >= http.StatusBadRequest {
		logf = logger.Warnf
	}
	if !production {
		shortID := requestID
		if len(shortID) > 8 {
			shortID = shortID[:8]
		}
		logf("%-4s %-28s %d %8s id=%s", method, route, status, formatDuration(elapsed), shortID)
		return
	}
	logf("HTTP request request_id=%s method=%q route=%q status=%d duration=%s",
		requestID, method, route, status, formatDuration(elapsed))
}

// APITimeout preserves a response already sent by a handler. Only an expired
// request with no response left to send needs the fallback problem.
func APITimeout(limit time.Duration) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx, cancel := context.WithTimeout(r.Context(), limit)
			defer cancel()
			response := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			next.ServeHTTP(response, r.WithContext(ctx))
			if ctx.Err() == context.DeadlineExceeded && response.Status() == 0 {
				WriteProblem(w, http.StatusGatewayTimeout, "request_timeout")
			}
		})
	}
}
