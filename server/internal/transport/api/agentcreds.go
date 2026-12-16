package api

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/soumajitgh/mobius/server/internal/integrations/llm"
	"github.com/soumajitgh/mobius/server/internal/modules/identity"
	"github.com/soumajitgh/mobius/server/internal/transport/middleware"
)

func AgentCredentials(r chi.Router, llmService *llm.Service, identityService *identity.Service, limit func(http.Handler) http.Handler) {
	r = r.With(middleware.Initialized(identityService), middleware.Bearer(identityService))
	r.Get("/api/v1/agent-credentials", func(w http.ResponseWriter, r *http.Request) {
		connections, err := llmService.ListConnections(r.Context(), middleware.Principal(r).User.ID)
		if err != nil {
			failAgentCredential(w, err)
			return
		}
		out := make([]AgentCredential, 0, len(connections))
		for _, c := range connections {
			out = append(out, agentCredentialView(c))
		}
		writeJSON(w, out)
	})
	r.With(limit).Post("/api/v1/agent-credentials", func(w http.ResponseWriter, r *http.Request) {
		input, err := decode[SaveAgentCredentialInput](w, r)
		if err != nil {
			failure(w, err)
			return
		}
		if input.ApiKey == nil {
			failAgentCredential(w, llm.ErrInvalidConnection)
			return
		}
		c, err := llmService.SaveAPIKey(r.Context(), middleware.Principal(r).User.ID, llm.APIKeyInput{
			ID: input.Id, Provider: string(input.Provider), Key: *input.ApiKey,
		})
		if err != nil {
			failAgentCredential(w, err)
			return
		}
		writeJSON(w, agentCredentialView(c.ConnectionMetadata))
	})
	r.Delete("/api/v1/agent-credentials/{id}", func(w http.ResponseWriter, r *http.Request) {
		if err := llmService.DeleteConnection(r.Context(), middleware.Principal(r).User.ID, chi.URLParam(r, "id")); err != nil {
			failAgentCredential(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func agentCredentialView(c llm.ConnectionMetadata) AgentCredential {
	return AgentCredential{Id: c.ID, Provider: c.Provider, AuthType: AgentCredentialAuthType(c.AuthType)}
}

func failAgentCredential(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, llm.ErrInvalidConnection):
		WriteProblem(w, http.StatusBadRequest, "invalid_provider_connection")
	case errors.Is(err, llm.ErrUnsupportedProvider):
		WriteProblem(w, http.StatusBadRequest, "unsupported_provider")
	case errors.Is(err, llm.ErrNotFound):
		WriteProblem(w, http.StatusNotFound, "not_found")
	case errors.Is(err, llm.ErrConnectionInUse):
		WriteProblem(w, http.StatusConflict, "provider_connection_in_use")
	case errors.Is(err, llm.ErrConnectionActive):
		WriteProblem(w, http.StatusConflict, "provider_connection_active")
	case errors.Is(err, llm.ErrConnectionManaged):
		WriteProblem(w, http.StatusConflict, "provider_connection_managed")
	case errors.Is(err, llm.ErrConnectionConflict):
		WriteProblem(w, http.StatusConflict, "provider_connection_conflict")
	case errors.Is(err, llm.ErrProviderRejected):
		WriteProblem(w, http.StatusUnprocessableEntity, "provider_key_rejected")
	case errors.Is(err, llm.ErrProviderUnavailable):
		WriteProblem(w, http.StatusBadGateway, "provider_unavailable")
	default:
		WriteProblem(w, http.StatusInternalServerError, "internal_error")
	}
}
