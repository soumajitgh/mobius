package web

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/httpserver/middleware"
	"github.com/soumajitgh/mobius/server/internal/identity"
	"github.com/soumajitgh/mobius/server/internal/llm"
	"github.com/soumajitgh/mobius/server/internal/llm/providers/chatgpt"
	"github.com/soumajitgh/mobius/server/internal/nanoid"
	"github.com/soumajitgh/mobius/server/internal/web/templates/pages"
)

var errOAuthBusy = errors.New("ChatGPT sign-in already pending")

type oauthAttempt struct {
	id         string
	connection string
	owner      uuid.UUID
	session    uuid.UUID
	cancel     context.CancelFunc
	url        string
	revision   int
	created    int
	finished   time.Time
	err        error
}

type oauthAttempts struct {
	ctx context.Context
	mu  sync.Mutex
	all map[string]*oauthAttempt
}

func newOAuthAttempts(ctx context.Context) *oauthAttempts {
	return &oauthAttempts{ctx: ctx, all: make(map[string]*oauthAttempt)}
}

func (a *oauthAttempts) start(p identity.Principal, connection string, run func(context.Context, llm.BrowserOpener) (int, error)) (string, error) {
	a.mu.Lock()
	now := time.Now()
	for id, attempt := range a.all {
		if !attempt.finished.IsZero() && now.Sub(attempt.finished) > 2*time.Minute {
			delete(a.all, id)
			continue
		}
		if attempt.session == p.Session && attempt.finished.IsZero() {
			a.mu.Unlock()
			return id, nil
		}
	}
	if len(a.all) >= 64 || a.ctx.Err() != nil {
		a.mu.Unlock()
		return "", errOAuthBusy
	}
	ctx, cancel := context.WithTimeout(a.ctx, 5*time.Minute)
	attempt := &oauthAttempt{id: nanoid.New(), connection: connection, owner: p.User.ID, session: p.Session, cancel: cancel}
	a.all[attempt.id] = attempt
	a.mu.Unlock()

	go func() {
		defer cancel()
		created, err := run(ctx, func(ctx context.Context, address string) error {
			url, err := url.Parse(address)
			if err != nil || url.Scheme != "https" || url.Host != "auth.openai.com" || url.User != nil ||
				url.Path != "/api/accounts/authorize" || url.Fragment != "" {
				return llm.ErrProviderUnavailable
			}
			a.mu.Lock()
			defer a.mu.Unlock()
			if err := ctx.Err(); err != nil {
				return err
			}
			attempt.url = address
			attempt.revision++
			return nil
		})
		a.mu.Lock()
		attempt.url = ""
		attempt.created = created
		attempt.err = err
		attempt.finished = time.Now()
		attempt.revision++
		a.mu.Unlock()
	}()
	return attempt.id, nil
}

func (a *oauthAttempts) read(p identity.Principal, id string, cancel bool) (oauthAttempt, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	attempt, ok := a.all[id]
	if !ok || attempt.owner != p.User.ID || attempt.session != p.Session {
		return oauthAttempt{}, false
	}
	if cancel || (!attempt.finished.IsZero() && time.Since(attempt.finished) > 2*time.Minute) {
		delete(a.all, id)
		attempt.cancel()
		if !cancel {
			return oauthAttempt{}, false
		}
	}
	return *attempt, true
}

func (a *oauthAttempts) cancelSession(p identity.Principal) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for id, attempt := range a.all {
		if attempt.owner == p.User.ID && attempt.session == p.Session {
			delete(a.all, id)
			attempt.cancel()
		}
	}
}

func localOAuth(r *http.Request) bool {
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || !net.ParseIP(peer).IsLoopback() {
		return false
	}
	for name := range r.Header {
		name = strings.ToLower(name)
		if name == "forwarded" || strings.HasPrefix(name, "x-forwarded-") {
			return false
		}
	}
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		host = strings.Trim(r.Host, "[]")
	}
	return strings.EqualFold(host, "localhost") || net.ParseIP(host).IsLoopback()
}

func (a llmAdmin) beginOAuth(w http.ResponseWriter, r *http.Request, connection, name string) error {
	p := middleware.Principal(r)
	id, err := a.oauth.start(p, connection, func(ctx context.Context, open llm.BrowserOpener) (int, error) {
		result, err := a.llm.ConnectChatGPTWithOptions(ctx, p.User.ID, llm.ChatGPTConnectInput{
			ID: connection, Name: name, Open: open,
			BeforeSave: func(ctx context.Context) error {
				return a.identity.CheckSession(ctx, p)
			},
		})
		return result.CreatedProfiles, err
	})
	if err == nil {
		redirectAdmin(w, r, providersPath+"/oauth/"+id)
	}
	return err
}

func (a llmAdmin) reconnect(w http.ResponseWriter, r *http.Request) {
	if !localOAuth(r) {
		Error(w, r, http.StatusForbidden)
		return
	}
	id := chi.URLParam(r, "id")
	connection, err := a.findConnection(r.Context(), middleware.Principal(r).User.ID, id)
	if err != nil {
		renderLookupError(w, r, err)
		return
	}
	if connection.Provider != llm.ProviderChatGPT {
		Error(w, r, http.StatusNotFound)
		return
	}
	if err := a.beginOAuth(w, r, id, ""); err != nil {
		a.renderProviders(w, r, http.StatusConflict, oauthMessage(err))
	}
}

func (a llmAdmin) signOutChatGPT(w http.ResponseWriter, r *http.Request) {
	err := a.llm.SignOutChatGPT(r.Context(), middleware.Principal(r).User.ID, chi.URLParam(r, "id"))
	switch {
	case err == nil:
		redirectAdmin(w, r, settingsSection("providers"))
	case errors.Is(err, llm.ErrChatGPTRevokeFailed):
		a.renderProviders(w, r, http.StatusBadGateway, "Signed out locally. You can remove Mobius access in ChatGPT settings.")
	default:
		renderLookupError(w, r, err)
	}
}

func (a llmAdmin) oauthStatus(w http.ResponseWriter, r *http.Request) {
	attempt, ok := a.oauth.read(middleware.Principal(r), chi.URLParam(r, "attempt"), false)
	if !ok || !localOAuth(r) {
		Error(w, r, http.StatusNotFound)
		return
	}
	w.Header().Set("Referrer-Policy", "no-referrer")
	if !attempt.finished.IsZero() && attempt.err == nil {
		redirectAdmin(w, r, savedProviderPath(attempt.connection, attempt.created))
		return
	}
	if isHTMX(r) && r.URL.Query().Get("revision") == strconv.Itoa(attempt.revision) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Add("Vary", "HX-Request")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	view := pages.OAuthStatus{
		Path: providersPath + "/oauth/" + attempt.id, Revision: strconv.Itoa(attempt.revision),
		URL: attempt.url, Error: oauthMessage(attempt.err),
	}
	a.renderSettings(w, r, http.StatusOK, pages.SettingsView{ProviderEditor: pages.OAuthEditor(view)}, pages.OAuthProgress(view))
}

func (a llmAdmin) cancelOAuth(w http.ResponseWriter, r *http.Request) {
	attempt, ok := a.oauth.read(middleware.Principal(r), chi.URLParam(r, "attempt"), true)
	if !ok {
		Error(w, r, http.StatusNotFound)
		return
	}
	if !attempt.finished.IsZero() && attempt.err == nil {
		redirectAdmin(w, r, savedProviderPath(attempt.connection, attempt.created))
		return
	}
	redirectAdmin(w, r, settingsSection("providers"))
}

func oauthMessage(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, errOAuthBusy):
		return "ChatGPT sign-in is busy. Try again shortly."
	case errors.Is(err, context.DeadlineExceeded):
		return "Sign-in expired. Start again."
	case errors.Is(err, context.Canceled), errors.Is(err, chatgpt.ErrDenied):
		return "ChatGPT sign-in was cancelled."
	case errors.Is(err, llm.ErrChatGPTPlanPermission):
		return "ChatGPT plan access was declined."
	case errors.Is(err, identity.ErrDenied):
		return "Your Mobius session ended. Sign in and try again."
	case errors.Is(err, llm.ErrConnectionConflict):
		return "This connection changed or belongs to another ChatGPT account."
	default:
		return "ChatGPT sign-in could not finish. Try again."
	}
}
