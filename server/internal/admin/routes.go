package admin

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"fmt"
	"html"
	"net/http"
	"time"

	"github.com/a-h/templ"
	"github.com/go-chi/chi/v5"
	"github.com/soumajitgh/mobius/server/internal/system"
	"go.uber.org/zap"
)

//go:embed assets/app.css
var css []byte

//go:embed assets/htmx.min.js
var htmx []byte

type statusView struct {
	Ready         bool
	Version       string
	UptimeSeconds int64
}

func Security(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'self'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		next.ServeHTTP(w, r)
	})
}

func Routes(service *system.Service, logger *zap.SugaredLogger) http.Handler {
	r := chi.NewRouter()
	r.Use(Security)
	dashboardPage := renderStatus(service, logger, dashboard)
	r.Get("/", func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path == "/admin" {
			http.Redirect(w, req, "/admin/", http.StatusTemporaryRedirect)
			return
		}
		dashboardPage(w, req)
	})
	r.Get("/partials/system-status", renderStatus(service, logger, statusFragment))
	assets := []struct {
		name, contentType string
		body              []byte
	}{
		{"app.css", "text/css; charset=utf-8", css},
		{"htmx.min.js", "text/javascript; charset=utf-8", htmx},
	}
	for _, asset := range assets {
		etag := fmt.Sprintf(`"%x"`, sha256.Sum256(asset.body))
		h := func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", asset.contentType)
			w.Header().Set("Cache-Control", "no-cache")
			w.Header().Set("ETag", etag)
			http.ServeContent(w, r, asset.name, time.Time{}, bytes.NewReader(asset.body))
		}
		r.Get("/assets/"+asset.name, h)
		r.Head("/assets/"+asset.name, h)
	}
	return r
}

func Error(w http.ResponseWriter, status int) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	title := html.EscapeString(http.StatusText(status))
	_, _ = fmt.Fprintf(w, "<!doctype html><html lang=\"en\"><head><meta charset=\"utf-8\"><title>%s</title></head><body><main><h1>%s</h1><a href=\"/admin/\">System status</a></main></body></html>", title, title)
}

func renderStatus(service *system.Service, logger *zap.SugaredLogger, view func(statusView) templ.Component) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		status := service.Status()
		var body bytes.Buffer
		if err := view(statusView{status.Ready, status.Version, status.UptimeSeconds}).Render(r.Context(), &body); err != nil {
			logger.Error("render system status")
			Error(w, http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = body.WriteTo(w)
	}
}
