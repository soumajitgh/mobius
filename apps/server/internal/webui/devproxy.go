package webui

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httputil"
	"net/url"

	"go.uber.org/zap"
)

// NewDevProxy returns a reverse proxy to a local Vite dev server for
// development runs without an embedded dashboard.
func NewDevProxy(rawTarget string, logger *zap.SugaredLogger) (http.Handler, error) {
	target, err := url.Parse(rawTarget)
	if err != nil || (target.Scheme != "http" && target.Scheme != "https") || target.Host == "" {
		return nil, fmt.Errorf("invalid web dev proxy target %q", rawTarget)
	}

	return &httputil.ReverseProxy{
		FlushInterval: -1,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.SetXForwarded()
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			if errors.Is(err, context.Canceled) {
				return
			}
			if logger != nil {
				logger.Warnw("web dev proxy request failed", "target", rawTarget, "path", r.URL.Path, "error", err)
			}
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(http.StatusBadGateway)
			_, _ = fmt.Fprintf(w, "Web dashboard dev server at %s is unavailable. Start it with make dev or make dev-web.\n", rawTarget)
		},
	}, nil
}
