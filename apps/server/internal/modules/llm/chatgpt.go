package llm

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

const ProviderChatGPT = "chatgpt"

var (
	ErrChatGPTSignInRequired = errors.New("sign in to ChatGPT to use this connection")
	ErrChatGPTPlanPermission = errors.New("ChatGPT plan access was not granted")
	ErrChatGPTRefreshEarly   = errors.New("ChatGPT token cannot be refreshed yet")
	ErrChatGPTRevokeFailed   = errors.New("ChatGPT session cleared locally without confirmed revocation")
	ErrConnectionConflict    = errors.New("provider connection changed during authorization")
)

type BrowserOpener func(ctx context.Context, authorizationURL string) error

type ChatGPTAuthenticator interface {
	// SignIn sends the browser to returnURL once ChatGPT answers, or shows a
	// plain message when it is empty.
	SignIn(ctx context.Context, hostID string, previous *OAuthTokens, open BrowserOpener, returnURL string) (OAuthTokens, error)
	Refresh(ctx context.Context, current OAuthTokens) (OAuthTokens, error)
	Revoke(ctx context.Context, current OAuthTokens) error
}

type ChatGPTStore interface {
	ChatGPTHostID(ctx context.Context) (string, error)
	// UpdateChatGPT serializes the callback across processes for the selected connection.
	// A nil result keeps the current session and an error cancels the update.
	UpdateChatGPT(ctx context.Context, owner uuid.UUID, id, name string, update func(*OAuthTokens) (*OAuthTokens, error)) (Connection, error)
	// UpdateChatGPTWithProfiles also inserts starter profiles when the connection is new.
	UpdateChatGPTWithProfiles(ctx context.Context, owner uuid.UUID, id, name string, starters []Profile, update func(*OAuthTokens) (*OAuthTokens, error)) (Connection, int, error)
}

func HasChatGPTPlan(scope string) bool {
	scopes := strings.Fields(scope)
	return slices.Contains(scopes, "resource.invoke") && slices.Contains(scopes, "chatgpt.tokens.use.direct")
}

func validChatGPTSession(session *OAuthTokens) bool {
	if session == nil || !ValidToken(session.ClientID) || session.ClientID == "dynamic_agent_client" || !ValidToken(session.Subject) {
		return false
	}
	if session.AccessToken == "" && session.RefreshToken == "" {
		return session.ExpiresAt.IsZero() && session.IDToken == "" && session.Scope == ""
	}
	return ValidToken(session.AccessToken) && ValidToken(session.RefreshToken) && ValidToken(session.IDToken) &&
		!session.ExpiresAt.IsZero() && HasChatGPTPlan(session.Scope)
}

func sameChatGPTSession(current, previous *OAuthTokens) bool {
	if current == nil || previous == nil {
		return current == previous
	}
	return current.ClientID == previous.ClientID && current.Subject == previous.Subject &&
		current.AccessToken == previous.AccessToken && current.RefreshToken == previous.RefreshToken
}

func (session OAuthTokens) registrationOnly() *OAuthTokens {
	return &OAuthTokens{ClientID: session.ClientID, Subject: session.Subject, Email: session.Email}
}

// ConnectChatGPT runs a local browser authorization and persists its verified credentials.
func (s *Service) ConnectChatGPT(ctx context.Context, owner uuid.UUID, id string, open BrowserOpener) (ConnectionSaveResult, error) {
	return s.ConnectChatGPTWithOptions(ctx, owner, ChatGPTConnectInput{ID: id, Open: open})
}

type ChatGPTConnectInput struct {
	ID         string
	Name       string
	Open       BrowserOpener
	ReturnURL  string
	BeforeSave func(context.Context) error
}

// ConnectChatGPTWithOptions supports named connections and a final caller authorization check.
func (s *Service) ConnectChatGPTWithOptions(ctx context.Context, owner uuid.UUID, input ChatGPTConnectInput) (ConnectionSaveResult, error) {
	if owner == uuid.Nil || !ValidID(input.ID) || input.Open == nil || (input.Name != "" && !ValidName(input.Name)) {
		return ConnectionSaveResult{}, ErrInvalidConnection
	}
	if s.chatGPT == nil {
		return ConnectionSaveResult{}, ErrProviderUnavailable
	}
	var previous *OAuthTokens
	switch existing, err := s.store.GetConnection(ctx, owner, input.ID); {
	case err == nil:
		if existing.Metadata.Provider != ProviderChatGPT || existing.OAuth == nil {
			return ConnectionSaveResult{}, ErrConnectionConflict
		}
		previous = existing.OAuth
	case !errors.Is(err, ErrNotFound):
		return ConnectionSaveResult{}, err
	}
	hostID, err := s.store.ChatGPTHostID(ctx)
	if err != nil {
		return ConnectionSaveResult{}, err
	}
	session, err := s.chatGPT.SignIn(ctx, hostID, previous, input.Open, input.ReturnURL)
	if err != nil {
		return ConnectionSaveResult{}, err
	}
	var starters []Profile
	if previous == nil {
		starters = StarterProfiles(ConnectionMetadata{ID: input.ID, Name: input.Name, Provider: ProviderChatGPT, AuthType: AuthOAuth}, nil)
	}
	conn, created, err := s.store.UpdateChatGPTWithProfiles(ctx, owner, input.ID, input.Name, starters, func(current *OAuthTokens) (*OAuthTokens, error) {
		if !sameChatGPTSession(current, previous) ||
			(current != nil && (session.ClientID != current.ClientID || session.Subject != current.Subject)) {
			return nil, ErrConnectionConflict
		}
		if input.BeforeSave != nil {
			if err := input.BeforeSave(ctx); err != nil {
				return nil, err
			}
		}
		return &session, nil
	})
	return ConnectionSaveResult{ConnectionMetadata: conn.Metadata, CreatedProfiles: created}, err
}

// ChatGPTConnection returns a usable access token and renews a near-expiry session when allowed.
func (s *Service) ChatGPTConnection(ctx context.Context, owner uuid.UUID, id string) (Connection, error) {
	if s.chatGPT == nil {
		return Connection{}, ErrProviderUnavailable
	}
	var signInRequired bool
	result, err := s.store.UpdateChatGPT(ctx, owner, id, "", func(current *OAuthTokens) (*OAuthTokens, error) {
		if current == nil || current.AccessToken == "" || !validChatGPTSession(current) {
			return nil, ErrChatGPTSignInRequired
		}
		now := time.Now()
		if current.ExpiresAt.After(now.Add(time.Minute)) {
			return nil, nil
		}
		if current.EarliestRefreshAt.After(now) {
			if current.ExpiresAt.After(now) {
				return nil, nil
			}
			return nil, ErrChatGPTRefreshEarly
		}
		next, err := s.chatGPT.Refresh(ctx, *current)
		if errors.Is(err, ErrChatGPTSignInRequired) || errors.Is(err, ErrChatGPTPlanPermission) {
			signInRequired = true
			return current.registrationOnly(), nil
		}
		if err != nil {
			if errors.Is(err, ErrProviderUnavailable) && current.ExpiresAt.After(time.Now()) {
				return nil, nil
			}
			return nil, err
		}
		if next.ClientID != current.ClientID || next.Subject != current.Subject {
			return nil, ErrConnectionConflict
		}
		return &next, nil
	})
	if err == nil && signInRequired {
		err = ErrChatGPTSignInRequired
	}
	if err != nil {
		return Connection{}, err
	}
	result.OAuth = &OAuthTokens{AccessToken: result.OAuth.AccessToken, ExpiresAt: result.OAuth.ExpiresAt}
	return result, nil
}

// SignOutChatGPT ends a renewable session and keeps the account's registration.
func (s *Service) SignOutChatGPT(ctx context.Context, owner uuid.UUID, id string) error {
	if s.chatGPT == nil {
		return ErrProviderUnavailable
	}
	var revokeFailed bool
	_, err := s.store.UpdateChatGPT(ctx, owner, id, "", func(current *OAuthTokens) (*OAuthTokens, error) {
		if current == nil {
			return nil, ErrNotFound
		}
		if current.RefreshToken == "" {
			return nil, nil
		}
		revokeFailed = s.chatGPT.Revoke(ctx, *current) != nil
		return current.registrationOnly(), nil
	})
	if err == nil && revokeFailed {
		return ErrChatGPTRevokeFailed
	}
	return err
}
