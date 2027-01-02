package gitprovider

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/google/uuid"
)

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
