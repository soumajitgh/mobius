package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/integrations/llm"
	"github.com/soumajitgh/mobius/server/internal/modules/identity"
	"github.com/soumajitgh/mobius/server/internal/modules/session"
	"github.com/soumajitgh/mobius/server/internal/transport/middleware"
	"go.uber.org/zap"
)

const (
	llmProfilesPath       = "/api/v1/llm-profiles"
	llmDefaultProfilePath = llmProfilesPath + "/default"
)

// LLMProfileRoutes mounts the authenticated LLM profiles REST API: the usable
// profiles and the account's default profile.
func LLMProfileRoutes(
	r chi.Router,
	service *llm.Service,
	auth, readLimit func(http.Handler) http.Handler,
	logger *zap.SugaredLogger,
) {
	if service == nil {
		return
	}
	protected := r.With(auth)
	if readLimit != nil {
		protected = protected.With(readLimit)
	}
	protected.Get(llmProfilesPath, func(w http.ResponseWriter, r *http.Request) {
		owner := middleware.Principal(r).User.ID
		profiles, err := usableLLMProfiles(r.Context(), service, owner)
		if err != nil {
			if logger != nil {
				logger.Errorw("list llm profiles", "error", err)
			}
			WriteProblem(w, http.StatusInternalServerError, "internal_error")
			return
		}
		writeJSON(w, LLMProfileList{Profiles: profiles})
	})
	r.With(auth).Put(llmProfilesPath+"/star", func(w http.ResponseWriter, r *http.Request) {
		// Distinguish an omitted star from an explicit request to unstar.
		input, err := decode[struct {
			Id      string `json:"id"`
			Starred *bool  `json:"starred"`
		}](w, r)
		if err != nil {
			failure(w, err)
			return
		}
		if input.Starred == nil {
			failure(w, identity.Fields{"starred": "required"})
			return
		}
		err = service.SetModelStar(r.Context(), middleware.Principal(r).User.ID, input.Id, *input.Starred)
		switch {
		case err == nil:
			w.WriteHeader(http.StatusNoContent)
		case errors.Is(err, llm.ErrInvalidProfile):
			failure(w, identity.Fields{"id": "invalid"})
		case errors.Is(err, llm.ErrNotFound):
			WriteProblem(w, http.StatusNotFound, "not_found")
		default:
			WriteProblem(w, http.StatusInternalServerError, "internal_error")
		}
	})
	r.With(auth).Put(llmDefaultProfilePath, func(w http.ResponseWriter, r *http.Request) {
		input, err := decode[DefaultLLMProfileInput](w, r)
		if err != nil {
			failure(w, err)
			return
		}
		err = service.SetDefaultProfile(r.Context(), middleware.Principal(r).User.ID, input.Id)
		switch {
		case err == nil:
			w.WriteHeader(http.StatusNoContent)
		case errors.Is(err, llm.ErrInvalidProfile):
			failure(w, identity.Fields{"id": "invalid"})
		case errors.Is(err, llm.ErrNotFound):
			WriteProblem(w, http.StatusNotFound, "not_found")
		default:
			if logger != nil {
				logger.Errorw("set default llm profile", "error", err)
			}
			WriteProblem(w, http.StatusInternalServerError, "internal_error")
		}
	})
}

// usableLLMProfiles returns the signed-in account's LLM profiles backed by an
// active API-key provider connection, matching the web dashboard's selection.
func usableLLMProfiles(ctx context.Context, service *llm.Service, owner uuid.UUID) ([]LLMProfile, error) {
	if service == nil {
		return []LLMProfile{}, nil
	}
	connections, err := service.ListConnections(ctx, owner)
	if err != nil {
		return nil, err
	}
	profiles, err := service.SessionProfiles(ctx, owner, connections)
	if err != nil {
		return nil, err
	}
	defaultID, _ := service.DefaultProfile(ctx, owner)
	out := make([]LLMProfile, 0, len(profiles))
	for _, p := range profiles {
		i := slices.IndexFunc(connections, func(c llm.ConnectionMetadata) bool { return c.ID == p.ConnectionID })
		if i < 0 {
			continue
		}
		c := connections[i]
		if c.AuthType != llm.AuthAPIKey || c.Disabled || c.NeedsSignIn {
			continue
		}
		kinds := session.ProfileHarnesses(c, p)
		if len(kinds) == 0 {
			continue
		}
		harnesses := make([]SessionHarness, len(kinds))
		for i, kind := range kinds {
			harnesses[i] = SessionHarness(kind)
		}
		item := LLMProfile{
			Harnesses:    harnesses,
			Id:           p.ID,
			Name:         p.Name,
			Model:        p.Model,
			Provider:     c.Provider,
			ConnectionId: p.ConnectionID,
			IsDefault:    p.ID == defaultID,
			Starred:      p.Starred,
		}
		if c.Name != "" {
			item.ConnectionName = &c.Name
		}
		if p.Thinking != "" {
			thinking := p.Thinking
			item.Thinking = &thinking
		}
		out = append(out, item)
	}
	slices.SortStableFunc(out, func(x, y LLMProfile) int {
		lx := x.Name + " · " + x.Model
		ly := y.Name + " · " + y.Model
		return strings.Compare(lx, ly)
	})
	return out, nil
}

// resolveSessionProfile picks the requested profile if the harness can run
// it, else the account's default profile when the harness can run it, else
// the first profile the harness can run.
func resolveSessionProfile(ctx context.Context, service *llm.Service, owner uuid.UUID, requested, harness string) (string, bool, error) {
	profiles, err := usableLLMProfiles(ctx, service, owner)
	if err != nil {
		return "", false, err
	}
	profiles = slices.DeleteFunc(profiles, func(p LLMProfile) bool {
		return !slices.Contains(p.Harnesses, SessionHarness(harness))
	})
	if requested != "" {
		if slices.ContainsFunc(profiles, func(p LLMProfile) bool { return p.Id == requested }) {
			return requested, true, nil
		}
		return "", false, nil
	}
	for _, p := range profiles {
		if p.IsDefault {
			return p.Id, true, nil
		}
	}
	if len(profiles) > 0 {
		return profiles[0].Id, true, nil
	}
	return "", false, nil
}
