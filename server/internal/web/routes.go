package web

import (
	"bytes"
	"context"
	"crypto/sha256"
	_ "embed"
	"fmt"
	"net/http"
	"time"

	"github.com/a-h/templ"
	"github.com/go-chi/chi/v5"
	"github.com/soumajitgh/mobius/server/internal/gitprovider"
	"github.com/soumajitgh/mobius/server/internal/identity"
	"github.com/soumajitgh/mobius/server/internal/llm"
	"github.com/soumajitgh/mobius/server/internal/system"
	"github.com/soumajitgh/mobius/server/internal/web/templates/pages"
	"go.uber.org/zap"
)

//go:embed assets/app.css
var css []byte

//go:embed assets/htmx.min.js
var htmx []byte

func Security(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; font-src 'self'; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("X-Frame-Options", "DENY")
		next.ServeHTTP(w, r)
	})
}

//go:embed assets/form.js
var formJS []byte

//go:embed assets/dialog.js
var dialogJS []byte

//go:embed assets/profiles.js
var profilesJS []byte

//go:embed assets/projects.js
var projectsJS []byte

//go:embed assets/geist.woff2
var geist []byte

//go:embed assets/geist-mono.woff2
var geistMono []byte

var assets = map[string]struct {
	contentType string
	body        []byte
}{
	"form.js":          {"application/javascript", formJS},
	"dialog.js":        {"application/javascript", dialogJS},
	"profiles.js":      {"application/javascript", profilesJS},
	"projects.js":      {"application/javascript", projectsJS},
	"app.css":          {"text/css; charset=utf-8", css},
	"htmx.min.js":      {"text/javascript; charset=utf-8", htmx},
	"geist.woff2":      {"font/woff2", geist},
	"geist-mono.woff2": {"font/woff2", geistMono},
}

func Routes(ctx context.Context, service *system.Service, identityService *identity.Service, llmService *llm.Service, gitService *gitprovider.Service, projects Projects, limit func(http.Handler) http.Handler, logger *zap.SugaredLogger) http.Handler {
	r := chi.NewRouter()
	r.Use(Security)
	projectPages := projectAdmin{Projects: projects, git: gitService, llm: llmService, logger: logger}
	if projects.Manager != nil {
		r.Use(projectPages.withNavigation)
	}
	settings := llmAdmin{llm: llmService, git: gitService, identity: identityService, logger: logger}
	forms(r, identityService, limit, func(p identity.Principal) {
		if settings.oauth != nil {
			settings.oauth.cancelSession(p)
		}
	})
	r.Get("/settings", func(w http.ResponseWriter, r *http.Request) {
		settings.renderSettings(w, r, http.StatusOK, pages.SettingsView{}, nil)
	})
	if gitService != nil {
		settings.gitRoutes(r, limit)
	}
	if projects.Manager != nil {
		projectPages.routes(r, limit)
	}
	if llmService != nil {
		settings.oauth = newOAuthAttempts(ctx)
		settings.routes(r, limit)
	}
	dashboardPage := renderStatus(service, logger, pages.Dashboard)
	r.Get("/", func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/web" {
			http.Redirect(w, req, "/web/", http.StatusTemporaryRedirect)
			return
		}
		dashboardPage(w, req)
	})
	r.Get("/partials/system-status", renderStatus(service, logger, pages.StatusFragment))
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

func Error(w http.ResponseWriter, r *http.Request, status int) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = pages.ErrorPage(http.StatusText(status)).Render(r.Context(), w)
}

func renderStatus(service *system.Service, logger *zap.SugaredLogger, view func(pages.Status) templ.Component) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		status := service.Status()
		var body bytes.Buffer
		if err := view(pages.Status{
			Ready:         status.Ready,
			Version:       status.Version,
			UptimeSeconds: status.UptimeSeconds,
		}).Render(r.Context(), &body); err != nil {
			logger.Error("render system status")
			Error(w, r, http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = body.WriteTo(w)
	}
}
