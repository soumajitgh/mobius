package llmapi

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/identity"
	"github.com/soumajitgh/mobius/apps/server/internal/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/llm/providers"
	"github.com/soumajitgh/mobius/apps/server/internal/llm/providers/chatgpt"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/nanoid"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/sandbox"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/middleware"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/rest"
	"go.uber.org/zap"
)

type llmCatalogEntry struct {
	ID          string
	Name        string
	Method      LLMProviderCatalogItemMethod
	SignInLabel string
	LocalOnly   bool
	KeyURL      string
}

var apiLLMProviderCatalog = []llmCatalogEntry{
	{ID: llm.ProviderChatGPT, Name: "ChatGPT subscription", Method: LLMProviderCatalogItemMethodSubscription, SignInLabel: "ChatGPT", LocalOnly: true},
	{ID: llm.ProviderClaude, Name: "Claude subscription", Method: LLMProviderCatalogItemMethodSubscription, SignInLabel: "Claude"},
	{ID: llm.ProviderAntigravity, Name: "Antigravity subscription", Method: LLMProviderCatalogItemMethodSubscription, SignInLabel: "Google"},
	{ID: providers.OpenAI, Name: "OpenAI API", Method: LLMProviderCatalogItemMethodApiKey, KeyURL: "https://platform.openai.com/api-keys"},
	{ID: providers.Anthropic, Name: "Anthropic API", Method: LLMProviderCatalogItemMethodApiKey, KeyURL: "https://console.anthropic.com/settings/keys"},
	{ID: providers.Gemini, Name: "Google Gemini API", Method: LLMProviderCatalogItemMethodApiKey, KeyURL: "https://aistudio.google.com/apikey"},
	{ID: providers.OpenRouter, Name: "OpenRouter API", Method: LLMProviderCatalogItemMethodApiKey, KeyURL: "https://openrouter.ai/keys"},
}

func findLLMCatalogEntry(id string) (llmCatalogEntry, bool) {
	for _, entry := range apiLLMProviderCatalog {
		if entry.ID == id {
			return entry, true
		}
	}
	return llmCatalogEntry{}, false
}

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

// ConnectionRoutes mounts LLM provider connection and subscription auth
// session endpoints under /api/v1/connections/llm.
func ConnectionRoutes(
	reads, writes, slowWrites rest.Group,
	llmService *llm.Service,
	identityService *identity.Service,
	authSessions *LLMAuthSessionStore,
	logger *zap.SugaredLogger,
) {
	if llmService == nil {
		return
	}
	h := llmConnectionHandlers{
		llm:          llmService,
		identity:     identityService,
		authSessions: authSessions,
		logger:       logger,
	}
	rest.Register(reads, rest.Operation{
		ID: "listLLMConnections", Method: http.MethodGet, Path: "/api/v1/connections/llm", Tag: "Connections",
		Summary: "List LLM providers and connections",
		Description: "Returns the supported LLM provider catalog (subscriptions and API key providers) and all " +
			"configured LLM connections.",
		Returns: "LLM provider catalog and connections.",
	}, h.list)
	rest.Register(slowWrites, rest.Operation{
		ID: "createLLMConnection", Method: http.MethodPost, Path: "/api/v1/connections/llm/{provider}", Tag: "Connections",
		Summary:     "Create an API-key LLM connection",
		Description: "Validates an API key with the LLM provider and creates a new connection.",
		Status:      http.StatusCreated,
		Returns:     "LLM connection created.",
		Errors:      []int{http.StatusBadRequest, http.StatusNotFound, http.StatusConflict, http.StatusUnprocessableEntity, http.StatusBadGateway},
	}, h.createAPIKey)
	rest.Register(slowWrites, rest.Operation{
		ID: "updateLLMConnection", Method: http.MethodPut, Path: "/api/v1/connections/llm/{provider}/{connectionId}", Tag: "Connections",
		Summary:     "Replace an API-key LLM connection",
		Description: "Validates a replacement API key and updates the connection's key and optional label.",
		Returns:     "LLM connection updated.",
		Errors:      []int{http.StatusBadRequest, http.StatusNotFound, http.StatusConflict, http.StatusUnprocessableEntity, http.StatusBadGateway},
	}, h.updateAPIKey)
	rest.Register(writes, rest.Operation{
		ID: "deleteLLMConnection", Method: http.MethodDelete, Path: "/api/v1/connections/llm/{provider}/{connectionId}", Tag: "Connections",
		Summary:     "Delete an LLM connection",
		Description: "Deletes a saved LLM connection owned by the signed-in account.",
		Status:      http.StatusNoContent,
		Returns:     "Connection deleted.",
		Errors:      []int{http.StatusNotFound, http.StatusConflict},
	}, h.deleteConnection)
	rest.Register(slowWrites, rest.Operation{
		ID: "signOutLLMConnection", Method: http.MethodPost, Path: "/api/v1/connections/llm/{provider}/{connectionId}/signout", Tag: "Connections",
		Summary: "Sign out of an LLM subscription connection",
		Description: "Revokes credentials for a subscription-backed LLM connection while keeping its registration for " +
			"later reconnection.",
		Status:  http.StatusNoContent,
		Returns: "Signed out of subscription connection.",
		Errors:  []int{http.StatusNotFound, http.StatusBadGateway},
	}, h.signOut)
	if authSessions != nil {
		rest.Register(writes, rest.Operation{
			ID: "startLLMAuthSession", Method: http.MethodPost, Path: "/api/v1/connections/llm/{provider}/auth-sessions", Tag: "Connections",
			Summary: "Start an LLM subscription sign-in session",
			Description: "Starts an asynchronous OAuth or CLI-backed subscription sign-in flow for the provider (or " +
				"reconnects an existing connection when connection_id is supplied). Poll the returned auth " +
				"session until authorize_url is ready or status reaches a terminal state.",
			Status:  http.StatusCreated,
			Returns: "Subscription auth session started.",
			Errors:  []int{http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound, http.StatusConflict},
		}, h.startAuthSession)
		rest.Register(reads, rest.Operation{
			ID: "getLLMAuthSession", Method: http.MethodGet, Path: "/api/v1/connections/llm/{provider}/auth-sessions/{sessionId}", Tag: "Connections",
			Summary:     "Poll an LLM subscription sign-in session",
			Description: "Returns the current state of an in-flight or recently completed subscription auth session.",
			Returns:     "Current auth session state.",
			Errors:      []int{http.StatusNotFound},
		}, h.getAuthSession)
		rest.Register(writes, rest.Operation{
			ID: "submitLLMAuthCode", Method: http.MethodPost, Path: "/api/v1/connections/llm/{provider}/auth-sessions/{sessionId}/code", Tag: "Connections",
			Summary:     "Submit a one-time authorization code",
			Description: "Submits the authorization code pasted by the user for a CLI-backed subscription sign-in session.",
			Returns:     "Updated auth session state.",
			Errors:      []int{http.StatusBadRequest, http.StatusNotFound, http.StatusConflict},
		}, h.submitAuthCode)
		rest.Register(writes, rest.Operation{
			ID: "cancelLLMAuthSession", Method: http.MethodDelete, Path: "/api/v1/connections/llm/{provider}/auth-sessions/{sessionId}", Tag: "Connections",
			Summary:     "Cancel an LLM subscription sign-in session",
			Description: "Cancels an in-flight subscription sign-in session.",
			Status:      http.StatusNoContent,
			Returns:     "Auth session cancelled.",
			Errors:      []int{http.StatusNotFound},
		}, h.cancelAuthSession)
	}
}

type llmConnectionHandlers struct {
	llm          *llm.Service
	identity     *identity.Service
	authSessions *LLMAuthSessionStore
	logger       *zap.SugaredLogger
}

func (h llmConnectionHandlers) list(ctx context.Context, _ *rest.NoInput) (*rest.Response[LLMConnectionList], error) {
	connections, err := h.llm.ListConnections(ctx, middleware.PrincipalFrom(ctx).User.ID)
	if err != nil {
		return nil, failAgentCredential(err)
	}
	return rest.Respond(BuildConnectionList(connections, IsDirectLoopback(rest.HTTPRequest(ctx)))), nil
}

type createLLMConnectionRequest struct {
	LLMProviderPath
	Body CreateLLMConnectionInput
}

func (h llmConnectionHandlers) createAPIKey(ctx context.Context, in *createLLMConnectionRequest) (*rest.Response[LLMConnection], error) {
	provider := in.Provider
	entry, ok := findLLMCatalogEntry(provider)
	if !ok || entry.Method != LLMProviderCatalogItemMethodApiKey {
		return nil, rest.NewProblem(http.StatusNotFound, "not_found")
	}
	input := in.Body
	fields := rest.FieldErrors{}
	name := rest.Trimmed(input.Name)
	if name != "" && !llm.ValidName(name) {
		fields["name"] = "invalid"
	}
	if strings.TrimSpace(input.ApiKey) == "" {
		fields["api_key"] = "required"
	}
	if len(fields) > 0 {
		return nil, rest.Invalid(fields)
	}
	if name == "" {
		name = entry.Name
	}
	saved, err := h.llm.SaveAPIKey(ctx, middleware.PrincipalFrom(ctx).User.ID, llm.APIKeyInput{
		ID:       nanoid.New(),
		Name:     name,
		Provider: entry.ID,
		Key:      strings.TrimSpace(input.ApiKey),
	})
	if err != nil {
		return nil, failAgentCredential(err)
	}
	return rest.Respond(buildLLMConnectionView(saved.ConnectionMetadata)), nil
}

type updateLLMConnectionRequest struct {
	LLMConnectionPath
	Body UpdateLLMConnectionInput
}

func (h llmConnectionHandlers) updateAPIKey(ctx context.Context, in *updateLLMConnectionRequest) (*rest.Response[LLMConnection], error) {
	provider := in.Provider
	connectionID := in.ConnectionID
	entry, ok := findLLMCatalogEntry(provider)
	if !ok || entry.Method != LLMProviderCatalogItemMethodApiKey || !llm.ValidID(connectionID) {
		return nil, rest.NewProblem(http.StatusNotFound, "not_found")
	}
	input := in.Body
	fields := rest.FieldErrors{}
	name := rest.Trimmed(input.Name)
	if name != "" && !llm.ValidName(name) {
		fields["name"] = "invalid"
	}
	if strings.TrimSpace(input.ApiKey) == "" {
		fields["api_key"] = "required"
	}
	if len(fields) > 0 {
		return nil, rest.Invalid(fields)
	}
	existing, err := h.findOwnedConnection(ctx, middleware.PrincipalFrom(ctx).User.ID, provider, connectionID)
	if err != nil {
		return nil, failAgentCredential(err)
	}
	if name == "" {
		name = existing.Name
	}
	saved, err := h.llm.SaveAPIKey(ctx, middleware.PrincipalFrom(ctx).User.ID, llm.APIKeyInput{
		ID:       connectionID,
		Name:     name,
		Provider: entry.ID,
		Key:      strings.TrimSpace(input.ApiKey),
	})
	if err != nil {
		return nil, failAgentCredential(err)
	}
	return rest.Respond(buildLLMConnectionView(saved.ConnectionMetadata)), nil
}

func (h llmConnectionHandlers) deleteConnection(ctx context.Context, in *LLMConnectionPath) (*rest.NoContent, error) {
	provider := in.Provider
	connectionID := in.ConnectionID
	if !llm.ValidID(connectionID) {
		return nil, rest.NewProblem(http.StatusNotFound, "not_found")
	}
	owner := middleware.PrincipalFrom(ctx).User.ID
	if _, err := h.findOwnedConnection(ctx, owner, provider, connectionID); err != nil {
		return nil, failAgentCredential(err)
	}
	if err := h.llm.DeleteConnection(ctx, owner, connectionID); err != nil {
		return nil, failAgentCredential(err)
	}
	return nil, nil
}

func (h llmConnectionHandlers) signOut(ctx context.Context, in *LLMConnectionPath) (*rest.NoContent, error) {
	provider := in.Provider
	connectionID := in.ConnectionID
	if !llm.ValidID(connectionID) {
		return nil, rest.NewProblem(http.StatusNotFound, "not_found")
	}
	owner := middleware.PrincipalFrom(ctx).User.ID
	conn, err := h.findOwnedConnection(ctx, owner, provider, connectionID)
	if err != nil {
		return nil, failAgentCredential(err)
	}
	switch conn.AuthType {
	case llm.AuthCLI:
		if err := h.llm.SignOutCLI(ctx, owner, connectionID); err != nil {
			if h.logger != nil {
				h.logger.Errorw("sign out of CLI subscription", "provider", provider, "error", err)
			}
			return nil, rest.NewProblem(http.StatusBadGateway, "provider_signout_failed")
		}
		return nil, nil
	case llm.AuthOAuth:
		err = h.llm.SignOutChatGPT(ctx, owner, connectionID)
		switch {
		case err == nil:
			return nil, nil
		case errors.Is(err, llm.ErrChatGPTRevokeFailed):
			return nil, rest.NewProblem(http.StatusBadGateway, "provider_revoke_failed")
		default:
			return nil, failAgentCredential(err)
		}
	default:
		return nil, rest.NewProblem(http.StatusNotFound, "not_found")
	}
}

type startLLMAuthSessionRequest struct {
	LLMProviderPath
	Body *StartLLMAuthSessionInput
}

func (h llmConnectionHandlers) startAuthSession(ctx context.Context, in *startLLMAuthSessionRequest) (*rest.Response[LLMAuthSession], error) {
	provider := in.Provider
	entry, ok := findLLMCatalogEntry(provider)
	if !ok || entry.Method != LLMProviderCatalogItemMethodSubscription {
		return nil, rest.NewProblem(http.StatusNotFound, "not_found")
	}
	if entry.LocalOnly && !IsDirectLoopback(rest.HTTPRequest(ctx)) {
		return nil, rest.NewProblem(http.StatusForbidden, "local_server_only")
	}
	var input StartLLMAuthSessionInput
	if in.Body != nil {
		input = *in.Body
	}
	name := rest.Trimmed(input.Name)
	if name != "" && !llm.ValidName(name) {
		return nil, rest.Invalid(rest.FieldErrors{"name": "invalid"})
	}

	p := middleware.PrincipalFrom(ctx)
	connectionID := rest.Trimmed(input.ConnectionId)
	if connectionID != "" {
		if !llm.ValidID(connectionID) {
			return nil, rest.Invalid(rest.FieldErrors{"connection_id": "invalid"})
		}
		if _, err := h.findOwnedConnection(ctx, p.User.ID, provider, connectionID); err != nil {
			return nil, failAgentCredential(err)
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
	if origin := rest.HTTPRequest(ctx).Header.Get("Origin"); origin != "" {
		returnURL = origin + signInReturnPath
	}

	var checkSession func(context.Context) error
	if h.identity != nil {
		checkSession = func(ctx context.Context) error { return h.identity.CheckSession(ctx, p) }
	}

	sessionView, err := h.authSessions.start(p, entry, connectionID, func(ctx context.Context, rec *llmAuthSessionRecord) error {
		if entry.ID != llm.ProviderChatGPT {
			_, err := h.llm.ConnectCLI(ctx, p.User.ID, llm.CLIConnectInput{
				ID:         connectionID,
				Name:       name,
				Provider:   entry.ID,
				BeforeSave: checkSession,
				Prompt: func(ctx context.Context, address string) (string, error) {
					if err := h.authSessions.publishURL(ctx, rec, address, true); err != nil {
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
			if err != nil && !errors.Is(err, context.Canceled) && h.logger != nil {
				h.logger.Warnw("connect subscription via API", "provider", entry.ID, "error", err)
			}
			return err
		}
		_, err := h.llm.ConnectChatGPTWithOptions(ctx, p.User.ID, llm.ChatGPTConnectInput{
			ID:         connectionID,
			Name:       name,
			BeforeSave: checkSession,
			ReturnURL:  returnURL,
			Open: func(ctx context.Context, address string) error {
				if !validOpenAIAuthorizeURL(address) {
					return llm.ErrProviderUnavailable
				}
				return h.authSessions.publishURL(ctx, rec, address, false)
			},
		})
		return err
	})
	if err != nil {
		if errors.Is(err, errAPIAuthSessionBusy) {
			return nil, rest.NewProblem(http.StatusConflict, "auth_session_busy")
		}
		return nil, rest.NewProblem(http.StatusInternalServerError, "internal_error")
	}
	return rest.Respond(sessionView), nil
}

func (h llmConnectionHandlers) getAuthSession(ctx context.Context, in *LLMAuthSessionPath) (*rest.Response[LLMAuthSession], error) {
	provider := in.Provider
	sessionID := in.SessionID
	entry, ok := findLLMCatalogEntry(provider)
	if !ok || (entry.LocalOnly && !IsDirectLoopback(rest.HTTPRequest(ctx))) {
		return nil, rest.NewProblem(http.StatusNotFound, "not_found")
	}
	view, found := h.authSessions.read(middleware.PrincipalFrom(ctx), provider, sessionID)
	if !found {
		return nil, rest.NewProblem(http.StatusNotFound, "not_found")
	}
	return rest.Respond(view), nil
}

type submitLLMAuthCodeRequest struct {
	LLMAuthSessionPath
	Body SubmitLLMAuthCodeInput
}

func (h llmConnectionHandlers) submitAuthCode(ctx context.Context, in *submitLLMAuthCodeRequest) (*rest.Response[LLMAuthSession], error) {
	provider := in.Provider
	sessionID := in.SessionID
	input := in.Body
	code := strings.TrimSpace(input.Code)
	if code == "" {
		return nil, rest.Invalid(rest.FieldErrors{"code": "required"})
	}
	view, found, accepted := h.authSessions.submitCode(middleware.PrincipalFrom(ctx), provider, sessionID, code)
	if !found {
		return nil, rest.NewProblem(http.StatusNotFound, "not_found")
	}
	if !accepted {
		return nil, rest.NewProblem(http.StatusConflict, "auth_code_not_expected")
	}
	return rest.Respond(view), nil
}

func (h llmConnectionHandlers) cancelAuthSession(ctx context.Context, in *LLMAuthSessionPath) (*rest.NoContent, error) {
	provider := in.Provider
	sessionID := in.SessionID
	if !h.authSessions.cancelAttempt(middleware.PrincipalFrom(ctx), provider, sessionID) {
		return nil, rest.NewProblem(http.StatusNotFound, "not_found")
	}
	return nil, nil
}

func (h llmConnectionHandlers) findOwnedConnection(ctx context.Context, owner uuid.UUID, provider, id string) (llm.ConnectionMetadata, error) {
	connections, err := h.llm.ListConnections(ctx, owner)
	if err != nil {
		return llm.ConnectionMetadata{}, err
	}
	for _, c := range connections {
		if c.ID == id && c.Provider == provider {
			return c, nil
		}
	}
	return llm.ConnectionMetadata{}, llm.ErrNotFound
}

func BuildConnectionList(connections []llm.ConnectionMetadata, localAllowed bool) LLMConnectionList {
	connViews := make([]LLMConnection, 0, len(connections))
	byProvider := make(map[string]LLMConnection, len(connections))
	for _, c := range connections {
		view := buildLLMConnectionView(c)
		connViews = append(connViews, view)
		if _, exists := byProvider[c.Provider]; !exists {
			byProvider[c.Provider] = view
		}
	}
	slices.SortStableFunc(connViews, func(a, b LLMConnection) int {
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})

	catalog := make([]LLMProviderCatalogItem, 0, len(apiLLMProviderCatalog))
	for _, entry := range apiLLMProviderCatalog {
		available := !entry.LocalOnly || localAllowed
		item := LLMProviderCatalogItem{
			Id:           entry.ID,
			Name:         entry.Name,
			Method:       entry.Method,
			Subscription: entry.Method == LLMProviderCatalogItemMethodSubscription,
			LocalOnly:    entry.LocalOnly,
			Available:    available,
			Connected:    false,
		}
		if entry.SignInLabel != "" {
			v := entry.SignInLabel
			item.SignInLabel = &v
		}
		if entry.KeyURL != "" {
			v := entry.KeyURL
			item.KeyUrl = &v
		}
		if !available {
			reason := "Local server only"
			item.UnavailableReason = &reason
		}
		if existing, ok := byProvider[entry.ID]; ok {
			item.Connected = true
			st := existing.Status
			item.Status = &st
			warn := existing.Warning
			item.Warning = &warn
		}
		catalog = append(catalog, item)
	}

	return LLMConnectionList{
		Providers:   catalog,
		Connections: connViews,
	}
}

func buildLLMConnectionView(c llm.ConnectionMetadata) LLMConnection {
	entry, ok := findLLMCatalogEntry(c.Provider)
	providerName := c.Provider
	method := LLMConnectionMethodApiKey
	if ok {
		providerName = entry.Name
		if entry.Method == LLMProviderCatalogItemMethodSubscription {
			method = LLMConnectionMethodSubscription
		}
	} else if c.AuthType == llm.AuthOAuth || c.AuthType == llm.AuthCLI {
		method = LLMConnectionMethodSubscription
	}

	status := "Saved"
	warning := false
	if method == LLMConnectionMethodSubscription {
		status = "Connected"
		if c.NeedsSignIn {
			status = "Reconnect required"
			warning = true
		}
	}
	if c.EnvironmentManaged {
		status = "Managed by environment"
		if c.Disabled {
			status = "Environment key missing"
			warning = true
		}
	}

	label := c.Name
	if label == "" {
		label = providerName
	}

	out := LLMConnection{
		Id:                 c.ID,
		Provider:           c.Provider,
		ProviderName:       providerName,
		Name:               label,
		AuthType:           LLMConnectionAuthType(c.AuthType),
		Method:             method,
		Status:             status,
		Warning:            warning,
		NeedsSignIn:        c.NeedsSignIn,
		EnvironmentManaged: c.EnvironmentManaged,
		Disabled:           c.Disabled,
		LocalOnly:          ok && entry.LocalOnly,
	}
	if ok && entry.SignInLabel != "" {
		v := entry.SignInLabel
		out.SignInLabel = &v
	}
	return out
}

func IsDirectLoopback(r *http.Request) bool {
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

type LLMProviderPath struct {
	Provider string `path:"provider" pattern:"^[a-z0-9_-]{1,32}$" doc:"LLM provider ID from the connections list, such as openai, chatgpt or claude-subscription."`
}

type LLMConnectionPath struct {
	Provider     string `path:"provider" pattern:"^[a-z0-9_-]{1,32}$" doc:"LLM provider ID from the connections list, such as openai, chatgpt or claude-subscription."`
	ConnectionID string `path:"connectionId" doc:"Connection identifier."`
}

type LLMAuthSessionPath struct {
	Provider  string `path:"provider" pattern:"^[a-z0-9_-]{1,32}$" doc:"LLM provider ID from the connections list, such as openai, chatgpt or claude-subscription."`
	SessionID string `path:"sessionId" doc:"Auth session identifier."`
}
