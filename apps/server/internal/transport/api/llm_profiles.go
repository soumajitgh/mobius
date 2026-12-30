package api

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/middleware"
	"go.uber.org/zap"
)

const llmProfilesPath = "/api/v1/llm-profiles"

// LLMProfileRoutes mounts the authenticated LLM profiles REST API onto the
// caller's pre-authenticated slow-read and write router groups.
func LLMProfileRoutes(slowReads, writes chi.Router, service *llm.Service, logger *zap.SugaredLogger) {
	if service == nil {
		return
	}
	h := llmProfileHandlers{llm: service, logger: logger}
	slowReads.Get(llmProfilesPath, h.list)
	writes.Patch(llmProfilesPath+"/{profileId}", h.update)
}

type llmProfileHandlers struct {
	llm    *llm.Service
	logger *zap.SugaredLogger
}

func (h llmProfileHandlers) list(w http.ResponseWriter, r *http.Request) {
	owner := middleware.Principal(r).User.ID
	profiles, err := session.UsableProfiles(r.Context(), h.llm, owner)
	if err != nil {
		if h.logger != nil {
			h.logger.Errorw("list llm profiles", "error", err)
		}
		WriteProblem(w, http.StatusInternalServerError, "internal_error")
		return
	}
	out := make([]LLMProfile, 0, len(profiles))
	for _, p := range profiles {
		out = append(out, llmProfileView(p))
	}
	writeJSON(w, LLMProfileList{Profiles: out})
}

func (h llmProfileHandlers) update(w http.ResponseWriter, r *http.Request) {
	profileID := chi.URLParam(r, "profileId")
	if !llm.ValidID(profileID) {
		WriteProblem(w, http.StatusNotFound, "not_found")
		return
	}
	input, ok := decodeJSON[struct {
		Starred *bool `json:"starred"`
	}](w, r)
	if !ok {
		return
	}
	if input.Starred == nil {
		writeFieldErrors(w, fieldErrors{"starred": "required"})
		return
	}
	ctx := r.Context()
	owner := middleware.Principal(r).User.ID
	err := h.llm.SetModelStar(ctx, owner, profileID, *input.Starred)
	switch {
	case err == nil:
	case errors.Is(err, llm.ErrInvalidProfile):
		writeFieldErrors(w, fieldErrors{"profileId": "invalid"})
		return
	case errors.Is(err, llm.ErrNotFound):
		WriteProblem(w, http.StatusNotFound, "not_found")
		return
	default:
		if h.logger != nil {
			h.logger.Errorw("update llm profile star", "error", err)
		}
		WriteProblem(w, http.StatusInternalServerError, "internal_error")
		return
	}

	resolved, err := h.llm.ResolveProfile(ctx, owner, profileID)
	if err != nil {
		if errors.Is(err, llm.ErrNotFound) {
			WriteProblem(w, http.StatusNotFound, "not_found")
			return
		}
		if h.logger != nil {
			h.logger.Errorw("reload llm profile", "error", err)
		}
		WriteProblem(w, http.StatusInternalServerError, "internal_error")
		return
	}
	defaultID, _ := h.llm.DefaultProfile(ctx, owner)
	c := resolved.Connection.Metadata
	p := resolved.Profile
	writeJSON(w, llmProfileView(session.UsableProfile{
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
	}))
}

func llmProfileView(p session.UsableProfile) LLMProfile {
	harnesses := make([]SessionHarness, len(p.Harnesses))
	for i, kind := range p.Harnesses {
		harnesses[i] = SessionHarness(kind)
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
