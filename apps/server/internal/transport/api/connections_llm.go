package api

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

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm/providers"
	"github.com/soumajitgh/mobius/apps/server/internal/integrations/llm/providers/chatgpt"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/identity"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/nanoid"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/sandbox"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/middleware"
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

// LLMConnectionRoutes mounts LLM provider connection and subscription auth
// session endpoints under /api/v1/connections/llm.
func LLMConnectionRoutes(
	reads, writes, slowWrites chi.Router,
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
	reads.Get("/api/v1/connections/llm", h.list)
	slowWrites.Post("/api/v1/connections/llm/{provider}", h.createAPIKey)
	slowWrites.Put("/api/v1/connections/llm/{provider}/{connectionId}", h.updateAPIKey)
	writes.Delete("/api/v1/connections/llm/{provider}/{connectionId}", h.deleteConnection)
	slowWrites.Post("/api/v1/connections/llm/{provider}/{connectionId}/signout", h.signOut)
	if authSessions != nil {
		writes.Post("/api/v1/connections/llm/{provider}/auth-sessions", h.startAuthSession)
		reads.Get("/api/v1/connections/llm/{provider}/auth-sessions/{sessionId}", h.getAuthSession)
		writes.Post("/api/v1/connections/llm/{provider}/auth-sessions/{sessionId}/code", h.submitAuthCode)
		writes.Delete("/api/v1/connections/llm/{provider}/auth-sessions/{sessionId}", h.cancelAuthSession)
	}
}

type llmConnectionHandlers struct {
	llm          *llm.Service
	identity     *identity.Service
	authSessions *LLMAuthSessionStore
	logger       *zap.SugaredLogger
}

func (h llmConnectionHandlers) list(w http.ResponseWriter, r *http.Request) {
	connections, err := h.llm.ListConnections(r.Context(), middleware.Principal(r).User.ID)
	if err != nil {
		failAgentCredential(w, err)
		return
	}
	writeJSON(w, buildLLMConnectionList(connections, isDirectLoopback(r)))
}

func (h llmConnectionHandlers) createAPIKey(w http.ResponseWriter, r *http.Request) {
	provider := chi.URLParam(r, "provider")
	entry, ok := findLLMCatalogEntry(provider)
	if !ok || entry.Method != LLMProviderCatalogItemMethodApiKey {
		WriteProblem(w, http.StatusNotFound, "not_found")
		return
	}
	input, ok := decodeJSON[CreateLLMConnectionInput](w, r)
	if !ok {
		return
	}
	fields := fieldErrors{}
	name := trimmed(input.Name)
	if name != "" && !llm.ValidName(name) {
		fields["name"] = "invalid"
	}
	if strings.TrimSpace(input.ApiKey) == "" {
		fields["api_key"] = "required"
	}
	if len(fields) > 0 {
		writeFieldErrors(w, fields)
		return
	}
	if name == "" {
		name = entry.Name
	}
	saved, err := h.llm.SaveAPIKey(r.Context(), middleware.Principal(r).User.ID, llm.APIKeyInput{
		ID:       nanoid.New(),
		Name:     name,
		Provider: entry.ID,
		Key:      strings.TrimSpace(input.ApiKey),
	})
	if err != nil {
		failAgentCredential(w, err)
		return
	}
	writeJSONStatus(w, http.StatusCreated, buildLLMConnectionView(saved.ConnectionMetadata))
}

func (h llmConnectionHandlers) updateAPIKey(w http.ResponseWriter, r *http.Request) {
	provider := chi.URLParam(r, "provider")
	connectionID := chi.URLParam(r, "connectionId")
	entry, ok := findLLMCatalogEntry(provider)
	if !ok || entry.Method != LLMProviderCatalogItemMethodApiKey || !llm.ValidID(connectionID) {
		WriteProblem(w, http.StatusNotFound, "not_found")
		return
	}
	input, ok := decodeJSON[UpdateLLMConnectionInput](w, r)
	if !ok {
		return
	}
	fields := fieldErrors{}
	name := trimmed(input.Name)
	if name != "" && !llm.ValidName(name) {
		fields["name"] = "invalid"
	}
	if strings.TrimSpace(input.ApiKey) == "" {
		fields["api_key"] = "required"
	}
	if len(fields) > 0 {
		writeFieldErrors(w, fields)
		return
	}
	existing, err := h.findOwnedConnection(r.Context(), middleware.Principal(r).User.ID, provider, connectionID)
	if err != nil {
		failAgentCredential(w, err)
		return
	}
	if name == "" {
		name = existing.Name
	}
	saved, err := h.llm.SaveAPIKey(r.Context(), middleware.Principal(r).User.ID, llm.APIKeyInput{
		ID:       connectionID,
		Name:     name,
		Provider: entry.ID,
		Key:      strings.TrimSpace(input.ApiKey),
	})
	if err != nil {
		failAgentCredential(w, err)
		return
	}
	writeJSON(w, buildLLMConnectionView(saved.ConnectionMetadata))
}

func (h llmConnectionHandlers) deleteConnection(w http.ResponseWriter, r *http.Request) {
	provider := chi.URLParam(r, "provider")
	connectionID := chi.URLParam(r, "connectionId")
	if !llm.ValidID(connectionID) {
		WriteProblem(w, http.StatusNotFound, "not_found")
		return
	}
	owner := middleware.Principal(r).User.ID
	if _, err := h.findOwnedConnection(r.Context(), owner, provider, connectionID); err != nil {
		failAgentCredential(w, err)
		return
	}
	if err := h.llm.DeleteConnection(r.Context(), owner, connectionID); err != nil {
		failAgentCredential(w, err)
		return
	}
	writeNoContent(w)
}

func (h llmConnectionHandlers) signOut(w http.ResponseWriter, r *http.Request) {
	provider := chi.URLParam(r, "provider")
	connectionID := chi.URLParam(r, "connectionId")
	if !llm.ValidID(connectionID) {
		WriteProblem(w, http.StatusNotFound, "not_found")
		return
	}
	owner := middleware.Principal(r).User.ID
	conn, err := h.findOwnedConnection(r.Context(), owner, provider, connectionID)
	if err != nil {
		failAgentCredential(w, err)
		return
	}
	switch conn.AuthType {
	case llm.AuthCLI:
		if err := h.llm.SignOutCLI(r.Context(), owner, connectionID); err != nil {
			if h.logger != nil {
				h.logger.Errorw("sign out of CLI subscription", "provider", provider, "error", err)
			}
			WriteProblem(w, http.StatusBadGateway, "provider_signout_failed")
			return
		}
		writeNoContent(w)
	case llm.AuthOAuth:
		err = h.llm.SignOutChatGPT(r.Context(), owner, connectionID)
		switch {
		case err == nil:
			writeNoContent(w)
		case errors.Is(err, llm.ErrChatGPTRevokeFailed):
			WriteProblem(w, http.StatusBadGateway, "provider_revoke_failed")
		default:
			failAgentCredential(w, err)
		}
	default:
		WriteProblem(w, http.StatusNotFound, "not_found")
	}
}

func (h llmConnectionHandlers) startAuthSession(w http.ResponseWriter, r *http.Request) {
	provider := chi.URLParam(r, "provider")
	entry, ok := findLLMCatalogEntry(provider)
	if !ok || entry.Method != LLMProviderCatalogItemMethodSubscription {
		WriteProblem(w, http.StatusNotFound, "not_found")
		return
	}
	if entry.LocalOnly && !isDirectLoopback(r) {
		WriteProblem(w, http.StatusForbidden, "local_server_only")
		return
	}
	input, ok := decodeOptionalJSON[StartLLMAuthSessionInput](w, r, defaultBodyLimit)
	if !ok {
		return
	}
	name := trimmed(input.Name)
	if name != "" && !llm.ValidName(name) {
		writeFieldErrors(w, fieldErrors{"name": "invalid"})
		return
	}

	p := middleware.Principal(r)
	connectionID := trimmed(input.ConnectionId)
	if connectionID != "" {
		if !llm.ValidID(connectionID) {
			writeFieldErrors(w, fieldErrors{"connection_id": "invalid"})
			return
		}
		if _, err := h.findOwnedConnection(r.Context(), p.User.ID, provider, connectionID); err != nil {
			failAgentCredential(w, err)
			return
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
	if origin := r.Header.Get("Origin"); origin != "" {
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
			WriteProblem(w, http.StatusConflict, "auth_session_busy")
			return
		}
		WriteProblem(w, http.StatusInternalServerError, "internal_error")
		return
	}
	writeJSONStatus(w, http.StatusCreated, sessionView)
}

func (h llmConnectionHandlers) getAuthSession(w http.ResponseWriter, r *http.Request) {
	provider := chi.URLParam(r, "provider")
	sessionID := chi.URLParam(r, "sessionId")
	entry, ok := findLLMCatalogEntry(provider)
	if !ok || (entry.LocalOnly && !isDirectLoopback(r)) {
		WriteProblem(w, http.StatusNotFound, "not_found")
		return
	}
	view, found := h.authSessions.read(middleware.Principal(r), provider, sessionID)
	if !found {
		WriteProblem(w, http.StatusNotFound, "not_found")
		return
	}
	writeJSON(w, view)
}

func (h llmConnectionHandlers) submitAuthCode(w http.ResponseWriter, r *http.Request) {
	provider := chi.URLParam(r, "provider")
	sessionID := chi.URLParam(r, "sessionId")
	input, ok := decodeJSON[SubmitLLMAuthCodeInput](w, r)
	if !ok {
		return
	}
	code := strings.TrimSpace(input.Code)
	if code == "" {
		writeFieldErrors(w, fieldErrors{"code": "required"})
		return
	}
	view, found, accepted := h.authSessions.submitCode(middleware.Principal(r), provider, sessionID, code)
	if !found {
		WriteProblem(w, http.StatusNotFound, "not_found")
		return
	}
	if !accepted {
		WriteProblem(w, http.StatusConflict, "auth_code_not_expected")
		return
	}
	writeJSON(w, view)
}

func (h llmConnectionHandlers) cancelAuthSession(w http.ResponseWriter, r *http.Request) {
	provider := chi.URLParam(r, "provider")
	sessionID := chi.URLParam(r, "sessionId")
	if !h.authSessions.cancelAttempt(middleware.Principal(r), provider, sessionID) {
		WriteProblem(w, http.StatusNotFound, "not_found")
		return
	}
	writeNoContent(w)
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

func buildLLMConnectionList(connections []llm.ConnectionMetadata, localAllowed bool) LLMConnectionList {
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
