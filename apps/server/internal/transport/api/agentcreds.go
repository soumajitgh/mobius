package api

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/middleware"
)

const agentCredentialsPath = "/api/v1/agent-credentials"

// AgentCredentialRoutes mounts authenticated LLM provider credential endpoints
// onto the caller's pre-authenticated read, write and slow-write router groups.
func AgentCredentialRoutes(reads, writes, slowWrites Group, llmService *llm.Service) {
	if llmService == nil {
		return
	}
	h := agentCredentialHandlers{llm: llmService}
	register(reads, operation{
		ID: "listAgentCredentials", Method: http.MethodGet, Path: agentCredentialsPath, Tag: "Agent Credentials",
		Summary:     "List credentials",
		Description: "Lists the signed-in account's provider connections. API keys are never returned.",
		Returns:     "Provider connection metadata.",
	}, h.list)
	register(slowWrites, operation{
		ID: "saveAgentCredential", Method: http.MethodPut, Path: agentCredentialsPath + "/{id}", Tag: "Agent Credentials",
		Summary:     "Save credential",
		Description: "Validates a provider API key with the provider and saves or replaces the connection with this ID.",
		Returns:     "Saved provider connection metadata.",
		Errors:      []int{http.StatusBadRequest, http.StatusConflict, http.StatusUnprocessableEntity, http.StatusBadGateway},
	}, h.save)
	register(writes, operation{
		ID: "deleteAgentCredential", Method: http.MethodDelete, Path: agentCredentialsPath + "/{id}", Tag: "Agent Credentials",
		Summary:     "Delete credential",
		Description: "Deletes a provider connection owned by the signed-in account.",
		Status:      http.StatusNoContent,
		Returns:     "Deleted.",
		Errors:      []int{http.StatusNotFound, http.StatusConflict},
	}, h.delete)
}

type agentCredentialHandlers struct {
	llm *llm.Service
}

func (h agentCredentialHandlers) list(ctx context.Context, _ *noInput) (*response[AgentCredentialList], error) {
	connections, err := h.llm.ListConnections(ctx, middleware.PrincipalFrom(ctx).User.ID)
	if err != nil {
		return nil, failAgentCredential(err)
	}
	out := make([]AgentCredential, 0, len(connections))
	for _, c := range connections {
		out = append(out, agentCredentialView(c))
	}
	return respond(AgentCredentialList{Credentials: out}), nil
}

type saveAgentCredentialRequest struct {
	AgentCredentialPath
	Body SaveAgentCredentialInput
}

func (h agentCredentialHandlers) save(ctx context.Context, in *saveAgentCredentialRequest) (*response[AgentCredential], error) {
	id := in.ID
	if !llm.ValidID(id) {
		return nil, invalid(fieldErrors{"id": "invalid"})
	}
	input := in.Body
	fields := fieldErrors{}
	if !input.Provider.Valid() {
		fields["provider"] = "invalid"
	}
	if input.ApiKey == nil || strings.TrimSpace(*input.ApiKey) == "" {
		fields["api_key"] = "required"
	}
	if len(fields) > 0 {
		return nil, invalid(fields)
	}
	c, err := h.llm.SaveAPIKey(ctx, middleware.PrincipalFrom(ctx).User.ID, llm.APIKeyInput{
		ID:       id,
		Provider: string(input.Provider),
		Key:      *input.ApiKey,
	})
	if err != nil {
		return nil, failAgentCredential(err)
	}
	return respond(agentCredentialView(c.ConnectionMetadata)), nil
}

func (h agentCredentialHandlers) delete(ctx context.Context, in *AgentCredentialPath) (*noContent, error) {
	id := in.ID
	if !llm.ValidID(id) {
		return nil, problem(http.StatusNotFound, "not_found")
	}
	if err := h.llm.DeleteConnection(ctx, middleware.PrincipalFrom(ctx).User.ID, id); err != nil {
		return nil, failAgentCredential(err)
	}
	return nil, nil
}

func agentCredentialView(c llm.ConnectionMetadata) AgentCredential {
	return AgentCredential{Id: c.ID, Provider: c.Provider, AuthType: AgentCredentialAuthType(c.AuthType)}
}

func failAgentCredential(err error) error {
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
