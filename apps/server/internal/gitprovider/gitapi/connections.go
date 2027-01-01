package gitapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/gitprovider"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/middleware"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/rest"
	"go.uber.org/zap"
)

// GitConnectionManager is the connection-management subset of gitprovider.Service.
type GitConnectionManager interface {
	Providers() []gitprovider.Provider
	SupportsCustomHost(kind gitprovider.Kind) bool
	Connections(ctx context.Context, owner uuid.UUID) ([]gitprovider.Connection, error)
	ConnectWithHost(ctx context.Context, owner uuid.UUID, kind gitprovider.Kind, token, host string) (gitprovider.Connection, error)
	SetDefaultProvider(ctx context.Context, owner uuid.UUID, kind gitprovider.Kind) error
	Disconnect(ctx context.Context, owner uuid.UUID, kind gitprovider.Kind) error
}

type gitCatalogEntry struct {
	ID               string
	Name             string
	DefaultHost      string
	HostPlaceholder  string
	TokenLabel       string
	TokenPlaceholder string
	TokenURL         string
}

var apiGitProviderCatalog = []gitCatalogEntry{
	{
		ID:               string(gitprovider.GitHub),
		Name:             "GitHub",
		DefaultHost:      "github.com",
		TokenLabel:       "Classic personal access token",
		TokenPlaceholder: "ghp_…",
		TokenURL:         "https://github.com/settings/tokens/new?description=Mobius&scopes=" + strings.Join(gitprovider.GitHubRequiredScopes, ","),
	},
	{
		ID:               string(gitprovider.GitLab),
		Name:             "GitLab",
		DefaultHost:      "gitlab.com",
		HostPlaceholder:  "gitlab.com",
		TokenLabel:       "Personal access token",
		TokenPlaceholder: "glpat-…",
		TokenURL:         "https://gitlab.com/-/user_settings/personal_access_tokens?name=Mobius&scopes=" + strings.Join(gitprovider.GitLabRequiredScopes, ","),
	},
	{
		ID:               string(gitprovider.Gitea),
		Name:             "Gitea",
		DefaultHost:      "gitea.com",
		HostPlaceholder:  "gitea.com",
		TokenLabel:       "Personal access token",
		TokenPlaceholder: "Access token",
		TokenURL:         "https://gitea.com/user/settings/applications",
	},
	{ID: "bitbucket", Name: "Bitbucket", TokenLabel: "Personal access token"},
	{ID: "azure_devops", Name: "Azure DevOps", TokenLabel: "Personal access token"},
}

// ConnectionRoutes mounts Git provider connection management under
// /api/v1/connections/git.
func ConnectionRoutes(reads, writes, slowWrites rest.Group, git GitConnectionManager, logger *zap.SugaredLogger) {
	if git == nil {
		return
	}
	h := gitConnectionHandlers{git: git, logger: logger}
	rest.Register(reads, rest.Operation{
		ID: "listGitConnections", Method: http.MethodGet, Path: "/api/v1/connections/git", Tag: "Connections",
		Summary:     "List Git providers and connections",
		Description: "Returns the Git provider catalog and all configured Git connections for the signed-in account.",
		Returns:     "Git provider catalog and connections.",
	}, h.list)
	rest.Register(slowWrites, rest.Operation{
		ID: "upsertGitConnection", Method: http.MethodPut, Path: "/api/v1/connections/git/{provider}", Tag: "Connections",
		Summary: "Connect or replace a Git provider token",
		Description: "Validates a personal access token (and optional custom host) with the Git provider and saves the " +
			"connection.",
		Returns: "Saved Git connection.",
		Errors:  []int{http.StatusBadRequest, http.StatusNotFound, http.StatusConflict, http.StatusUnprocessableEntity, http.StatusBadGateway},
	}, h.upsert)
	rest.Register(writes, rest.Operation{
		ID: "updateGitConnection", Method: http.MethodPatch, Path: "/api/v1/connections/git/{provider}", Tag: "Connections",
		Summary:     "Update a Git connection",
		Description: "Updates settings for a connected Git provider, such as making it the default provider.",
		Returns:     "Updated Git connection.",
		Errors:      []int{http.StatusBadRequest, http.StatusNotFound, http.StatusConflict},
	}, h.update)
	rest.Register(writes, rest.Operation{
		ID: "deleteGitConnection", Method: http.MethodDelete, Path: "/api/v1/connections/git/{provider}", Tag: "Connections",
		Summary: "Disconnect a Git provider",
		Description: "Removes a saved Git provider connection. Environment-managed connections cannot be removed via " +
			"the API.",
		Status:  http.StatusNoContent,
		Returns: "Git provider disconnected.",
		Errors:  []int{http.StatusNotFound, http.StatusConflict},
	}, h.disconnect)
}

type gitConnectionHandlers struct {
	git    GitConnectionManager
	logger *zap.SugaredLogger
}

func (h gitConnectionHandlers) supports(kind gitprovider.Kind) bool {
	for _, p := range h.git.Providers() {
		if p.Kind() == kind {
			return true
		}
	}
	return false
}

func (h gitConnectionHandlers) list(ctx context.Context, _ *rest.NoInput) (*rest.Response[GitConnectionList], error) {
	owner := middleware.PrincipalFrom(ctx).User.ID
	connections, err := h.git.Connections(ctx, owner)
	if err != nil {
		if h.logger != nil {
			h.logger.Errorw("list Git connections", "error", err)
		}
		return nil, rest.NewProblem(http.StatusInternalServerError, "internal_error")
	}
	now := time.Now().UTC()
	out := BuildConnectionList(h.git, connections, now)
	return rest.Respond(out), nil
}

type upsertGitConnectionRequest struct {
	GitProviderPath
	Body UpsertGitConnectionInput
}

func (h gitConnectionHandlers) upsert(ctx context.Context, in *upsertGitConnectionRequest) (*rest.Response[GitConnection], error) {
	provider := in.Provider
	if !ProviderID.MatchString(provider) || !h.supports(gitprovider.Kind(provider)) {
		return nil, rest.NewProblem(http.StatusNotFound, "not_found")
	}
	input := in.Body
	token := strings.TrimSpace(input.Token)
	if token == "" {
		return nil, rest.Invalid(rest.FieldErrors{"token": "required"})
	}
	host := ""
	if input.Host != nil && h.git.SupportsCustomHost(gitprovider.Kind(provider)) {
		host = strings.TrimSpace(*input.Host)
	}
	conn, err := h.git.ConnectWithHost(ctx, middleware.PrincipalFrom(ctx).User.ID, gitprovider.Kind(provider), token, host)
	if err != nil {
		return nil, failGitConnectionWrite(h.logger, provider, err)
	}
	return rest.Respond(buildGitConnectionView(conn, time.Now().UTC())), nil
}

type updateGitConnectionRequest struct {
	GitProviderPath
	Body UpdateGitConnectionInput
}

func (h gitConnectionHandlers) update(ctx context.Context, in *updateGitConnectionRequest) (*rest.Response[GitConnection], error) {
	provider := in.Provider
	if !ProviderID.MatchString(provider) || !h.supports(gitprovider.Kind(provider)) {
		return nil, rest.NewProblem(http.StatusNotFound, "not_found")
	}
	input := in.Body
	if !input.Default {
		return nil, rest.Invalid(rest.FieldErrors{"default": "invalid"})
	}
	owner := middleware.PrincipalFrom(ctx).User.ID
	if err := h.git.SetDefaultProvider(ctx, owner, gitprovider.Kind(provider)); err != nil {
		return nil, Fail(h.logger, provider, err)
	}
	connections, err := h.git.Connections(ctx, owner)
	if err != nil {
		return nil, rest.NewProblem(http.StatusInternalServerError, "internal_error")
	}
	now := time.Now().UTC()
	for _, conn := range connections {
		if string(conn.Provider) == provider {
			return rest.Respond(buildGitConnectionView(conn, now)), nil
		}
	}
	return nil, rest.NewProblem(http.StatusNotFound, "not_found")
}

func (h gitConnectionHandlers) disconnect(ctx context.Context, in *GitProviderPath) (*rest.NoContent, error) {
	provider := in.Provider
	if !ProviderID.MatchString(provider) || !h.supports(gitprovider.Kind(provider)) {
		return nil, rest.NewProblem(http.StatusNotFound, "not_found")
	}
	err := h.git.Disconnect(ctx, middleware.PrincipalFrom(ctx).User.ID, gitprovider.Kind(provider))
	switch {
	case err == nil:
		return nil, nil
	case errors.Is(err, gitprovider.ErrNotConnected):
		return nil, rest.NewProblem(http.StatusNotFound, "not_found")
	case errors.Is(err, gitprovider.ErrManaged):
		return nil, rest.NewProblem(http.StatusConflict, "git_connection_managed")
	default:
		if h.logger != nil {
			h.logger.Errorw("disconnect Git provider", "provider", provider, "error", err)
		}
		return nil, rest.NewProblem(http.StatusInternalServerError, "internal_error")
	}
}

func BuildConnectionList(git GitConnectionManager, connections []gitprovider.Connection, now time.Time) GitConnectionList {
	connViews := make([]GitConnection, 0, len(connections))
	byProvider := make(map[string]GitConnection, len(connections))
	for _, c := range connections {
		view := buildGitConnectionView(c, now)
		connViews = append(connViews, view)
		byProvider[view.Provider] = view
	}

	supported := make(map[gitprovider.Kind]bool)
	if git != nil {
		for _, p := range git.Providers() {
			supported[p.Kind()] = true
		}
	}

	providers := make([]GitProviderCatalogItem, 0, len(apiGitProviderCatalog))
	for _, entry := range apiGitProviderCatalog {
		kind := gitprovider.Kind(entry.ID)
		available := supported[kind]
		customHost := git != nil && available && git.SupportsCustomHost(kind)
		item := GitProviderCatalogItem{
			Id:                 entry.ID,
			Name:               entry.Name,
			Available:          available,
			Connected:          false,
			SupportsCustomHost: customHost,
			TokenLabel:         entry.TokenLabel,
		}
		if entry.DefaultHost != "" {
			v := entry.DefaultHost
			item.DefaultHost = &v
		}
		if entry.HostPlaceholder != "" {
			v := entry.HostPlaceholder
			item.HostPlaceholder = &v
		}
		if entry.TokenPlaceholder != "" {
			v := entry.TokenPlaceholder
			item.TokenPlaceholder = &v
		}
		if entry.TokenURL != "" {
			v := entry.TokenURL
			item.TokenUrl = &v
		}
		if existing, ok := byProvider[entry.ID]; ok {
			item.Connected = true
			if existing.StatusLabel != nil {
				v := *existing.StatusLabel
				item.Status = &v
			}
			w := existing.Warning
			item.Warning = &w
			if existing.Login != nil {
				v := *existing.Login
				item.Login = &v
			}
			m := existing.Managed
			item.Managed = &m
		}
		providers = append(providers, item)
	}

	return GitConnectionList{
		Providers:   providers,
		Connections: connViews,
	}
}

func buildGitConnectionView(c gitprovider.Connection, now time.Time) GitConnection {
	name := c.ProviderName
	for _, entry := range apiGitProviderCatalog {
		if entry.ID == string(c.Provider) {
			name = entry.Name
			break
		}
	}
	status := Connected
	statusLabel := "Connected"
	warning := false
	problem := ""

	if c.ExpiresAt != nil {
		switch {
		case !c.ExpiresAt.After(now):
			status = Expired
			statusLabel = "Token expired"
			warning = true
		case c.ExpiresAt.Before(now.Add(14 * 24 * time.Hour)):
			status = ExpiringSoon
			statusLabel = "Expires soon"
			warning = true
		}
	}
	envVar := ""
	if c.Managed {
		envVar = gitprovider.EnvironmentVariable(c.Provider)
		if !warning {
			status = Managed
			statusLabel = "Managed by environment"
		}
	}
	switch c.Status {
	case gitprovider.StatusInvalid:
		status = Invalid
		statusLabel = "Token invalid"
		warning = true
		problem = gitTokenProblemMessage(c.Problem, name)
	case gitprovider.StatusUnverified:
		status = Unverified
		statusLabel = "Not verified"
		warning = true
		problem = name + " could not be reached at startup. Mobius still uses the token and checks it before each clone."
	}
	if c.Managed && problem != "" && envVar != "" {
		problem += " Update " + envVar + " and restart the server."
	}

	out := GitConnection{
		Provider:    string(c.Provider),
		Name:        name,
		Status:      status,
		StatusLabel: &statusLabel,
		Warning:     warning,
		Default:     c.Default,
		Managed:     c.Managed,
		UpdatedAt:   c.UpdatedAt.UTC(),
	}
	if c.Login != "" {
		v := c.Login
		out.Login = &v
	}
	if c.Host != "" {
		v := c.Host
		out.Host = &v
	}
	if c.TokenHint != "" {
		v := c.TokenHint
		out.TokenHint = &v
	}
	if len(c.Scopes) > 0 {
		scopes := append([]string(nil), c.Scopes...)
		out.Scopes = &scopes
	}
	if problem != "" {
		out.Problem = &problem
	}
	if envVar != "" {
		out.EnvironmentVariable = &envVar
	}
	if c.ExpiresAt != nil {
		exp := c.ExpiresAt.UTC()
		out.ExpiresAt = &exp
	}
	return out
}

func gitTokenProblemMessage(err error, providerName string) string {
	var missing *gitprovider.MissingScopesError
	switch {
	case errors.Is(err, gitprovider.ErrInvalidToken):
		return "Enter a valid access token."
	case errors.Is(err, gitprovider.ErrInvalidHost):
		return "Enter a valid HTTPS hostname (for example, git.example.com), without a path or credentials."
	case errors.Is(err, gitprovider.ErrTokenType):
		return "Use a classic personal access token. Fine-grained and app tokens are not supported."
	case errors.As(err, &missing):
		return "This token is missing the " + strings.Join(missing.Scopes, ", ") + " scope. Edit the token on " + providerName + ", select it, and save again."
	case errors.Is(err, gitprovider.ErrRejected):
		return providerName + " rejected this token. Check that it has not expired or been revoked."
	case errors.Is(err, gitprovider.ErrUnavailable):
		return providerName + " could not verify the token. Try again."
	default:
		return ""
	}
}

func failGitConnectionWrite(logger *zap.SugaredLogger, provider string, err error) error {
	var missing *gitprovider.MissingScopesError
	switch {
	case errors.Is(err, gitprovider.ErrManaged):
		return rest.NewProblem(http.StatusConflict, "git_connection_managed")
	case errors.Is(err, gitprovider.ErrInvalidHost):
		return rest.Invalid(rest.FieldErrors{"host": "invalid"})
	case errors.Is(err, gitprovider.ErrInvalidToken):
		return rest.Invalid(rest.FieldErrors{"token": "invalid"})
	case errors.Is(err, gitprovider.ErrTokenType):
		return rest.NewProblem(http.StatusUnprocessableEntity, "git_token_type_unsupported")
	case errors.As(err, &missing):
		return rest.NewProblem(http.StatusUnprocessableEntity, "git_missing_scopes")
	case errors.Is(err, gitprovider.ErrRejected):
		return rest.NewProblem(http.StatusUnprocessableEntity, "git_token_rejected")
	case errors.Is(err, gitprovider.ErrUnavailable), errors.Is(err, context.DeadlineExceeded):
		return rest.NewProblem(http.StatusBadGateway, "git_provider_unavailable")
	default:
		if logger != nil {
			logger.Errorw("save Git provider connection", "provider", provider, "error", err)
		}
		return rest.NewProblem(http.StatusInternalServerError, "internal_error")
	}
}
