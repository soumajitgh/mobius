package api

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/soumajitgh/mobius/server/internal/agentcreds"
	"github.com/soumajitgh/mobius/server/internal/agentcreds/providers"
	"github.com/soumajitgh/mobius/server/internal/httpserver/middleware"
	"github.com/soumajitgh/mobius/server/internal/identity"
)

func AgentCredentials(r chi.Router, providerManager *providers.Manager, identityService *identity.Service, limit func(http.Handler) http.Handler) {
	r = r.With(middleware.Initialized(identityService), middleware.Bearer(identityService))
	r.Get("/api/v1/agent-credentials", func(w http.ResponseWriter, r *http.Request) {
		connections, err := providerManager.List(r.Context(), middleware.Principal(r).User.ID)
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
			failAgentCredential(w, agentcreds.ErrInvalid)
			return
		}
		c, err := providerManager.SaveAPIKey(r.Context(), middleware.Principal(r).User.ID, input.Id, string(input.Provider), *input.ApiKey)
		if err != nil {
			failAgentCredential(w, err)
			return
		}
		writeJSON(w, agentCredentialView(c))
	})
	r.Delete("/api/v1/agent-credentials/{id}", func(w http.ResponseWriter, r *http.Request) {
		if err := providerManager.Delete(r.Context(), middleware.Principal(r).User.ID, chi.URLParam(r, "id")); err != nil {
			failAgentCredential(w, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

func agentCredentialView(c agentcreds.Metadata) AgentCredential {
	return AgentCredential{Id: c.ID, Provider: c.Provider, AuthType: AgentCredentialAuthType(c.AuthType)}
}

func failAgentCredential(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, agentcreds.ErrInvalid):
		WriteProblem(w, http.StatusBadRequest, "invalid_provider_connection")
	case errors.Is(err, providers.ErrUnsupported):
		WriteProblem(w, http.StatusBadRequest, "unsupported_provider")
	case errors.Is(err, agentcreds.ErrNotFound):
		WriteProblem(w, http.StatusNotFound, "not_found")
	case errors.Is(err, providers.ErrRejected):
		WriteProblem(w, http.StatusUnprocessableEntity, "provider_key_rejected")
	case errors.Is(err, providers.ErrUnavailable):
		WriteProblem(w, http.StatusBadGateway, "provider_unavailable")
	default:
		WriteProblem(w, http.StatusInternalServerError, "internal_error")
	}
}
