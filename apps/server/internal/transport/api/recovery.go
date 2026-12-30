package api

import (
	"errors"
	"net"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/identity"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/middleware"
)

// RecoveryRoutes mounts the two-step JSON password recovery endpoints onto the
// auth rate-limited router group. Both endpoints require HTTPS or localhost.
func RecoveryRoutes(authLimited chi.Router, s *identity.Service) {
	if s == nil {
		return
	}
	h := recoveryHandlers{service: s}
	authLimited.Post("/api/v1/auth/recovery/verify", h.verify)
	authLimited.Post("/api/v1/auth/recovery/reset", h.reset)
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

func (h recoveryHandlers) verify(w http.ResponseWriter, r *http.Request) {
	if !isSecureOrLocalRequest(r) {
		WriteProblem(w, http.StatusForbidden, "https_required")
		return
	}
	input, ok := decodeJSON[RecoveryVerifyInput](w, r)
	if !ok {
		return
	}
	if trimmed(&input.SecretToken) == "" {
		writeFieldErrors(w, fieldErrors{"secret_token": "required"})
		return
	}
	ticket, err := h.service.BeginRecovery(input.SecretToken)
	if err != nil {
		writeIdentityError(w, err, "")
		return
	}
	writeJSON(w, RecoveryTicket{
		RecoveryToken: ticket,
		ExpiresIn:     int(identity.RecoveryTTL.Seconds()),
	})
}

func (h recoveryHandlers) reset(w http.ResponseWriter, r *http.Request) {
	if !isSecureOrLocalRequest(r) {
		WriteProblem(w, http.StatusForbidden, "https_required")
		return
	}
	input, ok := decodeJSON[RecoveryResetInput](w, r)
	if !ok {
		return
	}
	if trimmed(&input.RecoveryToken) == "" {
		writeFieldErrors(w, fieldErrors{"recovery_token": "required"})
		return
	}
	err := h.service.ResetPassword(r.Context(), input.RecoveryToken, input.Password, input.PasswordConfirmation)
	if err != nil {
		var fields identity.Fields
		switch {
		case errors.As(err, &fields):
			writeFieldErrors(w, fieldErrors(fields))
		case errors.Is(err, identity.ErrDenied):
			WriteProblem(w, http.StatusUnauthorized, "invalid_credentials")
		default:
			WriteProblem(w, http.StatusInternalServerError, "internal_error")
		}
		return
	}
	writeNoContent(w)
}
