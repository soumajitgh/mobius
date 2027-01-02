package httpapi

import (
	"context"
	"errors"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit/middleware"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/provider"
	"go.uber.org/zap"
)

// GitConnectionManager is the connection-management subset of gitprovider.Service.
type GitConnectionManager interface {
	Providers() []gitprovider.Provider
	SupportsCustomHost(kind gitprovider.Kind) bool
	Connections(ctx context.Context, owner uuid.UUID) ([]gitprovider.Connection, error)
	CreateConnection(ctx context.Context, owner uuid.UUID, kind gitprovider.Kind, token, host, name string) (gitprovider.Connection, error)
	UpdateConnection(ctx context.Context, owner uuid.UUID, kind gitprovider.Kind, id string, name, token *string) error
	SetDefaultConnection(ctx context.Context, owner uuid.UUID, id string) error
	Disconnect(ctx context.Context, owner uuid.UUID, kind gitprovider.Kind, id string) error
}

func (h *providerHandlers) disconnect(ctx context.Context, in *ProviderConnectionPath) (*httpkit.NoContent, error) {
	provider := in.Provider
	err := h.Git.Disconnect(ctx, middleware.PrincipalFrom(ctx).User.ID, gitprovider.Kind(provider), in.ConnectionID)
	switch {
	case err == nil:
		return nil, nil
	case errors.Is(err, gitprovider.ErrNotConnected):
		return nil, httpkit.FailureNotFound.Problem()
	case errors.Is(err, gitprovider.ErrInUse):
		return nil, httpkit.FailureProviderConnectionInUse.Problem()
	case errors.Is(err, gitprovider.ErrManaged):
		return nil, httpkit.FailureProviderConnectionManaged.Problem()
	default:
		if h.Logger != nil {
			h.Logger.Errorw("disconnect Git provider", "provider", provider, "error", err)
		}
		return nil, httpkit.FailureInternalError.Problem()
	}
}

func buildGitConnectionView(c gitprovider.Connection, now time.Time) ProviderConnection {
	name := c.ProviderName
	if entry, ok := provider.FindGitCatalogEntry(string(c.Provider)); ok {
		name = entry.Name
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

	out := GitConnectionDetails{AccountID: c.AccountID, Default: c.Default, UpdatedAt: c.UpdatedAt.UTC()}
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
		ID: c.ID, ProviderID: string(c.Provider), Category: "git", Name: c.Name,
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
		return httpkit.FailureProviderConnectionManaged.Problem()
	case errors.Is(err, gitprovider.ErrConflict):
		return httpkit.FailureProviderConnectionConflict.Problem()
	case errors.Is(err, gitprovider.ErrNotConnected):
		return httpkit.FailureNotFound.Problem()
	case errors.Is(err, gitprovider.ErrInvalidHost):
		return httpkit.Invalid(httpkit.FieldErrors{"host": "invalid"})
	case errors.Is(err, gitprovider.ErrInvalidToken):
		return httpkit.Invalid(httpkit.FieldErrors{"token": "invalid"})
	case errors.Is(err, gitprovider.ErrTokenType):
		return httpkit.FailureGitTokenTypeUnsupported.Problem()
	case errors.As(err, &missing):
		return httpkit.FailureGitMissingScopes.Problem()
	case errors.Is(err, gitprovider.ErrRejected):
		return httpkit.FailureGitTokenRejected.Problem()
	case errors.Is(err, gitprovider.ErrUnavailable), errors.Is(err, context.DeadlineExceeded):
		return httpkit.FailureGitProviderUnavailable.Problem()
	default:
		if logger != nil {
			logger.Errorw("save Git provider connection", "provider", provider, "error", err)
		}
		return httpkit.FailureInternalError.Problem()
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

func (h *providerHandlers) saveGit(ctx context.Context, provider, id string, in CreateProviderConnectionInput, makeDefault *bool) (*httpkit.Response[ProviderConnection], error) {
	owner := middleware.PrincipalFrom(ctx).User.ID
	kind := gitprovider.Kind(provider)
	if in.APIKey != nil {
		return nil, httpkit.Invalid(httpkit.FieldErrors{"api_key": "invalid"})
	}
	if in.Host != nil && (id != "" || !h.Git.SupportsCustomHost(kind)) {
		return nil, httpkit.Invalid(httpkit.FieldErrors{"host": "invalid"})
	}
	name := httpkit.TrimmedPtr(in.Name)
	if name != nil && (*name == "" || utf8.RuneCountInString(*name) > 100 || strings.IndexFunc(*name, unicode.IsControl) >= 0) {
		return nil, httpkit.Invalid(httpkit.FieldErrors{"name": "invalid"})
	}
	token := httpkit.TrimmedPtr(in.Token)
	if token != nil && *token == "" {
		return nil, httpkit.Invalid(httpkit.FieldErrors{"token": "required"})
	}
	switch {
	case id == "":
		if token == nil {
			return nil, httpkit.Invalid(httpkit.FieldErrors{"token": "required"})
		}
		c, err := h.Git.CreateConnection(ctx, owner, kind, *token, httpkit.Trimmed(in.Host), httpkit.Trimmed(name))
		if err != nil {
			return nil, failGitConnectionWrite(h.Logger, provider, err)
		}
		id = c.ID
	case makeDefault != nil:
		if !*makeDefault || name != nil || token != nil {
			return nil, httpkit.Invalid(httpkit.FieldErrors{"is_default": "invalid"})
		}
		if _, err := h.getConnection(ctx, &ProviderConnectionPath{Provider: provider, ConnectionID: id}); err != nil {
			return nil, err
		}
		if err := h.Git.SetDefaultConnection(ctx, owner, id); err != nil {
			return nil, failGit(h.Logger, provider, err)
		}
	default:
		if token == nil && name == nil {
			return nil, httpkit.Invalid(httpkit.FieldErrors{"body": "required"})
		}
		if err := h.Git.UpdateConnection(ctx, owner, kind, id, name, token); err != nil {
			return nil, failGitConnectionWrite(h.Logger, provider, err)
		}
	}
	return h.getConnection(ctx, &ProviderConnectionPath{Provider: provider, ConnectionID: id})
}

func failGit(logger *zap.SugaredLogger, kind string, err error) error {
	switch {
	case errors.Is(err, gitprovider.ErrUnavailableConnection), errors.Is(err, gitprovider.ErrUnsupported):
		return httpkit.FailureNotFound.Problem()
	case errors.Is(err, gitprovider.ErrNotConnected):
		return httpkit.FailureGitProviderNotConnected.Problem()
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
