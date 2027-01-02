package gitprovider

import (
	"context"
	"crypto/sha256"
	"sync"
	"time"
)

const repoListingTTL = 2 * time.Minute

// repoListing is one cached repository listing. Concurrent callers share the
// fetch that ready closes.
type repoListing struct {
	ready   chan struct{}
	repos   []RepositorySummary
	err     error
	expires time.Time
}

func (l *repoListing) expired(now time.Time) bool {
	select {
	case <-l.ready:
		return !now.Before(l.expires)
	default:
		return false
	}
}

// RepoListings caches repository listings per host and token.
type RepoListings struct {
	mu      sync.Mutex
	entries map[[32]byte]*repoListing
}

// Get returns a cached listing or shares an in-flight fetch.
func (c *RepoListings) Get(ctx context.Context, host, token string, fetch func(context.Context) ([]RepositorySummary, error)) ([]RepositorySummary, error) {
	key := sha256.Sum256([]byte(host + "\x00" + token))
	c.mu.Lock()
	if c.entries == nil {
		c.entries = map[[32]byte]*repoListing{}
	}
	entry := c.entries[key]
	if entry == nil || entry.expired(time.Now()) {
		entry = &repoListing{ready: make(chan struct{})}
		c.entries[key] = entry
		// The fetch outlives the request that started it, so a user who
		// keeps typing still benefits from the result.
		fetchCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		go func() {
			defer cancel()
			repos, err := fetch(fetchCtx)
			c.mu.Lock()
			entry.repos, entry.err, entry.expires = repos, err, time.Now().Add(repoListingTTL)
			if err != nil {
				delete(c.entries, key)
			}
			c.mu.Unlock()
			close(entry.ready)
		}()
	}
	c.mu.Unlock()
	select {
	case <-entry.ready:
		return entry.repos, entry.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}
