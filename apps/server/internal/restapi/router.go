package restapi

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/config"
	"github.com/soumajitgh/mobius/apps/server/internal/gitprovider"
	"github.com/soumajitgh/mobius/apps/server/internal/identity"
	"github.com/soumajitgh/mobius/apps/server/internal/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/event"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/nanoid"
	"github.com/soumajitgh/mobius/apps/server/internal/restapi/editorproxy"
	identitymw "github.com/soumajitgh/mobius/apps/server/internal/restapi/middleware"
	"github.com/soumajitgh/mobius/apps/server/internal/system"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/apidocs"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/spa"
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

// Router serves the API, the web editor and, in release builds, the dashboard.
func Router(ctx context.Context, service *system.Service, journal *event.Journal, stream *SystemStream, identityService *identity.Service, llmService *llm.Service, gitService *gitprovider.Service, projects Projects, monitor Monitor, cfg config.Config, logger *zap.SugaredLogger) http.Handler {
	r, spec := newRouter(ctx, service, journal, stream, identityService, llmService, gitService, projects, monitor, cfg, logger)
	if !cfg.Production {
		document, err := spec.JSON()
		if err != nil {
			logger.Errorw("describe API for "+apidocs.Path, "error", err)
			return r
		}
		apidocs.Routes(r, document)
	}
	return r
}

// newRouter also returns the OpenAPI description of the routes it mounted.
func newRouter(ctx context.Context, service *system.Service, journal *event.Journal, stream *SystemStream, identityService *identity.Service, llmService *llm.Service, gitService *gitprovider.Service, projects Projects, monitor Monitor, cfg config.Config, logger *zap.SugaredLogger) (chi.Router, *Spec) {
	spec := NewSpec()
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
						WriteProblem(response, http.StatusInternalServerError, "internal_error")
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
		WriteProblem(w, http.StatusNotFound, "not_found")
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, req *http.Request) {
		for _, method := range allowedMethods {
			if r.Match(chi.NewRouteContext(), method, req.URL.Path) {
				w.Header().Add("Allow", method)
			}
		}
		WriteProblem(w, http.StatusMethodNotAllowed, "method_not_allowed")
	})

	authLimit := identitymw.AuthLimit()
	refreshLimit := identitymw.RefreshLimit()
	writeLimit := identitymw.WriteLimit()
	readLimit := identitymw.ReadLimit()

	r.Use(identitymw.Transport(cfg))
	r.Use(identitymw.CORS(cfg))

	originAllowed := func(req *http.Request) bool {
		return identitymw.OriginAllowed(req, cfg)
	}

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

	// Public probes and system journal endpoints.
	SystemRoutes(spec.Public(fast), service, journal)

	if identityService != nil {
		onboardingLimited := spec.Public(fast.With(authLimit))
		initialized := fast.With(identitymw.Initialized(identityService))
		authLimited := spec.Public(initialized.With(authLimit))
		refreshLimited := spec.Public(initialized.With(refreshLimit))

		AuthPublicRoutes(spec.Public(fast), onboardingLimited, authLimited, refreshLimited, identityService)
		RecoveryRoutes(authLimited, identityService)
		if !cfg.Production && cfg.DevAutolink {
			logger.Warn("MOBIUS_SERVER_DEV_AUTOLINK is enabled; mobile dev clients can pair automatically without a QR code")
			DevAutolink(authLimited, identityService)
		}

		fastAuthed := initialized.With(identitymw.Bearer(identityService))
		fastReads := spec.Authenticated(fastAuthed.With(readLimit))
		fastWrites := spec.Authenticated(fastAuthed.With(writeLimit))

		slowAuthed := slow.With(
			identitymw.Initialized(identityService),
			identitymw.Bearer(identityService),
		)
		slowReads := spec.Authenticated(slowAuthed.With(readLimit))
		slowWrites := spec.Authenticated(slowAuthed.With(writeLimit))

		var gitAPI GitService
		var gitConns GitConnectionManager
		if gitService != nil {
			gitAPI = gitService
			gitConns = gitService
		}

		var authSessions *LLMAuthSessionStore
		if llmService != nil {
			authSessions = NewLLMAuthSessionStore(ctx)
		}

		prefsDeps := PreferencesDependencies{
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
			if h, ok := projects.Sessions.(SessionHarnessPrefs); ok {
				prefsDeps.Harness = h
			}
			if t, ok := projects.Sessions.(SessionTaskQueue); ok {
				prefsDeps.Tasks = t
			}
		}

		var editorLaunch func(string, uuid.UUID) string
		if projects.Sessions != nil {
			if opener, ok := projects.Sessions.(editorproxy.TunnelOpener); ok {
				editorProxy := editorproxy.New(projects.Sessions, opener, logger)
				editorProxy.Routes(r)
				editorLaunch = editorProxy.LaunchURL
			}
		}

		sessionDeps := SessionDependencies{
			Projects:      projects.Manager,
			Sessions:      projects.Sessions,
			Conversations: projects.Conversations,
			LLM:           llmService,
			Git:           gitService,
			Monitor:       monitor,
			Identity:      identityService,
			EditorLaunch:  editorLaunch,
			OriginAllowed: originAllowed,
			Stopping:      ctx,
			Logger:        logger,
		}

		AccountRoutes(fastReads, fastWrites, identityService, prefsDeps)
		DeviceRoutes(fastReads, fastWrites, identityService, logger)
		OnboardingStateRoutes(fastReads, fastWrites, OnboardingDependencies{
			Identity: identityService,
			Git:      gitConns,
			LLM:      llmService,
			Logger:   logger,
		})
		MonitoringRoutes(fastReads, service, monitor, projects.Manager, projects.Sessions, logger)
		AgentCredentialRoutes(fastReads, fastWrites, slowWrites, llmService)
		LLMProfileRoutes(slowReads, fastWrites, llmService, logger)
		GitRoutes(fastReads, slowReads, gitAPI, logger)
		GitConnectionRoutes(fastReads, fastWrites, slowWrites, gitConns, logger)
		LLMConnectionRoutes(fastReads, fastWrites, slowWrites, llmService, identityService, authSessions, logger)
		HarnessRoutes(fastReads, fastWrites, projects.Harnesses, prefsDeps.Harness, logger)
		ProjectRoutes(fastReads, fastWrites, slowWrites, projects.Manager, projects.Sessions, projects.Images, logger)
		SessionRoutes(fastReads, fastWrites, slowReads, slowWrites, sessionDeps)
		if projects.Sessions != nil {
			SessionStreamRoutes(r, sessionDeps)
		}
	}

	r.Get("/api/v1/system/stream", stream.Handler(originAllowed))

	// Only release builds embed the web dashboard.
	if web := spa.Handler(); web != nil {
		webRoutes(r, web)
	}
	return r, spec
}

// webRoutes serves the web dashboard under spa.Prefix and sends visitors of the
// root there. Every other unknown path keeps its JSON 404.
func webRoutes(r chi.Router, web http.Handler) {
	compressed := r.With(middleware.Compress(5, "text/html", "text/css", "text/javascript", "image/svg+xml"))
	redirect := http.RedirectHandler(spa.Prefix, http.StatusFound)
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		r.Method(method, "/", redirect)
		compressed.Method(method, spa.Prefix, web)
		compressed.Method(method, spa.Prefix+"/*", web)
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
