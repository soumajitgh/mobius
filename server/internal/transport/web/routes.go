package web

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"fmt"
	"io/fs"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/soumajitgh/mobius/server/internal/integrations/gitprovider"
	"github.com/soumajitgh/mobius/server/internal/integrations/llm"
	"github.com/soumajitgh/mobius/server/internal/modules/identity"
	"github.com/soumajitgh/mobius/server/internal/modules/system"
	"github.com/soumajitgh/mobius/server/internal/transport/web/templates/components"
	"github.com/soumajitgh/mobius/server/internal/transport/web/templates/pages"
	settingsview "github.com/soumajitgh/mobius/server/internal/transport/web/templates/settings"
	"go.uber.org/zap"
)

//go:embed assets/css/app.css
var css []byte

//go:embed assets/vendor/gsap.min.js
var gsap []byte

//go:embed assets/vendor/htmx.min.js
var htmx []byte

func Security(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isEditorProxyPath(r.URL.Path) {
			// OpenVSCode Server serves its own workbench, web workers, styles,
			// and webview iframes; keep clickjacking and referrer protections
			// without applying the dashboard's strict script-src policy.
			w.Header().Set("Referrer-Policy", "same-origin")
			w.Header().Set("X-Frame-Options", "SAMEORIGIN")
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; font-src 'self'; img-src 'self'; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("X-Frame-Options", "DENY")
		next.ServeHTTP(w, r)
	})
}

//go:embed assets/vendor/zxcvbn.js
var strengthJS []byte

//go:embed assets/js/form.js
var formJS []byte

//go:embed assets/js/dialog.js
var dialogJS []byte

//go:embed assets/js/signin.js
var signInJS []byte

//go:embed assets/js/session-list.js
var sessionListJS []byte

//go:embed assets/js/dashboard.js
var dashboardJS []byte

//go:embed assets/js/nav.js
var navJS []byte

//go:embed assets/js/monitoring.js
var monitoringJS []byte

//go:embed assets/js/devices.js
var devicesJS []byte

//go:embed assets/js/session.js
var sessionJS []byte

//go:embed assets/js/session-metrics.js
var sessionMetricsJS []byte

//go:embed assets/vendor/alpine.min.js
var alpineJS []byte

//go:embed assets/vendor/uplot.min.js
var uplotJS []byte

//go:embed assets/icons/favicon.svg
var faviconSVG []byte

//go:embed assets/icons/chevron-down.svg
var chevronSVG []byte

//go:embed assets/fonts/geist.woff2
var geist []byte

//go:embed assets/fonts/geist-mono.woff2
var geistMono []byte

// logos are model lab and provider logos, vendored from
// @lobehub/icons-static-svg by the web build.
//
//go:embed assets/logos/*.svg
var logos embed.FS

// images are app screenshots for the dashboard's pairing screen.
//
//go:embed assets/images/*.webp
var images embed.FS

func init() {
	files, _ := fs.Glob(logos, "assets/logos/*.svg")
	for _, file := range files {
		body, err := logos.ReadFile(file)
		if err != nil {
			panic(err)
		}
		assets[strings.TrimPrefix(file, "assets/")] = struct {
			contentType string
			body        []byte
		}{"image/svg+xml", body}
	}
	files, _ = fs.Glob(images, "assets/images/*.webp")
	for _, file := range files {
		body, err := images.ReadFile(file)
		if err != nil {
			panic(err)
		}
		assets[strings.TrimPrefix(file, "assets/")] = struct {
			contentType string
			body        []byte
		}{"image/webp", body}
	}
}

var assets = map[string]struct {
	contentType string
	body        []byte
}{
	"zxcvbn.js":          {"application/javascript", strengthJS},
	"form.js":            {"application/javascript", formJS},
	"dialog.js":          {"application/javascript", dialogJS},
	"signin.js":          {"application/javascript", signInJS},
	"session-list.js":    {"application/javascript", sessionListJS},
	"dashboard.js":       {"application/javascript", dashboardJS},
	"nav.js":             {"application/javascript", navJS},
	"monitoring.js":      {"application/javascript", monitoringJS},
	"devices.js":         {"application/javascript", devicesJS},
	"session.js":         {"application/javascript", sessionJS},
	"session-metrics.js": {"application/javascript", sessionMetricsJS},
	"alpine.min.js":      {"application/javascript", alpineJS},
	"uplot.min.js":       {"application/javascript", uplotJS},
	"app.css":            {"text/css; charset=utf-8", css},
	"gsap.min.js":        {"text/javascript; charset=utf-8", gsap},
	"htmx.min.js":        {"text/javascript; charset=utf-8", htmx},
	"favicon.svg":        {"image/svg+xml", faviconSVG},
	"chevron-down.svg":   {"image/svg+xml", chevronSVG},
	"geist.woff2":        {"font/woff2", geist},
	"geist-mono.woff2":   {"font/woff2", geistMono},
}

func Routes(ctx context.Context, service *system.Service, identityService *identity.Service, llmService *llm.Service, gitService *gitprovider.Service, projects Projects, monitor Monitor, limit func(http.Handler) http.Handler, logger *zap.SugaredLogger) http.Handler {
	r := chi.NewRouter()
	r.Use(Security, requestTimeout, sidebarState)
	projectPages := projectAdmin{Projects: projects, git: gitService, llm: llmService, monitor: monitor, editorProxy: &editorProxies{}, stopping: ctx, logger: logger}
	if projects.Manager != nil {
		r.Use(projectPages.withNavigation)
	}
	pairing := pairingAdmin{identity: identityService, logger: logger}
	if identityService != nil {
		r.Use(pairing.withPairing)
	}
	settings := llmAdmin{llm: llmService, git: gitService, identity: identityService, versions: projects.Harnesses, logger: logger}
	if prefs, ok := projects.Sessions.(HarnessPreferences); ok {
		settings.harness = prefs
	}
	forms(r, identityService, limit, func(p identity.Principal) {
		if settings.oauth != nil {
			settings.oauth.cancelSession(p)
		}
	})
	if identityService != nil {
		pairing.routes(r, limit)
		devices := devicesAdmin{identity: identityService, logger: logger}
		devices.routes(r, limit)
	}
	// Git providers and LLM configuration have pages of their own; the rest
	// is here.
	r.Get("/settings", settings.settingsPage)
	r.With(limit).Post("/settings/account", settings.updateAccountSettings)
	if gitService != nil {
		settings.gitRoutes(r, limit)
	} else {
		r.Get("/settings/git", func(w http.ResponseWriter, r *http.Request) {
			settings.render(w, r, http.StatusOK, settingsview.GitUnavailable())
		})
	}
	if projects.Manager != nil {
		projectPages.routes(r, limit)
	}
	if llmService != nil {
		settings.oauth = newOAuthAttempts(ctx)
		settings.routes(r, limit)
		// The default harness is set on the LLM configuration page.
		if settings.harness != nil {
			r.With(limit).Post("/settings/harness", settings.setDefaultHarness)
		}
		if settings.versions != nil {
			settings.harnessVersionRoutes(r, limit)
		}
	} else {
		r.Get("/settings/llm", func(w http.ResponseWriter, r *http.Request) {
			settings.render(w, r, http.StatusOK, settingsview.LLMUnavailable())
		})
	}
	// These share the OAuth attempts created above.
	if identityService != nil {
		settings.onboardingRoutes(r, limit)
	}
	monitorPages := monitoring{service: service, monitor: monitor, projects: projects, logger: logger}
	monitorPages.routes(r)
	r.Get("/partials/dashboard", projectPages.refreshDashboard)
	r.Get("/", func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/web" {
			http.Redirect(w, req, "/web/", http.StatusTemporaryRedirect)
			return
		}
		projectPages.dashboard(w, req)
	})
	for name, asset := range assets {
		etag := fmt.Sprintf(`"%x"`, sha256.Sum256(asset.body))
		h := func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", asset.contentType)
			w.Header().Set("Cache-Control", "no-cache")
			w.Header().Set("ETag", etag)
			http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(asset.body))
		}
		r.Get("/assets/"+name, h)
		r.Head("/assets/"+name, h)
	}
	return r
}

// nav.js saves the sidebar state so the next page renders without a flash.
const sidebarCookie = "mobius_sidebar"

func sidebarState(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if c, err := r.Cookie(sidebarCookie); err == nil && c.Value == "collapsed" {
			r = r.WithContext(components.WithSidebarCollapsed(r.Context(), true))
		}
		next.ServeHTTP(w, r)
	})
}

// requestTimeout bounds every dashboard request except a session's event
// stream and proxied web editor traffic, which stay open while the page does.
func requestTimeout(next http.Handler) http.Handler {
	timed := middleware.Timeout(10 * time.Second)(next)
	prTimed := middleware.Timeout(30 * time.Second)(next)
	editorLaunchTimed := middleware.Timeout(35 * time.Second)(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isEditorProxyPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		// Event streams stay open.
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, projectsPath+"/") &&
			strings.HasSuffix(r.URL.Path, "/stream") {
			next.ServeHTTP(w, r)
			return
		}
		// Launching OpenVSCode Server inside a sandbox may take a few seconds on cold start.
		if r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, projectsPath+"/") &&
			strings.HasSuffix(r.URL.Path, "/editor") {
			editorLaunchTimed.ServeHTTP(w, r)
			return
		}
		// PR draft generation may call an LLM and read git diffs.
		if strings.HasPrefix(r.URL.Path, projectsPath+"/") &&
			(strings.HasSuffix(r.URL.Path, "/pr") || strings.HasSuffix(r.URL.Path, "/pr/draft")) {
			prTimed.ServeHTTP(w, r)
			return
		}
		timed.ServeHTTP(w, r)
	})
}

func Error(w http.ResponseWriter, r *http.Request, status int) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = pages.ErrorPage(http.StatusText(status)).Render(r.Context(), w)
}
