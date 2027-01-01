//go:build !embedweb

package webui

import "net/http"

// Dashboard returns nil: only builds with the embedweb tag contain the dashboard.
func Dashboard() http.Handler { return nil }
