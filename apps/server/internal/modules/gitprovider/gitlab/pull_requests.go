package gitlab

import (
	"context"
	"errors"
	"fmt"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider"
	"net/url"
	"strconv"
)

type gitlabMergeRequest struct {
	IID            int    `json:"iid"`
	WebURL         string `json:"web_url"`
	Title          string `json:"title"`
	State          string `json:"state"`
	Draft          bool   `json:"draft"`
	WorkInProgress bool   `json:"work_in_progress"`
	TargetBranch   string `json:"target_branch"`
	SourceBranch   string `json:"source_branch"`
}

func (m gitlabMergeRequest) toPullRequest() *gitprovider.PullRequest {
	draft := m.Draft || m.WorkInProgress
	state := gitprovider.PRStateClosed
	switch {
	case m.State == "merged":
		state = gitprovider.PRStateMerged
	case m.State == "opened" && draft:
		state = gitprovider.PRStateDraft
	case m.State == "opened":
		state = gitprovider.PRStateOpen
	}
	return &gitprovider.PullRequest{
		Number: m.IID,
		URL:    m.WebURL,
		Title:  m.Title,
		State:  state,
		Draft:  draft,
		Base:   m.TargetBranch,
		Head:   m.SourceBranch,
	}
}

func (g *Provider) PullRequestByBranch(ctx context.Context, token string, repo gitprovider.Repository, branch string) (*gitprovider.PullRequest, error) {
	if branch == "" {
		return nil, nil
	}
	q := url.Values{
		"source_branch": {branch},
		"state":         {"all"},
		"order_by":      {"updated_at"},
		"sort":          {"desc"},
		"per_page":      {"1"},
	}
	var list []gitlabMergeRequest
	path := "/projects/" + url.PathEscape(repo.String()) + "/merge_requests?" + q.Encode()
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
	var mr gitlabMergeRequest
	path := "/projects/" + url.PathEscape(repo.String()) + "/merge_requests/" + strconv.Itoa(number)
	if _, err := g.get(ctx, token, path, &mr); err != nil {
		if errors.Is(err, gitprovider.ErrRepositoryAccess) {
			return nil, nil
		}
		return nil, err
	}
	if mr.IID == 0 {
		return nil, nil
	}
	return mr.toPullRequest(), nil
}

func (g *Provider) PRInstructions(repo gitprovider.Repository, existingNumber int, base, branch string, draft bool) string {
	endpoint := fmt.Sprintf("https://%s/api/v4/projects/%s/merge_requests", g.Host(), url.PathEscape(repo.String()))
	if existingNumber > 0 {
		return fmt.Sprintf("Update Merge Request !%d using the GitLab API (`PUT %s/%d` with header `PRIVATE-TOKEN: $GITLAB_TOKEN` and JSON `title` and `description` below).", existingNumber, endpoint, existingNumber)
	}
	draftNote := ""
	if draft {
		draftNote = ` (prefix the title with "Draft: " to mark it as a draft)`
	}
	return fmt.Sprintf("Create the Merge Request using the GitLab API (`POST %s` with header `PRIVATE-TOKEN: $GITLAB_TOKEN` and JSON fields `source_branch`: %q, `target_branch`: %q, `title`, and `description` below%s; if an open MR already exists for this branch, update it with `PUT` instead).", endpoint, branch, base, draftNote)
}
