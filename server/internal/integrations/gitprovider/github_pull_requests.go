package gitprovider

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"github.com/google/uuid"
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

func (p githubPullRequest) toPullRequest() *PullRequest {
	state := PRStateClosed
	switch {
	case p.MergedAt != "":
		state = PRStateMerged
	case p.State == "open" && p.Draft:
		state = PRStateDraft
	case p.State == "open":
		state = PRStateOpen
	}
	return &PullRequest{
		Number: p.Number,
		URL:    p.HTMLURL,
		Title:  p.Title,
		State:  state,
		Draft:  p.Draft,
		Base:   p.Base.Ref,
		Head:   p.Head.Ref,
	}
}

func (g *GitHubProvider) PullRequestByBranch(ctx context.Context, token string, repo Repository, branch string) (*PullRequest, error) {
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

func (g *GitHubProvider) PullRequest(ctx context.Context, token string, repo Repository, number int) (*PullRequest, error) {
	if number <= 0 {
		return nil, nil
	}
	var pr githubPullRequest
	path := "/repos/" + url.PathEscape(repo.Owner) + "/" + url.PathEscape(repo.Name) + "/pulls/" + strconv.Itoa(number)
	if _, err := g.get(ctx, token, path, &pr); err != nil {
		if errors.Is(err, ErrRepositoryAccess) {
			return nil, nil
		}
		return nil, err
	}
	if pr.Number == 0 {
		return nil, nil
	}
	return pr.toPullRequest(), nil
}

func (*GitHubProvider) PRInstructions(_ Repository, existingNumber int, base, branch string, draft bool) string {
	if existingNumber > 0 {
		return fmt.Sprintf("Update Pull Request #%d using `gh pr edit %d` with the title and body below.", existingNumber, existingNumber)
	}
	draftFlag := ""
	if draft {
		draftFlag = " --draft"
	}
	return fmt.Sprintf("Create the Pull Request using `gh pr create --base %s --head %s%s` with the title and body below (if a PR already exists for this branch, update it with `gh pr edit` instead).", base, branch, draftFlag)
}

// PullRequestByBranch looks up the latest pull request for branch on remote
// using the owner's connected provider token. Returns (nil, nil) when no
// matching provider is connected, the provider does not support PR lookups,
// or no PR exists for branch.
func (s *Service) PullRequestByBranch(ctx context.Context, owner uuid.UUID, remote, branch string) (*PullRequest, error) {
	reader, token, repo, err := s.prReader(ctx, owner, remote)
	if err != nil || reader == nil {
		return nil, err
	}
	return reader.PullRequestByBranch(ctx, token, repo, branch)
}

// PullRequest looks up a specific pull request number on remote.
func (s *Service) PullRequest(ctx context.Context, owner uuid.UUID, remote string, number int) (*PullRequest, error) {
	reader, token, repo, err := s.prReader(ctx, owner, remote)
	if err != nil || reader == nil {
		return nil, err
	}
	return reader.PullRequest(ctx, token, repo, number)
}

func (s *Service) prReader(ctx context.Context, owner uuid.UUID, remote string) (PullRequestReader, string, Repository, error) {
	if owner == uuid.Nil || remote == "" {
		return nil, "", Repository{}, nil
	}
	u, err := url.Parse(remote)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return nil, "", Repository{}, nil
	}
	provider, token, _, err := s.token(ctx, owner, strings.ToLower(u.Host))
	if errors.Is(err, ErrNotConnected) {
		return nil, "", Repository{}, nil
	}
	if err != nil {
		return nil, "", Repository{}, err
	}
	reader, ok := provider.(PullRequestReader)
	if !ok {
		return nil, "", Repository{}, nil
	}
	repo, err := provider.ParseRepository(u)
	if err != nil {
		return nil, "", Repository{}, fmt.Errorf("%s: %w", provider.Name(), err)
	}
	return reader, token, repo, nil
}
