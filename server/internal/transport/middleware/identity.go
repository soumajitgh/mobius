package middleware

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"

	"github.com/soumajitgh/mobius/server/internal/modules/identity"
	"github.com/soumajitgh/mobius/server/internal/platform/config"
)

type principalKey struct{}
type transportKey struct{}
type clientIPKey struct{}

// Principal returns the authenticated identity attached by Bearer or web auth.
func Principal(r *http.Request) identity.Principal {
	return r.Context().Value(principalKey{}).(identity.Principal)
}

// Optional returns the authenticated identity if present on the request context.
func Optional(r *http.Request) (identity.Principal, bool) {
	p, ok := r.Context().Value(principalKey{}).(identity.Principal)
	return p, ok
}

// With attaches an authenticated identity to the request context.
func With(r *http.Request, p identity.Principal) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), principalKey{}, p))
}

// Problem writes an RFC 9457 Problem Details JSON response.
func Problem(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"type":   "about:blank",
		"title":  http.StatusText(status),
		"status": status,
		"code":   code,
	})
}

// ExtractBearer parses an Authorization: Bearer <token> header.
// present is true whenever a non-empty Authorization header was sent.
func ExtractBearer(r *http.Request) (token string, present bool) {
	authHeader := strings.TrimSpace(r.Header.Get("Authorization"))
	if authHeader == "" {
		return "", false
	}
	scheme, raw, found := strings.Cut(authHeader, " ")
	raw = strings.TrimSpace(raw)
	if !found || !strings.EqualFold(scheme, "Bearer") || raw == "" || strings.ContainsAny(raw, " \t") {
		return "", true
	}
	return raw, true
}

// Bearer authenticates API requests using an Authorization: Bearer access token.
// Invalid/expired tokens return 401 invalid_credentials; transient storage or
// context failures return 503 unavailable so clients do not revoke sessions.
func Bearer(s *identity.Service) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if s == nil {
				Problem(w, http.StatusServiceUnavailable, "unavailable")
				return
			}
			token, present := ExtractBearer(r)
			if token != "" {
				p, err := s.Authenticate(r.Context(), token)
				if err == nil && p.User.IsActive {
					s.RecordActivity(r.Context(), p.Session, IP(r), r.Method+" "+r.URL.Path)
					next.ServeHTTP(w, With(r, p))
					return
				}
				if err != nil && !errors.Is(err, identity.ErrDenied) {
					Problem(w, http.StatusServiceUnavailable, "unavailable")
					return
				}
			}
			if present {
				w.Header().Set("WWW-Authenticate", `Bearer realm="mobius", error="invalid_token"`)
			} else {
				w.Header().Set("WWW-Authenticate", `Bearer realm="mobius"`)
			}
			Problem(w, http.StatusUnauthorized, "invalid_credentials")
		})
	}
}

// Role restricts an authenticated route to accounts with the given role.
func Role(role string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if Principal(r).User.Role != role {
				Problem(w, http.StatusForbidden, "forbidden")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func peerIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return strings.TrimSpace(r.RemoteAddr)
	}
	return host
}

// IP returns the client IP address, honoring X-Forwarded-For only when Transport
// verified that the direct peer belongs to a configured trusted proxy.
func IP(r *http.Request) string {
	if ip, ok := r.Context().Value(clientIPKey{}).(string); ok && ip != "" {
		return ip
	}
	return peerIP(r)
}

// Secure reports whether the request arrived over HTTPS directly or via a
// trusted reverse proxy configured in cfg.Proxy.
func Secure(r *http.Request) bool {
	return r.TLS != nil || r.Context().Value(transportKey{}) == true
}

// Transport enforces HTTPS in production, sets HSTS on secure connections, and
// extracts trusted proxy scheme and client IP headers when the peer is in cfg.Proxy.
func Transport(cfg config.Config) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			peer := peerIP(r)
			ip, err := netip.ParseAddr(peer)
			if err == nil && cfg.Proxy.Contains(ip) {
				if strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https") {
					r = r.WithContext(context.WithValue(r.Context(), transportKey{}, true))
				}
				if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
					first, _, _ := strings.Cut(xff, ",")
					if forwarded, parseErr := netip.ParseAddr(strings.TrimSpace(first)); parseErr == nil && forwarded.Zone() == "" {
						r = r.WithContext(context.WithValue(r.Context(), clientIPKey{}, forwarded.String()))
					}
				}
			}
			if Secure(r) {
				w.Header().Set("Strict-Transport-Security", "max-age=31536000")
			} else if cfg.Production {
				Problem(w, http.StatusForbidden, "https_required")
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			next.ServeHTTP(w, r)
		})
	}
}

// SameOrigin validates that any browser Origin header matches the request's
// effective scheme (including TLS-terminating trusted proxies) and host.
// Non-browser clients that omit Origin are permitted.
func SameOrigin(r *http.Request) bool {
	origins := r.Header.Values("Origin")
	if len(origins) == 0 {
		return true
	}
	if len(origins) != 1 {
		return false
	}
	origin, err := url.Parse(origins[0])
	if err != nil || origin.User != nil || origin.Path != "" || origin.RawQuery != "" || origin.ForceQuery || origin.Fragment != "" {
		return false
	}
	scheme := "http"
	if Secure(r) {
		scheme = "https"
	}
	return origin.Scheme == scheme && strings.EqualFold(origin.Host, r.Host)
}

// CSRF requires a matching Origin header on every state-changing web request.
func CSRF(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
			next.ServeHTTP(w, r)
			return
		}
		scheme := "http"
		if Secure(r) {
			scheme = "https"
		}
		if r.Header.Get("Origin") != scheme+"://"+r.Host {
			Problem(w, http.StatusForbidden, "invalid_origin")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// Initialized ensures the Mobius installation has completed onboarding before
// serving authenticated or sign-in endpoints.
func Initialized(s *identity.Service) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if s == nil {
				Problem(w, http.StatusServiceUnavailable, "unavailable")
				return
			}
			ready, err := s.Initialized(r.Context())
			if err != nil {
				Problem(w, http.StatusServiceUnavailable, "unavailable")
				return
			}
			if !ready {
				Problem(w, http.StatusConflict, "onboarding_required")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
