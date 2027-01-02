package gitea

import (
	"context"
	"errors"
	"fmt"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider"
	"net/url"
	"strconv"
)

const (
	giteaPRPageSize = 50
	giteaPRMaxPages = 5
)

type giteaPullRequest struct {
	Number   int    `json:"number"`
	HTMLURL  string `json:"html_url"`
	Title    string `json:"title"`
	State    string `json:"state"`
	Draft    bool   `json:"draft"`
	Merged   bool   `json:"merged"`
	MergedAt string `json:"merged_at"`
	Base     struct {
		Ref string `json:"ref"`
	} `json:"base"`
	Head struct {
		Ref string `json:"ref"`
	} `json:"head"`
}

func (p giteaPullRequest) toPullRequest() *gitprovider.PullRequest {
	state := gitprovider.PRStateClosed
	switch {
	case p.Merged || p.MergedAt != "":
		state = gitprovider.PRStateMerged
	case p.State == "open" && p.Draft:
		state = gitprovider.PRStateDraft
	case p.State == "open":
		state = gitprovider.PRStateOpen
	}
	return &gitprovider.PullRequest{
		Number: p.Number,
		URL:    p.HTMLURL,
		Title:  p.Title,
		State:  state,
		Draft:  p.Draft,
		Base:   p.Base.Ref,
		Head:   p.Head.Ref,
	}
}

// PullRequestByBranch scans recent pull requests for repo because Gitea's list
// endpoint does not filter by head branch on the server.
func (g *Provider) PullRequestByBranch(ctx context.Context, token string, repo gitprovider.Repository, branch string) (*gitprovider.PullRequest, error) {
	if branch == "" {
		return nil, nil
	}
	prefix := "/repos/" + url.PathEscape(repo.Owner) + "/" + url.PathEscape(repo.Name) + "/pulls?"
	for page := 1; page <= giteaPRMaxPages; page++ {
		q := url.Values{
			"state": {"all"},
			"sort":  {"recentupdate"},
			"limit": {strconv.Itoa(giteaPRPageSize)},
			"page":  {strconv.Itoa(page)},
		}
		var list []giteaPullRequest
		if _, err := g.get(ctx, token, prefix+q.Encode(), &list); err != nil {
			return nil, err
		}
		for _, pr := range list {
			if pr.Head.Ref == branch {
				return pr.toPullRequest(), nil
			}
		}
		if len(list) < giteaPRPageSize {
			break
		}
	}
	return nil, nil
}

func (g *Provider) PullRequest(ctx context.Context, token string, repo gitprovider.Repository, number int) (*gitprovider.PullRequest, error) {
	if number <= 0 {
		return nil, nil
	}
	var pr giteaPullRequest
	path := "/repos/" + url.PathEscape(repo.Owner) + "/" + url.PathEscape(repo.Name) + "/pulls/" + strconv.Itoa(number)
	if _, err := g.get(ctx, token, path, &pr); err != nil {
		if errors.Is(err, gitprovider.ErrRepositoryAccess) {
			return nil, nil
		}
		return nil, err
	}
	if pr.Number == 0 {
		return nil, nil
	}
	return pr.toPullRequest(), nil
}

func (g *Provider) PRInstructions(repo gitprovider.Repository, existingNumber int, base, branch string, draft bool) string {
	endpoint := fmt.Sprintf("https://%s/api/v1/repos/%s/%s/pulls", g.Host(), url.PathEscape(repo.Owner), url.PathEscape(repo.Name))
	if existingNumber > 0 {
		return fmt.Sprintf("Update Pull Request #%d using the Gitea API (`PATCH %s/%d` with header `Authorization: token $GITEA_TOKEN` and JSON `title` and `body` below).", existingNumber, endpoint, existingNumber)
	}
	draftNote := ""
	if draft {
		draftNote = ` (prefix the title with "WIP: " to mark it as a draft)`
	}
	return fmt.Sprintf("Create the Pull Request using the Gitea API (`POST %s` with header `Authorization: token $GITEA_TOKEN` and JSON fields `head`: %q, `base`: %q, `title`, and `body` below%s; if an open PR already exists for this branch, update it with `PATCH` instead).", endpoint, branch, base, draftNote)
}
