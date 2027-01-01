// Package webui serves the pages that people open in a browser: the web dashboard
// that release builds embed, and the Swagger UI of a development server.
package webui

import (
	_ "embed"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/swaggest/swgui/v5/static"
)

// Paths of the documentation page and of the OpenAPI document it reads.
const (
	APIDocsPath = "/docs"
	SpecPath    = "/openapi.json"
)

// Swagger UI needs inline styles and data: images. Scripts run only from files.
const apiDocsPolicy = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; " +
	"img-src 'self' data:; connect-src 'self'; object-src 'none'; base-uri 'none'; " +
	"frame-ancestors 'none'; form-action 'self'"

var (
	//go:embed apidocs/index.html
	apiDocsPage []byte
	//go:embed apidocs/init.js
	apiDocsScript []byte
)

// APIDocsRoutes mounts the page and the document, which is OpenAPI JSON.
func APIDocsRoutes(r chi.Router, document []byte) {
	r.Get(SpecPath, serveAPIDocs("application/json", "", document))
	r.Get(APIDocsPath, serveAPIDocs("text/html; charset=utf-8", "", apiDocsPage))
	r.Get(APIDocsPath+"/init.js", serveAPIDocs("text/javascript; charset=utf-8", "", apiDocsScript))
	r.Get(APIDocsPath+"/swagger-ui.css", apiDocsAsset("swagger-ui.css.gz", "text/css; charset=utf-8", "gzip"))
	r.Get(APIDocsPath+"/swagger-ui-bundle.js", apiDocsAsset("swagger-ui-bundle.js.gz", "text/javascript; charset=utf-8", "gzip"))
	r.Get(APIDocsPath+"/favicon-32x32.png", apiDocsAsset("favicon-32x32.png", "image/png", ""))
}

func apiDocsAsset(name, contentType, encoding string) http.HandlerFunc {
	body, err := static.FS.ReadFile(name)
	if err != nil {
		panic(err)
	}
	return serveAPIDocs(contentType, encoding, body)
}

func serveAPIDocs(contentType, encoding string, body []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		h := w.Header()
		h.Set("Content-Type", contentType)
		if encoding != "" {
			h.Set("Content-Encoding", encoding)
		}
		h.Set("Content-Security-Policy", apiDocsPolicy)
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Cache-Control", "no-cache")
		_, _ = w.Write(body)
	}
}
