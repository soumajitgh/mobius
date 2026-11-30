package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	openapi_types "github.com/oapi-codegen/runtime/types"
	"github.com/soumajitgh/mobius/server/internal/httpserver/middleware"
	"github.com/soumajitgh/mobius/server/internal/identity"
)

// Keep incoming email as a string so the identity service can normalize it before validation.
type bootstrapRequest struct {
	Email        string `json:"email"`
	Password     string `json:"password"`
	Confirmation string `json:"password_confirmation"`
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

type createAccountRequest struct {
	Name     string `json:"name"`
	Email    string `json:"email"`
	Password string `json:"password"`
	Role     string `json:"role"`
}

type updateAccountRequest struct {
	Name     *string `json:"name"`
	Email    *string `json:"email"`
	Role     *string `json:"role"`
	Active   *bool   `json:"is_active"`
	Password *string `json:"password"`
}

func decode[T any](w http.ResponseWriter, r *http.Request) (T, error) {
	var v *T
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384))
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
	return Account{Id: u.ID, Name: u.Name, Email: openapi_types.Email(u.Email), Role: AccountRole(u.Role), IsActive: u.IsActive}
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
	admins := protected.With(middleware.Role("admin"))
	admins.Post("/api/v1/users", endpoint(201, func(w http.ResponseWriter, r *http.Request) (any, error) {
		i, e := decode[createAccountRequest](w, r)
		if e != nil {
			return nil, e
		}
		return nil, s.Create(r.Context(), identity.CreateAccountInput{
			AccountInput: identity.AccountInput{Name: i.Name, Email: i.Email, Password: i.Password},
			Role:         i.Role,
		})
	}))
	admins.Get("/api/v1/users", endpoint(200, func(w http.ResponseWriter, r *http.Request) (any, error) {
		q := r.URL.Query()
		n, o := 100, 0
		var e error
		if q.Has("limit") {
			n, e = strconv.Atoi(q.Get("limit"))
		}
		if e != nil || n < 1 || n > 100 {
			return nil, identity.Fields{"limit": "range"}
		}
		if q.Has("offset") {
			o, e = strconv.Atoi(q.Get("offset"))
		}
		if e != nil || o < 0 {
			return nil, identity.Fields{"offset": "range"}
		}
		users, e := s.List(r.Context(), n, o)
		out := make([]Account, 0, len(users))
		for _, u := range users {
			out = append(out, view(u))
		}
		return out, e
	}))
	for _, method := range []string{"GET", "PATCH", "DELETE"} {
		code := 204
		if method == "GET" {
			code = 200
		}
		admins.Method(method, "/api/v1/users/{id}", endpoint(code, func(w http.ResponseWriter, r *http.Request) (any, error) {
			id, e := uuid.Parse(chi.URLParam(r, "id"))
			if e != nil {
				return nil, identity.Fields{"id": "uuid"}
			}
			if method == "GET" {
				u, e := s.Get(r.Context(), id)
				return view(u), e
			}
			var change identity.UpdateAccountInput
			if method == "PATCH" {
				input, e := decode[updateAccountRequest](w, r)
				if e != nil {
					return nil, e
				}
				change = identity.UpdateAccountInput(input)
			}
			return nil, s.Update(r.Context(), id, change, method == "DELETE")
		}))
	}
}
