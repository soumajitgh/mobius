package gitprovider

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
)

const (
	// GitHub lists at most this many of the token's most recently pushed repositories.
	githubPageSize = 50
	githubMaxPages = 10
)

var _ RepositoryBrowser = (*GitHubProvider)(nil)

func (*GitHubProvider) CloneURL(repo Repository) string {
	return "https://" + githubHost + "/" + repo.Owner + "/" + repo.Name + ".git"
}

// Repositories filters the token's cached repository listing locally. The
// search API has a low rate limit and inconsistent coverage of private
// organization repositories, so it is not used.
func (g *GitHubProvider) Repositories(ctx context.Context, token, query string, limit int) ([]RepositorySummary, error) {
	if g.listings == nil {
		g.listings = &repoListings{}
	}
	repos, err := g.listings.get(ctx, g.Host(), token, func(fetchCtx context.Context) ([]RepositorySummary, error) {
		return g.fetchRepositories(fetchCtx, token)
	})
	if err != nil {
		return nil, err
	}
	return RankRepositories(repos, query, limit), nil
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
