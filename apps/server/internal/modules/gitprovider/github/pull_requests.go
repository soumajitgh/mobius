package github

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider"
)

type githubPullRequest struct {
	Number   int    `json:"number"`
	HTMLURL  string `json:"html_url"`
	Title    string `json:"title"`
	State    string `json:"state"`
	Draft    bool   `json:"draft"`
	MergedAt string `json:"merged_at"`
	Base     struct {
		Ref string `json:"ref"`
	} `json:"base"`
	Head struct {
		Ref string `json:"ref"`
	} `json:"head"`
}

func (p githubPullRequest) toPullRequest() *gitprovider.PullRequest {
	state := gitprovider.PRStateClosed
	switch {
	case p.MergedAt != "":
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

func (g *Provider) PullRequestByBranch(ctx context.Context, token string, repo gitprovider.Repository, branch string) (*gitprovider.PullRequest, error) {
	if branch == "" {
		return nil, nil
	}
	q := url.Values{
		"head":      {repo.Owner + ":" + branch},
		"state":     {"all"},
		"sort":      {"updated"},
		"direction": {"desc"},
		"per_page":  {"1"},
	}
	var list []githubPullRequest
	path := "/repos/" + url.PathEscape(repo.Owner) + "/" + url.PathEscape(repo.Name) + "/pulls?" + q.Encode()
	if _, err := g.get(ctx, token, path, &list); err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, nil
	}
	return list[0].toPullRequest(), nil
}

func (g *Provider) PullRequest(ctx context.Context, token string, repo gitprovider.Repository, number int) (*gitprovider.PullRequest, error) {
	if number <= 0 {
		return nil, nil
	}
	var pr githubPullRequest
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

func (*Provider) PRInstructions(_ gitprovider.Repository, existingNumber int, base, branch string, draft bool) string {
	if existingNumber > 0 {
		return fmt.Sprintf("Update Pull Request #%d using `gh pr edit %d` with the title and body below.", existingNumber, existingNumber)
	}
	draftFlag := ""
	if draft {
		draftFlag = " --draft"
	}
	return fmt.Sprintf("Create the Pull Request using `gh pr create --base %s --head %s%s` with the title and body below (if a PR already exists for this branch, update it with `gh pr edit` instead).", base, branch, draftFlag)
}
