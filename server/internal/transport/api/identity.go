package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/go-chi/chi/v5"
	openapi_types "github.com/oapi-codegen/runtime/types"
	"github.com/soumajitgh/mobius/server/internal/modules/identity"
	"github.com/soumajitgh/mobius/server/internal/transport/middleware"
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

func decode[T any](w http.ResponseWriter, r *http.Request) (T, error) {
	return decodeLimit[T](w, r, 16384)
}

func decodeLimit[T any](w http.ResponseWriter, r *http.Request, maxBytes int64) (T, error) {
	var v *T
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBytes))
	d.DisallowUnknownFields()
	e := d.Decode(&v)
	if e != nil || v == nil || d.Decode(new(any)) != io.EOF {
		var zero T
		return zero, identity.Fields{"body": "invalid"}
	}
	return *v, nil
}
func failure(w http.ResponseWriter, e error) {
	var f identity.Fields
	switch {
	case errors.As(e, &f):
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(400)
		json.NewEncoder(w).Encode(map[string]any{"type": "about:blank", "title": "Invalid input", "status": 400, "code": "invalid_input", "fields": f})
	case errors.Is(e, identity.ErrMissing):
		WriteProblem(w, 404, e.Error())
	case errors.Is(e, identity.ErrConflict):
		WriteProblem(w, 409, e.Error())
	case errors.Is(e, identity.ErrDenied):
		WriteProblem(w, 401, e.Error())
	default:
		WriteProblem(w, 500, "internal_error")
	}
}

type action func(http.ResponseWriter, *http.Request) (any, error)

func endpoint(code int, f action) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, e := f(w, r)
		if e != nil {
			failure(w, e)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		if body != nil {
			json.NewEncoder(w).Encode(body)
		}
	}
}

func view(u identity.Account) Account {
	out := Account{Id: u.ID, Name: u.Name, Email: openapi_types.Email(u.Email), Role: AccountRole(u.Role), IsActive: u.IsActive}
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
	return TokenPair{AccessToken: pair.Access, RefreshToken: pair.Refresh}
}

func Identity(r chi.Router, s *identity.Service, limit func(http.Handler) http.Handler) {
	r.Get("/api/v1/onboarding/status", endpoint(200, func(w http.ResponseWriter, r *http.Request) (any, error) {
		ok, e := s.Initialized(r.Context())
		return map[string]bool{"initialized": ok}, e
	}))
	r.With(limit).Post("/api/v1/onboarding", endpoint(201, func(w http.ResponseWriter, r *http.Request) (any, error) {
		i, e := decode[bootstrapRequest](w, r)
		if e != nil {
			return nil, e
		}
		return nil, s.Bootstrap(r.Context(), identity.BootstrapInput(i))
	}))
	r = r.With(middleware.Initialized(s))
	r.With(limit).Post("/api/v1/auth/signin", endpoint(200, func(w http.ResponseWriter, r *http.Request) (any, error) {
		i, e := decode[loginRequest](w, r)
		if e != nil {
			return nil, e
		}
		pair, e := s.Login(r.Context(), identity.LoginInput(i), r.UserAgent(), middleware.IP(r), false)
		return tokenView(pair), e
	}))
	r.With(limit).Post("/api/v1/auth/pair", endpoint(200, func(w http.ResponseWriter, r *http.Request) (any, error) {
		i, e := decode[struct {
			Code string `json:"code"`
		}](w, r)
		if e != nil {
			return nil, e
		}
		pair, e := s.RedeemPairingCode(r.Context(), i.Code, r.UserAgent(), middleware.IP(r))
		return tokenView(pair), e
	}))
	r.With(limit).Post("/api/v1/auth/refresh", endpoint(200, func(w http.ResponseWriter, r *http.Request) (any, error) {
		i, e := decode[struct {
			Token string `json:"refresh_token"`
		}](w, r)
		if e != nil {
			return nil, e
		}
		if i.Token == "" {
			return nil, identity.Fields{"refresh_token": "required"}
		}
		pair, e := s.Refresh(r.Context(), i.Token)
		return tokenView(pair), e
	}))
	protected := r.With(middleware.Bearer(s))
	protected.Get("/api/v1/auth/me", endpoint(200, func(w http.ResponseWriter, r *http.Request) (any, error) {
		return view(middleware.Principal(r).User), nil
	}))
	protected.Post("/api/v1/auth/logout", endpoint(204, func(w http.ResponseWriter, r *http.Request) (any, error) {
		return nil, s.Logout(r.Context(), middleware.Principal(r))
	}))
	protected.Patch("/api/v1/auth/me", endpoint(204, func(w http.ResponseWriter, r *http.Request) (any, error) {
		i, err := decode[struct {
			Name           *string `json:"name"`
			Email          *string `json:"email"`
			Password       *string `json:"password"`
			GitAuthorName  *string `json:"git_author_name"`
			GitAuthorEmail *string `json:"git_author_email"`
		}](w, r)
		if err != nil {
			return nil, err
		}
		return nil, s.Update(r.Context(), middleware.Principal(r).User.ID, identity.UpdateAccountInput{
			Name:           i.Name,
			Email:          i.Email,
			Password:       i.Password,
			GitAuthorName:  i.GitAuthorName,
			GitAuthorEmail: i.GitAuthorEmail,
		})
	}))
}

// DevAutolink mounts the development-only auto-pairing endpoint. Callers must
// only register this when APP_ENV=development and MOBIUS_DEV_AUTOLINK=true.
func DevAutolink(r chi.Router, s *identity.Service, limit func(http.Handler) http.Handler) {
	r.With(middleware.Initialized(s), limit).Post("/api/v1/auth/dev-autolink", endpoint(200, func(w http.ResponseWriter, r *http.Request) (any, error) {
		pair, err := s.DevAutolink(r.Context(), r.UserAgent(), middleware.IP(r))
		return tokenView(pair), err
	}))
}
