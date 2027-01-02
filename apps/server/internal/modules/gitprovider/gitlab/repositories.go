package gitlab

import (
	"context"
	"fmt"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider"
	"net/url"
	"time"
)

const (
	gitlabPageSize = 50
	gitlabMaxPages = 10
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

type gitlabProject struct {
	PathWithNamespace string    `json:"path_with_namespace"`
	Description       string    `json:"description"`
	DefaultBranch     string    `json:"default_branch"`
	Visibility        string    `json:"visibility"`
	Archived          bool      `json:"archived"`
	ForkedFromProject any       `json:"forked_from_project"`
	LastActivityAt    time.Time `json:"last_activity_at"`
}

func (g *Provider) fetchRepositories(ctx context.Context, token string) ([]gitprovider.RepositorySummary, error) {
	var out []gitprovider.RepositorySummary
	for page := 1; page <= gitlabMaxPages; page++ {
		var batch []gitlabProject
		path := fmt.Sprintf("/projects?membership=true&order_by=last_activity_at&sort=desc&per_page=%d&page=%d", gitlabPageSize, page)
		if _, err := g.get(ctx, token, path, &batch); err != nil {
			return nil, err
		}
		for _, r := range batch {
			repo, err := g.ParseRepository(&url.URL{Path: "/" + r.PathWithNamespace})
			if err != nil {
				continue
			}
			out = append(out, gitprovider.RepositorySummary{
				Repository:    repo,
				Description:   r.Description,
				CloneURL:      g.CloneURL(repo),
				DefaultBranch: r.DefaultBranch,
				Private:       r.Visibility != "public",
				Archived:      r.Archived,
				Fork:          r.ForkedFromProject != nil,
				PushedAt:      r.LastActivityAt,
			})
		}
		if len(batch) < gitlabPageSize {
			break
		}
	}
	return out, nil
}
