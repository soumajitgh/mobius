package httpapi

import (
	"context"
	"errors"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit/middleware"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/provider"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/nanoid"
)

func (h *providerHandlers) deleteConnection(ctx context.Context, in *ProviderConnectionPath) (*httpkit.NoContent, error) {
	provider := in.Provider
	connectionID := in.ConnectionID
	if !llm.ValidID(connectionID) {
		return nil, httpkit.FailureNotFound.Problem()
	}
	owner := middleware.PrincipalFrom(ctx).User.ID
	if _, err := h.findOwnedConnection(ctx, owner, provider, connectionID); err != nil {
		return nil, failLLMConnection(err)
	}
	if err := h.LLM.DeleteConnection(ctx, owner, connectionID); err != nil {
		return nil, failLLMConnection(err)
	}
	return nil, nil
}

func (h *providerHandlers) signOut(ctx context.Context, in *ProviderConnectionPath) (*httpkit.NoContent, error) {
	provider := in.Provider
	connectionID := in.ConnectionID
	if !llm.ValidID(connectionID) {
		return nil, httpkit.FailureNotFound.Problem()
	}
	owner := middleware.PrincipalFrom(ctx).User.ID
	conn, err := h.findOwnedConnection(ctx, owner, provider, connectionID)
	if err != nil {
		return nil, failLLMConnection(err)
	}
	switch conn.AuthType {
	case llm.AuthCLI:
		if err := h.LLM.SignOutCLI(ctx, owner, connectionID); err != nil {
			if h.Logger != nil {
				h.Logger.Errorw("sign out of CLI subscription", "provider", provider, "error", err)
			}
			return nil, httpkit.FailureProviderSignoutFailed.Problem()
		}
		return nil, nil
	case llm.AuthOAuth:
		err = h.LLM.SignOutChatGPT(ctx, owner, connectionID)
		switch {
		case err == nil:
			return nil, nil
		case errors.Is(err, llm.ErrChatGPTRevokeFailed):
			return nil, httpkit.FailureProviderRevokeFailed.Problem()
		default:
			return nil, failLLMConnection(err)
		}
	default:
		return nil, httpkit.FailureNotFound.Problem()
	}
}

func (h *providerHandlers) findOwnedConnection(ctx context.Context, owner uuid.UUID, provider, id string) (llm.ConnectionMetadata, error) {
	connections, err := h.LLM.ListConnections(ctx, owner)
	if err != nil {
		return llm.ConnectionMetadata{}, err
	}
	for _, c := range connections {
		if c.ID == id && c.Provider == provider {
			return c, nil
		}
	}
	return llm.ConnectionMetadata{}, llm.ErrNotFound
}

func failLLMConnection(err error) error {
	switch {
	case errors.Is(err, llm.ErrInvalidConnection):
		return httpkit.Invalid(httpkit.FieldErrors{"id": "invalid"})
	case errors.Is(err, llm.ErrUnsupportedProvider):
		return httpkit.Invalid(httpkit.FieldErrors{"provider": "invalid"})
	case errors.Is(err, llm.ErrNotFound):
		return httpkit.FailureNotFound.Problem()
	case errors.Is(err, llm.ErrConnectionInUse):
		return httpkit.FailureProviderConnectionInUse.Problem()
	case errors.Is(err, llm.ErrConnectionActive):
		return httpkit.FailureProviderConnectionActive.Problem()
	case errors.Is(err, llm.ErrConnectionManaged):
		return httpkit.FailureProviderConnectionManaged.Problem()
	case errors.Is(err, llm.ErrConnectionConflict):
		return httpkit.FailureProviderConnectionConflict.Problem()
	case errors.Is(err, llm.ErrProviderRejected):
		return httpkit.FailureProviderKeyRejected.Problem()
	case errors.Is(err, llm.ErrProviderUnavailable):
		return httpkit.FailureProviderUnavailable.Problem()
	default:
		return httpkit.FailureInternalError.Problem()
	}
}

func (h *providerHandlers) saveKey(ctx context.Context, providerID, id string, input CreateProviderConnectionInput) (*httpkit.Response[ProviderConnection], error) {
	entry, ok := provider.FindLLMCatalogEntry(providerID)
	if h.LLM == nil || !ok || entry.Method != "api_key" {
		return nil, httpkit.FailureNotFound.Problem()
	}
	if input.Token != nil {
		return nil, httpkit.Invalid(httpkit.FieldErrors{"token": "invalid"})
	}
	if input.Host != nil {
		return nil, httpkit.Invalid(httpkit.FieldErrors{"host": "invalid"})
	}
	key, name := httpkit.Trimmed(input.APIKey), httpkit.Trimmed(input.Name)
	if key == "" {
		return nil, httpkit.Invalid(httpkit.FieldErrors{"api_key": "required"})
	}
	if !llm.ValidToken(key) {
		return nil, httpkit.Invalid(httpkit.FieldErrors{"api_key": "invalid"})
	}
	if name != "" && (!llm.ValidName(name) || utf8.RuneCountInString(name) > 100) {
		return nil, httpkit.Invalid(httpkit.FieldErrors{"name": "invalid"})
	}
	owner := middleware.PrincipalFrom(ctx).User.ID
	replace := id != ""
	if replace {
		existing, err := h.findOwnedConnection(ctx, owner, providerID, id)
		if err != nil {
			return nil, failLLMConnection(err)
		}
		if existing.EnvironmentManaged {
			return nil, httpkit.FailureProviderConnectionManaged.Problem()
		}
		if name == "" {
			name = existing.Name
		}
	} else {
		id = nanoid.New()
		if name == "" {
			name = entry.Name
		}
	}
	saved, err := h.LLM.SaveAPIKey(ctx, owner, llm.APIKeyInput{ID: id, Name: name, Provider: providerID, Key: key, Replace: replace})
	if err != nil {
		return nil, failLLMConnection(err)
	}
	return httpkit.Respond(buildLLMConnectionView(saved.ConnectionMetadata)), nil
}

func buildLLMConnectionView(c llm.ConnectionMetadata) ProviderConnection {
	name := c.Name
	if name == "" {
		name = c.Provider
		if entry, ok := provider.FindLLMCatalogEntry(c.Provider); ok {
			name = entry.Name
		}
	}
	method := string(c.AuthType)
	if c.AuthType == llm.AuthCLI || c.AuthType == llm.AuthOAuth {
		method = "subscription"
	}
	status, label := "connected", "Connected"
	switch {
	case c.Disabled:
		status, label = "disabled", "Disabled"
	case c.NeedsSignIn:
		status, label = "reconnect_required", "Reconnect required"
	case c.EnvironmentManaged:
		label = "Managed by environment"
	}
	return ProviderConnection{
		ID: c.ID, ProviderID: c.Provider, Name: name, Category: "llm",
		AuthMethod: method, Status: status, StatusLabel: label, Managed: c.EnvironmentManaged, Warning: c.Disabled || c.NeedsSignIn,
		LLM: &LLMConnectionDetails{AuthType: string(c.AuthType), NeedsSignIn: c.NeedsSignIn, Disabled: c.Disabled},
	}
}
