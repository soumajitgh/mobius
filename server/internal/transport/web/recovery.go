package web

import (
	"errors"
	"net"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/soumajitgh/mobius/server/internal/modules/identity"
	"github.com/soumajitgh/mobius/server/internal/transport/middleware"
	authview "github.com/soumajitgh/mobius/server/internal/transport/web/templates/auth"
)

const recoveryPath = "/web/forgot-password"

func recoveryRoutes(r chi.Router, s *identity.Service, limit func(http.Handler) http.Handler) {
	handler := func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		secure := middleware.Secure(r)
		peer, _, _ := net.SplitHostPort(r.RemoteAddr)
		host := r.Host
		if hostname, _, err := net.SplitHostPort(host); err == nil {
			host = hostname
		}
		local := net.ParseIP(peer).IsLoopback() && (host == "localhost" || net.ParseIP(host).IsLoopback())
		if !secure && !local {
			w.WriteHeader(http.StatusForbidden)
			_ = authview.RecoveryUnavailable().Render(r.Context(), w)
			return
		}
		cookie := &http.Cookie{Name: "mobius_reset", Path: recoveryPath, HttpOnly: true, Secure: secure, SameSite: http.SameSiteStrictMode, MaxAge: -1}
		var ticket string
		if c, err := r.Cookie(cookie.Name); err == nil {
			ticket = c.Value
		}
		if r.Method == http.MethodGet {
			_ = authview.RecoveryForm(s.CanResetPassword(ticket), "").Render(r.Context(), w)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 16384)
		if r.ParseForm() != nil {
			Error(w, r, 400)
			return
		}
		v := r.PostForm
		if v.Has("secret_token") {
			grant, err := s.BeginRecovery(v.Get("secret_token"))
			if err != nil {
				w.WriteHeader(http.StatusUnauthorized)
				_ = authview.RecoveryForm(false, "Token not accepted. Check the value on your server.").Render(r.Context(), w)
				return
			}
			cookie.Value = grant
			cookie.MaxAge = int(identity.RecoveryTTL.Seconds())
			http.SetCookie(w, cookie)
			redirectAdmin(w, r, recoveryPath)
			return
		}
		err := s.ResetPassword(r.Context(), ticket, v.Get("password"), v.Get("password_confirmation"))
		var fields identity.Fields
		switch {
		case err == nil:
			http.SetCookie(w, cookie)
			cookies(w, r, identity.Pair{})
			redirectAdmin(w, r, "/web/signin")
		case errors.As(err, &fields):
			message := "Enter 8 to 128 characters."
			if fields["password_confirmation"] != "" {
				message = "Passwords must match."
			}
			w.WriteHeader(http.StatusBadRequest)
			_ = authview.RecoveryForm(true, message).Render(r.Context(), w)
		case errors.Is(err, identity.ErrDenied):
			http.SetCookie(w, cookie)
			w.WriteHeader(http.StatusUnauthorized)
			_ = authview.RecoveryForm(false, "Verify your server token again to continue.").Render(r.Context(), w)
		default:
			Error(w, r, 503)
		}
	}
	r.Get("/forgot-password", handler)
	r.With(limit).Post("/forgot-password", handler)
}
