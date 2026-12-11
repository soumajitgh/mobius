package middleware

import (
	"net/http"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// APISecurity applies baseline security headers to JSON API responses.
func APISecurity(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

// ReadLimit applies a per-IP and global rate limit suitable for authenticated
// API polling and read endpoints. It sets Retry-After when rejecting requests.
func ReadLimit() func(http.Handler) http.Handler {
	type bucket struct {
		lim  *rate.Limiter
		seen time.Time
	}
	var mu sync.Mutex
	byIP := map[string]*bucket{}
	global := rate.NewLimiter(100, 200)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			key := "ip:" + IP(r)
			if p, ok := Optional(r); ok {
				key = "user:" + p.User.ID.String()
			}
			mu.Lock()
			b := byIP[key]
			if b == nil {
				if len(byIP) >= 4096 {
					for k, entry := range byIP {
						if time.Since(entry.seen) > time.Minute {
							delete(byIP, k)
						}
					}
				}
				if len(byIP) < 4096 {
					b = &bucket{lim: rate.NewLimiter(rate.Limit(5), 30)}
					byIP[key] = b
				}
			}
			ok := false
			if b != nil {
				b.seen = time.Now()
				ok = b.lim.Allow() && global.Allow()
			}
			mu.Unlock()
			if !ok {
				w.Header().Set("Retry-After", "2")
				Problem(w, http.StatusTooManyRequests, "rate_limited")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}
