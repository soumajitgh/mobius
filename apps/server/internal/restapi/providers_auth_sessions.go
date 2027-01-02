package restapi

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/identity"
	"github.com/soumajitgh/mobius/apps/server/internal/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/llm/providers/chatgpt"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/nanoid"
	"github.com/soumajitgh/mobius/apps/server/internal/restapi/middleware"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/sandbox"
)

// signInReturnPath is the dashboard page that closes a finished sign-in tab.
const signInReturnPath = "/web/signin/return"

var errAPIAuthSessionBusy = errors.New("too many auth sessions pending")

type llmAuthSessionRecord struct {
	id            string
	provider      llmCatalogEntry
	connectionID  string
	owner         uuid.UUID
	session       uuid.UUID
	cancel        context.CancelFunc
	status        LLMAuthSessionStatus
	authorizeURL  string
	wantsCode     bool
	codeSubmitted bool
	errorCode     string
	errorMessage  string
	revision      int
	expiresAt     time.Time
	finishedAt    time.Time
	codes         chan string
}

// LLMAuthSessionStore manages in-flight asynchronous subscription sign-in
// sessions for API callers.
type LLMAuthSessionStore struct {
	ctx context.Context
	mu  sync.Mutex
	all map[string]*llmAuthSessionRecord
}

func NewLLMAuthSessionStore(ctx context.Context) *LLMAuthSessionStore {
	return &LLMAuthSessionStore{
		ctx: ctx,
		all: make(map[string]*llmAuthSessionRecord),
	}
}

func (s *LLMAuthSessionStore) CancelSession(p identity.Principal) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, rec := range s.all {
		if rec.owner == p.User.ID && rec.session == p.Session {
			delete(s.all, id)
			rec.cancel()
		}
	}
}

func (s *LLMAuthSessionStore) start(
	p identity.Principal,
	provider llmCatalogEntry,
	connectionID string,
	run func(context.Context, *llmAuthSessionRecord) error,
) (LLMAuthSession, error) {
	s.mu.Lock()
	now := time.Now().UTC()
	for id, rec := range s.all {
		if !rec.finishedAt.IsZero() && now.Sub(rec.finishedAt) > 2*time.Minute {
			delete(s.all, id)
			continue
		}
		if rec.session == p.Session && rec.provider.ID == provider.ID && rec.finishedAt.IsZero() {
			view := rec.view()
			s.mu.Unlock()
			return view, nil
		}
	}
	if len(s.all) >= 64 || s.ctx.Err() != nil {
		s.mu.Unlock()
		return LLMAuthSession{}, errAPIAuthSessionBusy
	}

	const ttl = 5 * time.Minute
	ctx, cancel := context.WithTimeout(s.ctx, ttl)
	rec := &llmAuthSessionRecord{
		id:           nanoid.New(),
		provider:     provider,
		connectionID: connectionID,
		owner:        p.User.ID,
		session:      p.Session,
		cancel:       cancel,
		status:       LLMAuthSessionStatusPending,
		expiresAt:    now.Add(ttl),
		codes:        make(chan string, 1),
	}
	s.all[rec.id] = rec
	initial := rec.view()
	s.mu.Unlock()

	go func() {
		defer cancel()
		err := run(ctx, rec)
		s.mu.Lock()
		rec.authorizeURL = ""
		rec.finishedAt = time.Now().UTC()
		rec.revision++
		switch {
		case err == nil:
			rec.status = LLMAuthSessionStatusSucceeded
		case errors.Is(err, context.Canceled) || errors.Is(err, chatgpt.ErrDenied):
			if rec.status != LLMAuthSessionStatusCancelled {
				rec.status = LLMAuthSessionStatusCancelled
			}
			rec.errorCode, rec.errorMessage = classifyLLMAuthError(provider, err)
		default:
			rec.status = LLMAuthSessionStatusFailed
			rec.errorCode, rec.errorMessage = classifyLLMAuthError(provider, err)
		}
		s.mu.Unlock()
	}()

	return initial, nil
}

func (s *LLMAuthSessionStore) publishURL(ctx context.Context, rec *llmAuthSessionRecord, address string, wantsCode bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	rec.authorizeURL = address
	rec.wantsCode = wantsCode
	if wantsCode {
		rec.status = LLMAuthSessionStatusAwaitingCode
	}
	rec.revision++
	return nil
}

func (s *LLMAuthSessionStore) read(p identity.Principal, providerID, id string) (LLMAuthSession, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.all[id]
	if !ok || rec.owner != p.User.ID || rec.session != p.Session || rec.provider.ID != providerID {
		return LLMAuthSession{}, false
	}
	if !rec.finishedAt.IsZero() && time.Since(rec.finishedAt) > 2*time.Minute {
		delete(s.all, id)
		return LLMAuthSession{}, false
	}
	return rec.view(), true
}

func (s *LLMAuthSessionStore) submitCode(p identity.Principal, providerID, id, code string) (LLMAuthSession, bool, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.all[id]
	if !ok || rec.owner != p.User.ID || rec.session != p.Session || rec.provider.ID != providerID {
		return LLMAuthSession{}, false, false
	}
	if !rec.wantsCode || rec.codeSubmitted || !rec.finishedAt.IsZero() {
		return rec.view(), true, false
	}
	rec.codeSubmitted = true
	rec.status = LLMAuthSessionStatusCompleting
	rec.revision++
	rec.codes <- code
	return rec.view(), true, true
}

func (s *LLMAuthSessionStore) cancelAttempt(p identity.Principal, providerID, id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.all[id]
	if !ok || rec.owner != p.User.ID || rec.session != p.Session || rec.provider.ID != providerID {
		return false
	}
	if rec.finishedAt.IsZero() {
		rec.status = LLMAuthSessionStatusCancelled
	}
	delete(s.all, id)
	rec.cancel()
	return true
}

func (rec *llmAuthSessionRecord) view() LLMAuthSession {
	out := LLMAuthSession{
		Id:            rec.id,
		Provider:      rec.provider.ID,
		ConnectionId:  rec.connectionID,
		Status:        rec.status,
		WantsCode:     rec.wantsCode,
		CodeSubmitted: rec.codeSubmitted,
		Revision:      rec.revision,
		ExpiresAt:     rec.expiresAt,
	}
	if rec.authorizeURL != "" {
		u := rec.authorizeURL
		out.AuthorizeUrl = &u
	}
	if rec.errorCode != "" {
		c := rec.errorCode
		out.ErrorCode = &c
	}
	if rec.errorMessage != "" {
		m := rec.errorMessage
		out.ErrorMessage = &m
	}
	return out
}

func (h *providerHandlers) registerAuth(reads, writes, slowWrites Group) {
	register(slowWrites, operation{
		ID: "signOutProviderConnection", Method: http.MethodPost, Path: providerConnectionPath + "/signout", Tag: "Providers",
		Summary: "Sign out of an LLM subscription connection",
		Description: "Revokes credentials for a subscription-backed LLM connection while keeping its registration for " +
			"later reconnection.",
		Status:  http.StatusNoContent,
		Returns: "Signed out of subscription connection.",
		Errors:  []int{http.StatusNotFound, http.StatusBadGateway},
	}, h.signOut)
	if h.AuthSessions != nil {
		register(writes, operation{
			ID: "startProviderAuthSession", Method: http.MethodPost, Path: providerPath + "/auth-sessions", Tag: "Providers",
			Summary: "Start an LLM subscription sign-in session",
			Description: "Starts an asynchronous OAuth or CLI-backed subscription sign-in flow for the provider (or " +
				"reconnects an existing connection when connection_id is supplied). Poll the returned auth " +
				"session until authorize_url is ready or status reaches a terminal state.",
			Status:  http.StatusCreated,
			Returns: "Subscription auth session started.",
			Errors:  []int{http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound, http.StatusConflict},
		}, h.startAuthSession)
		register(reads, operation{
			ID: "getProviderAuthSession", Method: http.MethodGet, Path: providerPath + "/auth-sessions/{sessionId}", Tag: "Providers",
			Summary:     "Poll an LLM subscription sign-in session",
			Description: "Returns the current state of an in-flight or recently completed subscription auth session.",
			Returns:     "Current auth session state.",
			Errors:      []int{http.StatusNotFound},
		}, h.getAuthSession)
		register(writes, operation{
			ID: "submitProviderAuthCode", Method: http.MethodPost, Path: providerPath + "/auth-sessions/{sessionId}/code", Tag: "Providers",
			Summary:     "Submit a one-time authorization code",
			Description: "Submits the authorization code pasted by the user for a CLI-backed subscription sign-in session.",
			Returns:     "Updated auth session state.",
			Errors:      []int{http.StatusBadRequest, http.StatusNotFound, http.StatusConflict},
		}, h.submitAuthCode)
		register(writes, operation{
			ID: "cancelProviderAuthSession", Method: http.MethodDelete, Path: providerPath + "/auth-sessions/{sessionId}", Tag: "Providers",
			Summary:     "Cancel an LLM subscription sign-in session",
			Description: "Cancels an in-flight subscription sign-in session.",
			Status:      http.StatusNoContent,
			Returns:     "Auth session cancelled.",
			Errors:      []int{http.StatusNotFound},
		}, h.cancelAuthSession)
	}
}

type startLLMAuthSessionRequest struct {
	ProviderPath
	Body *StartLLMAuthSessionInput
}

func (h *providerHandlers) startAuthSession(ctx context.Context, in *startLLMAuthSessionRequest) (*created[LLMAuthSession], error) {
	provider := in.Provider
	entry, ok := findLLMCatalogEntry(provider)
	if !ok || entry.Method != "subscription" {
		return nil, problem(http.StatusNotFound, "not_found")
	}
	if entry.LocalOnly && !isDirectLoopback(httpRequest(ctx)) {
		return nil, problem(http.StatusForbidden, "local_server_only")
	}
	var input StartLLMAuthSessionInput
	if in.Body != nil {
		input = *in.Body
	}
	name := trimmed(input.Name)
	if name != "" && (!llm.ValidName(name) || utf8.RuneCountInString(name) > 100) {
		return nil, invalid(fieldErrors{"name": "invalid"})
	}

	p := middleware.PrincipalFrom(ctx)
	connectionID := trimmed(input.ConnectionId)
	if connectionID != "" {
		if !llm.ValidID(connectionID) {
			return nil, invalid(fieldErrors{"connection_id": "invalid"})
		}
		if _, err := h.findOwnedConnection(ctx, p.User.ID, provider, connectionID); err != nil {
			return nil, failLLMConnection(err)
		}
	} else {
		connectionID = nanoid.New()
		if name == "" {
			name = entry.Name
		}
	}

	// Browsers always send the dashboard's origin with this request, so ChatGPT's
	// tab can end on the dashboard. Other clients get a plain message instead.
	var returnURL string
	if origin := httpRequest(ctx).Header.Get("Origin"); origin != "" {
		returnURL = origin + signInReturnPath
	}

	var checkSession func(context.Context) error
	if h.Identity != nil {
		checkSession = func(ctx context.Context) error { return h.Identity.CheckSession(ctx, p) }
	}

	sessionView, err := h.AuthSessions.start(p, entry, connectionID, func(ctx context.Context, rec *llmAuthSessionRecord) error {
		if entry.ID != llm.ProviderChatGPT {
			_, err := h.LLM.ConnectCLI(ctx, p.User.ID, llm.CLIConnectInput{
				ID:         connectionID,
				Name:       name,
				Provider:   entry.ID,
				BeforeSave: checkSession,
				Prompt: func(ctx context.Context, address string) (string, error) {
					if err := h.AuthSessions.publishURL(ctx, rec, address, true); err != nil {
						return "", err
					}
					select {
					case code := <-rec.codes:
						return code, nil
					case <-ctx.Done():
						return "", ctx.Err()
					}
				},
			})
			if err != nil && !errors.Is(err, context.Canceled) && h.Logger != nil {
				h.Logger.Warnw("connect subscription via API", "provider", entry.ID, "error", err)
			}
			return err
		}
		_, err := h.LLM.ConnectChatGPTWithOptions(ctx, p.User.ID, llm.ChatGPTConnectInput{
			ID:         connectionID,
			Name:       name,
			BeforeSave: checkSession,
			ReturnURL:  returnURL,
			Open: func(ctx context.Context, address string) error {
				if !validOpenAIAuthorizeURL(address) {
					return llm.ErrProviderUnavailable
				}
				return h.AuthSessions.publishURL(ctx, rec, address, false)
			},
		})
		return err
	})
	if err != nil {
		if errors.Is(err, errAPIAuthSessionBusy) {
			return nil, problem(http.StatusConflict, "auth_session_busy")
		}
		return nil, problem(http.StatusInternalServerError, "internal_error")
	}
	return newResource(providersPath+"/"+provider+"/auth-sessions/"+sessionView.Id, sessionView), nil
}

func (h *providerHandlers) getAuthSession(ctx context.Context, in *LLMAuthSessionPath) (*response[LLMAuthSession], error) {
	provider := in.Provider
	sessionID := in.SessionID
	entry, ok := findLLMCatalogEntry(provider)
	if !ok || (entry.LocalOnly && !isDirectLoopback(httpRequest(ctx))) {
		return nil, problem(http.StatusNotFound, "not_found")
	}
	view, found := h.AuthSessions.read(middleware.PrincipalFrom(ctx), provider, sessionID)
	if !found {
		return nil, problem(http.StatusNotFound, "not_found")
	}
	return respond(view), nil
}

type submitLLMAuthCodeRequest struct {
	LLMAuthSessionPath
	Body SubmitLLMAuthCodeInput
}

func (h *providerHandlers) submitAuthCode(ctx context.Context, in *submitLLMAuthCodeRequest) (*response[LLMAuthSession], error) {
	provider := in.Provider
	sessionID := in.SessionID
	input := in.Body
	code := strings.TrimSpace(input.Code)
	if code == "" {
		return nil, invalid(fieldErrors{"code": "required"})
	}
	view, found, accepted := h.AuthSessions.submitCode(middleware.PrincipalFrom(ctx), provider, sessionID, code)
	if !found {
		return nil, problem(http.StatusNotFound, "not_found")
	}
	if !accepted {
		return nil, problem(http.StatusConflict, "auth_code_not_expected")
	}
	return respond(view), nil
}

func (h *providerHandlers) cancelAuthSession(ctx context.Context, in *LLMAuthSessionPath) (*noContent, error) {
	provider := in.Provider
	sessionID := in.SessionID
	if !h.AuthSessions.cancelAttempt(middleware.PrincipalFrom(ctx), provider, sessionID) {
		return nil, problem(http.StatusNotFound, "not_found")
	}
	return nil, nil
}

func isDirectLoopback(r *http.Request) bool {
	peer, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || !net.ParseIP(peer).IsLoopback() {
		return false
	}
	for name := range r.Header {
		lower := strings.ToLower(name)
		if lower == "forwarded" || strings.HasPrefix(lower, "x-forwarded-") {
			return false
		}
	}
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		host = strings.Trim(r.Host, "[]")
	}
	return strings.EqualFold(host, "localhost") || net.ParseIP(host).IsLoopback()
}

func validOpenAIAuthorizeURL(address string) bool {
	u, err := url.Parse(address)
	return err == nil && u.Scheme == "https" && u.Host == "auth.openai.com" && u.User == nil &&
		u.Path == "/api/accounts/authorize" && u.Fragment == ""
}

func classifyLLMAuthError(provider llmCatalogEntry, err error) (code, message string) {
	name := provider.SignInLabel
	if name == "" {
		name = provider.Name
	}
	switch {
	case err == nil:
		return "", ""
	case errors.Is(err, errAPIAuthSessionBusy):
		return "auth_session_busy", name + " sign-in is busy. Try again shortly."
	case errors.Is(err, context.DeadlineExceeded):
		return "auth_session_expired", "Sign-in expired. Start again."
	case errors.Is(err, context.Canceled), errors.Is(err, chatgpt.ErrDenied):
		return "auth_session_cancelled", name + " sign-in was cancelled."
	case errors.Is(err, llm.ErrChatGPTPlanPermission):
		return "chatgpt_plan_declined", "ChatGPT plan access was declined."
	case errors.Is(err, identity.ErrDenied):
		return "session_ended", "Your Mobius session ended. Sign in and try again."
	case errors.Is(err, llm.ErrConnectionConflict):
		return "provider_connection_conflict", "This connection changed or belongs to another " + name + " account."
	case errors.Is(err, sandbox.ErrNoBaseImage):
		return "sandbox_image_missing", "The sandbox image " + sandbox.BaseImageTag + " is missing. Build or pull it, then start again."
	case errors.Is(err, llm.ErrCLISignInFailed):
		return "cli_signin_failed", name + " did not accept the sign-in. The code may be incomplete or expired. Start again to get a new one."
	default:
		return "provider_signin_failed", name + " sign-in could not finish. Try again."
	}
}
