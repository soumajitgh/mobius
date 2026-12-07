package httpserver

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/admin"
	"github.com/soumajitgh/mobius/server/internal/api"
	"github.com/soumajitgh/mobius/server/internal/config"
	"github.com/soumajitgh/mobius/server/internal/event"
	identitymw "github.com/soumajitgh/mobius/server/internal/httpserver/middleware"
	"github.com/soumajitgh/mobius/server/internal/identity"
	"github.com/soumajitgh/mobius/server/internal/llm"
	"github.com/soumajitgh/mobius/server/internal/system"
	"go.uber.org/zap"
)

func Router(ctx context.Context, service *system.Service, journal *event.Journal, stream *Stream, identityService *identity.Service, llmService *llm.Service, cfg config.Config, logger *zap.SugaredLogger) http.Handler {
	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			start := time.Now()
			requestID := uuid.New().String()
			w.Header().Set("X-Request-ID", requestID)
			w.Header().Set("X-Content-Type-Options", "nosniff")
			response := middleware.NewWrapResponseWriter(w, req.ProtoMajor)
			defer func() {
				if value := recover(); value != nil {
					if value == http.ErrAbortHandler {
						panic(value)
					}
					logger.Errorf("HTTP handler panicked request_id=%s", requestID)
					if response.Status() == 0 {
						routeError(response, req, http.StatusInternalServerError, "internal_error")
					}
				}
				logger.Infof("HTTP request request_id=%s method=%q route=%q status=%d duration=%s",
					requestID, req.Method, chi.RouteContext(req.Context()).RoutePattern(),
					response.Status(), time.Since(start))
			}()
			next.ServeHTTP(response, req)
		})
	})

	r.NotFound(func(w http.ResponseWriter, req *http.Request) {
		routeError(w, req, http.StatusNotFound, "not_found")
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, req *http.Request) {
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			if r.Match(chi.NewRouteContext(), method, req.URL.Path) {
				w.Header().Add("Allow", method)
			}
		}
		routeError(w, req, http.StatusMethodNotAllowed, "method_not_allowed")
	})

	limit := identitymw.Limit()
	r.Use(identitymw.Transport(cfg))
	r.Group(func(ordinary chi.Router) {
		ordinary.Use(middleware.Timeout(10 * time.Second))
		redirect := func(w http.ResponseWriter, req *http.Request) {
			http.Redirect(w, req, "/admin/", http.StatusTemporaryRedirect)
		}
		ordinary.Get("/", redirect)
		ordinary.Mount("/admin", admin.Routes(ctx, service, identityService, llmService, limit, logger))
		api.Identity(ordinary, identityService, limit)
		if llmService != nil {
			api.AgentCredentials(ordinary, llmService, identityService, limit)
		}
		api.HandlerWithOptions(api.New(service, journal), api.ChiServerOptions{
			BaseRouter: ordinary, ErrorHandlerFunc: api.InvalidParams,
		})
	})
	r.Get("/api/v1/system/stream", stream.ServeHTTP)
	return r
}

func routeError(w http.ResponseWriter, req *http.Request, status int, code string) {
	path := req.URL.Path
	switch {
	case path == "/api" || strings.HasPrefix(path, "/api/") || path == "/readyz":
		api.WriteProblem(w, status, code)
	case path == "/admin" || strings.HasPrefix(path, "/admin/") || path == "/":
		admin.Security(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			admin.Error(w, r, status)
		})).ServeHTTP(w, req)
	default:
		http.Error(w, http.StatusText(status), status)
	}
}
