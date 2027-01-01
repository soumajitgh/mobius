package identityapi

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/gitprovider"
	"github.com/soumajitgh/mobius/apps/server/internal/gitprovider/gitapi"
	"github.com/soumajitgh/mobius/apps/server/internal/harness/harnessapi"
	"github.com/soumajitgh/mobius/apps/server/internal/identity"
	"github.com/soumajitgh/mobius/apps/server/internal/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/session"
	"github.com/soumajitgh/mobius/apps/server/internal/session/sessionapi"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/middleware"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/rest"
	"go.uber.org/zap"
)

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
	Git      gitapi.GitService
	OnLogout func(identity.Principal)
	Logger   *zap.SugaredLogger
}

// AuthPublicRoutes mounts unauthenticated onboarding, sign-in, pairing and
// refresh routes onto their dedicated middleware groups.
func AuthPublicRoutes(
	public, onboardingLimited, authLimited, refreshLimited rest.Group,
	s *identity.Service,
) {
	if s == nil {
		return
	}
	h := identityHandlers{service: s}
	rest.Register(public, rest.Operation{
		ID: "onboardingStatus", Method: http.MethodGet, Path: "/api/v1/onboarding/status", Tag: "Identity",
		Summary: "Get onboarding status",
		Description: "Reports whether the installation already has its account. Clients send the user to onboarding " +
			"while initialized is false.",
		Returns: "Initialization state of the installation.",
	}, h.onboardingStatus)
	rest.Register(onboardingLimited, rest.Operation{
		ID: "completeOnboarding", Method: http.MethodPost, Path: "/api/v1/onboarding", Tag: "Identity",
		Summary: "Complete onboarding",
		Description: "Creates the single account of the installation during initial setup. Fails with 409 " +
			"already_initialized once the installation is initialized. Restrict network access to the server " +
			"until onboarding completes.",
		Status:  http.StatusCreated,
		Returns: "Account created.",
		Errors:  []int{http.StatusBadRequest, http.StatusConflict},
	}, h.completeOnboarding)
	rest.Register(authLimited, rest.Operation{
		ID: "signIn", Method: http.MethodPost, Path: "/api/v1/auth/signin", Tag: "Identity",
		Summary: "Sign in",
		Description: "Exchanges the account's credentials for an access token and a rotating refresh token. When the " +
			"`X-Client-Platform: web` header is sent, the session is recorded as a web browser device and " +
			"requires an admin account.",
		Returns: "Token pair for the signed-in session.",
		Errors:  []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusConflict},
	}, h.signIn)
	rest.Register(authLimited, rest.Operation{
		ID: "pairDevice", Method: http.MethodPost, Path: "/api/v1/auth/pair", Tag: "Identity",
		Summary: "Pair device",
		Description: "Exchanges a short-lived pairing code shown in the web dashboard for an access token and a " +
			"refresh token. The mobile app reads the code from a QR code of the form " +
			"mobius://pair?url=...&code=.... Codes expire after five minutes.",
		Returns: "Token pair for the paired device session.",
		Errors:  []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusConflict},
	}, h.pair)
	rest.Register(refreshLimited, rest.Operation{
		ID: "refreshSession", Method: http.MethodPost, Path: "/api/v1/auth/refresh", Tag: "Identity",
		Summary: "Refresh tokens",
		Description: "Exchanges a refresh token for a new token pair and invalidates the old refresh token. Serialize " +
			"refresh requests per session and store both new tokens. Reusing a previous refresh token revokes " +
			"the session.",
		Returns: "Rotated token pair.",
		Errors:  []int{http.StatusBadRequest, http.StatusUnauthorized},
	}, h.refresh)
}

// DevAutolink mounts the development-only auto-pairing endpoint. Callers must
// only register this when MOBIUS_SERVER_APP_ENV=development and MOBIUS_SERVER_DEV_AUTOLINK=true.
func DevAutolink(authLimited rest.Group, s *identity.Service) {
	if s == nil {
		return
	}
	h := identityHandlers{service: s}
	rest.Register(authLimited, rest.Operation{
		ID: "devAutolink", Method: http.MethodPost, Path: "/api/v1/auth/dev-autolink",
		Hidden: true,
	}, h.devAutolink)
}

// AccountRoutes mounts authenticated logout, account profile and preferences
// routes onto the caller's pre-authenticated read/write router groups.
func AccountRoutes(reads, writes rest.Group, s *identity.Service, prefs PreferencesDependencies) {
	if s == nil {
		return
	}
	h := identityHandlers{service: s, prefs: prefs}
	rest.Register(writes, rest.Operation{
		ID: "logout", Method: http.MethodPost, Path: "/api/v1/auth/logout", Tag: "Identity",
		Summary:     "Sign out",
		Description: "Revokes the session of the access token, including its refresh token.",
		Status:      http.StatusNoContent,
		Returns:     "Session revoked.",
	}, h.logout)
	rest.Register(reads, rest.Operation{
		ID: "getAccount", Method: http.MethodGet, Path: "/api/v1/account", Tag: "Identity",
		Summary: "Get account",
		Description: "Returns the account of the access token. Clients call it after sign-in or pairing to verify the " +
			"tokens.",
		Returns: "The signed-in account.",
	}, h.getAccount)
	rest.Register(writes, rest.Operation{
		ID: "updateAccount", Method: http.MethodPatch, Path: "/api/v1/account", Tag: "Identity",
		Summary: "Update account",
		Description: "Changes the account's name, email, password or Git commit author overrides. A password change " +
			"revokes every existing session.",
		Returns: "Updated account. Password changes revoke existing sessions.",
		Errors:  []int{http.StatusBadRequest},
	}, h.updateAccount)
	rest.Register(reads, rest.Operation{
		ID: "getAccountPreferences", Method: http.MethodGet, Path: "/api/v1/account/preferences", Tag: "Identity",
		Summary: "Get account preferences",
		Description: "Returns the signed-in account's defaults for new sessions, Git operations and queued task " +
			"parallelism.",
		Returns: "Current account preferences.",
	}, h.getPreferences)
	rest.Register(writes, rest.Operation{
		ID: "updateAccountPreferences", Method: http.MethodPatch, Path: "/api/v1/account/preferences", Tag: "Identity",
		Summary: "Update account preferences",
		Description: "Partially updates the account's default harness, default LLM profile, default Git provider or " +
			"task queue mode. Only supplied fields change.",
		Returns: "Updated account preferences.",
		Errors:  []int{http.StatusBadRequest, http.StatusNotFound, http.StatusConflict},
	}, h.updatePreferences)
}

type identityHandlers struct {
	service *identity.Service
	prefs   PreferencesDependencies
}

func accountView(u identity.Account) Account {
	out := Account{
		Id:       u.ID,
		Name:     u.Name,
		Email:    u.Email,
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

func (h identityHandlers) onboardingStatus(ctx context.Context, _ *rest.NoInput) (*rest.Response[InstanceStatus], error) {
	ok, err := h.service.Initialized(ctx)
	if err != nil {
		return nil, rest.NewProblem(http.StatusServiceUnavailable, "unavailable")
	}
	return rest.Respond(InstanceStatus{Initialized: ok}), nil
}

func (h identityHandlers) completeOnboarding(ctx context.Context, in *rest.BodyInput[SetupInput]) (*rest.Response[Account], error) {
	input := in.Body
	account, err := h.service.Bootstrap(ctx, identity.BootstrapInput{
		Name:         input.Name,
		Email:        input.Email,
		Password:     input.Password,
		Confirmation: input.PasswordConfirmation,
	})
	if err != nil {
		return nil, identityError(err, "already_initialized")
	}
	return rest.Respond(accountView(account)), nil
}

type signInRequest struct {
	ClientPlatform string `header:"X-Client-Platform" maxLength:"64" doc:"Optional client platform identifier (e.g. web, mobile-ios, mobile-android)."`
	Body           LoginInput
}

func (h identityHandlers) signIn(ctx context.Context, in *signInRequest) (*rest.Response[TokenPair], error) {
	r := rest.HTTPRequest(ctx)
	input := in.Body
	webClient := strings.EqualFold(strings.TrimSpace(in.ClientPlatform), identity.DeviceKindWeb)
	pair, err := h.service.Login(ctx, identity.LoginInput{Email: input.Email, Password: input.Password}, r.UserAgent(), middleware.IP(r), webClient)
	if err != nil {
		return nil, identityError(err, "")
	}
	return rest.Respond(tokenView(pair)), nil
}

func (h identityHandlers) pair(ctx context.Context, in *rest.BodyInput[PairInput]) (*rest.Response[TokenPair], error) {
	r := rest.HTTPRequest(ctx)
	pair, err := h.service.RedeemPairingCode(ctx, in.Body.Code, r.UserAgent(), middleware.IP(r))
	if err != nil {
		return nil, identityError(err, "")
	}
	return rest.Respond(tokenView(pair)), nil
}

func (h identityHandlers) devAutolink(ctx context.Context, _ *rest.NoInput) (*rest.Response[TokenPair], error) {
	r := rest.HTTPRequest(ctx)
	pair, err := h.service.DevAutolink(ctx, r.UserAgent(), middleware.IP(r))
	if err != nil {
		return nil, identityError(err, "")
	}
	return rest.Respond(tokenView(pair)), nil
}

func (h identityHandlers) refresh(ctx context.Context, in *rest.BodyInput[RefreshInput]) (*rest.Response[TokenPair], error) {
	input := in.Body
	if strings.TrimSpace(input.RefreshToken) == "" {
		return nil, rest.Invalid(rest.FieldErrors{"refresh_token": "required"})
	}
	pair, err := h.service.Refresh(ctx, input.RefreshToken)
	if err != nil {
		return nil, identityError(err, "")
	}
	return rest.Respond(tokenView(pair)), nil
}

func (h identityHandlers) logout(ctx context.Context, _ *rest.NoInput) (*rest.NoContent, error) {
	p := middleware.PrincipalFrom(ctx)
	if err := h.service.Logout(ctx, p); err != nil {
		return nil, identityError(err, "")
	}
	if h.prefs.OnLogout != nil {
		h.prefs.OnLogout(p)
	}
	return nil, nil
}

type getAccountRequest struct {
	DeviceModel string `header:"X-Mobius-Device-Model" doc:"Optional percent-encoded hardware model reported by the mobile app. The server uses it as the default label for this session. Invalid values or models longer than 80 characters are ignored."`
}

func (h identityHandlers) getAccount(ctx context.Context, in *getAccountRequest) (*rest.Response[Account], error) {
	principal := middleware.PrincipalFrom(ctx)
	if raw := in.DeviceModel; raw != "" {
		if model, err := url.PathUnescape(raw); err == nil {
			h.service.RecordDeviceModel(ctx, principal.Session, model)
		}
	}
	return rest.Respond(accountView(principal.User)), nil
}

func (h identityHandlers) updateAccount(ctx context.Context, in *rest.BodyInput[UpdateAccountInput]) (*rest.Response[Account], error) {
	input := in.Body
	ownerID := middleware.PrincipalFrom(ctx).User.ID
	if err := h.service.Update(ctx, ownerID, identity.UpdateAccountInput{
		Name:           input.Name,
		Email:          input.Email,
		Password:       input.Password,
		GitAuthorName:  input.GitAuthorName,
		GitAuthorEmail: input.GitAuthorEmail,
	}); err != nil {
		return nil, identityError(err, "conflict")
	}
	updated, err := h.service.Owner(ctx)
	if err != nil {
		return nil, identityError(err, "")
	}
	return rest.Respond(accountView(updated)), nil
}

func (h identityHandlers) readPreferences(ctx context.Context, owner uuid.UUID) (AccountPreferences, error) {
	out := AccountPreferences{
		DefaultHarness: harnessapi.SessionHarness(session.DefaultHarness),
		TaskMode:       sessionapi.TaskModeAuto,
	}
	if h.prefs.Harness != nil {
		kind, err := h.prefs.Harness.DefaultHarness(ctx, owner)
		if err != nil {
			return out, err
		}
		if kind != "" {
			out.DefaultHarness = harnessapi.SessionHarness(kind)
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
			out.TaskMode = sessionapi.TaskMode(mode)
		}
	}
	return out, nil
}

func (h identityHandlers) getPreferences(ctx context.Context, _ *rest.NoInput) (*rest.Response[AccountPreferences], error) {
	prefs, err := h.readPreferences(ctx, middleware.PrincipalFrom(ctx).User.ID)
	if err != nil {
		if h.prefs.Logger != nil {
			h.prefs.Logger.Errorw("read account preferences", "error", err)
		}
		return nil, rest.NewProblem(http.StatusInternalServerError, "internal_error")
	}
	return rest.Respond(prefs), nil
}

func (h identityHandlers) updatePreferences(ctx context.Context, in *rest.BodyInput[UpdateAccountPreferencesInput]) (*rest.Response[AccountPreferences], error) {
	input := in.Body
	fields := rest.FieldErrors{}
	if input.DefaultHarness != nil && !session.ValidHarness(string(*input.DefaultHarness)) {
		fields["default_harness"] = "invalid"
	}
	if input.TaskMode != nil && !input.TaskMode.Valid() {
		fields["task_mode"] = "invalid"
	}
	var gitProvider string
	if input.DefaultGitProvider != nil {
		gitProvider = strings.TrimSpace(*input.DefaultGitProvider)
		if !gitapi.ProviderID.MatchString(gitProvider) {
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
		return nil, rest.Invalid(fields)
	}

	owner := middleware.PrincipalFrom(ctx).User.ID

	if input.DefaultHarness != nil {
		if h.prefs.Harness == nil {
			return nil, rest.NewProblem(http.StatusServiceUnavailable, "unavailable")
		}
		if err := h.prefs.Harness.SetDefaultHarness(ctx, owner, string(*input.DefaultHarness)); err != nil {
			if h.prefs.Logger != nil {
				h.prefs.Logger.Errorw("save default harness", "error", err)
			}
			return nil, rest.NewProblem(http.StatusInternalServerError, "internal_error")
		}
	}
	if input.DefaultProfileId != nil {
		if h.prefs.LLM == nil {
			return nil, rest.NewProblem(http.StatusServiceUnavailable, "unavailable")
		}
		err := h.prefs.LLM.SetDefaultProfile(ctx, owner, profileID)
		switch {
		case err == nil:
		case errors.Is(err, llm.ErrInvalidProfile):
			return nil, rest.Invalid(rest.FieldErrors{"default_profile_id": "invalid"})
		case errors.Is(err, llm.ErrNotFound):
			return nil, rest.NewProblem(http.StatusNotFound, "not_found")
		default:
			if h.prefs.Logger != nil {
				h.prefs.Logger.Errorw("set default llm profile", "error", err)
			}
			return nil, rest.NewProblem(http.StatusInternalServerError, "internal_error")
		}
	}
	if input.DefaultGitProvider != nil {
		if h.prefs.Git == nil {
			return nil, rest.NewProblem(http.StatusServiceUnavailable, "unavailable")
		}
		if err := h.prefs.Git.SetDefaultProvider(ctx, owner, gitprovider.Kind(gitProvider)); err != nil {
			return nil, gitapi.Fail(h.prefs.Logger, gitProvider, err)
		}
	}
	if input.TaskMode != nil {
		if h.prefs.Tasks == nil {
			return nil, rest.NewProblem(http.StatusServiceUnavailable, "unavailable")
		}
		if err := h.prefs.Tasks.SetTaskMode(ctx, owner, string(*input.TaskMode)); err != nil {
			if errors.Is(err, session.ErrInvalid) {
				return nil, rest.Invalid(rest.FieldErrors{"task_mode": "invalid"})
			}
			if h.prefs.Logger != nil {
				h.prefs.Logger.Errorw("set task mode", "error", err)
			}
			return nil, rest.NewProblem(http.StatusInternalServerError, "internal_error")
		}
	}

	updated, err := h.readPreferences(ctx, owner)
	if err != nil {
		if h.prefs.Logger != nil {
			h.prefs.Logger.Errorw("reload account preferences", "error", err)
		}
		return nil, rest.NewProblem(http.StatusInternalServerError, "internal_error")
	}
	return rest.Respond(updated), nil
}

func identityError(err error, conflictCode string) error {
	var fields identity.Fields
	switch {
	case errors.As(err, &fields):
		return rest.Invalid(rest.FieldErrors(fields))
	case errors.Is(err, identity.ErrMissing):
		return rest.NewProblem(http.StatusNotFound, "not_found")
	case errors.Is(err, identity.ErrConflict):
		if conflictCode == "" {
			conflictCode = "conflict"
		}
		return rest.NewProblem(http.StatusConflict, conflictCode)
	case errors.Is(err, identity.ErrDenied):
		return rest.NewProblem(http.StatusUnauthorized, "invalid_credentials")
	default:
		return rest.NewProblem(http.StatusInternalServerError, "internal_error")
	}
}
