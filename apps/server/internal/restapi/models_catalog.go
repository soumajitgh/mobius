package restapi

import (
	"context"
	"errors"

	"github.com/soumajitgh/mobius/apps/server/internal/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/restapi/middleware"
)

type modelPath struct {
	ID string `path:"modelId"`
}

func (h llmProfileHandlers) models(ctx context.Context, _ *noInput) (*response[ModelList], error) {
	return h.connectionModels(ctx, &ProviderConnectionPath{})
}
func (h llmProfileHandlers) connectionModels(ctx context.Context, in *ProviderConnectionPath) (*response[ModelList], error) {
	items, err := h.llm.ModelCatalog(ctx, middleware.PrincipalFrom(ctx).User.ID, in.Provider, in.ConnectionID)
	if errors.Is(err, llm.ErrNotFound) {
		return nil, problem(404, "not_found")
	}
	if err != nil {
		return nil, problem(502, "llm_provider_unavailable")
	}
	out := ModelList{Items: make([]Model, 0, len(items))}
	for _, c := range items {
		out.Items = append(out.Items, Model{ID: c.ID, ProviderID: c.Provider, ConnectionID: c.Connection, Model: c.Model, ThinkingLevels: append([]string{}, llm.ThinkingLevels(c.Provider, c.Model)...)})
	}
	return respond(out), nil
}
func (h llmProfileHandlers) model(ctx context.Context, in *modelPath) (*response[Model], error) {
	list, err := h.models(ctx, &noInput{})
	if err != nil {
		return nil, err
	}
	for _, item := range list.Body.Data.Items {
		if item.ID == in.ID {
			return respond(item), nil
		}
	}
	return nil, problem(404, "not_found")
}
