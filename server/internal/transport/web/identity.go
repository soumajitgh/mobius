package web

import (
	"errors"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/soumajitgh/mobius/server/internal/modules/identity"
	"github.com/soumajitgh/mobius/server/internal/transport/middleware"
	authview "github.com/soumajitgh/mobius/server/internal/transport/web/templates/auth"
)

func cookies(w http.ResponseWriter, r *http.Request, p identity.Pair) {
	for name, value := range map[string]string{"mobius_access": p.Access, "mobius_refresh": p.Refresh} {
		age := 30 * 86400
		if name == "mobius_access" {
			age = 900
		}
		if value == "" {
			age = -1
		}
		http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/web", HttpOnly: true, Secure: middleware.Secure(r), SameSite: http.SameSiteStrictMode, MaxAge: age})
	}
}

const (
	onboardingPath    = "/web/onboarding"
	onboardingGitPath = onboardingPath + "/git"
	onboardingLLMPath = onboardingPath + "/llm"
	// signInReturnPath is public: the browser withholds the strict session
	// cookies from a page that another site redirects to.
	signInReturnPath = "/web/signin/return/"
)

func browser(w http.ResponseWriter, r *http.Request, s *identity.Service) (identity.Principal, error) {
	if c, e := r.Cookie("mobius_access"); e == nil {
		if p, e := s.Authenticate(r.Context(), c.Value); e == nil {
			return p, nil
		} else if !errors.Is(e, identity.ErrDenied) {
			return identity.Principal{}, e
		}
	}
	if c, e := r.Cookie("mobius_refresh"); e == nil {
		pair, e := s.Refresh(r.Context(), c.Value)
		if e == nil {
			cookies(w, r, pair)
			return s.Authenticate(r.Context(), pair.Access)
		}
		if !errors.Is(e, identity.ErrDenied) {
			return identity.Principal{}, e
		}
	}
	if _, e := r.Cookie("mobius_access"); e == nil {
		cookies(w, r, identity.Pair{})
	} else if _, e = r.Cookie("mobius_refresh"); e == nil {
		cookies(w, r, identity.Pair{})
	}
	return identity.Principal{}, identity.ErrDenied
}
func forms(r chi.Router, s *identity.Service, limit func(http.Handler) http.Handler, onLogout func(identity.Principal)) {
	redirect := func(w http.ResponseWriter, r *http.Request, path string) { redirectAdmin(w, r, "/web/"+path) }
	r.Use(middleware.CSRF, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			path := r.URL.Path
			asset, publicAssetPath := strings.CutPrefix(path, "/web/assets/")
			if _, ok := assets[asset]; publicAssetPath && ok {
				next.ServeHTTP(w, r)
				return
			}
			if strings.HasPrefix(path, signInReturnPath) {
				next.ServeHTTP(w, r)
				return
			}
			ok, e := s.Initialized(r.Context())
			if e != nil {
				Error(w, r, 503)
				return
			}
			if !ok {
				if path != onboardingPath {
					redirectAdmin(w, r, onboardingPath)
					return
				}
				next.ServeHTTP(w, r)
				return
			}
			completed, e := s.OnboardingCompleted(r.Context())
			if e != nil {
				Error(w, r, 503)
				return
			}
			if completed && path == onboardingPath {
				Error(w, r, 404)
				return
			}
			p, e := browser(w, r, s)
			if e != nil && !errors.Is(e, identity.ErrDenied) {
				Error(w, r, 503)
				return
			}
			if path == "/web/logout" {
				if e == nil {
					r = middleware.With(r, p)
				}
				next.ServeHTTP(w, r)
				return
			}
			if p.User.Role != "admin" {
				if path == "/web/signin" || path == "/web/forgot-password" {
					next.ServeHTTP(w, r)
				} else {
					redirect(w, r, "signin")
				}
				return
			}
			if path == "/web/signin" || path == "/web/forgot-password" {
				redirect(w, r, "")
				return
			}
			// The account exists, but the owner has not finished or skipped the
			// remaining steps.
			if step := strings.HasPrefix(path, onboardingPath+"/"); completed && step {
				redirect(w, r, "")
				return
			} else if !completed && !step {
				redirectAdmin(w, r, onboardingGitPath)
				return
			}
			if !strings.HasPrefix(path, "/web/partials/") && !strings.HasSuffix(path, "/series") {
				s.RecordActivity(r.Context(), p.Session, middleware.IP(r), r.Method+" "+path)
			}
			next.ServeHTTP(w, middleware.With(r, p))
		})
	})
	recoveryRoutes(r, s, limit)
	for _, page := range []string{"onboarding", "signin"} {
		handler := func(w http.ResponseWriter, r *http.Request) {
			fields := identity.Fields{}
			values := map[string]string{}
			msg := ""
			on := page == "onboarding"
			if r.Method == "POST" {
				r.Body = http.MaxBytesReader(w, r.Body, 16384)
				if r.ParseForm() != nil {
					Error(w, r, 400)
					return
				}
				v := r.PostForm
				values["name"] = strings.TrimSpace(v.Get("name"))
				values["email"] = strings.TrimSpace(v.Get("email"))
				var e error
				if on {
					_, e = s.Bootstrap(r.Context(), identity.BootstrapInput{
						Name:         v.Get("name"),
						Email:        v.Get("email"),
						Password:     v.Get("password"),
						Confirmation: v.Get("password_confirmation"),
					})
					if e == nil {
						// Continue to the next step without asking for the password again.
						pair, err := s.Login(r.Context(), identity.LoginInput{Email: v.Get("email"), Password: v.Get("password")}, r.UserAgent(), middleware.IP(r), true)
						if err != nil {
							redirect(w, r, "signin")
							return
						}
						cookies(w, r, pair)
						redirectAdmin(w, r, onboardingGitPath)
						return
					}
				} else {
					var pair identity.Pair
					pair, e = s.Login(r.Context(), identity.LoginInput{Email: v.Get("email"), Password: v.Get("password")}, r.UserAgent(), middleware.IP(r), true)
					if e == nil {
						cookies(w, r, pair)
						redirect(w, r, "")
						return
					}
				}
				status := 401
				msg = "Credentials were not accepted."
				if errors.As(e, &fields) {
					msg = "Check the highlighted fields."
					status = 400
				} else if errors.Is(e, identity.ErrConflict) {
					status = 409
					msg = "Setup has already completed."
				} else if !errors.Is(e, identity.ErrDenied) {
					Error(w, r, 503)
					return
				}
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				w.WriteHeader(status)
			}
			_ = authview.IdentityForm(on, msg, values, fields).Render(r.Context(), w)
		}
		r.Get("/"+page, handler)
		r.With(limit).Post("/"+page, handler)
	}
	r.Post("/logout", func(w http.ResponseWriter, r *http.Request) {
		if p, ok := middleware.Optional(r); ok {
			if e := s.Logout(r.Context(), p); e != nil {
				Error(w, r, 503)
				return
			}
			onLogout(p)
		}
		cookies(w, r, identity.Pair{})
		redirect(w, r, "signin")
	})
}
