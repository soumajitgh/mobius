package httpkit

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"sync"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/httpkit/middleware"
)

// RetryHeader declares the optional Idempotency-Key request header.
type RetryHeader struct {
	Key string `header:"Idempotency-Key" minLength:"8" maxLength:"80" doc:"Optional retry key. Successful results replay for ten minutes on this server process."`
}

type retryEntry[T any] struct {
	digest  [32]byte
	done    chan struct{}
	value   *T
	err     error
	expires time.Time
}

// Retriable scopes keys to the account and operation. Cache only successful
// non-secret responses. Concurrent retries wait for the original handler.
func Retriable[I, O any](handle func(context.Context, *I) (*O, error)) func(context.Context, *I) (*O, error) {
	var mu sync.Mutex
	entries := map[string]*retryEntry[O]{}
	return func(ctx context.Context, in *I) (out *O, err error) {
		keys := HTTPRequest(ctx).Header.Values("Idempotency-Key")
		if len(keys) == 0 {
			return handle(ctx, in)
		}
		if len(keys) != 1 || len(keys[0]) < 8 || len(keys[0]) > 80 {
			return nil, Invalid(FieldErrors{"Idempotency-Key": "invalid"})
		}
		key := middleware.PrincipalFrom(ctx).User.ID.String() + "/" + keys[0]
		body, err := json.Marshal(in)
		if err != nil {
			return nil, FailureInvalidInput.Problem()
		}
		digest := sha256.Sum256(body)
		mu.Lock()
		now := time.Now()
		for k, e := range entries {
			if !e.expires.IsZero() && !e.expires.After(now) {
				delete(entries, k)
			}
		}
		if e := entries[key]; e != nil {
			mu.Unlock()
			if e.digest != digest {
				return nil, FailureIdempotencyConflict.Problem()
			}
			select {
			case <-ctx.Done():
				return nil, FailureUnavailable.Problem()
			case <-e.done:
				return e.value, e.err
			}
		}
		if len(entries) >= 1024 {
			mu.Unlock()
			return nil, FailureUnavailable.Problem()
		}
		e := &retryEntry[O]{digest: digest, done: make(chan struct{})}
		entries[key] = e
		mu.Unlock()
		defer func() {
			mu.Lock()
			defer mu.Unlock()
			e.value, e.err = out, err
			if err != nil || out == nil {
				delete(entries, key)
				if err == nil {
					e.err = FailureInternalError.Problem()
				}
			} else {
				e.expires = time.Now().Add(10 * time.Minute)
			}
			close(e.done)
		}()
		return handle(ctx, in)
	}
}
