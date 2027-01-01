package restapi

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/identity"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/nanoid"
	"github.com/soumajitgh/mobius/apps/server/internal/restapi/editorproxy"
	identitymw "github.com/soumajitgh/mobius/apps/server/internal/restapi/middleware"
	"github.com/soumajitgh/mobius/apps/server/internal/webui"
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
func Router(ctx context.Context, s Services) http.Handler {
	r, spec := newRouter(ctx, s)
	if !s.Config.Production {
		document, err := spec.JSON()
		if err != nil {
			s.Logger.Errorw("describe API for "+webui.APIDocsPath, "error", err)
			return r
		}
		webui.APIDocsRoutes(r, document)
	}
	return r
}

// newRouter also returns the OpenAPI description of the routes it mounted.
func newRouter(ctx context.Context, s Services) (chi.Router, *Spec) {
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
					s.Logger.Errorf("HTTP handler panicked request_id=%s", requestID)
					if response.Status() == 0 {
						WriteProblem(response, http.StatusInternalServerError, "internal_error")
					}
				}
				status := response.Status()
				if status == 0 {
					status = http.StatusOK
				}
				logHTTPRequest(s.Logger, s.Config.Production, requestID, req.Method, requestRoute(req), status, time.Since(start))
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

	r.Use(identitymw.Transport(s.Config))
	r.Use(identitymw.CORS(s.Config))

	originAllowed := func(req *http.Request) bool {
		return identitymw.OriginAllowed(req, s.Config)
	}

	fast := r.With(
		apiTimeout(10*time.Second),
		identitymw.APISecurity,
		middleware.Compress(5, "application/json", "application/problem+json"),
	)
	slow := r.With(
		apiTimeout(30*time.Second),
		identitymw.APISecurity,
		middleware.Compress(5, "application/json", "application/problem+json"),
	)

	// Public probes and system journal endpoints.
	SystemRoutes(spec.Public(fast), s.System, s.Journal)

	if s.Identity != nil {
		setupLimited := spec.Public(fast.With(authLimit))
		initialized := fast.With(identitymw.Initialized(s.Identity))
		authLimited := spec.Public(initialized.With(authLimit))
		refreshLimited := spec.Public(initialized.With(refreshLimit))

		SetupRoutes(spec.Public(fast), setupLimited, s.Identity)
		AuthPublicRoutes(authLimited, refreshLimited, s.Identity)
		RecoveryRoutes(authLimited, s.Identity)
		if !s.Config.Production && s.Config.DevAutolink {
			s.Logger.Warn("MOBIUS_SERVER_DEV_AUTOLINK is enabled; mobile dev clients can pair automatically without a QR code")
			DevAutolink(authLimited, s.Identity)
		}

		fastAuthed := initialized.With(identitymw.Bearer(s.Identity))
		fastReads := spec.Authenticated(fastAuthed.With(readLimit))
		fastWrites := spec.Authenticated(fastAuthed.With(writeLimit))

		slowAuthed := slow.With(
			identitymw.Initialized(s.Identity),
			identitymw.Bearer(s.Identity),
		)
		slowReads := spec.Authenticated(slowAuthed.With(readLimit))
		slowWrites := spec.Authenticated(slowAuthed.With(writeLimit))

		var gitAPI GitService
		var gitConns GitConnectionManager
		if s.Git != nil {
			gitAPI = s.Git
			gitConns = s.Git
		}

		var authSessions *LLMAuthSessionStore
		if s.LLM != nil {
			authSessions = NewLLMAuthSessionStore(ctx)
		}

		prefsDeps := PreferencesDependencies{
			LLM:    s.LLM,
			Git:    gitAPI,
			Logger: s.Logger,
		}
		if s.Sessions != nil {
			if h, ok := s.Sessions.(SessionHarnessPrefs); ok {
				prefsDeps.Harness = h
			}
			if t, ok := s.Sessions.(SessionTaskQueue); ok {
				prefsDeps.Tasks = t
			}
		}

		var editorLaunch func(string, uuid.UUID) string
		if s.Sessions != nil {
			if opener, ok := s.Sessions.(editorproxy.TunnelOpener); ok {
				editorProxy := editorproxy.New(s.Sessions, opener, s.Logger)
				editorProxy.Routes(r)
				editorLaunch = editorProxy.LaunchURL
			}
		}

		sessionDeps := SessionDependencies{
			Projects:      s.Projects,
			Sessions:      s.Sessions,
			Conversations: s.Conversations,
			LLM:           s.LLM,
			Git:           s.Git,
			Monitor:       s.Monitor,
			Identity:      s.Identity,
			EditorLaunch:  editorLaunch,
			OriginAllowed: originAllowed,
			Stopping:      ctx,
			Logger:        s.Logger,
		}

		AuthRoutes(fastWrites, s.Identity, func(p identity.Principal) {
			if authSessions != nil {
				authSessions.CancelSession(p)
			}
		})
		PairingRoutes(authLimited, fastWrites, s.Identity)
		AccountRoutes(fastReads, fastWrites, s.Identity, prefsDeps)
		AuthSessionRoutes(fastReads, fastWrites, s.Identity, s.Logger)
		OnboardingStateRoutes(fastReads, fastWrites, OnboardingDependencies{
			Identity: s.Identity,
			Git:      gitConns,
			LLM:      s.LLM,
			Logger:   s.Logger,
		})
		MonitoringRoutes(fastReads, s.System, s.Monitor, s.Projects, s.Sessions, s.Logger)
		AgentCredentialRoutes(fastReads, fastWrites, slowWrites, s.LLM)
		LLMProfileRoutes(slowReads, fastWrites, s.LLM, s.Logger)
		GitRoutes(fastReads, slowReads, gitAPI, s.Logger)
		GitConnectionRoutes(fastReads, fastWrites, slowWrites, gitConns, s.Logger)
		LLMConnectionRoutes(fastReads, fastWrites, slowWrites, s.LLM, s.Identity, authSessions, s.Logger)
		HarnessRoutes(fastReads, fastWrites, s.Harnesses, prefsDeps.Harness, s.Logger)
		ProjectRoutes(fastReads, fastWrites, slowWrites, s.Projects, s.Sessions, s.SandboxImages, s.Logger)
		SessionRoutes(fastReads, fastWrites, slowReads, slowWrites, sessionDeps)
		if s.Sessions != nil {
			SessionStreamRoutes(r, sessionDeps)
		}
	}

	r.Get("/api/v1/system/stream", s.SystemStream.Handler(originAllowed))

	// Only release builds embed the web dashboard.
	if web := webui.Dashboard(); web != nil {
		webRoutes(r, web)
	}
	return r, spec
}

// webRoutes serves the web dashboard under webui.DashboardPath and sends visitors of the
// root there. Every other unknown path keeps its JSON 404.
func webRoutes(r chi.Router, web http.Handler) {
	compressed := r.With(middleware.Compress(5, "text/html", "text/css", "text/javascript", "image/svg+xml"))
	redirect := http.RedirectHandler(webui.DashboardPath, http.StatusFound)
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		r.Method(method, "/", redirect)
		compressed.Method(method, webui.DashboardPath, web)
		compressed.Method(method, webui.DashboardPath+"/*", web)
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

// apiTimeout preserves a response already sent by a handler. Only an expired
// request with no response left to send needs the fallback problem.
func apiTimeout(limit time.Duration) func(http.Handler) http.Handler {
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
