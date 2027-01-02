package middleware

import (
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"slices"
	"strings"

	"github.com/soumajitgh/mobius/apps/server/internal/config"
)

const (
	corsAllowMethods = "GET, POST, PUT, PATCH, DELETE, OPTIONS"
	corsAllowHeaders = "Authorization, Content-Type, Idempotency-Key, X-Client-Platform, X-Client-Version"
	corsExposeHeader = "X-Request-ID, Retry-After, Location, ETag"
	corsMaxAge       = "600"
)

// OriginAllowed reports whether a request's browser Origin header is allowed by
// same-origin rules, configured MOBIUS_SERVER_CORS_ORIGINS, or loopback origins in
// development mode. Non-browser requests without an Origin header are allowed.
func OriginAllowed(r *http.Request, cfg config.Config) bool {
	origins := r.Header.Values("Origin")
	if len(origins) == 0 {
		return true
	}
	if len(origins) != 1 {
		return false
	}
	normalized, ok := parseOriginHeader(origins[0])
	if !ok {
		return false
	}
	if SameOrigin(r) {
		return true
	}
	if slices.Contains(cfg.CORSOrigins, normalized) {
		return true
	}
	return !cfg.Production && isDevLoopbackOrigin(normalized)
}

// CORS handles cross-origin browser requests and preflight OPTIONS checks for
// the standalone API server using MOBIUS_SERVER_CORS_ORIGINS (plus localhost in dev).
func CORS(cfg config.Config) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Add("Vary", "Origin")

			originHeader := r.Header.Get("Origin")
			isPreflight := r.Method == http.MethodOptions && r.Header.Get("Access-Control-Request-Method") != ""
			if isPreflight {
				w.Header().Add("Vary", "Access-Control-Request-Method")
				w.Header().Add("Vary", "Access-Control-Request-Headers")
			}

			if originHeader != "" && OriginAllowed(r, cfg) {
				h := w.Header()
				h.Set("Access-Control-Allow-Origin", originHeader)
				h.Set("Access-Control-Allow-Methods", corsAllowMethods)
				h.Set("Access-Control-Allow-Headers", corsAllowHeaders)
				h.Set("Access-Control-Expose-Headers", corsExposeHeader)
				h.Set("Access-Control-Max-Age", corsMaxAge)
				if isPreflight {
					w.WriteHeader(http.StatusNoContent)
					return
				}
			} else if isPreflight {
				writeProblem(w, http.StatusForbidden, "origin_forbidden")
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

func parseOriginHeader(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
		u.User != nil || u.Path != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return "", false
	}
	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host), true
}

func isDevLoopbackOrigin(normalized string) bool {
	u, err := url.Parse(normalized)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return false
	}
	host := u.Hostname()
	if strings.EqualFold(host, "localhost") {
		return true
	}
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.IsLoopback()
	}
	// Handle bracketed IPv6 if Parse failed on zone/format.
	if h, _, err := net.SplitHostPort(u.Host); err == nil {
		if ip, err := netip.ParseAddr(h); err == nil {
			return ip.IsLoopback()
		}
	}
	return false
}
