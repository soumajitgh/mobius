package restapi

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/gitprovider"
	"github.com/soumajitgh/mobius/apps/server/internal/restapi/middleware"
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

func (h *providerHandlers) disconnect(ctx context.Context, in *ProviderConnectionPath) (*noContent, error) {
	provider := in.Provider
	if provider != in.ConnectionID {
		return nil, problem(http.StatusNotFound, "not_found")
	}
	err := h.Git.Disconnect(ctx, middleware.PrincipalFrom(ctx).User.ID, gitprovider.Kind(provider))
	switch {
	case err == nil:
		return nil, nil
	case errors.Is(err, gitprovider.ErrNotConnected):
		return nil, problem(http.StatusNotFound, "not_found")
	case errors.Is(err, gitprovider.ErrManaged):
		return nil, problem(http.StatusConflict, "provider_connection_managed")
	default:
		if h.Logger != nil {
			h.Logger.Errorw("disconnect Git provider", "provider", provider, "error", err)
		}
		return nil, problem(http.StatusInternalServerError, "internal_error")
	}
}

func buildGitConnectionView(c gitprovider.Connection, now time.Time) ProviderConnection {
	name := c.ProviderName
	for _, entry := range apiGitProviderCatalog {
		if entry.ID == string(c.Provider) {
			name = entry.Name
			break
		}
	}
	status := "connected"
	statusLabel := "Connected"
	warning := false
	problem := ""

	if c.ExpiresAt != nil {
		switch {
		case !c.ExpiresAt.After(now):
			status = "expired"
			statusLabel = "Token expired"
			warning = true
		case c.ExpiresAt.Before(now.Add(14 * 24 * time.Hour)):
			status = "expiring_soon"
			statusLabel = "Expires soon"
			warning = true
		}
	}
	envVar := ""
	if c.Managed {
		envVar = gitprovider.EnvironmentVariable(c.Provider)
		if !warning {
			statusLabel = "Managed by environment"
		}
	}
	switch c.Status {
	case gitprovider.StatusInvalid:
		status = "invalid"
		statusLabel = "Token invalid"
		warning = true
		problem = gitTokenProblemMessage(c.Problem, name)
	case gitprovider.StatusUnverified:
		status = "unverified"
		statusLabel = "Not verified"
		warning = true
		problem = name + " could not be reached at startup. Mobius still uses the token and checks it before each clone."
	}
	if c.Managed && problem != "" && envVar != "" {
		problem += " Update " + envVar + " and restart the server."
	}

	out := GitConnectionDetails{Default: c.Default, UpdatedAt: c.UpdatedAt.UTC()}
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
	return ProviderConnection{
		ID: string(c.Provider), ProviderID: string(c.Provider), Category: "git", Name: name,
		AuthMethod: "token", Status: status, StatusLabel: statusLabel, Warning: warning, Managed: c.Managed, Git: &out,
	}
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
		return problem(http.StatusConflict, "provider_connection_managed")
	case errors.Is(err, gitprovider.ErrInvalidHost):
		return invalid(fieldErrors{"host": "invalid"})
	case errors.Is(err, gitprovider.ErrInvalidToken):
		return invalid(fieldErrors{"token": "invalid"})
	case errors.Is(err, gitprovider.ErrTokenType):
		return problem(http.StatusUnprocessableEntity, "git_token_type_unsupported")
	case errors.As(err, &missing):
		return problem(http.StatusUnprocessableEntity, "git_missing_scopes")
	case errors.Is(err, gitprovider.ErrRejected):
		return problem(http.StatusUnprocessableEntity, "git_token_rejected")
	case errors.Is(err, gitprovider.ErrUnavailable), errors.Is(err, context.DeadlineExceeded):
		return problem(http.StatusBadGateway, "git_provider_unavailable")
	default:
		if logger != nil {
			logger.Errorw("save Git provider connection", "provider", provider, "error", err)
		}
		return problem(http.StatusInternalServerError, "internal_error")
	}
}

func (h *providerHandlers) supportsGit(id string) bool {
	if h.Git == nil {
		return false
	}
	for _, p := range h.Git.Providers() {
		if string(p.Kind()) == id {
			return true
		}
	}
	return false
}

func (h *providerHandlers) saveGit(ctx context.Context, id string, create bool, in UpdateProviderConnectionInput) (*response[ProviderConnection], error) {
	if in.APIKey != nil {
		return nil, invalid(fieldErrors{"api_key": "invalid"})
	}
	if in.Name != nil {
		return nil, invalid(fieldErrors{"name": "invalid"})
	}
	kind := gitprovider.Kind(id)
	if in.Host != nil && !h.Git.SupportsCustomHost(kind) {
		return nil, invalid(fieldErrors{"host": "invalid"})
	}
	if in.Default != nil && (!*in.Default || in.Host != nil || in.Token != nil) {
		return nil, invalid(fieldErrors{"default": "invalid"})
	}
	if in.Default == nil && trimmed(in.Token) == "" {
		return nil, invalid(fieldErrors{"token": "required"})
	}
	h.gitWrite.Lock()
	defer h.gitWrite.Unlock()
	owner := middleware.PrincipalFrom(ctx).User.ID
	existing, err := h.Git.Connections(ctx, owner)
	if err != nil {
		return nil, problem(http.StatusInternalServerError, "internal_error")
	}
	var current *gitprovider.Connection
	for i := range existing {
		if existing[i].Provider == kind {
			current = &existing[i]
			break
		}
	}
	if current == nil && !create {
		return nil, problem(http.StatusNotFound, "not_found")
	}
	if current != nil && create {
		return nil, problem(http.StatusConflict, "provider_connection_conflict")
	}
	if in.Default != nil {
		if err := h.Git.SetDefaultProvider(ctx, owner, kind); err != nil {
			return nil, failGit(h.Logger, id, err)
		}
	} else {
		host := trimmed(in.Host)
		if current != nil && in.Host == nil && h.Git.SupportsCustomHost(kind) {
			host = current.Host
		}
		if _, err := h.Git.ConnectWithHost(ctx, owner, kind, trimmed(in.Token), host); err != nil {
			return nil, failGitConnectionWrite(h.Logger, id, err)
		}
	}
	// The saved token does not include the resolved account default.
	return h.getConnection(ctx, &ProviderConnectionPath{Provider: id, ConnectionID: id})
}
