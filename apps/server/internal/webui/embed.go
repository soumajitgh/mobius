//go:build embedweb

package webui

import (
	"embed"
	"io/fs"
	"net/http"
)

// Naming index.html makes the build fail when the dashboard has not been built.
//
//go:embed dist/index.html all:dist
var embedded embed.FS

// Dashboard serves the embedded dashboard.
func Dashboard() http.Handler {
	dist, err := fs.Sub(embedded, "dist")
	if err != nil {
		panic(err)
	}
	return NewDashboard(dist)
}
