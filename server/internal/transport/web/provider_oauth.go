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
	"github.com/soumajitgh/mobius/server/internal/integrations/llm"
	"github.com/soumajitgh/mobius/server/internal/integrations/llm/providers/chatgpt"
	"github.com/soumajitgh/mobius/server/internal/modules/identity"
	"github.com/soumajitgh/mobius/server/internal/platform/nanoid"
	"github.com/soumajitgh/mobius/server/internal/runtime/sandbox"
	"github.com/soumajitgh/mobius/server/internal/transport/middleware"
	settingsview "github.com/soumajitgh/mobius/server/internal/transport/web/templates/settings"
)

var errOAuthBusy = errors.New("too many provider sign-ins are pending")

// oauthAttempt is one provider sign-in. A provider that hands the browser a
// code reads it from codes; codeWanted and codeSent track that exchange.
type oauthAttempt struct {
	id         string
	path       string // the status page
	provider   settingsview.ProviderOption
	connection string
	owner      uuid.UUID
	session    uuid.UUID
	cancel     context.CancelFunc
	url        string
	revision   int
	opened     bool
	finished   time.Time
	err        error
	codes      chan string
	codeWanted bool
	codeSent   bool
}

type oauthAttempts struct {
	ctx context.Context
	mu  sync.Mutex
	all map[string]*oauthAttempt
}

func newOAuthAttempts(ctx context.Context) *oauthAttempts {
	return &oauthAttempts{ctx: ctx, all: make(map[string]*oauthAttempt)}
}

// show publishes the provider's sign-in page to the attempt's status page.
func (a *oauthAttempts) show(ctx context.Context, attempt *oauthAttempt, address string, wantCode bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	// A second page in one sign-in has to be opened as well.
	if attempt.url != "" {
		attempt.opened = false
	}
	attempt.url = address
	attempt.codeWanted = wantCode
	attempt.revision++
	return nil
}

// open moves the status page to the step after opening the provider's page.
func (a *oauthAttempts) open(p identity.Principal, id string) (oauthAttempt, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	attempt, ok := a.all[id]
	if !ok || attempt.owner != p.User.ID || attempt.session != p.Session {
		return oauthAttempt{}, false
	}
	// Opening the page again must not redraw a half-filled code form.
	if attempt.finished.IsZero() && !attempt.opened {
		attempt.opened = true
		attempt.revision++
	}
	return *attempt, true
}

// statusPath returns the status page of an attempt, whoever asks.
func (a *oauthAttempts) statusPath(id string) (string, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	attempt, ok := a.all[id]
	if !ok {
		return "", false
	}
	return attempt.path, true
}

// submitCode hands the attempt its one-time code. Only the first code counts.
func (a *oauthAttempts) submitCode(p identity.Principal, id, code string) (found bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	attempt, ok := a.all[id]
	if !ok || attempt.owner != p.User.ID || attempt.session != p.Session {
		return false
	}
	if attempt.codeWanted && !attempt.codeSent && attempt.finished.IsZero() {
		attempt.codeSent = true
		attempt.revision++
		attempt.codes <- code
	}
	return true
}

func (a *oauthAttempts) start(p identity.Principal, provider settingsview.ProviderOption, connection, base string, run func(context.Context, *oauthAttempt) error) (string, error) {
	a.mu.Lock()
	now := time.Now()
	for id, attempt := range a.all {
		if !attempt.finished.IsZero() && now.Sub(attempt.finished) > 2*time.Minute {
			delete(a.all, id)
			continue
		}
		if attempt.session == p.Session && attempt.provider.ID == provider.ID && attempt.finished.IsZero() {
			a.mu.Unlock()
			return id, nil
		}
	}
	if len(a.all) >= 64 || a.ctx.Err() != nil {
		a.mu.Unlock()
		return "", errOAuthBusy
	}
	ctx, cancel := context.WithTimeout(a.ctx, 5*time.Minute)
	id := nanoid.New()
	attempt := &oauthAttempt{id: id, path: base + "/oauth/" + id, provider: provider, codes: make(chan string, 1), connection: connection, owner: p.User.ID, session: p.Session, cancel: cancel}
	a.all[attempt.id] = attempt
	a.mu.Unlock()

	go func() {
		defer cancel()
		err := run(ctx, attempt)
		a.mu.Lock()
		attempt.url = ""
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

func validChatGPTPage(address string) bool {
	url, err := url.Parse(address)
	return err == nil && url.Scheme == "https" && url.Host == "auth.openai.com" && url.User == nil &&
		url.Path == "/api/accounts/authorize" && url.Fragment == ""
}

// beginSignIn starts a sign-in and redirects to its status page under base.
func (a llmAdmin) beginSignIn(w http.ResponseWriter, r *http.Request, provider settingsview.ProviderOption, connection, name, base string) error {
	p := middleware.Principal(r)
	origin := "http://" + r.Host
	if middleware.Secure(r) {
		origin = "https://" + r.Host
	}
	checkSession := func(ctx context.Context) error { return a.identity.CheckSession(ctx, p) }
	id, err := a.oauth.start(p, provider, connection, base, func(ctx context.Context, attempt *oauthAttempt) error {
		if provider.ID != llm.ProviderChatGPT {
			_, err := a.llm.ConnectCLI(ctx, p.User.ID, llm.CLIConnectInput{
				ID: connection, Name: name, Provider: provider.ID, BeforeSave: checkSession,
				Prompt: func(ctx context.Context, address string) (string, error) {
					if err := a.oauth.show(ctx, attempt, address, true); err != nil {
						return "", err
					}
					select {
					case code := <-attempt.codes:
						return code, nil
					case <-ctx.Done():
						return "", ctx.Err()
					}
				},
			})
			if err != nil && !errors.Is(err, context.Canceled) {
				a.logger.Warnw("connect subscription", "provider", provider.ID, "error", err)
			}
			return err
		}
		_, err := a.llm.ConnectChatGPTWithOptions(ctx, p.User.ID, llm.ChatGPTConnectInput{
			ID: connection, Name: name, BeforeSave: checkSession, ReturnURL: origin + signInReturnPath + attempt.id,
			Open: func(ctx context.Context, address string) error {
				if !validChatGPTPage(address) {
					return llm.ErrProviderUnavailable
				}
				return a.oauth.show(ctx, attempt, address, false)
			},
		})
		return err
	})
	if err == nil {
		redirectAdmin(w, r, base+"/oauth/"+id)
	}
	return err
}

func (a llmAdmin) reconnect(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	connection, err := a.findConnection(r.Context(), middleware.Principal(r).User.ID, id)
	if err != nil {
		renderLookupError(w, r, err)
		return
	}
	option, ok := providerOption(connection.Provider)
	if !ok || option.SignIn == "" {
		Error(w, r, http.StatusNotFound)
		return
	}
	if option.LocalOnly && !localOAuth(r) {
		Error(w, r, http.StatusForbidden)
		return
	}
	if err := a.beginSignIn(w, r, option, id, "", providersPath); err != nil {
		a.renderProviders(w, r, http.StatusConflict, oauthMessage(option, err))
	}
}

func (a llmAdmin) signOutProvider(w http.ResponseWriter, r *http.Request) {
	owner, id := middleware.Principal(r).User.ID, chi.URLParam(r, "id")
	connection, err := a.findConnection(r.Context(), owner, id)
	if err != nil {
		renderLookupError(w, r, err)
		return
	}
	if connection.AuthType == llm.AuthCLI {
		if err := a.llm.SignOutCLI(r.Context(), owner, id); err != nil {
			option, _ := providerOption(connection.Provider)
			a.logger.Errorw("sign out of subscription", "provider", connection.Provider, "error", err)
			a.renderProviders(w, r, http.StatusBadGateway, option.SignIn+" sign-out could not finish. Check that Docker is running, then try again.")
			return
		}
		redirectAdmin(w, r, llmPagePath)
		return
	}
	err = a.llm.SignOutChatGPT(r.Context(), owner, id)
	switch {
	case err == nil:
		redirectAdmin(w, r, llmPagePath)
	case errors.Is(err, llm.ErrChatGPTRevokeFailed):
		a.renderProviders(w, r, http.StatusBadGateway, "Signed out locally. You can remove Mobius access in ChatGPT settings.")
	default:
		renderLookupError(w, r, err)
	}
}

// openSignIn sends the new tab to the provider's sign-in page, waiting for it
// if the provider is still preparing it.
func (a llmAdmin) openSignIn(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "attempt")
	attempt, ok := a.oauth.read(middleware.Principal(r), id, false)
	if !ok || attempt.provider.LocalOnly && !localOAuth(r) {
		Error(w, r, http.StatusNotFound)
		return
	}
	attempt, ok = a.oauth.open(middleware.Principal(r), id)
	switch {
	case !ok:
		Error(w, r, http.StatusNotFound)
	case !attempt.finished.IsZero():
		redirectAdmin(w, r, oauthPath(r, id))
	case attempt.url != "":
		redirectAdmin(w, r, attempt.url)
	case isHTMX(r):
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNoContent)
	default:
		a.render(w, r, http.StatusOK, settingsview.SignInWaiting(attempt.provider.SignIn, oauthPath(r, id)+"/open"))
	}
}

// returnFromSignIn is where a provider that can redirect ends its tab.
func (a llmAdmin) returnFromSignIn(w http.ResponseWriter, r *http.Request) {
	path, ok := a.oauth.statusPath(chi.URLParam(r, "attempt"))
	if !ok {
		Error(w, r, http.StatusNotFound)
		return
	}
	a.render(w, r, http.StatusOK, settingsview.SignInReturn(path))
}

// submitSignInCode passes the pasted one-time code to the waiting sign-in.
func (a llmAdmin) submitSignInCode(w http.ResponseWriter, r *http.Request) {
	if !parseForm(w, r) {
		return
	}
	id := chi.URLParam(r, "attempt")
	if !a.oauth.submitCode(middleware.Principal(r), id, strings.TrimSpace(r.PostForm.Get("code"))) {
		Error(w, r, http.StatusNotFound)
		return
	}
	redirectAdmin(w, r, oauthPath(r, id))
}

// oauthPath is the status page of a sign-in, inside setup or Settings like r.
func oauthPath(r *http.Request, id string) string {
	if duringOnboarding(r) {
		return onboardingLLMPath + "/oauth/" + id
	}
	return providersPath + "/oauth/" + id
}

// duringOnboarding reports whether r belongs to first-time setup, which cannot
// reach Settings yet.
func duringOnboarding(r *http.Request) bool {
	return strings.HasPrefix(r.URL.Path, onboardingPath+"/")
}

// oauthFinished is where a completed sign-in returns.
func oauthFinished(r *http.Request, attempt oauthAttempt) string {
	if duringOnboarding(r) {
		return onboardingLLMPath
	}
	return savedPath("connection", attempt.connection)
}

func (a llmAdmin) oauthStatus(w http.ResponseWriter, r *http.Request) {
	attempt, ok := a.oauth.read(middleware.Principal(r), chi.URLParam(r, "attempt"), false)
	if !ok || attempt.provider.LocalOnly && !localOAuth(r) {
		Error(w, r, http.StatusNotFound)
		return
	}
	if !attempt.finished.IsZero() && attempt.err == nil {
		redirectAdmin(w, r, oauthFinished(r, attempt))
		return
	}
	if isHTMX(r) && r.URL.Query().Get("revision") == strconv.Itoa(attempt.revision) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Add("Vary", "HX-Request")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	view := settingsview.OAuthStatus{
		Path: oauthPath(r, attempt.id), Revision: strconv.Itoa(attempt.revision),
		Provider: attempt.provider.SignIn, URL: attempt.url, Opened: attempt.opened, WantsCode: attempt.codeWanted, CodeSent: attempt.codeSent,
		Error: oauthMessage(attempt.provider, attempt.err), Back: llmPagePath + "#providers",
	}
	if duringOnboarding(r) {
		view.Back = onboardingLLMPath
		w.Header().Add("Vary", "HX-Request")
		if isHTMX(r) {
			a.render(w, r, http.StatusOK, settingsview.OAuthProgress(view))
			return
		}
		a.render(w, r, http.StatusOK, settingsview.LLMOnboardingOAuth(attempt.provider, view))
		return
	}
	a.renderLLM(w, r, http.StatusOK, settingsview.LLMView{ProviderEditor: settingsview.OAuthEditor(view)}, settingsview.OAuthProgress(view))
}

func (a llmAdmin) cancelOAuth(w http.ResponseWriter, r *http.Request) {
	attempt, ok := a.oauth.read(middleware.Principal(r), chi.URLParam(r, "attempt"), true)
	if !ok {
		Error(w, r, http.StatusNotFound)
		return
	}
	if !attempt.finished.IsZero() && attempt.err == nil {
		redirectAdmin(w, r, oauthFinished(r, attempt))
		return
	}
	if duringOnboarding(r) {
		redirectAdmin(w, r, onboardingLLMPath)
		return
	}
	redirectAdmin(w, r, llmPagePath)
}

func oauthMessage(provider settingsview.ProviderOption, err error) string {
	name := provider.SignIn
	switch {
	case err == nil:
		return ""
	case errors.Is(err, errOAuthBusy):
		return name + " sign-in is busy. Try again shortly."
	case errors.Is(err, context.DeadlineExceeded):
		return "Sign-in expired. Start again."
	case errors.Is(err, context.Canceled), errors.Is(err, chatgpt.ErrDenied):
		return name + " sign-in was cancelled."
	case errors.Is(err, llm.ErrChatGPTPlanPermission):
		return "ChatGPT plan access was declined."
	case errors.Is(err, identity.ErrDenied):
		return "Your Mobius session ended. Sign in and try again."
	case errors.Is(err, llm.ErrConnectionConflict):
		return "This connection changed or belongs to another " + name + " account."
	case errors.Is(err, sandbox.ErrNoBaseImage):
		return "The sandbox image " + sandbox.BaseImageTag + " is missing. Build or pull it, then start again."
	case errors.Is(err, llm.ErrCLISignInFailed):
		return name + " did not accept the sign-in. The code may be incomplete or expired. Start again to get a new one."
	default:
		return name + " sign-in could not finish. Try again."
	}
}
