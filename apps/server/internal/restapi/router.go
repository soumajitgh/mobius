package restapi

import (
	"context"
	"net/http"
	"reflect"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	identitymw "github.com/soumajitgh/mobius/apps/server/internal/httpkit/middleware"
	githttp "github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider/httpapi"
	harnesshttp "github.com/soumajitgh/mobius/apps/server/internal/modules/harness/httpapi"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/identity"
	identityhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/identity/httpapi"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm/authsessions"
	llmhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/llm/httpapi"
	monitoringhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/monitoring/httpapi"
	projecthttp "github.com/soumajitgh/mobius/apps/server/internal/modules/project/httpapi"
	providerhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/provider/httpapi"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session/editorproxy"
	sessionhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/session/httpapi"
	taskhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/session/task/httpapi"
	systemhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/system/httpapi"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/nanoid"
	"github.com/soumajitgh/mobius/apps/server/internal/webui"
	"go.uber.org/zap"
)

// NewServer returns an HTTP server with Mobius's timeouts and limits.
func NewServer(handler http.Handler, logger *zap.SugaredLogger) *http.Server {
	return httpkit.NewServer(handler, logger)
}

// NewSpec creates a Mobius OpenAPI specification with all WebSocket streams registered.
func NewSpec() *httpkit.Spec {
	spec := httpkit.NewSpec()
	spec.RegisterWebSocket("/api/v1/system/stream",
		[]reflect.Type{reflect.TypeFor[systemhttp.SystemEvent](), reflect.TypeFor[systemhttp.SystemStartedEvent]()}, nil)
	spec.RegisterWebSocket("/api/v1/sessions/{sessionId}/stream",
		[]reflect.Type{reflect.TypeFor[sessionhttp.SessionStreamFrame]()}, nil)
	spec.RegisterWebSocket("/api/v1/sessions/{sessionId}/browser/stream",
		[]reflect.Type{reflect.TypeFor[sessionhttp.BrowserStreamFrame]()},
		[]reflect.Type{reflect.TypeFor[sessionhttp.BrowserStreamMessage]()})
	return spec
}

// Router serves the API, the web editor and, in release builds (or when
// MOBIUS_SERVER_DEV_WEB_URL is set in development), the dashboard.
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
func newRouter(ctx context.Context, s Services) (chi.Router, *httpkit.Spec) {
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
						httpkit.WriteProblem(response, http.StatusInternalServerError, "internal_error")
					}
				}
				status := response.Status()
				if status == 0 {
					status = http.StatusOK
				}
				httpkit.LogHTTPRequest(s.Logger, s.Config.Production, requestID, req.Method, httpkit.RequestRoute(req), status, time.Since(start))
			}()
			next.ServeHTTP(response, req)
		})
	})

	r.NotFound(func(w http.ResponseWriter, req *http.Request) {
		httpkit.WriteProblem(w, http.StatusNotFound, "not_found")
	})
	r.MethodNotAllowed(func(w http.ResponseWriter, req *http.Request) {
		for _, method := range httpkit.AllowedMethods {
			if r.Match(chi.NewRouteContext(), method, req.URL.Path) {
				w.Header().Add("Allow", method)
			}
		}
		httpkit.WriteProblem(w, http.StatusMethodNotAllowed, "method_not_allowed")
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
		httpkit.APITimeout(10*time.Second),
		identitymw.APISecurity,
		middleware.Compress(5, "application/json", "application/problem+json"),
	)
	slow := r.With(
		httpkit.APITimeout(30*time.Second),
		identitymw.APISecurity,
		middleware.Compress(5, "application/json", "application/problem+json"),
	)

	// Public probes and system journal endpoints.
	systemhttp.SystemRoutes(spec.Public(fast), s.System, s.Journal)

	if s.Identity != nil {
		setupLimited := spec.Public(fast.With(authLimit))
		initialized := fast.With(identitymw.Initialized(s.Identity))
		authLimited := spec.Public(initialized.With(authLimit))
		refreshLimited := spec.Public(initialized.With(refreshLimit))

		identityhttp.SetupRoutes(spec.Public(fast), setupLimited, s.Identity)
		identityhttp.AuthPublicRoutes(authLimited, refreshLimited, s.Identity)
		identityhttp.RecoveryRoutes(authLimited, s.Identity)
		if !s.Config.Production && s.Config.DevAutolink {
			s.Logger.Warn("MOBIUS_SERVER_DEV_AUTOLINK is enabled; mobile dev clients can pair automatically without a QR code")
			identityhttp.DevAutolink(authLimited, s.Identity)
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

		var gitAPI githttp.GitService
		var gitConns providerhttp.GitConnectionManager
		var gitPrefs identityhttp.GitPreferences
		var gitOnboard identityhttp.GitConnectionLister
		if s.Git != nil {
			gitAPI = s.Git
			gitConns = s.Git
			gitPrefs = s.Git
			gitOnboard = s.Git
		}

		var authSessions *authsessions.AuthSessionStore
		if s.LLM != nil {
			authSessions = authsessions.NewAuthSessionStore(ctx)
		}

		prefsDeps := identityhttp.PreferencesDependencies{
			LLM:    s.LLM,
			Git:    gitPrefs,
			Logger: s.Logger,
		}
		var harnessPrefs harnesshttp.SessionHarnessPrefs
		var taskQueue taskhttp.TaskQueue
		if s.Sessions != nil {
			if h, ok := s.Sessions.(harnesshttp.SessionHarnessPrefs); ok {
				prefsDeps.Harness = h
				harnessPrefs = h
			}
			if t, ok := s.Sessions.(taskhttp.TaskQueue); ok {
				prefsDeps.Tasks = t
				taskQueue = t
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

		sessionDeps := sessionhttp.SessionDependencies{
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

		identityhttp.AuthRoutes(fastWrites, s.Identity, func(p identity.Principal) {
			if authSessions != nil {
				authSessions.CancelSession(p)
			}
		})
		identityhttp.PairingRoutes(authLimited, fastWrites, s.Identity)
		identityhttp.AccountRoutes(fastReads, fastWrites, s.Identity, prefsDeps)
		identityhttp.AuthSessionRoutes(fastReads, fastWrites, s.Identity, s.Logger)
		identityhttp.OnboardingStateRoutes(fastReads, fastWrites, identityhttp.OnboardingDependencies{
			Identity: s.Identity,
			Git:      gitOnboard,
			LLM:      s.LLM,
			Logger:   s.Logger,
		})
		monitoringhttp.MonitoringRoutes(fastReads, s.System, s.Monitor, s.Projects, s.Sessions, s.Logger)
		llmhttp.LLMProfileRoutes(slowReads, fastWrites, s.LLM, s.Logger)
		githttp.GitRoutes(slowReads, gitAPI, s.Logger)
		providerhttp.ProviderRoutes(fastReads, fastWrites, slowWrites, providerhttp.ProviderDependencies{
			Git: gitConns, LLM: s.LLM, Identity: s.Identity, AuthSessions: authSessions, Logger: s.Logger,
		})
		harnesshttp.HarnessRoutes(fastReads, fastWrites, s.Harnesses, harnessPrefs, s.Logger)
		systemhttp.SandboxRoutes(fastReads, s.SandboxImages, s.Logger)
		projecthttp.ProjectRoutes(fastReads, fastWrites, slowWrites, s.Projects, s.Sessions, s.SandboxImages, s.Git, s.Logger)
		sessionhttp.SessionRoutes(fastReads, fastWrites, slowReads, slowWrites, sessionDeps)
		taskhttp.TaskRoutes(fastReads, fastWrites, taskQueue, s.Logger)
		if s.Sessions != nil {
			sessionhttp.SessionStreamRoutes(r, sessionDeps)
		}
	}

	r.Get("/api/v1/system/stream", s.SystemStream.Handler(originAllowed))

	// Release builds embed the web dashboard. In development, MOBIUS_SERVER_DEV_WEB_URL
	// proxies the same paths to Vite so Go stays the single entrypoint.
	if web := webui.Dashboard(); web != nil {
		webRoutes(r, web)
	} else if !s.Config.Production && s.Config.DevWebURL != "" {
		proxy, err := webui.NewDevProxy(s.Config.DevWebURL, s.Logger)
		if err != nil {
			s.Logger.Errorw("configure web dev proxy", "target", s.Config.DevWebURL, "error", err)
		} else {
			s.Logger.Infof("proxying web dashboard path=%s target=%s", webui.DashboardPath, s.Config.DevWebURL)
			devWebRoutes(r, proxy)
		}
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

// devWebRoutes proxies the web dashboard path to the Vite dev server without
// compression so HMR WebSocket upgrades pass through unchanged.
func devWebRoutes(r chi.Router, proxy http.Handler) {
	redirect := http.RedirectHandler(webui.DashboardPath+"/", http.StatusFound)
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		r.Method(method, "/", redirect)
	}
	r.Handle(webui.DashboardPath, proxy)
	r.Handle(webui.DashboardPath+"/*", proxy)
}
