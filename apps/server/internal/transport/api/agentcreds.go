package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/middleware"
)

const agentCredentialsPath = "/api/v1/agent-credentials"

// AgentCredentialRoutes mounts authenticated LLM provider credential endpoints
// onto the caller's pre-authenticated read, write and slow-write router groups.
func AgentCredentialRoutes(reads, writes, slowWrites chi.Router, llmService *llm.Service) {
	if llmService == nil {
		return
	}
	h := agentCredentialHandlers{llm: llmService}
	reads.Get(agentCredentialsPath, h.list)
	slowWrites.Put(agentCredentialsPath+"/{id}", h.save)
	writes.Delete(agentCredentialsPath+"/{id}", h.delete)
}

type agentCredentialHandlers struct {
	llm *llm.Service
}

func (h agentCredentialHandlers) list(w http.ResponseWriter, r *http.Request) {
	connections, err := h.llm.ListConnections(r.Context(), middleware.Principal(r).User.ID)
	if err != nil {
		failAgentCredential(w, err)
		return
	}
	out := make([]AgentCredential, 0, len(connections))
	for _, c := range connections {
		out = append(out, agentCredentialView(c))
	}
	writeJSON(w, AgentCredentialList{Credentials: out})
}

func (h agentCredentialHandlers) save(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if !llm.ValidID(id) {
		writeFieldErrors(w, fieldErrors{"id": "invalid"})
		return
	}
	input, ok := decodeJSON[SaveAgentCredentialInput](w, r)
	if !ok {
		return
	}
	fields := fieldErrors{}
	if !input.Provider.Valid() {
		fields["provider"] = "invalid"
	}
	if input.ApiKey == nil || strings.TrimSpace(*input.ApiKey) == "" {
		fields["api_key"] = "required"
	}
	if len(fields) > 0 {
		writeFieldErrors(w, fields)
		return
	}
	c, err := h.llm.SaveAPIKey(r.Context(), middleware.Principal(r).User.ID, llm.APIKeyInput{
		ID:       id,
		Provider: string(input.Provider),
		Key:      *input.ApiKey,
	})
	if err != nil {
		failAgentCredential(w, err)
		return
	}
	writeJSON(w, agentCredentialView(c.ConnectionMetadata))
}

func (h agentCredentialHandlers) delete(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	if !llm.ValidID(id) {
		WriteProblem(w, http.StatusNotFound, "not_found")
		return
	}
	if err := h.llm.DeleteConnection(r.Context(), middleware.Principal(r).User.ID, id); err != nil {
		failAgentCredential(w, err)
		return
	}
	writeNoContent(w)
}

func agentCredentialView(c llm.ConnectionMetadata) AgentCredential {
	return AgentCredential{Id: c.ID, Provider: c.Provider, AuthType: AgentCredentialAuthType(c.AuthType)}
}

func failAgentCredential(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, llm.ErrInvalidConnection):
		writeFieldErrors(w, fieldErrors{"id": "invalid"})
	case errors.Is(err, llm.ErrUnsupportedProvider):
		writeFieldErrors(w, fieldErrors{"provider": "invalid"})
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
