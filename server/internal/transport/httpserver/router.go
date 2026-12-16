package httpserver

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/soumajitgh/mobius/server/internal/integrations/gitprovider"
	"github.com/soumajitgh/mobius/server/internal/integrations/llm"
	"github.com/soumajitgh/mobius/server/internal/modules/identity"
	"github.com/soumajitgh/mobius/server/internal/modules/system"
	"github.com/soumajitgh/mobius/server/internal/platform/config"
	"github.com/soumajitgh/mobius/server/internal/platform/event"
	"github.com/soumajitgh/mobius/server/internal/platform/nanoid"
	"github.com/soumajitgh/mobius/server/internal/transport/api"
	identitymw "github.com/soumajitgh/mobius/server/internal/transport/middleware"
	"github.com/soumajitgh/mobius/server/internal/transport/web"
	"go.uber.org/zap"
)

func Router(ctx context.Context, service *system.Service, journal *event.Journal, stream *Stream, identityService *identity.Service, llmService *llm.Service, gitService *gitprovider.Service, projects web.Projects, monitor web.Monitor, cfg config.Config, logger *zap.SugaredLogger) http.Handler {
	r := chi.NewRouter()
	r.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			start := time.Now()
			requestID := nanoid.New()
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
				status := response.Status()
				if status == 0 {
					status = http.StatusOK
				}
				logHTTPRequest(logger, cfg.Production, requestID, req.Method, requestRoute(req), status, time.Since(start))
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
	readLimit := identitymw.ReadLimit()
	r.Use(identitymw.Transport(cfg))
	bearer := func(next http.Handler) http.Handler {
		return identitymw.Initialized(identityService)(identitymw.Bearer(identityService)(next))
	}
	sessionDeps := api.SessionDependencies{
		Projects:      projects.Manager,
		Sessions:      projects.Sessions,
		Conversations: projects.Conversations,
		LLM:           llmService,
		Profile:       web.DefaultSessionProfile(llmService),
		Git:           gitService,
		Monitor:       monitor,
		Identity:      identityService,
		Stopping:      ctx,
		Logger:        logger,
	}
	r.Group(func(ordinary chi.Router) {
		ordinary.Use(middleware.Timeout(10 * time.Second))
		ordinary.Use(identitymw.APISecurity)
		ordinary.Use(middleware.Compress(5, "application/json", "application/problem+json"))
		redirect := func(w http.ResponseWriter, req *http.Request) {
			http.Redirect(w, req, "/web/", http.StatusTemporaryRedirect)
		}
		ordinary.Get("/", redirect)
		ordinary.Get("/settings", func(w http.ResponseWriter, req *http.Request) {
			http.Redirect(w, req, "/web/settings", http.StatusTemporaryRedirect)
		})
		api.Identity(ordinary, identityService, limit)
		if !cfg.Production && cfg.DevAutolink {
			logger.Warn("MOBIUS_DEV_AUTOLINK is enabled; mobile dev clients can pair automatically without a QR code")
			api.DevAutolink(ordinary, identityService, limit)
		}
		if llmService != nil {
			api.AgentCredentials(ordinary, llmService, identityService, limit)
		}
		if identityService != nil {
			if llmService != nil {
				api.LLMProfileRoutes(ordinary, llmService, bearer, readLimit, logger)
			}
			api.MonitoringRoutes(ordinary, service, monitor, projects.Manager, projects.Sessions, bearer, readLimit, logger)
			if projects.Manager != nil {
				api.ProjectRoutes(ordinary, projects.Manager, projects.Sessions, projects.Images, web.DefaultSessionProfile(llmService), bearer, limit, readLimit, logger)
			}
			if projects.Sessions != nil {
				api.SessionRoutes(ordinary, sessionDeps, bearer, limit, readLimit)
			}
			if gitService != nil {
				api.GitRoutes(ordinary, gitService, bearer, readLimit, logger)
			}
		}
		api.HandlerWithOptions(api.New(service, journal), api.ChiServerOptions{
			BaseRouter: ordinary, ErrorHandlerFunc: api.InvalidParams,
		})
	})
	if identityService != nil && projects.Sessions != nil {
		r.Group(func(longAPI chi.Router) {
			longAPI.Use(middleware.Timeout(30 * time.Second))
			longAPI.Use(identitymw.APISecurity)
			longAPI.Use(middleware.Compress(5, "application/json", "application/problem+json"))
			api.SessionLongRoutes(longAPI, sessionDeps, bearer, limit, readLimit)
		})
		api.SessionStreamRoutes(r, sessionDeps)
	}
	// The dashboard bounds its own requests: session event streams stay open.
	r.Mount("/web", web.Routes(ctx, service, identityService, llmService, gitService, projects, monitor, limit, logger))
	r.Get("/api/v1/system/stream", stream.ServeHTTP)
	return r
}

func routeError(w http.ResponseWriter, req *http.Request, status int, code string) {
	path := req.URL.Path
	switch {
	case path == "/api" || strings.HasPrefix(path, "/api/") || path == "/readyz":
		api.WriteProblem(w, status, code)
	case path == "/web" || strings.HasPrefix(path, "/web/") || path == "/":
		web.Security(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			web.Error(w, r, status)
		})).ServeHTTP(w, req)
	default:
		http.Error(w, http.StatusText(status), status)
	}
}

func requestRoute(req *http.Request) string {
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

func logHTTPRequest(logger *zap.SugaredLogger, production bool, requestID, method, route string, status int, elapsed time.Duration) {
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
