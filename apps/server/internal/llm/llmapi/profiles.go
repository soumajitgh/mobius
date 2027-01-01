package llmapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/soumajitgh/mobius/apps/server/internal/harness/harnessapi"
	"github.com/soumajitgh/mobius/apps/server/internal/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/session"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/middleware"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/rest"
	"go.uber.org/zap"
)

const llmProfilesPath = "/api/v1/llm-profiles"

// ProfileRoutes mounts the authenticated LLM profiles REST API onto the
// caller's pre-authenticated slow-read and write router groups.
func ProfileRoutes(slowReads, writes rest.Group, service *llm.Service, logger *zap.SugaredLogger) {
	if service == nil {
		return
	}
	h := llmProfileHandlers{llm: service, logger: logger}
	rest.Register(slowReads, rest.Operation{
		ID: "listLLMProfiles", Method: http.MethodGet, Path: llmProfilesPath, Tag: "LLM Profiles",
		Summary: "List session models",
		Description: "Lists models from the account's active API key providers and saved presets, including the " +
			"harnesses that can run each choice. Pass the opaque id as profile_id when starting or updating a " +
			"session. Selecting a discovered model saves its settings automatically. If discovery fails, " +
			"cached models and saved presets remain available.",
		Returns: "Usable LLM profiles.",
	}, h.list)
	rest.Register(writes, rest.Operation{
		ID: "updateLLMProfile", Method: http.MethodPatch, Path: llmProfilesPath + "/{profileId}", Tag: "LLM Profiles",
		Summary:     "Update LLM profile",
		Description: "Stars or unstars a model choice for the signed-in account. A missing choice returns 404.",
		Returns:     "Updated LLM profile.",
		Errors:      []int{http.StatusBadRequest, http.StatusNotFound},
	}, h.update)
}

type llmProfileHandlers struct {
	llm    *llm.Service
	logger *zap.SugaredLogger
}

func (h llmProfileHandlers) list(ctx context.Context, _ *rest.NoInput) (*rest.Response[LLMProfileList], error) {
	owner := middleware.PrincipalFrom(ctx).User.ID
	profiles, err := session.UsableProfiles(ctx, h.llm, owner)
	if err != nil {
		if h.logger != nil {
			h.logger.Errorw("list llm profiles", "error", err)
		}
		return nil, rest.NewProblem(http.StatusInternalServerError, "internal_error")
	}
	out := make([]LLMProfile, 0, len(profiles))
	for _, p := range profiles {
		out = append(out, llmProfileView(p))
	}
	return rest.Respond(LLMProfileList{Profiles: out}), nil
}

type updateLLMProfileRequest struct {
	LLMProfilePath
	Body UpdateLLMProfileInput
}

func (h llmProfileHandlers) update(ctx context.Context, in *updateLLMProfileRequest) (*rest.Response[LLMProfile], error) {
	profileID := in.ProfileID
	if !llm.ValidID(profileID) {
		return nil, rest.NewProblem(http.StatusNotFound, "not_found")
	}
	input := in.Body
	if input.Starred == nil {
		return nil, rest.Invalid(rest.FieldErrors{"starred": "required"})
	}
	owner := middleware.PrincipalFrom(ctx).User.ID
	err := h.llm.SetModelStar(ctx, owner, profileID, *input.Starred)
	switch {
	case err == nil:
	case errors.Is(err, llm.ErrInvalidProfile):
		return nil, rest.Invalid(rest.FieldErrors{"profileId": "invalid"})
	case errors.Is(err, llm.ErrNotFound):
		return nil, rest.NewProblem(http.StatusNotFound, "not_found")
	default:
		if h.logger != nil {
			h.logger.Errorw("update llm profile star", "error", err)
		}
		return nil, rest.NewProblem(http.StatusInternalServerError, "internal_error")
	}

	resolved, err := h.llm.ResolveProfile(ctx, owner, profileID)
	if err != nil {
		if errors.Is(err, llm.ErrNotFound) {
			return nil, rest.NewProblem(http.StatusNotFound, "not_found")
		}
		if h.logger != nil {
			h.logger.Errorw("reload llm profile", "error", err)
		}
		return nil, rest.NewProblem(http.StatusInternalServerError, "internal_error")
	}
	defaultID, _ := h.llm.DefaultProfile(ctx, owner)
	c := resolved.Connection.Metadata
	p := resolved.Profile
	return rest.Respond(llmProfileView(session.UsableProfile{
		ID:             p.ID,
		Name:           p.Name,
		Model:          p.Model,
		Provider:       c.Provider,
		ConnectionID:   p.ConnectionID,
		ConnectionName: c.Name,
		Thinking:       p.Thinking,
		Starred:        p.Starred,
		IsDefault:      p.ID == defaultID,
		Harnesses:      session.ProfileHarnesses(c, p),
	})), nil
}

func llmProfileView(p session.UsableProfile) LLMProfile {
	harnesses := make([]harnessapi.SessionHarness, len(p.Harnesses))
	for i, kind := range p.Harnesses {
		harnesses[i] = harnessapi.SessionHarness(kind)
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

type LLMProfilePath struct {
	ProfileID string `path:"profileId" pattern:"^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$" doc:"LLM profile or discovered model choice ID."`
}
