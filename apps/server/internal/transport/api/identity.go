package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	openapi_types "github.com/oapi-codegen/runtime/types"
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/gitprovider"
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/identity"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/middleware"
	"go.uber.org/zap"
)

// Keep incoming email as a string so the identity service can normalize it before validation.
type bootstrapRequest struct {
	Name         string `json:"name"`
	Email        string `json:"email"`
	Password     string `json:"password"`
	Confirmation string `json:"password_confirmation"`
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

// PreferencesDependencies bundles the optional services backing
// GET/PATCH /api/v1/account/preferences.
type PreferencesDependencies struct {
	Harness interface {
		DefaultHarness(ctx context.Context, owner uuid.UUID) (string, error)
		SetDefaultHarness(ctx context.Context, owner uuid.UUID, kind string) error
	}
	Tasks interface {
		TaskMode(ctx context.Context, owner uuid.UUID) (string, error)
		SetTaskMode(ctx context.Context, owner uuid.UUID, mode string) error
	}
	LLM      *llm.Service
	Git      GitService
	OnLogout func(identity.Principal)
	Logger   *zap.SugaredLogger
}

// AuthPublicRoutes mounts unauthenticated onboarding, sign-in, pairing and
// refresh routes onto their dedicated middleware groups.
func AuthPublicRoutes(
	public, onboardingLimited, authLimited, refreshLimited chi.Router,
	s *identity.Service,
) {
	if s == nil {
		return
	}
	h := identityHandlers{service: s}
	public.Get("/api/v1/onboarding/status", h.onboardingStatus)
	onboardingLimited.Post("/api/v1/onboarding", h.completeOnboarding)
	authLimited.Post("/api/v1/auth/signin", h.signIn)
	authLimited.Post("/api/v1/auth/pair", h.pair)
	refreshLimited.Post("/api/v1/auth/refresh", h.refresh)
}

// DevAutolink mounts the development-only auto-pairing endpoint. Callers must
// only register this when MOBIUS_SERVER_APP_ENV=development and MOBIUS_SERVER_DEV_AUTOLINK=true.
func DevAutolink(authLimited chi.Router, s *identity.Service) {
	if s == nil {
		return
	}
	h := identityHandlers{service: s}
	authLimited.Post("/api/v1/auth/dev-autolink", h.devAutolink)
}

// AccountRoutes mounts authenticated logout, account profile and preferences
// routes onto the caller's pre-authenticated read/write router groups.
func AccountRoutes(reads, writes chi.Router, s *identity.Service, prefs PreferencesDependencies) {
	if s == nil {
		return
	}
	h := identityHandlers{service: s, prefs: prefs}
	writes.Post("/api/v1/auth/logout", h.logout)
	reads.Get("/api/v1/account", h.getAccount)
	writes.Patch("/api/v1/account", h.updateAccount)
	reads.Get("/api/v1/account/preferences", h.getPreferences)
	writes.Patch("/api/v1/account/preferences", h.updatePreferences)
}

type identityHandlers struct {
	service *identity.Service
	prefs   PreferencesDependencies
}

func accountView(u identity.Account) Account {
	out := Account{
		Id:       u.ID,
		Name:     u.Name,
		Email:    openapi_types.Email(u.Email),
		Role:     AccountRole(u.Role),
		IsActive: u.IsActive,
	}
	if u.GitAuthorName != "" {
		v := u.GitAuthorName
		out.GitAuthorName = &v
	}
	if u.GitAuthorEmail != "" {
		v := u.GitAuthorEmail
		out.GitAuthorEmail = &v
	}
	return out
}

func tokenView(pair identity.Pair) TokenPair {
	return TokenPair{
		AccessToken:  pair.Access,
		RefreshToken: pair.Refresh,
		ExpiresIn:    int(identity.AccessTokenTTL.Seconds()),
	}
}

func (h identityHandlers) onboardingStatus(w http.ResponseWriter, r *http.Request) {
	ok, err := h.service.Initialized(r.Context())
	if err != nil {
		WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	writeJSON(w, InstanceStatus{Initialized: ok})
}

func (h identityHandlers) completeOnboarding(w http.ResponseWriter, r *http.Request) {
	input, ok := decodeJSON[bootstrapRequest](w, r)
	if !ok {
		return
	}
	account, err := h.service.Bootstrap(r.Context(), identity.BootstrapInput(input))
	if err != nil {
		writeIdentityError(w, err, "already_initialized")
		return
	}
	writeJSONStatus(w, http.StatusCreated, accountView(account))
}

func (h identityHandlers) signIn(w http.ResponseWriter, r *http.Request) {
	input, ok := decodeJSON[loginRequest](w, r)
	if !ok {
		return
	}
	webClient := strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Client-Platform")), identity.DeviceKindWeb)
	pair, err := h.service.Login(r.Context(), identity.LoginInput(input), r.UserAgent(), middleware.IP(r), webClient)
	if err != nil {
		writeIdentityError(w, err, "")
		return
	}
	writeJSON(w, tokenView(pair))
}

func (h identityHandlers) pair(w http.ResponseWriter, r *http.Request) {
	input, ok := decodeJSON[PairInput](w, r)
	if !ok {
		return
	}
	pair, err := h.service.RedeemPairingCode(r.Context(), input.Code, r.UserAgent(), middleware.IP(r))
	if err != nil {
		writeIdentityError(w, err, "")
		return
	}
	writeJSON(w, tokenView(pair))
}

func (h identityHandlers) devAutolink(w http.ResponseWriter, r *http.Request) {
	pair, err := h.service.DevAutolink(r.Context(), r.UserAgent(), middleware.IP(r))
	if err != nil {
		writeIdentityError(w, err, "")
		return
	}
	writeJSON(w, tokenView(pair))
}

func (h identityHandlers) refresh(w http.ResponseWriter, r *http.Request) {
	input, ok := decodeJSON[RefreshInput](w, r)
	if !ok {
		return
	}
	if strings.TrimSpace(input.RefreshToken) == "" {
		writeFieldErrors(w, fieldErrors{"refresh_token": "required"})
		return
	}
	pair, err := h.service.Refresh(r.Context(), input.RefreshToken)
	if err != nil {
		writeIdentityError(w, err, "")
		return
	}
	writeJSON(w, tokenView(pair))
}

func (h identityHandlers) logout(w http.ResponseWriter, r *http.Request) {
	p := middleware.Principal(r)
	if err := h.service.Logout(r.Context(), p); err != nil {
		writeIdentityError(w, err, "")
		return
	}
	if h.prefs.OnLogout != nil {
		h.prefs.OnLogout(p)
	}
	writeNoContent(w)
}

func (h identityHandlers) getAccount(w http.ResponseWriter, r *http.Request) {
	principal := middleware.Principal(r)
	if raw := r.Header.Get("X-Mobius-Device-Model"); raw != "" {
		if model, err := url.PathUnescape(raw); err == nil {
			h.service.RecordDeviceModel(r.Context(), principal.Session, model)
		}
	}
	writeJSON(w, accountView(principal.User))
}

func (h identityHandlers) updateAccount(w http.ResponseWriter, r *http.Request) {
	input, ok := decodeJSON[struct {
		Name           *string `json:"name"`
		Email          *string `json:"email"`
		Password       *string `json:"password"`
		GitAuthorName  *string `json:"git_author_name"`
		GitAuthorEmail *string `json:"git_author_email"`
	}](w, r)
	if !ok {
		return
	}
	ownerID := middleware.Principal(r).User.ID
	if err := h.service.Update(r.Context(), ownerID, identity.UpdateAccountInput{
		Name:           input.Name,
		Email:          input.Email,
		Password:       input.Password,
		GitAuthorName:  input.GitAuthorName,
		GitAuthorEmail: input.GitAuthorEmail,
	}); err != nil {
		writeIdentityError(w, err, "conflict")
		return
	}
	updated, err := h.service.Owner(r.Context())
	if err != nil {
		writeIdentityError(w, err, "")
		return
	}
	writeJSON(w, accountView(updated))
}

func (h identityHandlers) readPreferences(ctx context.Context, owner uuid.UUID) (AccountPreferences, error) {
	out := AccountPreferences{
		DefaultHarness: SessionHarness(session.DefaultHarness),
		TaskMode:       TaskModeAuto,
	}
	if h.prefs.Harness != nil {
		kind, err := h.prefs.Harness.DefaultHarness(ctx, owner)
		if err != nil {
			return out, err
		}
		if kind != "" {
			out.DefaultHarness = SessionHarness(kind)
		}
	}
	if h.prefs.LLM != nil {
		if id, err := h.prefs.LLM.DefaultProfile(ctx, owner); err == nil && id != "" {
			out.DefaultProfileId = &id
		}
	}
	if h.prefs.Git != nil {
		connections, err := h.prefs.Git.Connections(ctx, owner)
		if err != nil {
			return out, err
		}
		for _, c := range connections {
			if c.Default && c.Status != gitprovider.StatusInvalid {
				p := string(c.Provider)
				out.DefaultGitProvider = &p
				break
			}
		}
	}
	if h.prefs.Tasks != nil {
		mode, err := h.prefs.Tasks.TaskMode(ctx, owner)
		if err != nil {
			return out, err
		}
		if mode != "" {
			out.TaskMode = TaskMode(mode)
		}
	}
	return out, nil
}

func (h identityHandlers) getPreferences(w http.ResponseWriter, r *http.Request) {
	prefs, err := h.readPreferences(r.Context(), middleware.Principal(r).User.ID)
	if err != nil {
		if h.prefs.Logger != nil {
			h.prefs.Logger.Errorw("read account preferences", "error", err)
		}
		WriteProblem(w, http.StatusInternalServerError, "internal_error")
		return
	}
	writeJSON(w, prefs)
}

func (h identityHandlers) updatePreferences(w http.ResponseWriter, r *http.Request) {
	input, ok := decodeJSON[UpdateAccountPreferencesInput](w, r)
	if !ok {
		return
	}
	fields := fieldErrors{}
	if input.DefaultHarness != nil && !session.ValidHarness(string(*input.DefaultHarness)) {
		fields["default_harness"] = "invalid"
	}
	if input.TaskMode != nil && !input.TaskMode.Valid() {
		fields["task_mode"] = "invalid"
	}
	var gitProvider string
	if input.DefaultGitProvider != nil {
		gitProvider = strings.TrimSpace(*input.DefaultGitProvider)
		if !providerID.MatchString(gitProvider) {
			fields["default_git_provider"] = "invalid"
		}
	}
	var profileID string
	if input.DefaultProfileId != nil {
		profileID = strings.TrimSpace(*input.DefaultProfileId)
		if !llm.ValidID(profileID) {
			fields["default_profile_id"] = "invalid"
		}
	}
	if len(fields) > 0 {
		writeFieldErrors(w, fields)
		return
	}

	ctx := r.Context()
	owner := middleware.Principal(r).User.ID

	if input.DefaultHarness != nil {
		if h.prefs.Harness == nil {
			WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
			return
		}
		if err := h.prefs.Harness.SetDefaultHarness(ctx, owner, string(*input.DefaultHarness)); err != nil {
			if h.prefs.Logger != nil {
				h.prefs.Logger.Errorw("save default harness", "error", err)
			}
			WriteProblem(w, http.StatusInternalServerError, "internal_error")
			return
		}
	}
	if input.DefaultProfileId != nil {
		if h.prefs.LLM == nil {
			WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
			return
		}
		err := h.prefs.LLM.SetDefaultProfile(ctx, owner, profileID)
		switch {
		case err == nil:
		case errors.Is(err, llm.ErrInvalidProfile):
			writeFieldErrors(w, fieldErrors{"default_profile_id": "invalid"})
			return
		case errors.Is(err, llm.ErrNotFound):
			WriteProblem(w, http.StatusNotFound, "not_found")
			return
		default:
			if h.prefs.Logger != nil {
				h.prefs.Logger.Errorw("set default llm profile", "error", err)
			}
			WriteProblem(w, http.StatusInternalServerError, "internal_error")
			return
		}
	}
	if input.DefaultGitProvider != nil {
		if h.prefs.Git == nil {
			WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
			return
		}
		if err := h.prefs.Git.SetDefaultProvider(ctx, owner, gitprovider.Kind(gitProvider)); err != nil {
			failGit(w, h.prefs.Logger, gitProvider, err)
			return
		}
	}
	if input.TaskMode != nil {
		if h.prefs.Tasks == nil {
			WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
			return
		}
		if err := h.prefs.Tasks.SetTaskMode(ctx, owner, string(*input.TaskMode)); err != nil {
			if errors.Is(err, session.ErrInvalid) {
				writeFieldErrors(w, fieldErrors{"task_mode": "invalid"})
				return
			}
			if h.prefs.Logger != nil {
				h.prefs.Logger.Errorw("set task mode", "error", err)
			}
			WriteProblem(w, http.StatusInternalServerError, "internal_error")
			return
		}
	}

	updated, err := h.readPreferences(ctx, owner)
	if err != nil {
		if h.prefs.Logger != nil {
			h.prefs.Logger.Errorw("reload account preferences", "error", err)
		}
		WriteProblem(w, http.StatusInternalServerError, "internal_error")
		return
	}
	writeJSON(w, updated)
}
