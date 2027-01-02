package github

import (
	"context"
	"fmt"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider"
	"time"
)

const (
	// GitHub lists at most this many of the token's most recently pushed repositories.
	githubPageSize = 50
	githubMaxPages = 10
)

var _ gitprovider.RepositoryBrowser = (*Provider)(nil)

func (*Provider) CloneURL(repo gitprovider.Repository) string {
	return "https://" + githubHost + "/" + repo.Owner + "/" + repo.Name + ".git"
}

// Repositories filters the token's cached repository listing locally. The
// search API has a low rate limit and inconsistent coverage of private
// organization repositories, so it is not used.
func (g *Provider) Repositories(ctx context.Context, token, query string, limit int) ([]gitprovider.RepositorySummary, error) {
	if g.listings == nil {
		g.listings = &gitprovider.RepoListings{}
	}
	repos, err := g.listings.Get(ctx, g.Host(), token, func(fetchCtx context.Context) ([]gitprovider.RepositorySummary, error) {
		return g.fetchRepositories(fetchCtx, token)
	})
	if err != nil {
		return nil, err
	}
	return gitprovider.RankRepositories(repos, query, limit), nil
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

func (g *Provider) fetchRepositories(ctx context.Context, token string) ([]gitprovider.RepositorySummary, error) {
	var out []gitprovider.RepositorySummary
	for page := 1; page <= githubMaxPages; page++ {
		var batch []githubRepository
		path := fmt.Sprintf("/user/repos?affiliation=owner,collaborator,organization_member&sort=pushed&per_page=%d&page=%d", githubPageSize, page)
		if _, err := g.get(ctx, token, path, &batch); err != nil {
			return nil, err
		}
		for _, r := range batch {
			repo := gitprovider.Repository{Owner: r.Owner.Login, Name: r.Name}
			if !githubSegment.MatchString(repo.Owner) || !githubSegment.MatchString(repo.Name) {
				continue
			}
			out = append(out, gitprovider.RepositorySummary{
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
