package httpapi

import (
	"context"
	"errors"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	"net"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/soumajitgh/mobius/apps/server/internal/httpkit/middleware"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/identity"
)

// RecoveryRoutes mounts the two-step JSON password recovery endpoints onto the
// auth rate-limited router group. Both endpoints require HTTPS or localhost.
func RecoveryRoutes(authLimited httpkit.Group, s *identity.Service) {
	if s == nil {
		return
	}
	h := recoveryHandlers{service: s}
	httpkit.Register(authLimited, httpkit.Operation{
		ID: "verifyRecoveryToken", Method: http.MethodPost, Path: "/api/v1/auth/recovery/verify", Tag: "Auth",
		Summary: "Verify server recovery token",
		Description: "Verifies MOBIUS_SERVER_SECRET_TOKEN over HTTPS or localhost and issues a single-use recovery " +
			"token valid for five minutes.",
		Returns: "Recovery token issued.",
		Errors:  []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden},
		Before:  requireSecureOrLocal,
	}, h.verify)
	httpkit.Register(authLimited, httpkit.Operation{
		ID: "resetPassword", Method: http.MethodPost, Path: "/api/v1/auth/recovery/reset", Tag: "Auth",
		Summary: "Reset password with recovery token",
		Description: "Consumes a verified recovery token over HTTPS or localhost, updates the account password, and " +
			"revokes all existing sessions.",
		Status:  http.StatusNoContent,
		Returns: "Password updated and all sessions revoked.",
		Errors:  []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden},
		Before:  requireSecureOrLocal,
	}, h.reset)
}

type recoveryHandlers struct {
	service *identity.Service
}

func isSecureOrLocalRequest(r *http.Request) bool {
	if middleware.Secure(r) {
		return true
	}
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		peer = r.RemoteAddr
	}
	host := r.Host
	if hostname, _, err := net.SplitHostPort(host); err == nil {
		host = hostname
	}
	peerIP := net.ParseIP(peer)
	if peerIP == nil || !peerIP.IsLoopback() {
		return false
	}
	if host == "localhost" {
		return true
	}
	hostIP := net.ParseIP(host)
	return hostIP != nil && hostIP.IsLoopback()
}

// requireSecureOrLocal answers before the body, which holds a secret, is read.
func requireSecureOrLocal(ctx huma.Context, next func(huma.Context)) {
	r, w := humachi.Unwrap(ctx)
	if !isSecureOrLocalRequest(r) {
		httpkit.WriteProblem(w, http.StatusForbidden, "https_required")
		return
	}
	next(ctx)
}

func (h recoveryHandlers) verify(_ context.Context, in *httpkit.BodyInput[RecoveryVerifyInput]) (*httpkit.Response[RecoveryTicket], error) {
	input := in.Body
	if httpkit.Trimmed(&input.SecretToken) == "" {
		return nil, httpkit.Invalid(httpkit.FieldErrors{"secret_token": "required"})
	}
	ticket, err := h.service.BeginRecovery(input.SecretToken)
	if err != nil {
		return nil, identityError(err, "")
	}
	return httpkit.Respond(RecoveryTicket{
		RecoveryToken: ticket,
		ExpiresIn:     int(identity.RecoveryTTL.Seconds()),
	}), nil
}

func (h recoveryHandlers) reset(ctx context.Context, in *httpkit.BodyInput[RecoveryResetInput]) (*httpkit.NoContent, error) {
	input := in.Body
	if httpkit.Trimmed(&input.RecoveryToken) == "" {
		return nil, httpkit.Invalid(httpkit.FieldErrors{"recovery_token": "required"})
	}
	err := h.service.ResetPassword(ctx, input.RecoveryToken, input.Password, input.PasswordConfirmation)
	if err != nil {
		var fields identity.Fields
		switch {
		case errors.As(err, &fields):
			return nil, httpkit.Invalid(httpkit.FieldErrors(fields))
		case errors.Is(err, identity.ErrDenied):
			return nil, httpkit.FailureInvalidCredentials.Problem()
		default:
			return nil, httpkit.FailureInternalError.Problem()
		}
	}
	return nil, nil
}

func (h authHandlers) registerPassword(writes httpkit.Group) {
	httpkit.Register(writes, httpkit.Operation{
		ID: "changePassword", Method: http.MethodPut, Path: "/api/v1/auth/password", Tag: "Auth",
		Summary:     "Change password",
		Description: "Changes the signed-in account's password and revokes all sessions, including the current session.",
		Status:      http.StatusNoContent, Returns: "Password changed. Sign in again.",
		Errors: []int{http.StatusBadRequest},
	}, h.changePassword)
}

func (h authHandlers) changePassword(ctx context.Context, in *httpkit.BodyInput[ChangePasswordInput]) (*httpkit.NoContent, error) {
	owner := middleware.PrincipalFrom(ctx).User.ID
	if err := h.service.Update(ctx, owner, identity.UpdateAccountInput{Password: &in.Body.Password}); err != nil {
		return nil, identityError(err, "conflict")
	}
	return nil, nil
}
