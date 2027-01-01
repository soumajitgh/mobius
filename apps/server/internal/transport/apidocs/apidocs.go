// Package apidocs serves Swagger UI for the REST API of a development server.
package apidocs

import (
	_ "embed"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/swaggest/swgui/v5/static"
)

// Paths of the documentation page and of the OpenAPI document it reads.
const (
	Path     = "/docs"
	SpecPath = "/openapi.json"
)

// Swagger UI needs inline styles and data: images. Scripts run only from files.
const contentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data:; connect-src 'self'; object-src 'none'; base-uri 'none'; " +
	"frame-ancestors 'none'; form-action 'self'"

var (
	//go:embed index.html
	page []byte
	//go:embed init.js
	script []byte
)

// Routes mounts the page and the document, which is OpenAPI JSON.
func Routes(r chi.Router, document []byte) {
	r.Get(SpecPath, serve("application/json", "", document))
	r.Get(Path, serve("text/html; charset=utf-8", "", page))
	r.Get(Path+"/init.js", serve("text/javascript; charset=utf-8", "", script))
	r.Get(Path+"/swagger-ui.css", asset("swagger-ui.css.gz", "text/css; charset=utf-8", "gzip"))
	r.Get(Path+"/swagger-ui-bundle.js", asset("swagger-ui-bundle.js.gz", "text/javascript; charset=utf-8", "gzip"))
	r.Get(Path+"/favicon-32x32.png", asset("favicon-32x32.png", "image/png", ""))
}

func asset(name, contentType, encoding string) http.HandlerFunc {
	body, err := static.FS.ReadFile(name)
	if err != nil {
		panic(err)
	}
	return serve(contentType, encoding, body)
}

func serve(contentType, encoding string, body []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		h := w.Header()
		h.Set("Content-Type", contentType)
		if encoding != "" {
			h.Set("Content-Encoding", encoding)
		}
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Cache-Control", "no-cache")
		_, _ = w.Write(body)
	}
}
