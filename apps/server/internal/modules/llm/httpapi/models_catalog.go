package httpapi

import (
	"context"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"

	"github.com/soumajitgh/mobius/apps/server/internal/httpkit/middleware"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm"
)

const providerConnectionPath = "/api/v1/providers/{providerId}/connections/{connectionId}"

type ProviderConnectionPath struct {
	Provider     string `path:"providerId" pattern:"^[a-z0-9_-]{1,32}$" doc:"Provider ID from the catalog."`
	ConnectionID string `path:"connectionId" doc:"Connection identifier."`
}

type modelPath struct {
	ID string `path:"modelId"`
}

func (h llmProfileHandlers) models(ctx context.Context, _ *httpkit.NoInput) (*httpkit.Response[ModelList], error) {
	return h.connectionModels(ctx, &ProviderConnectionPath{})
}

func (h llmProfileHandlers) connectionModels(ctx context.Context, in *ProviderConnectionPath) (*httpkit.Response[ModelList], error) {
	items, err := h.llm.ModelCatalog(ctx, middleware.PrincipalFrom(ctx).User.ID, in.Provider, in.ConnectionID)
	if err != nil {
		return nil, h.fail(err)
	}
	out := ModelList{Items: make([]Model, 0, len(items))}
	for _, c := range items {
		out.Items = append(out.Items, Model{ID: c.ID, ProviderID: c.Provider, ConnectionID: c.Connection, Model: c.Model, ThinkingLevels: append([]string{}, llm.ThinkingLevels(c.Provider, c.Model)...)})
	}
	return httpkit.Respond(out), nil
}

func (h llmProfileHandlers) model(ctx context.Context, in *modelPath) (*httpkit.Response[Model], error) {
	list, err := h.models(ctx, &httpkit.NoInput{})
	if err != nil {
		return nil, err
	}
	for _, item := range list.Body.Data.Items {
		if item.ID == in.ID {
			return httpkit.Respond(item), nil
		}
	}
	return nil, httpkit.FailureNotFound.Problem()
}
