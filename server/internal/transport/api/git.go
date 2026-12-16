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
	"github.com/soumajitgh/mobius/server/internal/integrations/gitprovider"
	"github.com/soumajitgh/mobius/server/internal/modules/identity"
	"github.com/soumajitgh/mobius/server/internal/transport/middleware"
	"go.uber.org/zap"
)

// GitBrowser is the part of gitprovider.Service the repository picker uses.
type GitBrowser interface {
	Providers() []gitprovider.Provider
	Browsable(gitprovider.Kind) bool
	Connections(context.Context, uuid.UUID) ([]gitprovider.Connection, error)
	Repositories(ctx context.Context, owner uuid.UUID, kind gitprovider.Kind, query string, limit int) ([]gitprovider.RepositorySummary, error)
}

// gitDefaultSetter is optionally implemented by GitBrowser (gitprovider.Service)
// to persist the account's default Git provider.
type gitDefaultSetter interface {
	SetDefaultProvider(ctx context.Context, owner uuid.UUID, kind gitprovider.Kind) error
}

const (
	gitSourcesPath       = "/api/v1/git/sources"
	gitDefaultPath       = "/api/v1/git/default"
	defaultRepositories  = 20
	maxRepositories      = 50
	maxRepositoryQuery   = 200
	repositoriesTemplate = gitSourcesPath + "/{provider}/repositories"
)

var providerID = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)

// GitRoutes mounts the authenticated repository picker: the Git providers an
// account can browse, repository search on one of them, and default provider
// selection.
func GitRoutes(r chi.Router, git GitBrowser, auth, readLimit func(http.Handler) http.Handler, logger *zap.SugaredLogger) {
	h := gitHandlers{git: git, logger: logger}
	authed := r.With(auth)
	reads := authed
	if readLimit != nil {
		reads = reads.With(readLimit)
	}
	reads.Get(gitSourcesPath, h.sources)
	reads.Get(repositoriesTemplate, h.repositories)
	authed.Put(gitDefaultPath, h.setDefault)
}

type gitHandlers struct {
	git    GitBrowser
	logger *zap.SugaredLogger
}

// sources lists every provider the server can browse, in registry order,
// with whether the account has a usable token for it.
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

func (h gitHandlers) setDefault(w http.ResponseWriter, r *http.Request) {
	setter, ok := h.git.(gitDefaultSetter)
	if !ok {
		WriteProblem(w, http.StatusNotFound, "not_found")
		return
	}
	input, err := decode[DefaultGitProviderInput](w, r)
	if err != nil {
		failure(w, err)
		return
	}
	kind := strings.TrimSpace(input.Provider)
	if !providerID.MatchString(kind) {
		failure(w, identity.Fields{"provider": "invalid"})
		return
	}
	if err := setter.SetDefaultProvider(r.Context(), middleware.Principal(r).User.ID, gitprovider.Kind(kind)); err != nil {
		h.fail(w, kind, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h gitHandlers) repositories(w http.ResponseWriter, r *http.Request) {
	kind := chi.URLParam(r, "provider")
	if !providerID.MatchString(kind) || !h.git.Browsable(gitprovider.Kind(kind)) {
		WriteProblem(w, http.StatusNotFound, "not_found")
		return
	}
	query, limit, fields := repositoryParams(r.URL.RawQuery)
	if len(fields) > 0 {
		failure(w, fields)
		return
	}
	repos, err := h.git.Repositories(r.Context(), middleware.Principal(r).User.ID, gitprovider.Kind(kind), query, limit)
	if err != nil {
		h.fail(w, kind, err)
		return
	}
	out := GitRepositoryList{Repositories: make([]GitRepository, 0, len(repos))}
	for _, repo := range repos {
		view := GitRepository{
			FullName: repo.String(), Owner: repo.Owner, Name: repo.Name, Description: repo.Description,
			CloneUrl: repo.CloneURL, DefaultBranch: repo.DefaultBranch,
			Private: repo.Private, Archived: repo.Archived, Fork: repo.Fork,
		}
		if !repo.PushedAt.IsZero() {
			pushed := repo.PushedAt.UTC()
			view.PushedAt = &pushed
		}
		out.Repositories = append(out.Repositories, view)
	}
	writeJSON(w, out)
}

// repositoryParams reads query and limit, each given at most once.
func repositoryParams(raw string) (string, int, identity.Fields) {
	fields := identity.Fields{}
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

func (h gitHandlers) fail(w http.ResponseWriter, kind string, err error) {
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
		if h.logger != nil {
			h.logger.Warnw("list Git repositories", "provider", kind, "error", err)
		}
		WriteProblem(w, http.StatusBadGateway, "git_provider_unavailable")
	}
}
