package gitea

import (
	"context"
	"fmt"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider"
	"slices"
	"time"
)

const (
	giteaPageSize = 50
	giteaMaxPages = 10
)

func (g *Provider) CloneURL(repo gitprovider.Repository) string {
	return "https://" + g.Host() + "/" + repo.Owner + "/" + repo.Name + ".git"
}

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

type giteaRepository struct {
	Name  string `json:"name"`
	Owner struct {
		Login    string `json:"login"`
		Username string `json:"username"`
	} `json:"owner"`
	Description   string    `json:"description"`
	DefaultBranch string    `json:"default_branch"`
	Private       bool      `json:"private"`
	Archived      bool      `json:"archived"`
	Fork          bool      `json:"fork"`
	UpdatedAt     time.Time `json:"updated_at"`
}

func (g *Provider) fetchRepositories(ctx context.Context, token string) ([]gitprovider.RepositorySummary, error) {
	var out []gitprovider.RepositorySummary
	for page := 1; page <= giteaMaxPages; page++ {
		var batch []giteaRepository
		path := fmt.Sprintf("/user/repos?limit=%d&page=%d", giteaPageSize, page)
		if _, err := g.get(ctx, token, path, &batch); err != nil {
			return nil, err
		}
		for _, r := range batch {
			owner := r.Owner.Login
			if owner == "" {
				owner = r.Owner.Username
			}
			repo := gitprovider.Repository{Owner: owner, Name: r.Name}
			if !giteaSegment.MatchString(repo.Owner) || !giteaSegment.MatchString(repo.Name) {
				continue
			}
			out = append(out, gitprovider.RepositorySummary{
				Repository:    repo,
				Description:   r.Description,
				CloneURL:      g.CloneURL(repo),
				DefaultBranch: r.DefaultBranch,
				Private:       r.Private,
				Archived:      r.Archived,
				Fork:          r.Fork,
				PushedAt:      r.UpdatedAt,
			})
		}
		if len(batch) < giteaPageSize {
			break
		}
	}
	// /user/repos does not accept a sort query parameter; order most recently updated first.
	slices.SortStableFunc(out, func(a, b gitprovider.RepositorySummary) int {
		switch {
		case a.PushedAt.After(b.PushedAt):
			return -1
		case a.PushedAt.Before(b.PushedAt):
			return 1
		default:
			return 0
		}
	})
	return out, nil
}
