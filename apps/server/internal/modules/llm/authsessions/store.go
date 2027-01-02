// Package authsessions tracks in-flight asynchronous LLM subscription sign-in
// attempts (OAuth and CLI-backed login flows).
package authsessions

import (
	"context"
	"errors"
	"net/url"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/identity"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/llm/providers/chatgpt"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/nanoid"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/sandbox"
)

// AuthSessionStatus tracks the lifecycle of an asynchronous provider sign-in.
type AuthSessionStatus string

const (
	AuthSessionPending      AuthSessionStatus = "pending"
	AuthSessionAwaitingCode AuthSessionStatus = "awaiting_code"
	AuthSessionCompleting   AuthSessionStatus = "completing"
	AuthSessionSucceeded    AuthSessionStatus = "succeeded"
	AuthSessionFailed       AuthSessionStatus = "failed"
	AuthSessionCancelled    AuthSessionStatus = "cancelled"
)

// ErrAuthSessionBusy reports that too many auth sessions are pending or the store is shutting down.
var ErrAuthSessionBusy = errors.New("too many auth sessions pending")

// AuthSession is a snapshot of one asynchronous subscription sign-in attempt.
type AuthSession struct {
	ID            string
	Provider      string
	ConnectionID  string
	Status        AuthSessionStatus
	AuthorizeURL  string
	WantsCode     bool
	CodeSubmitted bool
	ErrorCode     string
	ErrorMessage  string
	Revision      int
	ExpiresAt     time.Time
}

// AuthSessionHandle exposes the narrow callbacks used by the sign-in goroutine.
type AuthSessionHandle struct {
	rec   *authSessionRecord
	store *AuthSessionStore
}

// PublishURL updates the authorization URL (and marks awaiting_code when wantsCode is true).
func (h *AuthSessionHandle) PublishURL(ctx context.Context, address string, wantsCode bool) error {
	return h.store.publishURL(ctx, h.rec, address, wantsCode)
}

// WaitCode blocks until the caller submits a one-time code or ctx is cancelled.
func (h *AuthSessionHandle) WaitCode(ctx context.Context) (string, error) {
	select {
	case code := <-h.rec.codes:
		return code, nil
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// Provider describes the LLM provider metadata needed by an auth session.
type Provider struct {
	ID          string
	Name        string
	SignInLabel string
}

type authSessionRecord struct {
	id            string
	provider      Provider
	connectionID  string
	owner         uuid.UUID
	session       uuid.UUID
	cancel        context.CancelFunc
	status        AuthSessionStatus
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

// AuthSessionStore manages in-flight asynchronous subscription sign-in sessions.
type AuthSessionStore struct {
	ctx context.Context
	mu  sync.Mutex
	all map[string]*authSessionRecord
}

// NewAuthSessionStore creates a store scoped to ctx.
func NewAuthSessionStore(ctx context.Context) *AuthSessionStore {
	return &AuthSessionStore{
		ctx: ctx,
		all: make(map[string]*authSessionRecord),
	}
}

// CancelSession cancels every in-flight sign-in owned by the given principal's auth session.
func (s *AuthSessionStore) CancelSession(p identity.Principal) {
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

// Start launches (or returns an existing in-flight) sign-in session.
func (s *AuthSessionStore) Start(
	p identity.Principal,
	entry Provider,
	connectionID string,
	run func(context.Context, *AuthSessionHandle) error,
) (AuthSession, error) {
	s.mu.Lock()
	now := time.Now().UTC()
	for id, rec := range s.all {
		if !rec.finishedAt.IsZero() && now.Sub(rec.finishedAt) > 2*time.Minute {
			delete(s.all, id)
			continue
		}
		if rec.session == p.Session && rec.provider.ID == entry.ID && rec.finishedAt.IsZero() {
			view := rec.snapshot()
			s.mu.Unlock()
			return view, nil
		}
	}
	if len(s.all) >= 64 || s.ctx.Err() != nil {
		s.mu.Unlock()
		return AuthSession{}, ErrAuthSessionBusy
	}

	const ttl = 5 * time.Minute
	ctx, cancel := context.WithTimeout(s.ctx, ttl)
	rec := &authSessionRecord{
		id:           nanoid.New(),
		provider:     entry,
		connectionID: connectionID,
		owner:        p.User.ID,
		session:      p.Session,
		cancel:       cancel,
		status:       AuthSessionPending,
		expiresAt:    now.Add(ttl),
		codes:        make(chan string, 1),
	}
	s.all[rec.id] = rec
	initial := rec.snapshot()
	s.mu.Unlock()

	handle := &AuthSessionHandle{rec: rec, store: s}
	go func() {
		defer cancel()
		err := run(ctx, handle)
		s.mu.Lock()
		rec.authorizeURL = ""
		rec.finishedAt = time.Now().UTC()
		rec.revision++
		switch {
		case err == nil:
			rec.status = AuthSessionSucceeded
		case errors.Is(err, context.Canceled) || errors.Is(err, chatgpt.ErrDenied):
			if rec.status != AuthSessionCancelled {
				rec.status = AuthSessionCancelled
			}
			rec.errorCode, rec.errorMessage = ClassifyAuthError(entry, err)
		default:
			rec.status = AuthSessionFailed
			rec.errorCode, rec.errorMessage = ClassifyAuthError(entry, err)
		}
		s.mu.Unlock()
	}()

	return initial, nil
}

func (s *AuthSessionStore) publishURL(ctx context.Context, rec *authSessionRecord, address string, wantsCode bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	rec.authorizeURL = address
	rec.wantsCode = wantsCode
	if wantsCode {
		rec.status = AuthSessionAwaitingCode
	}
	rec.revision++
	return nil
}

// Read returns the current state of an auth session if owned by p and unexpired.
func (s *AuthSessionStore) Read(p identity.Principal, providerID, id string) (AuthSession, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.all[id]
	if !ok || rec.owner != p.User.ID || rec.session != p.Session || rec.provider.ID != providerID {
		return AuthSession{}, false
	}
	if !rec.finishedAt.IsZero() && time.Since(rec.finishedAt) > 2*time.Minute {
		delete(s.all, id)
		return AuthSession{}, false
	}
	return rec.snapshot(), true
}

// SubmitCode forwards a user-pasted code to a CLI sign-in session.
func (s *AuthSessionStore) SubmitCode(p identity.Principal, providerID, id, code string) (AuthSession, bool, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.all[id]
	if !ok || rec.owner != p.User.ID || rec.session != p.Session || rec.provider.ID != providerID {
		return AuthSession{}, false, false
	}
	if !rec.wantsCode || rec.codeSubmitted || !rec.finishedAt.IsZero() {
		return rec.snapshot(), true, false
	}
	rec.codeSubmitted = true
	rec.status = AuthSessionCompleting
	rec.revision++
	rec.codes <- code
	return rec.snapshot(), true, true
}

// CancelAttempt cancels one in-flight auth session owned by p.
func (s *AuthSessionStore) CancelAttempt(p identity.Principal, providerID, id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.all[id]
	if !ok || rec.owner != p.User.ID || rec.session != p.Session || rec.provider.ID != providerID {
		return false
	}
	if rec.finishedAt.IsZero() {
		rec.status = AuthSessionCancelled
	}
	delete(s.all, id)
	rec.cancel()
	return true
}

func (rec *authSessionRecord) snapshot() AuthSession {
	return AuthSession{
		ID:            rec.id,
		Provider:      rec.provider.ID,
		ConnectionID:  rec.connectionID,
		Status:        rec.status,
		AuthorizeURL:  rec.authorizeURL,
		WantsCode:     rec.wantsCode,
		CodeSubmitted: rec.codeSubmitted,
		ErrorCode:     rec.errorCode,
		ErrorMessage:  rec.errorMessage,
		Revision:      rec.revision,
		ExpiresAt:     rec.expiresAt,
	}
}

// ValidOpenAIAuthorizeURL validates that an authorize URL points to OpenAI's expected endpoint.
func ValidOpenAIAuthorizeURL(address string) bool {
	u, err := url.Parse(address)
	return err == nil && u.Scheme == "https" && u.Host == "auth.openai.com" && u.User == nil &&
		u.Path == "/api/accounts/authorize" && u.Fragment == ""
}

// ClassifyAuthError maps a sign-in failure into a public code and user-facing message.
func ClassifyAuthError(entry Provider, err error) (code, message string) {
	name := entry.SignInLabel
	if name == "" {
		name = entry.Name
	}
	switch {
	case err == nil:
		return "", ""
	case errors.Is(err, ErrAuthSessionBusy):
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
