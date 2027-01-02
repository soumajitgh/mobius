package httpapi

import (
	"context"
	"errors"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	"net/http"
	"slices"

	"github.com/soumajitgh/mobius/apps/server/internal/httpkit/middleware"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/nanoid"
	"go.uber.org/zap"
)

const llmProfilesPath = "/api/v1/profiles"

func LLMProfileRoutes(reads, writes httpkit.Group, service *llm.Service, logger *zap.SugaredLogger) {
	if service == nil {
		return
	}
	h := llmProfileHandlers{llm: service, logger: logger}
	httpkit.Register(reads, httpkit.Operation{
		ID: "listLLMProfiles", Method: http.MethodGet, Path: llmProfilesPath, Tag: "Profiles",
		Summary: "List saved profiles",
		Returns: "Saved model configurations.",
	}, h.list)
	httpkit.Register(reads, httpkit.Operation{
		ID: "getLLMProfile", Method: http.MethodGet, Path: llmProfilesPath + "/{profileId}", Tag: "Profiles",
		Summary: "Get a saved profile",
		Returns: "Profile.",
		Errors:  []int{404},
	}, h.get)
	httpkit.Register(writes, httpkit.Operation{
		ID: "createLLMProfile", Method: http.MethodPost, Path: llmProfilesPath, Tag: "Profiles",
		Summary:     "Save a model configuration",
		Description: "Use connection_id and model from the model catalog. Use the new profile ID for sessions.",
		Status:      201,
		Returns:     "Created profile.",
		Errors:      []int{400, 404, 502},
	}, h.create)
	httpkit.Register(writes, httpkit.Operation{
		ID: "updateLLMProfile", Method: http.MethodPatch, Path: llmProfilesPath + "/{profileId}", Tag: "Profiles",
		Summary: "Edit a profile label, star or thinking level",
		Returns: "Updated profile.",
		Errors:  []int{400, 404},
	}, h.update)
	httpkit.Register(writes, httpkit.Operation{
		ID: "deleteLLMProfile", Method: http.MethodDelete, Path: llmProfilesPath + "/{profileId}", Tag: "Profiles",
		Summary: "Delete a profile and detach it from sessions",
		Status:  204,
		Returns: "Profile removed.",
		Errors:  []int{404},
	}, h.remove)
	httpkit.Register(reads, httpkit.Operation{
		ID: "listModels", Method: http.MethodGet, Path: "/api/v1/models", Tag: "Models",
		Summary: "List models across active connections",
		Returns: "Available models.",
	}, h.models)
	httpkit.Register(reads, httpkit.Operation{
		ID: "getModel", Method: http.MethodGet, Path: "/api/v1/models/{modelId}", Tag: "Models",
		Summary: "Get a model by catalog ID",
		Returns: "Model.",
		Errors:  []int{404},
	}, h.model)
	httpkit.Register(reads, httpkit.Operation{
		ID: "listConnectionModels", Method: http.MethodGet, Path: providerConnectionPath + "/models", Tag: "Providers",
		Summary: "List models on an LLM connection",
		Returns: "Connection models.",
		Errors:  []int{404, 502},
	}, h.connectionModels)
}

type llmProfileHandlers struct {
	llm    *llm.Service
	logger *zap.SugaredLogger
}

func (h llmProfileHandlers) fail(err error) error {
	switch {
	case errors.Is(err, llm.ErrNotFound):
		return httpkit.FailureNotFound.Problem()
	case errors.Is(err, llm.ErrProviderUnavailable):
		return httpkit.FailureProviderUnavailable.Problem()
	case errors.Is(err, llm.ErrInvalidProfile):
		return httpkit.Invalid(httpkit.FieldErrors{"body": "invalid"})
	default:
		if h.logger != nil {
			h.logger.Errorw("profile operation", "error", err)
		}
		return httpkit.FailureInternalError.Problem()
	}
}

func (h llmProfileHandlers) list(ctx context.Context, _ *httpkit.NoInput) (*httpkit.Response[LLMProfileList], error) {
	owner := middleware.PrincipalFrom(ctx).User.ID
	profiles, err := h.llm.ListProfiles(ctx, owner)
	if err != nil {
		return nil, h.fail(err)
	}
	connections, err := h.llm.ListConnections(ctx, owner)
	if err != nil {
		return nil, h.fail(err)
	}
	byID := make(map[string]llm.ConnectionMetadata)
	for _, c := range connections {
		byID[c.ID] = c
	}
	def, err := h.llm.DefaultProfile(ctx, owner)
	if err != nil {
		return nil, h.fail(err)
	}
	out := make([]LLMProfile, 0, len(profiles))
	for _, p := range profiles {
		c := byID[p.ConnectionID]
		item := llmProfileView(session.UsableProfile{ID: p.ID, Name: p.Name, Model: p.Model, Provider: c.Provider, ConnectionID: p.ConnectionID, ConnectionName: c.Name, Thinking: p.Thinking, Starred: p.Starred, IsDefault: p.ID == def, Harnesses: session.ProfileHarnesses(c, p)})
		out = append(out, item)
	}
	return httpkit.Respond(LLMProfileList{Profiles: out}), nil
}

func (h llmProfileHandlers) get(ctx context.Context, in *LLMProfilePath) (*httpkit.Response[LLMProfile], error) {
	list, err := h.list(ctx, &httpkit.NoInput{})
	if err != nil {
		return nil, err
	}
	for _, item := range list.Body.Data.Profiles {
		if item.Id == in.ProfileID {
			return httpkit.Respond(item), nil
		}
	}
	return nil, httpkit.FailureNotFound.Problem()
}

func (h llmProfileHandlers) create(ctx context.Context, in *httpkit.BodyInput[CreateProfileInput]) (*httpkit.Created[LLMProfile], error) {
	owner := middleware.PrincipalFrom(ctx).User.ID
	v := in.Body
	p := llm.Profile{ID: nanoid.New(), ConnectionID: v.ConnectionID, Model: v.Model, Name: httpkit.Trimmed(v.Name), Thinking: httpkit.Trimmed(v.Thinking)}
	if v.Name == nil {
		p.Name = p.Model
	}
	if !p.Valid() {
		return nil, httpkit.Invalid(httpkit.FieldErrors{"body": "invalid"})
	}
	connections, err := h.llm.ListConnections(ctx, owner)
	if err != nil {
		return nil, h.fail(err)
	}
	i := slices.IndexFunc(connections, func(c llm.ConnectionMetadata) bool { return c.ID == p.ConnectionID })
	if i < 0 {
		return nil, httpkit.FailureNotFound.Problem()
	}
	c := connections[i]
	if !c.RunsSessions() || len(session.ProfileHarnesses(c, p)) == 0 {
		return nil, httpkit.Invalid(httpkit.FieldErrors{"model": "invalid"})
	}
	if p.Thinking != "" && !slices.Contains(llm.ThinkingLevels(c.Provider, p.Model), p.Thinking) {
		return nil, httpkit.Invalid(httpkit.FieldErrors{"thinking": "invalid"})
	}
	catalog, err := h.llm.ModelCatalog(ctx, owner, c.Provider, c.ID)
	if err != nil {
		return nil, h.fail(err)
	}
	if !slices.ContainsFunc(catalog, func(item llm.ModelChoice) bool { return item.Model == p.Model }) {
		return nil, httpkit.Invalid(httpkit.FieldErrors{"model": "invalid"})
	}
	if err := h.llm.SaveProfile(ctx, owner, p); err != nil {
		return nil, h.fail(err)
	}
	result, err := h.get(ctx, &LLMProfilePath{ProfileID: p.ID})
	if err != nil {
		return nil, err
	}
	return httpkit.NewResource(llmProfilesPath+"/"+p.ID, result.Body.Data), nil
}

type updateLLMProfileRequest struct {
	LLMProfilePath
	Body UpdateLLMProfileInput
}

func (h llmProfileHandlers) update(ctx context.Context, in *updateLLMProfileRequest) (*httpkit.Response[LLMProfile], error) {
	v := in.Body
	if v.Name == nil && v.Thinking == nil && v.Starred == nil {
		return nil, httpkit.Invalid(httpkit.FieldErrors{"body": "required"})
	}
	if !llm.ValidID(in.ProfileID) {
		return nil, httpkit.FailureNotFound.Problem()
	}
	err := h.llm.PatchProfile(ctx, middleware.PrincipalFrom(ctx).User.ID, in.ProfileID, llm.ProfilePatch{Name: httpkit.TrimmedPtr(v.Name), Thinking: httpkit.TrimmedPtr(v.Thinking), Starred: v.Starred})
	if err != nil {
		return nil, h.fail(err)
	}
	return h.get(ctx, &in.LLMProfilePath)
}

func (h llmProfileHandlers) remove(ctx context.Context, in *LLMProfilePath) (*httpkit.NoContent, error) {
	if !llm.ValidID(in.ProfileID) {
		return nil, httpkit.FailureNotFound.Problem()
	}
	if err := h.llm.DeleteProfile(ctx, middleware.PrincipalFrom(ctx).User.ID, in.ProfileID); err != nil {
		return nil, h.fail(err)
	}
	return nil, nil
}

func llmProfileView(p session.UsableProfile) LLMProfile {
	harnesses := make([]httpkit.SessionHarness, len(p.Harnesses))
	for i, kind := range p.Harnesses {
		harnesses[i] = httpkit.SessionHarness(kind)
	}
	item := LLMProfile{
		Harnesses:    harnesses,
		Id:           p.ID,
		Name:         p.Name,
		Model:        p.Model,
		Provider:     p.Provider,
		ConnectionId: p.ConnectionID,
		IsDefault:    p.IsDefault,
		Starred:      p.Starred,
	}
	if p.ConnectionName != "" {
		name := p.ConnectionName
		item.ConnectionName = &name
	}
	if p.Thinking != "" {
		thinking := p.Thinking
		item.Thinking = &thinking
	}
	return item
}
