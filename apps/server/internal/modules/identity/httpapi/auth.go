package httpapi

import (
	"context"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	"net/http"
	"strings"

	"github.com/soumajitgh/mobius/apps/server/internal/httpkit/middleware"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/identity"
)

type authHandlers struct {
	service  *identity.Service
	onLogout func(identity.Principal)
}

func AuthPublicRoutes(authLimited, refreshLimited httpkit.Group, s *identity.Service) {
	h := authHandlers{service: s}
	httpkit.Register(authLimited, httpkit.Operation{
		ID: "login", Method: http.MethodPost, Path: "/api/v1/auth/login", Tag: "Auth",
		Summary: "Sign in",
		Description: "Exchanges the account's credentials for an access token and a rotating refresh token. When the " +
			"`X-Client-Platform: web` header is sent, the session is recorded as a web browser device and " +
			"requires an admin account.",
		Returns: "Token pair for the signed-in session.",
		Errors:  []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusConflict},
	}, h.login)
	httpkit.Register(refreshLimited, httpkit.Operation{
		ID: "refreshTokens", Method: http.MethodPost, Path: "/api/v1/auth/refresh", Tag: "Auth",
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
func DevAutolink(authLimited httpkit.Group, s *identity.Service) {
	if s == nil {
		return
	}
	h := authHandlers{service: s}
	httpkit.Register(authLimited, httpkit.Operation{
		ID: "devAutolink", Method: http.MethodPost, Path: "/api/v1/auth/dev-autolink",
		Hidden: true,
	}, h.devAutolink)
}

func AuthRoutes(writes httpkit.Group, s *identity.Service, onLogout func(identity.Principal)) {
	h := authHandlers{service: s, onLogout: onLogout}
	httpkit.Register(writes, httpkit.Operation{
		ID: "logout", Method: http.MethodPost, Path: "/api/v1/auth/logout", Tag: "Auth",
		Summary:     "Sign out",
		Description: "Revokes the session of the access token, including its refresh token.",
		Status:      http.StatusNoContent,
		Returns:     "Session revoked.",
	}, h.logout)
	h.registerPassword(writes)
}

func tokenView(pair identity.Pair) TokenPair {
	return TokenPair{
		AccessToken:  pair.Access,
		RefreshToken: pair.Refresh,
		ExpiresIn:    int(identity.AccessTokenTTL.Seconds()),
	}
}

type loginRequest struct {
	ClientPlatform string `header:"X-Client-Platform" maxLength:"64" doc:"Optional client platform identifier (e.g. web, mobile-ios, mobile-android)."`
	Body           LoginInput
}

func (h authHandlers) login(ctx context.Context, in *loginRequest) (*httpkit.Response[TokenPair], error) {
	r := httpkit.HTTPRequest(ctx)
	input := in.Body
	webClient := strings.EqualFold(strings.TrimSpace(in.ClientPlatform), identity.DeviceKindWeb)
	pair, err := h.service.Login(ctx, identity.LoginInput{Email: input.Email, Password: input.Password}, r.UserAgent(), middleware.IP(r), webClient)
	if err != nil {
		return nil, identityError(err, "")
	}
	return httpkit.Respond(tokenView(pair)), nil
}

func (h authHandlers) devAutolink(ctx context.Context, _ *httpkit.NoInput) (*httpkit.Response[TokenPair], error) {
	r := httpkit.HTTPRequest(ctx)
	pair, err := h.service.DevAutolink(ctx, r.UserAgent(), middleware.IP(r))
	if err != nil {
		return nil, identityError(err, "")
	}
	return httpkit.Respond(tokenView(pair)), nil
}

func (h authHandlers) refresh(ctx context.Context, in *httpkit.BodyInput[RefreshInput]) (*httpkit.Response[TokenPair], error) {
	input := in.Body
	if strings.TrimSpace(input.RefreshToken) == "" {
		return nil, httpkit.Invalid(httpkit.FieldErrors{"refresh_token": "required"})
	}
	pair, err := h.service.Refresh(ctx, input.RefreshToken)
	if err != nil {
		return nil, identityError(err, "")
	}
	return httpkit.Respond(tokenView(pair)), nil
}

func (h authHandlers) logout(ctx context.Context, _ *httpkit.NoInput) (*httpkit.NoContent, error) {
	p := middleware.PrincipalFrom(ctx)
	if err := h.service.Logout(ctx, p); err != nil {
		return nil, identityError(err, "")
	}
	if h.onLogout != nil {
		h.onLogout(p)
	}
	return nil, nil
}
