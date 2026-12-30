//go:build !embedweb

package spa

import "net/http"

// Handler returns nil: only builds with the embedweb tag contain the dashboard.
func Handler() http.Handler { return nil }
