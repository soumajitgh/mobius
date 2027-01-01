package restapi

import (
	"context"
	"errors"
	"net/http"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/llm/providers"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/nanoid"
	"github.com/soumajitgh/mobius/apps/server/internal/restapi/middleware"
)

type llmCatalogEntry struct {
	ID          string
	Name        string
	Method      string
	SignInLabel string
	LocalOnly   bool
	KeyURL      string
}

var apiLLMProviderCatalog = []llmCatalogEntry{
	{ID: llm.ProviderChatGPT, Name: "ChatGPT subscription", Method: "subscription", SignInLabel: "ChatGPT", LocalOnly: true},
	{ID: llm.ProviderClaude, Name: "Claude subscription", Method: "subscription", SignInLabel: "Claude"},
	{ID: llm.ProviderAntigravity, Name: "Antigravity subscription", Method: "subscription", SignInLabel: "Google"},
	{ID: providers.OpenAI, Name: "OpenAI API", Method: "api_key", KeyURL: "https://platform.openai.com/api-keys"},
	{ID: providers.Anthropic, Name: "Anthropic API", Method: "api_key", KeyURL: "https://console.anthropic.com/settings/keys"},
	{ID: providers.Gemini, Name: "Google Gemini API", Method: "api_key", KeyURL: "https://aistudio.google.com/apikey"},
	{ID: providers.OpenRouter, Name: "OpenRouter API", Method: "api_key", KeyURL: "https://openrouter.ai/keys"},
}

func findLLMCatalogEntry(id string) (llmCatalogEntry, bool) {
	for _, entry := range apiLLMProviderCatalog {
		if entry.ID == id {
			return entry, true
		}
	}
	return llmCatalogEntry{}, false
}

func (h *providerHandlers) deleteConnection(ctx context.Context, in *ProviderConnectionPath) (*noContent, error) {
	provider := in.Provider
	connectionID := in.ConnectionID
	if !llm.ValidID(connectionID) {
		return nil, problem(http.StatusNotFound, "not_found")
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

func (h *providerHandlers) signOut(ctx context.Context, in *ProviderConnectionPath) (*noContent, error) {
	provider := in.Provider
	connectionID := in.ConnectionID
	if !llm.ValidID(connectionID) {
		return nil, problem(http.StatusNotFound, "not_found")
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
			return nil, problem(http.StatusBadGateway, "provider_signout_failed")
		}
		return nil, nil
	case llm.AuthOAuth:
		err = h.LLM.SignOutChatGPT(ctx, owner, connectionID)
		switch {
		case err == nil:
			return nil, nil
		case errors.Is(err, llm.ErrChatGPTRevokeFailed):
			return nil, problem(http.StatusBadGateway, "provider_revoke_failed")
		default:
			return nil, failLLMConnection(err)
		}
	default:
		return nil, problem(http.StatusNotFound, "not_found")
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
		return invalid(fieldErrors{"id": "invalid"})
	case errors.Is(err, llm.ErrUnsupportedProvider):
		return invalid(fieldErrors{"provider": "invalid"})
	case errors.Is(err, llm.ErrNotFound):
		return problem(http.StatusNotFound, "not_found")
	case errors.Is(err, llm.ErrConnectionInUse):
		return problem(http.StatusConflict, "provider_connection_in_use")
	case errors.Is(err, llm.ErrConnectionActive):
		return problem(http.StatusConflict, "provider_connection_active")
	case errors.Is(err, llm.ErrConnectionManaged):
		return problem(http.StatusConflict, "provider_connection_managed")
	case errors.Is(err, llm.ErrConnectionConflict):
		return problem(http.StatusConflict, "provider_connection_conflict")
	case errors.Is(err, llm.ErrProviderRejected):
		return problem(http.StatusUnprocessableEntity, "provider_key_rejected")
	case errors.Is(err, llm.ErrProviderUnavailable):
		return problem(http.StatusBadGateway, "provider_unavailable")
	default:
		return problem(http.StatusInternalServerError, "internal_error")
	}
}

func (h *providerHandlers) saveKey(ctx context.Context, provider, id string, input CreateProviderConnectionInput) (*response[ProviderConnection], error) {
	entry, ok := findLLMCatalogEntry(provider)
	if h.LLM == nil || !ok || entry.Method != "api_key" {
		return nil, problem(http.StatusNotFound, "not_found")
	}
	if input.Token != nil {
		return nil, invalid(fieldErrors{"token": "invalid"})
	}
	if input.Host != nil {
		return nil, invalid(fieldErrors{"host": "invalid"})
	}
	key, name := trimmed(input.APIKey), trimmed(input.Name)
	if key == "" {
		return nil, invalid(fieldErrors{"api_key": "required"})
	}
	if !llm.ValidToken(key) {
		return nil, invalid(fieldErrors{"api_key": "invalid"})
	}
	if name != "" && (!llm.ValidName(name) || utf8.RuneCountInString(name) > 100) {
		return nil, invalid(fieldErrors{"name": "invalid"})
	}
	owner := middleware.PrincipalFrom(ctx).User.ID
	replace := id != ""
	if replace {
		existing, err := h.findOwnedConnection(ctx, owner, provider, id)
		if err != nil {
			return nil, failLLMConnection(err)
		}
		if existing.EnvironmentManaged {
			return nil, problem(http.StatusConflict, "provider_connection_managed")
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
	saved, err := h.LLM.SaveAPIKey(ctx, owner, llm.APIKeyInput{ID: id, Name: name, Provider: provider, Key: key, Replace: replace})
	if err != nil {
		return nil, failLLMConnection(err)
	}
	return respond(buildLLMConnectionView(saved.ConnectionMetadata)), nil
}

func buildLLMConnectionView(c llm.ConnectionMetadata) ProviderConnection {
	name := c.Name
	if name == "" {
		name = c.Provider
		if entry, ok := findLLMCatalogEntry(c.Provider); ok {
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
