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

type limiterConfig struct {
	perKeyRate   rate.Limit
	perKeyBurst  int
	globalRate   rate.Limit
	globalBurst  int
	retryAfter   string
	keyByUser    bool
	allowRequest func(r *http.Request) bool
}

func newKeyedLimiter(cfg limiterConfig) func(http.Handler) http.Handler {
	type bucket struct {
		lim  *rate.Limiter
		seen time.Time
	}
	var mu sync.Mutex
	buckets := map[string]*bucket{}
	global := rate.NewLimiter(cfg.globalRate, cfg.globalBurst)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if cfg.allowRequest != nil && !cfg.allowRequest(r) {
				next.ServeHTTP(w, r)
				return
			}
			key := "ip:" + IP(r)
			if cfg.keyByUser {
				if p, ok := Optional(r); ok {
					key = "user:" + p.User.ID.String()
				}
			}
			mu.Lock()
			b := buckets[key]
			if b == nil {
				if len(buckets) >= 4096 {
					for k, entry := range buckets {
						if time.Since(entry.seen) > time.Minute {
							delete(buckets, k)
						}
					}
				}
				if len(buckets) < 4096 {
					b = &bucket{lim: rate.NewLimiter(cfg.perKeyRate, cfg.perKeyBurst)}
					buckets[key] = b
				}
			}
			ok := false
			if b != nil {
				b.seen = time.Now()
				ok = b.lim.Allow() && global.Allow()
			}
			mu.Unlock()
			if !ok {
				if cfg.retryAfter != "" {
					w.Header().Set("Retry-After", cfg.retryAfter)
				}
				Problem(w, http.StatusTooManyRequests, "rate_limited")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// AuthLimit applies a strict IP-keyed rate limit to unauthenticated onboarding,
// sign-in and device pairing POST endpoints.
func AuthLimit() func(http.Handler) http.Handler {
	return newKeyedLimiter(limiterConfig{
		perKeyRate:  rate.Every(5 * time.Second),
		perKeyBurst: 10,
		globalRate:  20,
		globalBurst: 40,
		retryAfter:  "5",
		allowRequest: func(r *http.Request) bool {
			return r.Method == http.MethodPost
		},
	})
}

// Limit is an alias for AuthLimit used on web form POST endpoints.
func Limit() func(http.Handler) http.Handler {
	return AuthLimit()
}

// RefreshLimit applies a moderate IP-keyed rate limit to token rotation so
// normal multi-tab or mobile refreshes are never throttled by chat traffic.
func RefreshLimit() func(http.Handler) http.Handler {
	return newKeyedLimiter(limiterConfig{
		perKeyRate:  rate.Limit(1),
		perKeyBurst: 10,
		globalRate:  30,
		globalBurst: 60,
		retryAfter:  "2",
		allowRequest: func(r *http.Request) bool {
			return r.Method == http.MethodPost
		},
	})
}

// WriteLimit applies a per-account rate limit to all mutating authenticated
// API operations (POST, PUT, PATCH, DELETE).
func WriteLimit() func(http.Handler) http.Handler {
	return newKeyedLimiter(limiterConfig{
		perKeyRate:  rate.Limit(2),
		perKeyBurst: 20,
		globalRate:  50,
		globalBurst: 100,
		retryAfter:  "2",
		keyByUser:   true,
		allowRequest: func(r *http.Request) bool {
			switch r.Method {
			case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
				return true
			default:
				return false
			}
		},
	})
}

// ReadLimit applies a per-account rate limit to authenticated API reads and
// polling endpoints.
func ReadLimit() func(http.Handler) http.Handler {
	return newKeyedLimiter(limiterConfig{
		perKeyRate:  rate.Limit(5),
		perKeyBurst: 30,
		globalRate:  100,
		globalBurst: 200,
		retryAfter:  "2",
		keyByUser:   true,
	})
}
