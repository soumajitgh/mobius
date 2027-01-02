package httpapi

import (
	"context"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	"net/http"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/identity"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm/authsessions"
	"go.uber.org/zap"
)

const (
	providersPath           = "/api/v1/providers"
	providerPath            = providersPath + "/{providerId}"
	providerConnectionsPath = providerPath + "/connections"
	providerConnectionPath  = providerConnectionsPath + "/{connectionId}"
)

type ProviderDependencies struct {
	Git          GitConnectionManager
	LLM          *llm.Service
	Identity     *identity.Service
	AuthSessions *authsessions.AuthSessionStore
	Logger       *zap.SugaredLogger
}

type providerHandlers struct {
	ProviderDependencies
}

func ProviderRoutes(reads, writes, slowWrites httpkit.Group, deps ProviderDependencies) {
	h := &providerHandlers{ProviderDependencies: deps}
	httpkit.Register(reads, httpkit.Operation{
		ID: "listProviders", Method: http.MethodGet, Path: providersPath, Tag: "Providers",
		Summary:     "List providers",
		Description: "Filter the catalog by category or whether the account has saved connections. Availability reflects this request's origin and server configuration.",
		Returns:     "Provider catalog and connection counts.",
		Errors:      []int{http.StatusBadRequest},
	}, h.listProviders)
	httpkit.Register(reads, httpkit.Operation{
		ID: "getProvider", Method: http.MethodGet, Path: providerPath, Tag: "Providers",
		Summary:     "Get provider details",
		Description: "Returns the supported sign-in methods, capabilities and number of saved connections.",
		Returns:     "Provider details.",
		Errors:      []int{http.StatusNotFound},
	}, h.getProvider)
	httpkit.Register(reads, httpkit.Operation{
		ID: "listProviderConnections", Method: http.MethodGet, Path: providersPath + "/connections", Tag: "Providers",
		Summary:     "List account connections",
		Description: "Lists saved Git and LLM connections without credentials.",
		Returns:     "Account connections.",
		Errors:      []int{http.StatusBadRequest},
	}, h.listConnections)
	httpkit.Register(reads, httpkit.Operation{
		ID: "listConnectionsForProvider", Method: http.MethodGet, Path: providerConnectionsPath, Tag: "Providers",
		Summary:     "List connections for one provider",
		Description: "Lists all saved connections for this provider, including connections that need attention.",
		Returns:     "Provider connections.",
		Errors:      []int{http.StatusNotFound},
	}, h.listForProvider)
	httpkit.Register(reads, httpkit.Operation{
		ID: "getProviderConnection", Method: http.MethodGet, Path: providerConnectionPath, Tag: "Providers",
		Summary:     "Get a connection",
		Description: "Returns the connection metadata for this account and provider.",
		Returns:     "Connection details.",
		Errors:      []int{http.StatusNotFound},
	}, h.getConnection)
	httpkit.Register(slowWrites, httpkit.Operation{
		ID: "createProviderConnection", Method: http.MethodPost, Path: providerConnectionsPath, Tag: "Providers",
		Summary:     "Connect a provider",
		Description: "Send token and optional name and host for Git, or api_key and optional name for LLM API keys. Use a different account for each Git connection on the same host. Use auth-sessions for subscriptions.",
		Status:      http.StatusCreated,
		Returns:     "Created connection.",
		Errors:      []int{http.StatusBadRequest, http.StatusNotFound, http.StatusConflict, http.StatusUnprocessableEntity, http.StatusBadGateway},
	}, h.create)
	httpkit.Register(slowWrites, httpkit.Operation{
		ID: "updateProviderConnection", Method: http.MethodPatch, Path: providerConnectionPath, Tag: "Providers",
		Summary:     "Update a connection",
		Description: "Rename a Git connection, rotate its token for the same account and host, set is_default to true alone, or replace an LLM key with an optional name.",
		Returns:     "Updated connection.",
		Errors:      []int{http.StatusBadRequest, http.StatusNotFound, http.StatusConflict, http.StatusUnprocessableEntity, http.StatusBadGateway},
	}, h.update)
	httpkit.Register(writes, httpkit.Operation{
		ID: "deleteProviderConnection", Method: http.MethodDelete, Path: providerConnectionPath, Tag: "Providers",
		Summary:     "Remove a connection",
		Description: "Removes a saved connection. Managed, active subscription or referenced connections can require additional steps.",
		Status:      http.StatusNoContent,
		Returns:     "Connection removed.",
		Errors:      []int{http.StatusNotFound, http.StatusConflict},
	}, h.remove)
	if deps.LLM != nil {
		h.registerAuth(reads, writes, slowWrites)
	}
}

type createProviderRequest struct {
	ProviderPath
	Body CreateProviderConnectionInput
}

type updateProviderRequest struct {
	ProviderConnectionPath
	Body UpdateProviderConnectionInput
}

func (h *providerHandlers) create(ctx context.Context, in *createProviderRequest) (*httpkit.Created[ProviderConnection], error) {
	saved, err := h.connect(ctx, in)
	if err != nil {
		return nil, err
	}
	c := saved.Body.Data
	return httpkit.NewResource(providersPath+"/"+c.ProviderID+"/connections/"+c.ID, c), nil
}
func (h *providerHandlers) connect(ctx context.Context, in *createProviderRequest) (*httpkit.Response[ProviderConnection], error) {
	if h.supportsGit(in.Provider) {
		return h.saveGit(ctx, in.Provider, "", in.Body, nil)
	}
	return h.saveKey(ctx, in.Provider, "", in.Body)
}

func (h *providerHandlers) update(ctx context.Context, in *updateProviderRequest) (*httpkit.Response[ProviderConnection], error) {
	if h.supportsGit(in.Provider) {
		return h.saveGit(ctx, in.Provider, in.ConnectionID, CreateProviderConnectionInput{Token: in.Body.Token, Name: in.Body.Name, APIKey: in.Body.APIKey}, in.Body.Default)
	}
	if in.Body.Default != nil {
		return nil, httpkit.Invalid(httpkit.FieldErrors{"is_default": "invalid"})
	}
	if !llm.ValidID(in.ConnectionID) {
		return nil, httpkit.FailureNotFound.Problem()
	}
	return h.saveKey(ctx, in.Provider, in.ConnectionID, CreateProviderConnectionInput{APIKey: in.Body.APIKey, Name: in.Body.Name, Token: in.Body.Token})
}

func (h *providerHandlers) remove(ctx context.Context, in *ProviderConnectionPath) (*httpkit.NoContent, error) {
	if h.supportsGit(in.Provider) {
		return h.disconnect(ctx, in)
	}
	if h.LLM == nil {
		return nil, httpkit.FailureNotFound.Problem()
	}
	return h.deleteConnection(ctx, in)
}
