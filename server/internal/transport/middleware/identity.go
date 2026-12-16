package middleware

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/soumajitgh/mobius/server/internal/modules/identity"
	"github.com/soumajitgh/mobius/server/internal/platform/config"
	"golang.org/x/time/rate"
)

type key struct{}

func Principal(r *http.Request) identity.Principal {
	return r.Context().Value(key{}).(identity.Principal)
}
func With(r *http.Request, p identity.Principal) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), key{}, p))
}
func Problem(w http.ResponseWriter, code int, msg string) {
	w.Header().Set("Content-Type", "application/problem+json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(map[string]any{"type": "about:blank", "title": http.StatusText(code), "status": code, "code": msg})
}
func Bearer(s *identity.Service) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if s == nil {
				Problem(w, http.StatusServiceUnavailable, "unavailable")
				return
			}
			authHeader := strings.TrimSpace(r.Header.Get("Authorization"))
			scheme, token, found := strings.Cut(authHeader, " ")
			token = strings.TrimSpace(token)
			if found && strings.EqualFold(scheme, "Bearer") && token != "" && !strings.ContainsAny(token, " \t") {
				if p, e := s.Authenticate(r.Context(), token); e == nil && p.User.IsActive {
					s.RecordActivity(r.Context(), p.Session, IP(r), r.Method+" "+r.URL.Path)
					next.ServeHTTP(w, With(r, p))
					return
				}
			}
			if authHeader != "" {
				w.Header().Set("WWW-Authenticate", `Bearer realm="mobius", error="invalid_token"`)
			} else {
				w.Header().Set("WWW-Authenticate", `Bearer realm="mobius"`)
			}
			Problem(w, http.StatusUnauthorized, "invalid_credentials")
		})
	}
}
func Role(role string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if Principal(r).User.Role != role {
				Problem(w, 403, "forbidden")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
func IP(r *http.Request) string { host, _, _ := net.SplitHostPort(r.RemoteAddr); return host }
func Limit() func(http.Handler) http.Handler {
	type bucket struct {
		lim  *rate.Limiter
		seen time.Time
	}
	var mu sync.Mutex
	byIP := map[string]*bucket{}
	global := rate.NewLimiter(20, 40)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != "POST" {
				next.ServeHTTP(w, r)
				return
			}
			ip := IP(r)
			mu.Lock()
			b := byIP[ip]
			if b == nil {
				if len(byIP) >= 4096 {
					for k, b := range byIP {
						if time.Since(b.seen) > time.Minute {
							delete(byIP, k)
						}
					}
				}
				if len(byIP) < 4096 {
					b = &bucket{lim: rate.NewLimiter(rate.Every(5*time.Second), 10)}
					byIP[ip] = b
				}
			}
			ok := false
			if b != nil {
				b.seen = time.Now()
				ok = b.lim.Allow() && global.Allow()
			}
			mu.Unlock()
			if !ok {
				Problem(w, 429, "rate_limited")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

type transportKey struct{}

func Secure(r *http.Request) bool { return r.TLS != nil || r.Context().Value(transportKey{}) == true }
func Transport(cfg config.Config) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip, _ := netip.ParseAddr(IP(r))
			if cfg.Proxy.Contains(ip) && r.Header.Get("X-Forwarded-Proto") == "https" {
				r = r.WithContext(context.WithValue(r.Context(), transportKey{}, true))
			}
			if Secure(r) {
				w.Header().Set("Strict-Transport-Security", "max-age=31536000")
			} else if cfg.Production {
				Problem(w, 403, "https_required")
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			next.ServeHTTP(w, r)
		})
	}
}
func CSRF(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "POST" {
			scheme := "http"
			if Secure(r) {
				scheme = "https"
			}
			if r.Header.Get("Origin") != scheme+"://"+r.Host {
				Problem(w, 403, "invalid_origin")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
func Optional(r *http.Request) (identity.Principal, bool) {
	p, ok := r.Context().Value(key{}).(identity.Principal)
	return p, ok
}

func Initialized(s *identity.Service) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ready, e := s.Initialized(r.Context())
			if e != nil {
				Problem(w, 503, "unavailable")
				return
			}
			if !ready {
				Problem(w, 409, "onboarding_required")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
