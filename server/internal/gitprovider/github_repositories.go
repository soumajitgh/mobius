package gitprovider

import (
	"cmp"
	"context"
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	// GitHub lists at most this many of the token's most recently pushed repositories.
	githubPageSize = 50
	githubMaxPages = 10
	// githubListingTTL bounds how stale the picker can be. It also keeps a
	// typing user from spending one API request per keystroke.
	githubListingTTL = 2 * time.Minute
)

var _ RepositoryBrowser = (*GitHubProvider)(nil)

// githubListing is one cached /user/repos listing. Concurrent callers share
// the fetch that ready closes.
type githubListing struct {
	ready   chan struct{}
	repos   []RepositorySummary
	err     error
	expires time.Time
}

type githubListings struct {
	mu      sync.Mutex
	entries map[[32]byte]*githubListing
}

func (*GitHubProvider) CloneURL(repo Repository) string {
	return "https://" + githubHost + "/" + repo.Owner + "/" + repo.Name + ".git"
}

// Repositories filters the token's cached repository listing locally. The
// search API has a low rate limit and inconsistent coverage of private
// organization repositories, so it is not used.
func (g *GitHubProvider) Repositories(ctx context.Context, token, query string, limit int) ([]RepositorySummary, error) {
	repos, err := g.listing(ctx, token)
	if err != nil {
		return nil, err
	}
	return RankRepositories(repos, query, limit), nil
}

func (g *GitHubProvider) listing(ctx context.Context, token string) ([]RepositorySummary, error) {
	key := sha256.Sum256([]byte(token))
	g.listings.mu.Lock()
	if g.listings.entries == nil {
		g.listings.entries = map[[32]byte]*githubListing{}
	}
	entry := g.listings.entries[key]
	if entry == nil || entry.expired(time.Now()) {
		entry = &githubListing{ready: make(chan struct{})}
		g.listings.entries[key] = entry
		// The fetch outlives the request that started it, so a user who
		// keeps typing still benefits from the result.
		fetch, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		go func() {
			defer cancel()
			repos, err := g.fetchRepositories(fetch, token)
			g.listings.mu.Lock()
			entry.repos, entry.err, entry.expires = repos, err, time.Now().Add(githubListingTTL)
			if err != nil {
				delete(g.listings.entries, key)
			}
			g.listings.mu.Unlock()
			close(entry.ready)
		}()
	}
	g.listings.mu.Unlock()
	select {
	case <-entry.ready:
		return entry.repos, entry.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (l *githubListing) expired(now time.Time) bool {
	select {
	case <-l.ready:
		return !now.Before(l.expires)
	default:
		return false
	}
}

type githubRepository struct {
	Name     string `json:"name"`
	FullName string `json:"full_name"`
	Owner    struct {
		Login string `json:"login"`
	} `json:"owner"`
	Description   string    `json:"description"`
	DefaultBranch string    `json:"default_branch"`
	Private       bool      `json:"private"`
	Archived      bool      `json:"archived"`
	Fork          bool      `json:"fork"`
	PushedAt      time.Time `json:"pushed_at"`
}

func (g *GitHubProvider) fetchRepositories(ctx context.Context, token string) ([]RepositorySummary, error) {
	var out []RepositorySummary
	for page := 1; page <= githubMaxPages; page++ {
		var batch []githubRepository
		path := fmt.Sprintf("/user/repos?affiliation=owner,collaborator,organization_member&sort=pushed&per_page=%d&page=%d", githubPageSize, page)
		if _, err := g.get(ctx, token, path, &batch); err != nil {
			return nil, err
		}
		for _, r := range batch {
			repo := Repository{Owner: r.Owner.Login, Name: r.Name}
			if !githubSegment.MatchString(repo.Owner) || !githubSegment.MatchString(repo.Name) {
				continue
			}
			out = append(out, RepositorySummary{
				Repository: repo, Description: r.Description, CloneURL: g.CloneURL(repo),
				DefaultBranch: r.DefaultBranch, Private: r.Private, Archived: r.Archived, Fork: r.Fork, PushedAt: r.PushedAt,
			})
		}
		if len(batch) < githubPageSize {
			break
		}
	}
	return out, nil
}

// RankRepositories keeps repositories matching query, ordered by how closely
// the name matches, then by their original order. An empty query keeps the
// first limit repositories.
func RankRepositories(repos []RepositorySummary, query string, limit int) []RepositorySummary {
	q := strings.ToLower(strings.TrimSpace(query))
	type ranked struct {
		repo  RepositorySummary
		score int
	}
	var matches []ranked
	for _, r := range repos {
		name, full := strings.ToLower(r.Name), strings.ToLower(r.String())
		score := -1
		switch {
		case q == "", name == q, full == q:
			score = 0
		case strings.HasPrefix(name, q):
			score = 1
		case strings.HasPrefix(full, q):
			score = 2
		case strings.Contains(name, q):
			score = 3
		case strings.Contains(full, q):
			score = 4
		case strings.Contains(strings.ToLower(r.Description), q):
			score = 5
		}
		if score >= 0 {
			matches = append(matches, ranked{r, score})
		}
	}
	slices.SortStableFunc(matches, func(a, b ranked) int { return cmp.Compare(a.score, b.score) })
	if limit > 0 && len(matches) > limit {
		matches = matches[:limit]
	}
	out := make([]RepositorySummary, len(matches))
	for i, m := range matches {
		out[i] = m.repo
	}
	return out
}
