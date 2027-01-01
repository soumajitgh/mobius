package gitapi

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/gitprovider"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/middleware"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/rest"
	"go.uber.org/zap"
)

// GitService is the compile-time contract the Git and preferences APIs need
// from gitprovider.Service.
type GitService interface {
	Providers() []gitprovider.Provider
	Browsable(gitprovider.Kind) bool
	Connections(context.Context, uuid.UUID) ([]gitprovider.Connection, error)
	SetDefaultProvider(ctx context.Context, owner uuid.UUID, kind gitprovider.Kind) error
	Repositories(ctx context.Context, owner uuid.UUID, kind gitprovider.Kind, query string, limit int) ([]gitprovider.RepositorySummary, error)
}

const (
	gitSourcesPath       = "/api/v1/git/sources"
	repositoriesTemplate = gitSourcesPath + "/{provider}/repositories"
)

var ProviderID = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)

// Routes mounts the authenticated repository picker onto the caller's
// pre-authenticated read and slow-read router groups.
func Routes(reads, slowReads rest.Group, git GitService, logger *zap.SugaredLogger) {
	if git == nil {
		return
	}
	h := gitHandlers{git: git, logger: logger}
	rest.Register(reads, rest.Operation{
		ID: "listGitSources", Method: http.MethodGet, Path: gitSourcesPath, Tag: "Git",
		Summary: "List repository sources",
		Description: "Lists the Git providers whose repositories can be browsed when creating a project, whether the " +
			"signed-in account has connected each one, and which connected provider is the default. Connect " +
			"providers from the server dashboard's settings.",
		Returns: "Browsable Git providers.",
	}, h.sources)
	rest.Register(slowReads, rest.Operation{
		ID: "listGitRepositories", Method: http.MethodGet, Path: repositoriesTemplate, Tag: "Git",
		Summary: "Search repositories",
		Description: "Lists repositories the account's token for a provider can read, best match first. Without a " +
			"query it lists recently updated repositories. Pass a repository's clone_url as repository_url " +
			"when creating a project. Fails with 409 git_provider_not_connected when the provider has no " +
			"usable token.",
		Returns: "Matching repositories.",
		Errors:  []int{http.StatusBadRequest, http.StatusNotFound, http.StatusConflict, http.StatusBadGateway},
	}, h.repositories)
}

type gitHandlers struct {
	git    GitService
	logger *zap.SugaredLogger
}

func (h gitHandlers) sources(ctx context.Context, _ *rest.NoInput) (*rest.Response[GitSourceList], error) {
	out := GitSourceList{Sources: []GitSource{}}
	connections, err := h.git.Connections(ctx, middleware.PrincipalFrom(ctx).User.ID)
	if err != nil {
		if h.logger != nil {
			h.logger.Errorw("list Git connections", "error", err)
		}
		return nil, rest.NewProblem(http.StatusInternalServerError, "internal_error")
	}
	for _, p := range h.git.Providers() {
		if !h.git.Browsable(p.Kind()) {
			continue
		}
		host := p.Host()
		source := GitSource{Provider: string(p.Kind()), Name: p.Name(), Host: &host}
		i := slices.IndexFunc(connections, func(c gitprovider.Connection) bool {
			return c.Provider == p.Kind() && c.Status != gitprovider.StatusInvalid
		})
		if i >= 0 {
			source.Connected = true
			if connections[i].Host != "" {
				connectedHost := connections[i].Host
				source.Host = &connectedHost
			}
			if connections[i].Default {
				isDefault := true
				source.Default = &isDefault
			}
			if login := connections[i].Login; login != "" {
				source.Login = &login
			}
		}
		out.Sources = append(out.Sources, source)
	}
	return rest.Respond(out), nil
}

type listGitRepositoriesRequest struct {
	GitProviderPath
	Query string `query:"query" maxLength:"200" doc:"Text to match against repository names."`
	Limit int    `query:"limit" minimum:"1" maximum:"50" default:"20" doc:"Maximum number of repositories to return."`
}

func (h gitHandlers) repositories(ctx context.Context, in *listGitRepositoriesRequest) (*rest.Response[GitRepositoryList], error) {
	kind := in.Provider
	if !ProviderID.MatchString(kind) || !h.git.Browsable(gitprovider.Kind(kind)) {
		return nil, rest.NewProblem(http.StatusNotFound, "not_found")
	}
	repos, err := h.git.Repositories(ctx, middleware.PrincipalFrom(ctx).User.ID, gitprovider.Kind(kind), strings.TrimSpace(in.Query), in.Limit)
	if err != nil {
		return nil, Fail(h.logger, kind, err)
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
	return rest.Respond(out), nil
}

func Fail(logger *zap.SugaredLogger, kind string, err error) error {
	switch {
	case errors.Is(err, gitprovider.ErrNotConnected):
		return rest.NewProblem(http.StatusConflict, "git_provider_not_connected")
	case errors.Is(err, gitprovider.ErrUnsupported):
		return rest.NewProblem(http.StatusNotFound, "not_found")
	case errors.Is(err, gitprovider.ErrRejected), errors.Is(err, gitprovider.ErrInvalidToken),
		errors.Is(err, gitprovider.ErrTokenType), errors.Is(err, gitprovider.ErrMissingScopes):
		return rest.NewProblem(http.StatusConflict, "git_token_rejected")
	case errors.Is(err, gitprovider.ErrUnavailable), errors.Is(err, context.DeadlineExceeded):
		return rest.NewProblem(http.StatusBadGateway, "git_provider_unavailable")
	case errors.Is(err, context.Canceled):
		return rest.NewProblem(http.StatusServiceUnavailable, "unavailable")
	default:
		if logger != nil {
			logger.Warnw("Git provider operation failed", "provider", kind, "error", err)
		}
		return rest.NewProblem(http.StatusBadGateway, "git_provider_unavailable")
	}
}

type GitProviderPath struct {
	Provider string `path:"provider" pattern:"^[a-z0-9_-]{1,32}$" doc:"Git provider slug, such as github, gitlab or gitea."`
}
