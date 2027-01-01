package restapi

import (
	"context"
	"errors"
	"net"
	"net/http"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/soumajitgh/mobius/apps/server/internal/identity"
	"github.com/soumajitgh/mobius/apps/server/internal/restapi/middleware"
)

// RecoveryRoutes mounts the two-step JSON password recovery endpoints onto the
// auth rate-limited router group. Both endpoints require HTTPS or localhost.
func RecoveryRoutes(authLimited Group, s *identity.Service) {
	if s == nil {
		return
	}
	h := recoveryHandlers{service: s}
	register(authLimited, operation{
		ID: "verifyRecoveryToken", Method: http.MethodPost, Path: "/api/v1/auth/recovery/verify", Tag: "Auth",
		Summary: "Verify server recovery token",
		Description: "Verifies MOBIUS_SERVER_SECRET_TOKEN over HTTPS or localhost and issues a single-use recovery " +
			"token valid for five minutes.",
		Returns: "Recovery token issued.",
		Errors:  []int{http.StatusBadRequest, http.StatusUnauthorized, http.StatusForbidden},
		Before:  requireSecureOrLocal,
	}, h.verify)
	register(authLimited, operation{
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
		WriteProblem(w, http.StatusForbidden, "https_required")
		return
	}
	next(ctx)
}

func (h recoveryHandlers) verify(_ context.Context, in *bodyInput[RecoveryVerifyInput]) (*response[RecoveryTicket], error) {
	input := in.Body
	if trimmed(&input.SecretToken) == "" {
		return nil, invalid(fieldErrors{"secret_token": "required"})
	}
	ticket, err := h.service.BeginRecovery(input.SecretToken)
	if err != nil {
		return nil, identityError(err, "")
	}
	return respond(RecoveryTicket{
		RecoveryToken: ticket,
		ExpiresIn:     int(identity.RecoveryTTL.Seconds()),
	}), nil
}

func (h recoveryHandlers) reset(ctx context.Context, in *bodyInput[RecoveryResetInput]) (*noContent, error) {
	input := in.Body
	if trimmed(&input.RecoveryToken) == "" {
		return nil, invalid(fieldErrors{"recovery_token": "required"})
	}
	err := h.service.ResetPassword(ctx, input.RecoveryToken, input.Password, input.PasswordConfirmation)
	if err != nil {
		var fields identity.Fields
		switch {
		case errors.As(err, &fields):
			return nil, invalid(fieldErrors(fields))
		case errors.Is(err, identity.ErrDenied):
			return nil, problem(http.StatusUnauthorized, "invalid_credentials")
		default:
			return nil, problem(http.StatusInternalServerError, "internal_error")
		}
	}
	return nil, nil
}

func (h authHandlers) registerPassword(writes Group) {
	register(writes, operation{
		ID: "changePassword", Method: http.MethodPut, Path: "/api/v1/auth/password", Tag: "Auth",
		Summary:     "Change password",
		Description: "Changes the signed-in account's password and revokes all sessions, including the current session.",
		Status:      http.StatusNoContent, Returns: "Password changed. Sign in again.",
		Errors: []int{http.StatusBadRequest},
	}, h.changePassword)
}

func (h authHandlers) changePassword(ctx context.Context, in *bodyInput[ChangePasswordInput]) (*noContent, error) {
	owner := middleware.PrincipalFrom(ctx).User.ID
	if err := h.service.Update(ctx, owner, identity.UpdateAccountInput{Password: &in.Body.Password}); err != nil {
		return nil, identityError(err, "conflict")
	}
	return nil, nil
}
