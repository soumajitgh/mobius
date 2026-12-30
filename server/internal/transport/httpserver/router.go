package httpserver

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/integrations/gitprovider"
	"github.com/soumajitgh/mobius/server/internal/integrations/llm"
	"github.com/soumajitgh/mobius/server/internal/modules/identity"
	"github.com/soumajitgh/mobius/server/internal/modules/system"
	"github.com/soumajitgh/mobius/server/internal/platform/config"
	"github.com/soumajitgh/mobius/server/internal/platform/event"
	"github.com/soumajitgh/mobius/server/internal/platform/nanoid"
	"github.com/soumajitgh/mobius/server/internal/transport/api"
	"github.com/soumajitgh/mobius/server/internal/transport/editor"
	identitymw "github.com/soumajitgh/mobius/server/internal/transport/middleware"
	"github.com/soumajitgh/mobius/server/internal/transport/web"
	"go.uber.org/zap"
)

var allowedMethods = []string{
	http.MethodGet,
	http.MethodHead,
	http.MethodPost,
	http.MethodPut,
	http.MethodPatch,
	http.MethodDelete,
	http.MethodOptions,
}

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
		for _, method := range allowedMethods {
			if r.Match(chi.NewRouteContext(), method, req.URL.Path) {
				w.Header().Add("Allow", method)
			}
		}
		routeError(w, req, http.StatusMethodNotAllowed, "method_not_allowed")
	})

	authLimit := identitymw.AuthLimit()
	refreshLimit := identitymw.RefreshLimit()
	writeLimit := identitymw.WriteLimit()
	readLimit := identitymw.ReadLimit()

	r.Use(identitymw.Transport(cfg))

	fast := r.With(
		middleware.Timeout(10*time.Second),
		identitymw.APISecurity,
		middleware.Compress(5, "application/json", "application/problem+json"),
	)
	slow := r.With(
		middleware.Timeout(30*time.Second),
		identitymw.APISecurity,
		middleware.Compress(5, "application/json", "application/problem+json"),
	)

	fast.Get("/", func(w http.ResponseWriter, req *http.Request) {
		http.Redirect(w, req, "/web/", http.StatusTemporaryRedirect)
	})
	fast.Get("/settings", func(w http.ResponseWriter, req *http.Request) {
		http.Redirect(w, req, "/web/settings", http.StatusTemporaryRedirect)
	})

	// Public probes and system journal endpoints.
	api.SystemRoutes(fast, service, journal)

	if identityService != nil {
		onboardingLimited := fast.With(authLimit)
		initialized := fast.With(identitymw.Initialized(identityService))
		authLimited := initialized.With(authLimit)
		refreshLimited := initialized.With(refreshLimit)

		api.AuthPublicRoutes(fast, onboardingLimited, authLimited, refreshLimited, identityService)
		api.RecoveryRoutes(authLimited, identityService)
		if !cfg.Production && cfg.DevAutolink {
			logger.Warn("MOBIUS_DEV_AUTOLINK is enabled; mobile dev clients can pair automatically without a QR code")
			api.DevAutolink(authLimited, identityService)
		}

		fastAuthed := initialized.With(identitymw.Bearer(identityService))
		fastReads := fastAuthed.With(readLimit)
		fastWrites := fastAuthed.With(writeLimit)

		slowAuthed := slow.With(
			identitymw.Initialized(identityService),
			identitymw.Bearer(identityService),
		)
		slowReads := slowAuthed.With(readLimit)
		slowWrites := slowAuthed.With(writeLimit)

		var gitAPI api.GitService
		var gitConns api.GitConnectionManager
		if gitService != nil {
			gitAPI = gitService
			gitConns = gitService
		}

		var authSessions *api.LLMAuthSessionStore
		if llmService != nil {
			authSessions = api.NewLLMAuthSessionStore(ctx)
		}

		prefsDeps := api.PreferencesDependencies{
			LLM:    llmService,
			Git:    gitAPI,
			Logger: logger,
			OnLogout: func(p identity.Principal) {
				if authSessions != nil {
					authSessions.CancelSession(p)
				}
			},
		}
		if projects.Sessions != nil {
			if h, ok := projects.Sessions.(api.SessionHarnessPrefs); ok {
				prefsDeps.Harness = h
			}
			if t, ok := projects.Sessions.(api.SessionTaskQueue); ok {
				prefsDeps.Tasks = t
			}
		}

		var editorLaunch func(string, uuid.UUID) string
		if projects.Sessions != nil {
			if opener, ok := projects.Sessions.(editor.TunnelOpener); ok {
				editorProxy := editor.New(projects.Sessions, opener, logger)
				editorProxy.Routes(r)
				editorLaunch = editorProxy.LaunchURL
			}
		}

		sessionDeps := api.SessionDependencies{
			Projects:      projects.Manager,
			Sessions:      projects.Sessions,
			Conversations: projects.Conversations,
			LLM:           llmService,
			Git:           gitService,
			Monitor:       monitor,
			Identity:      identityService,
			EditorLaunch:  editorLaunch,
			Stopping:      ctx,
			Logger:        logger,
		}

		api.AccountRoutes(fastReads, fastWrites, identityService, prefsDeps)
		api.DeviceRoutes(fastReads, fastWrites, identityService, logger)
		api.OnboardingStateRoutes(fastReads, fastWrites, api.OnboardingDependencies{
			Identity: identityService,
			Git:      gitConns,
			LLM:      llmService,
			Logger:   logger,
		})
		api.MonitoringRoutes(fastReads, service, monitor, projects.Manager, projects.Sessions, logger)
		api.AgentCredentialRoutes(fastReads, fastWrites, slowWrites, llmService)
		api.LLMProfileRoutes(slowReads, fastWrites, llmService, logger)
		api.GitRoutes(fastReads, slowReads, gitAPI, logger)
		api.GitConnectionRoutes(fastReads, fastWrites, slowWrites, gitConns, logger)
		api.LLMConnectionRoutes(fastReads, fastWrites, slowWrites, llmService, identityService, authSessions, logger)
		api.HarnessRoutes(fastReads, fastWrites, projects.Harnesses, prefsDeps.Harness, logger)
		api.ProjectRoutes(fastReads, fastWrites, slowWrites, projects.Manager, projects.Sessions, projects.Images, logger)
		api.SessionRoutes(fastReads, fastWrites, slowReads, slowWrites, sessionDeps)
		if projects.Sessions != nil {
			api.SessionStreamRoutes(r, sessionDeps)
		}
	}

	// The dashboard bounds its own requests: session event streams stay open.
	r.Mount("/web", web.Routes(ctx, service, identityService, llmService, gitService, projects, monitor, authLimit, logger))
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
