package web

import (
	"context"
	"errors"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/soumajitgh/mobius/server/internal/modules/session"
	"github.com/soumajitgh/mobius/server/internal/runtime/protocol"
	"github.com/soumajitgh/mobius/server/internal/transport/middleware"
)

const editorPathPrefix = "/web/editor/"

// sessionEditors launches and tunnels OpenVSCode Server inside session
// sandboxes; session.Manager provides it.
type sessionEditors interface {
	OpenEditor(ctx context.Context, sessionID, basePath string) (*session.EditorTunnel, error)
}

func isEditorProxyPath(path string) bool {
	return path == "/web/editor" || strings.HasPrefix(path, editorPathPrefix)
}

func editorBasePath(sessionID string) string {
	return editorPathPrefix + sessionID
}

func editorRedirectURL(sessionID string) string {
	return editorBasePath(sessionID) + "/?folder=" + url.QueryEscape(protocol.WorkspaceRoot)
}

func (a projectAdmin) editors() sessionEditors {
	e, _ := a.Sessions.(sessionEditors)
	return e
}

// editorProxies caches one ReverseProxy (and its keep-alive HTTP transport)
// per live EditorTunnel so VS Code asset loads reuse pooled yamux streams.
type editorProxies struct {
	mu      sync.Mutex
	byEntry map[*session.EditorTunnel]*httputil.ReverseProxy
}

func (p *editorProxies) get(tunnel *session.EditorTunnel) *httputil.ReverseProxy {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.byEntry == nil {
		p.byEntry = map[*session.EditorTunnel]*httputil.ReverseProxy{}
	}
	for t, proxy := range p.byEntry {
		if !t.Alive() {
			if tr, ok := proxy.Transport.(*http.Transport); ok {
				tr.CloseIdleConnections()
			}
			delete(p.byEntry, t)
		}
	}
	if proxy := p.byEntry[tunnel]; proxy != nil {
		return proxy
	}
	transport := &http.Transport{
		DialContext:         tunnel.DialContext,
		MaxIdleConns:        32,
		MaxIdleConnsPerHost: 32,
		IdleConnTimeout:     90 * time.Second,
	}
	target := &url.URL{Scheme: "http", Host: "127.0.0.1"}
	token := tunnel.Token()
	proxy := &httputil.ReverseProxy{
		Transport: transport,
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.Host = pr.In.Host
			proto := "http"
			if middleware.Secure(pr.In) {
				proto = "https"
			}
			pr.Out.Header.Set("X-Forwarded-Proto", proto)
			pr.Out.Header.Set("X-Forwarded-Host", pr.In.Host)
			// Strip Mobius auth cookies so sandboxed extensions never see them,
			// and inject the per-launch connection token via the vscode-tkn
			// cookie instead of a ?tkn= query parameter (OpenVSCode Server
			// 302-redirects any ?tkn= URL to strip it, which would otherwise
			// loop forever).
			pr.Out.Header.Del("Cookie")
			for _, c := range pr.In.Cookies() {
				switch c.Name {
				case "mobius_access", "mobius_refresh", "mobius_sidebar", "vscode-tkn":
					continue
				}
				pr.Out.AddCookie(c)
			}
			if token != "" {
				pr.Out.AddCookie(&http.Cookie{Name: "vscode-tkn", Value: token})
			}
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, _ error) {
			Error(w, r, http.StatusBadGateway)
		},
	}
	p.byEntry[tunnel] = proxy
	return proxy
}

// openSessionEditor starts the session's web editor if needed and redirects the
// browser into the proxied OpenVSCode Server workspace.
func (a projectAdmin) openSessionEditor(w http.ResponseWriter, r *http.Request) {
	editors := a.editors()
	if editors == nil {
		Error(w, r, http.StatusNotFound)
		return
	}
	s, ok := a.loadSession(w, r)
	if !ok {
		return
	}
	if s.Status != session.Ready {
		http.Redirect(w, r, sessionURL(s.ProjectID, s.ID), http.StatusSeeOther)
		return
	}
	if _, err := editors.OpenEditor(r.Context(), s.ID, editorBasePath(s.ID)); err != nil {
		switch {
		case errors.Is(err, session.ErrNotReady):
			http.Redirect(w, r, sessionURL(s.ProjectID, s.ID), http.StatusSeeOther)
		default:
			a.logger.Errorw("open session editor", "session", s.ID, "error", err)
			Error(w, r, http.StatusServiceUnavailable)
		}
		return
	}
	http.Redirect(w, r, editorRedirectURL(s.ID), http.StatusFound)
}

// proxySessionEditor authenticates the caller, checks session ownership, and
// reverse-proxies HTTP and WebSocket traffic to the session's OpenVSCode Server.
func (a projectAdmin) proxySessionEditor(w http.ResponseWriter, r *http.Request) {
	editors := a.editors()
	if editors == nil {
		Error(w, r, http.StatusNotFound)
		return
	}
	id := chi.URLParam(r, "session")
	s, err := a.Sessions.Get(r.Context(), id)
	switch {
	case errors.Is(err, session.ErrNotFound):
		Error(w, r, http.StatusNotFound)
		return
	case err != nil:
		Error(w, r, http.StatusServiceUnavailable)
		return
	case s.OwnerID != middleware.Principal(r).User.ID:
		Error(w, r, http.StatusNotFound)
		return
	}

	base := editorBasePath(s.ID)
	if r.URL.Path == base {
		http.Redirect(w, r, editorRedirectURL(s.ID), http.StatusFound)
		return
	}

	if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		scheme := "http"
		if middleware.Secure(r) {
			scheme = "https"
		}
		if r.Header.Get("Origin") != scheme+"://"+r.Host {
			Error(w, r, http.StatusForbidden)
			return
		}
	}

	tunnel, err := editors.OpenEditor(r.Context(), s.ID, base)
	switch {
	case errors.Is(err, session.ErrNotReady):
		Error(w, r, http.StatusConflict)
		return
	case err != nil:
		a.logger.Errorw("proxy session editor", "session", s.ID, "error", err)
		Error(w, r, http.StatusServiceUnavailable)
		return
	}
	// Let upstream OpenVSCode Server control caching of its static assets.
	w.Header().Del("Cache-Control")
	a.editorProxy.get(tunnel).ServeHTTP(w, r)
}
