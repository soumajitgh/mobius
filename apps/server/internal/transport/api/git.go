package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/gitprovider"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/middleware"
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
	defaultRepositories  = 20
	maxRepositories      = 50
	maxRepositoryQuery   = 200
	repositoriesTemplate = gitSourcesPath + "/{provider}/repositories"
)

var providerID = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)

// GitRoutes mounts the authenticated repository picker onto the caller's
// pre-authenticated read and slow-read router groups.
func GitRoutes(reads, slowReads chi.Router, git GitService, logger *zap.SugaredLogger) {
	if git == nil {
		return
	}
	h := gitHandlers{git: git, logger: logger}
	reads.Get(gitSourcesPath, h.sources)
	slowReads.Get(repositoriesTemplate, h.repositories)
}

type gitHandlers struct {
	git    GitService
	logger *zap.SugaredLogger
}

func (h gitHandlers) sources(w http.ResponseWriter, r *http.Request) {
	out := GitSourceList{Sources: []GitSource{}}
	connections, err := h.git.Connections(r.Context(), middleware.Principal(r).User.ID)
	if err != nil {
		if h.logger != nil {
			h.logger.Errorw("list Git connections", "error", err)
		}
		WriteProblem(w, http.StatusInternalServerError, "internal_error")
		return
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
	writeJSON(w, out)
}

func (h gitHandlers) repositories(w http.ResponseWriter, r *http.Request) {
	kind := chi.URLParam(r, "provider")
	if !providerID.MatchString(kind) || !h.git.Browsable(gitprovider.Kind(kind)) {
		WriteProblem(w, http.StatusNotFound, "not_found")
		return
	}
	query, limit, fields := repositoryParams(r.URL.RawQuery)
	if len(fields) > 0 {
		writeFieldErrors(w, fields)
		return
	}
	repos, err := h.git.Repositories(r.Context(), middleware.Principal(r).User.ID, gitprovider.Kind(kind), query, limit)
	if err != nil {
		failGit(w, h.logger, kind, err)
		return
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
	writeJSON(w, out)
}

func repositoryParams(raw string) (string, int, fieldErrors) {
	fields := fieldErrors{}
	values, err := url.ParseQuery(raw)
	if err != nil {
		fields["query"] = "invalid"
		return "", 0, fields
	}
	query := strings.TrimSpace(values.Get("query"))
	if len(values["query"]) > 1 {
		fields["query"] = "invalid"
	} else if utf8.RuneCountInString(query) > maxRepositoryQuery {
		fields["query"] = "max"
	}
	limit := defaultRepositories
	if values.Has("limit") {
		n, err := strconv.Atoi(values.Get("limit"))
		if err != nil || len(values["limit"]) > 1 || n < 1 || n > maxRepositories {
			fields["limit"] = "invalid"
		}
		limit = n
	}
	return query, limit, fields
}

func failGit(w http.ResponseWriter, logger *zap.SugaredLogger, kind string, err error) {
	switch {
	case errors.Is(err, gitprovider.ErrNotConnected):
		WriteProblem(w, http.StatusConflict, "git_provider_not_connected")
	case errors.Is(err, gitprovider.ErrUnsupported):
		WriteProblem(w, http.StatusNotFound, "not_found")
	case errors.Is(err, gitprovider.ErrRejected), errors.Is(err, gitprovider.ErrInvalidToken),
		errors.Is(err, gitprovider.ErrTokenType), errors.Is(err, gitprovider.ErrMissingScopes):
		WriteProblem(w, http.StatusConflict, "git_token_rejected")
	case errors.Is(err, gitprovider.ErrUnavailable), errors.Is(err, context.DeadlineExceeded):
		WriteProblem(w, http.StatusBadGateway, "git_provider_unavailable")
	case errors.Is(err, context.Canceled):
		WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
	default:
		if logger != nil {
			logger.Warnw("Git provider operation failed", "provider", kind, "error", err)
		}
		WriteProblem(w, http.StatusBadGateway, "git_provider_unavailable")
	}
}
