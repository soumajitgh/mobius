package gitprovider

import (
	"context"
	"fmt"
	"slices"
	"time"
)

const (
	giteaPageSize = 50
	giteaMaxPages = 10
)

func (g *GiteaProvider) CloneURL(repo Repository) string {
	return "https://" + g.Host() + "/" + repo.Owner + "/" + repo.Name + ".git"
}

func (g *GiteaProvider) Repositories(ctx context.Context, token, query string, limit int) ([]RepositorySummary, error) {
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

func (g *GiteaProvider) fetchRepositories(ctx context.Context, token string) ([]RepositorySummary, error) {
	var out []RepositorySummary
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
			repo := Repository{Owner: owner, Name: r.Name}
			if !giteaSegment.MatchString(repo.Owner) || !giteaSegment.MatchString(repo.Name) {
				continue
			}
			out = append(out, RepositorySummary{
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
	slices.SortStableFunc(out, func(a, b RepositorySummary) int {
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
