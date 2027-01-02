package httpapi

import (
	"context"
	"errors"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	"net/http"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit/middleware"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider"
	"go.uber.org/zap"
)

const providerConnectionPath = "/api/v1/providers/{providerId}/connections/{connectionId}"

type ProviderConnectionPath struct {
	Provider     string `path:"providerId" pattern:"^[a-z0-9_-]{1,32}$" doc:"Provider ID from the catalog."`
	ConnectionID string `path:"connectionId" doc:"Connection identifier."`
}

// GitService is the compile-time contract the Git repository picker needs
// from gitprovider.Service.
type GitService interface {
	Browsable(gitprovider.Kind) bool
	Repositories(ctx context.Context, owner uuid.UUID, kind gitprovider.Kind, query string, limit int) ([]gitprovider.RepositorySummary, error)
}

var providerID = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)

// GitRoutes mounts the authenticated repository picker onto the caller's
// authenticated slow-read router group.
func GitRoutes(slowReads httpkit.Group, git GitService, logger *zap.SugaredLogger) {
	if git == nil {
		return
	}
	h := gitHandlers{git: git, logger: logger}
	httpkit.Register(slowReads, httpkit.Operation{
		ID: "listGitRepositories", Method: http.MethodGet, Path: providerConnectionPath + "/repositories", Tag: "Providers",
		Summary: "Search repositories",
		Description: "Lists repositories the account's token for a provider can read, best match first. Without a " +
			"query it lists recently updated repositories. Send clone_url and the selected git_connection_id " +
			"when creating a project. The connection must belong to this provider and account.",
		Returns: "Matching repositories.",
		Errors:  []int{http.StatusBadRequest, http.StatusNotFound, http.StatusConflict, http.StatusBadGateway},
	}, h.repositories)
}

type gitHandlers struct {
	git    GitService
	logger *zap.SugaredLogger
}

type listGitRepositoriesRequest struct {
	ProviderConnectionPath
	Query string `query:"query" maxLength:"200" doc:"Text to match against repository names."`
	Limit int    `query:"limit" minimum:"1" maximum:"50" default:"20" doc:"Maximum number of repositories to return."`
}

func (h gitHandlers) repositories(ctx context.Context, in *listGitRepositoriesRequest) (*httpkit.Response[GitRepositoryList], error) {
	kind := in.Provider
	if !providerID.MatchString(kind) || !h.git.Browsable(gitprovider.Kind(kind)) {
		return nil, httpkit.FailureNotFound.Problem()
	}
	repos, err := h.git.Repositories(gitprovider.WithConnection(ctx, in.ConnectionID), middleware.PrincipalFrom(ctx).User.ID, gitprovider.Kind(kind), strings.TrimSpace(in.Query), in.Limit)
	if err != nil {
		return nil, failGit(h.logger, kind, err)
	}
	out := GitRepositoryList{Repositories: make([]GitRepository, 0, len(repos))}
	for _, repo := range repos {
		view := GitRepository{
			FullName:      repo.String(),
			Owner:         repo.Owner,
			Name:          repo.Name,
			Description:   repo.Description,
			CloneUrl:      repo.CloneURL,
			DefaultBranch: repo.DefaultBranch,
			Private:       repo.Private,
			Archived:      repo.Archived,
			Fork:          repo.Fork,
		}
		if !repo.PushedAt.IsZero() {
			pushed := repo.PushedAt.UTC()
			view.PushedAt = &pushed
		}
		out.Repositories = append(out.Repositories, view)
	}
	return httpkit.Respond(out), nil
}

func failGit(logger *zap.SugaredLogger, kind string, err error) error {
	switch {
	case errors.Is(err, gitprovider.ErrUnavailableConnection):
		return httpkit.FailureNotFound.Problem()
	case errors.Is(err, gitprovider.ErrNotConnected):
		return httpkit.FailureGitProviderNotConnected.Problem()
	case errors.Is(err, gitprovider.ErrUnsupported):
		return httpkit.FailureNotFound.Problem()
	case errors.Is(err, gitprovider.ErrRejected), errors.Is(err, gitprovider.ErrInvalidToken),
		errors.Is(err, gitprovider.ErrTokenType), errors.Is(err, gitprovider.ErrMissingScopes):
		return httpkit.FailureGitConnectionRejected.Problem()
	case errors.Is(err, gitprovider.ErrUnavailable), errors.Is(err, context.DeadlineExceeded):
		return httpkit.FailureGitProviderUnavailable.Problem()
	case errors.Is(err, context.Canceled):
		return httpkit.FailureUnavailable.Problem()
	default:
		if logger != nil {
			logger.Warnw("Git provider operation failed", "provider", kind, "error", err)
		}
		return httpkit.FailureGitProviderUnavailable.Problem()
	}
}
