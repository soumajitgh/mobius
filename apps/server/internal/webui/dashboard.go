package webui

import (
	"errors"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
)

// DashboardPath is the path the dashboard is served under. It matches `base` in
// apps/web/vite.config.ts.
const DashboardPath = "/web"

// Scripts run only from the dashboard's own files. Charts and highlighted code
// need inline styles.
const dashboardPolicy = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data: blob:; connect-src 'self'; object-src 'none'; base-uri 'self'; " +
	"frame-ancestors 'none'; form-action 'self'"

// NewDashboard serves the built dashboard in dist under DashboardPath. Paths that match no
// file get index.html, so that the client router can resolve them.
func NewDashboard(dist fs.FS) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(path.Clean(strings.TrimPrefix(r.URL.Path, DashboardPath)+"/"), "/")
		asset := strings.HasPrefix(name, "assets/")

		body, err := fs.ReadFile(dist, name)
		if err != nil {
			// A missing asset belongs to another build; HTML in its place would only
			// fail later, as a script with the wrong type.
			if asset {
				http.NotFound(w, r)
				return
			}
			name = "index.html"
			if body, err = fs.ReadFile(dist, name); err != nil {
				status := http.StatusInternalServerError
				if errors.Is(err, fs.ErrNotExist) {
					status = http.StatusNotFound
				}
				http.Error(w, http.StatusText(status), status)
				return
			}
		}

		contentType := mime.TypeByExtension(path.Ext(name))
		if contentType == "" {
			contentType = http.DetectContentType(body)
		}
		h := w.Header()
		h.Set("Content-Type", contentType)
		h.Set("Content-Security-Policy", dashboardPolicy)
		h.Set("Referrer-Policy", "same-origin")
		h.Set("X-Frame-Options", "DENY")
		// Vite puts a content hash in the name of every file in assets.
		if asset {
			h.Set("Cache-Control", "public, max-age=31536000, immutable")
		} else {
			h.Set("Cache-Control", "no-cache")
		}
		_, _ = w.Write(body)
	})
}
