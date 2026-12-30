package editor

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/modules/session"
	"github.com/soumajitgh/mobius/server/internal/platform/nanoid"
	"github.com/soumajitgh/mobius/server/internal/runtime/protocol"
	"github.com/soumajitgh/mobius/server/internal/transport/middleware"
	"go.uber.org/zap"
)

const (
	PathPrefix = "/editor/"
	cookieName = "mobius_editor"
	ticketTTL  = 60 * time.Second
	grantTTL   = 12 * time.Hour
	maxTickets = 256
	maxGrants  = 512
)

// SessionReader loads session metadata to verify ownership and readiness.
type SessionReader interface {
	Get(context.Context, string) (*session.Session, error)
}

// TunnelOpener launches and tunnels OpenVSCode Server inside a sandbox.
type TunnelOpener interface {
	OpenEditor(ctx context.Context, sessionID, basePath string) (*session.EditorTunnel, error)
}

type ticketRecord struct {
	sessionID string
	ownerID   uuid.UUID
	expiresAt time.Time
}

type grantRecord struct {
	sessionID string
	ownerID   uuid.UUID
	expiresAt time.Time
}

// Handler authenticates and reverse-proxies HTTP and WebSocket traffic to
// session OpenVSCode Server instances under /editor/{session}/* using
// short-lived single-use launch tickets exchanged for scoped HttpOnly cookies.
type Handler struct {
	sessions SessionReader
	editors  TunnelOpener
	logger   *zap.SugaredLogger

	mu      sync.Mutex
	tickets map[string]ticketRecord
	grants  map[string]grantRecord
	proxies map[*session.EditorTunnel]*httputil.ReverseProxy
}

// New constructs a standalone editor proxy handler.
func New(sessions SessionReader, editors TunnelOpener, logger *zap.SugaredLogger) *Handler {
	return &Handler{
		sessions: sessions,
		editors:  editors,
		logger:   logger,
		tickets:  make(map[string]ticketRecord),
		grants:   make(map[string]grantRecord),
		proxies:  make(map[*session.EditorTunnel]*httputil.ReverseProxy),
	}
}

// BasePath returns the reverse-proxy base path for a session's web editor.
func BasePath(sessionID string) string {
	return PathPrefix + sessionID
}

// WorkspaceURL returns the canonical proxied workspace URL for a session.
func WorkspaceURL(sessionID string) string {
	return BasePath(sessionID) + "/?folder=" + url.QueryEscape(protocol.WorkspaceRoot)
}

// LaunchURL mints a single-use launch ticket bound to sessionID and ownerID
// and returns the relative URL the browser opens in a new tab.
func (h *Handler) LaunchURL(sessionID string, ownerID uuid.UUID) string {
	ticket := randomToken()
	now := time.Now().UTC()

	h.mu.Lock()
	for k, v := range h.tickets {
		if now.After(v.expiresAt) {
			delete(h.tickets, k)
		}
	}
	if len(h.tickets) >= maxTickets {
		for k := range h.tickets {
			delete(h.tickets, k)
			if len(h.tickets) < maxTickets {
				break
			}
		}
	}
	h.tickets[ticket] = ticketRecord{
		sessionID: sessionID,
		ownerID:   ownerID,
		expiresAt: now.Add(ticketTTL),
	}
	h.mu.Unlock()

	return BasePath(sessionID) + "?ticket=" + url.QueryEscape(ticket)
}

// Routes mounts the standalone editor proxy routes onto r.
func (h *Handler) Routes(r chi.Router) {
	r.HandleFunc("/editor/{session}", h.serve)
	r.HandleFunc("/editor/{session}/*", h.serve)
}

func (h *Handler) redeemTicket(ticket, sessionID string) (uuid.UUID, bool) {
	now := time.Now().UTC()
	h.mu.Lock()
	defer h.mu.Unlock()
	rec, ok := h.tickets[ticket]
	if !ok {
		return uuid.Nil, false
	}
	delete(h.tickets, ticket)
	if now.After(rec.expiresAt) || rec.sessionID != sessionID {
		return uuid.Nil, false
	}
	return rec.ownerID, true
}

func (h *Handler) issueGrant(sessionID string, ownerID uuid.UUID) string {
	token := randomToken()
	now := time.Now().UTC()
	h.mu.Lock()
	for k, v := range h.grants {
		if now.After(v.expiresAt) {
			delete(h.grants, k)
		}
	}
	if len(h.grants) >= maxGrants {
		for k := range h.grants {
			delete(h.grants, k)
			if len(h.grants) < maxGrants {
				break
			}
		}
	}
	h.grants[token] = grantRecord{
		sessionID: sessionID,
		ownerID:   ownerID,
		expiresAt: now.Add(grantTTL),
	}
	h.mu.Unlock()
	return token
}

func (h *Handler) checkGrant(token, sessionID string) (uuid.UUID, bool) {
	now := time.Now().UTC()
	h.mu.Lock()
	defer h.mu.Unlock()
	rec, ok := h.grants[token]
	if !ok || now.After(rec.expiresAt) || rec.sessionID != sessionID {
		if ok && now.After(rec.expiresAt) {
			delete(h.grants, token)
		}
		return uuid.Nil, false
	}
	return rec.ownerID, true
}

func (h *Handler) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("X-Frame-Options", "SAMEORIGIN")

	if h.sessions == nil || h.editors == nil {
		http.Error(w, http.StatusText(http.StatusNotFound), http.StatusNotFound)
		return
	}

	id := chi.URLParam(r, "session")
	if !nanoid.Valid(id) {
		http.Error(w, http.StatusText(http.StatusNotFound), http.StatusNotFound)
		return
	}

	base := BasePath(id)

	// Launch flow: exchange single-use ticket for a scoped HttpOnly cookie and
	// redirect to strip the ticket from the browser address bar.
	if r.Method == http.MethodGet && r.URL.Path == base {
		if ticket := strings.TrimSpace(r.URL.Query().Get("ticket")); ticket != "" {
			ownerID, ok := h.redeemTicket(ticket, id)
			if !ok {
				http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
				return
			}
			s, err := h.sessions.Get(r.Context(), id)
			if err != nil || s == nil || s.OwnerID != ownerID {
				http.Error(w, http.StatusText(http.StatusNotFound), http.StatusNotFound)
				return
			}
			if s.Status != session.Ready {
				http.Error(w, http.StatusText(http.StatusConflict), http.StatusConflict)
				return
			}
			grant := h.issueGrant(id, ownerID)
			http.SetCookie(w, &http.Cookie{
				Name:     cookieName,
				Value:    grant,
				Path:     base,
				HttpOnly: true,
				Secure:   middleware.Secure(r),
				SameSite: http.SameSiteLaxMode,
				MaxAge:   int(grantTTL.Seconds()),
			})
			http.Redirect(w, r, WorkspaceURL(id), http.StatusFound)
			return
		}
	}

	cookie, err := r.Cookie(cookieName)
	if err != nil || strings.TrimSpace(cookie.Value) == "" {
		http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
		return
	}
	ownerID, ok := h.checkGrant(cookie.Value, id)
	if !ok {
		http.Error(w, http.StatusText(http.StatusUnauthorized), http.StatusUnauthorized)
		return
	}

	s, err := h.sessions.Get(r.Context(), id)
	switch {
	case errors.Is(err, session.ErrNotFound):
		http.Error(w, http.StatusText(http.StatusNotFound), http.StatusNotFound)
		return
	case err != nil:
		http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
		return
	case s.OwnerID != ownerID:
		http.Error(w, http.StatusText(http.StatusNotFound), http.StatusNotFound)
		return
	}

	if r.URL.Path == base {
		http.Redirect(w, r, WorkspaceURL(s.ID), http.StatusFound)
		return
	}

	if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		scheme := "http"
		if middleware.Secure(r) {
			scheme = "https"
		}
		if r.Header.Get("Origin") != scheme+"://"+r.Host {
			http.Error(w, http.StatusText(http.StatusForbidden), http.StatusForbidden)
			return
		}
	}

	tunnel, err := h.editors.OpenEditor(r.Context(), s.ID, base)
	switch {
	case errors.Is(err, session.ErrNotReady):
		http.Error(w, http.StatusText(http.StatusConflict), http.StatusConflict)
		return
	case err != nil:
		if h.logger != nil {
			h.logger.Errorw("proxy session editor", "session", s.ID, "error", err)
		}
		http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
		return
	}

	w.Header().Del("Cache-Control")
	h.proxyFor(tunnel).ServeHTTP(w, r)
}

func (h *Handler) proxyFor(tunnel *session.EditorTunnel) *httputil.ReverseProxy {
	h.mu.Lock()
	defer h.mu.Unlock()
	for t, proxy := range h.proxies {
		if !t.Alive() {
			if tr, ok := proxy.Transport.(*http.Transport); ok {
				tr.CloseIdleConnections()
			}
			delete(h.proxies, t)
		}
	}
	if proxy := h.proxies[tunnel]; proxy != nil {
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
			pr.Out.Header.Del("Cookie")
			for _, c := range pr.In.Cookies() {
				switch c.Name {
				case "mobius_access", "mobius_refresh", "mobius_sidebar", cookieName, "vscode-tkn":
					continue
				}
				pr.Out.AddCookie(c)
			}
			if token != "" {
				pr.Out.AddCookie(&http.Cookie{Name: "vscode-tkn", Value: token})
			}
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			http.Error(w, http.StatusText(http.StatusBadGateway), http.StatusBadGateway)
		},
	}
	h.proxies[tunnel] = proxy
	return proxy
}

func randomToken() string {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b[:])
}
