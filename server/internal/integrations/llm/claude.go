package llm

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
)

// ProviderClaude is a Claude plan used through the Claude Code CLI. The CLI
// signs in and keeps its own credentials, so a connection holds no secret.
const ProviderClaude = "claude-subscription"

var (
	ErrClaudeSignInRequired = errors.New("sign in to Claude to use this connection")
	ErrClaudeSignInFailed   = errors.New("Claude Code could not finish sign-in")
)

// claudeSignOutTimeout bounds signing out, which finishes even when its caller
// goes away so that the saved state matches the CLI's.
const claudeSignOutTimeout = 30 * time.Second

var claudeModels = []string{"claude-sonnet-5-5", "claude-haiku-4-5", "claude-opus-5-5"}

// CodePrompt shows the authorization URL to the account's owner and returns
// the one-time code the page gives them.
type CodePrompt func(ctx context.Context, authorizationURL string) (code string, err error)

// ClaudeCLI runs the Claude Code CLI's own sign-in. Each connection has a
// login directory that only the CLI reads and writes.
type ClaudeCLI interface {
	SignIn(ctx context.Context, owner uuid.UUID, id string, prompt CodePrompt) error
	SignOut(ctx context.Context, owner uuid.UUID, id string) error
	// LoginDir returns the connection's login directory, creating it if needed.
	LoginDir(owner uuid.UUID, id string) (string, error)
	// Remove deletes the connection's login directory.
	Remove(owner uuid.UUID, id string) error
}

type ClaudeConnectInput struct {
	ID     string
	Name   string
	Prompt CodePrompt
	// BeforeSave is a final caller authorization check.
	BeforeSave func(context.Context) error
}

func claudeConnection(id, name string, needsSignIn bool) Connection {
	return Connection{Metadata: ConnectionMetadata{
		ID: id, Name: name, Provider: ProviderClaude, AuthType: AuthCLI, NeedsSignIn: needsSignIn,
	}}
}

// ConnectClaude signs in to a new connection, or again to an existing one.
func (s *Service) ConnectClaude(ctx context.Context, owner uuid.UUID, input ClaudeConnectInput) (ConnectionSaveResult, error) {
	if owner == uuid.Nil || !ValidID(input.ID) || input.Prompt == nil || (input.Name != "" && !ValidName(input.Name)) {
		return ConnectionSaveResult{}, ErrInvalidConnection
	}
	if s.Claude == nil {
		return ConnectionSaveResult{}, ErrProviderUnavailable
	}
	existing, err := s.store.GetConnection(ctx, owner, input.ID)
	isNew := errors.Is(err, ErrNotFound)
	switch {
	case err != nil && !isNew:
		return ConnectionSaveResult{}, err
	case !isNew && existing.Metadata.Provider != ProviderClaude:
		return ConnectionSaveResult{}, ErrConnectionConflict
	}

	if err := s.Claude.SignIn(ctx, owner, input.ID, input.Prompt); err != nil {
		if isNew {
			err = errors.Join(err, s.Claude.Remove(owner, input.ID))
		}
		return ConnectionSaveResult{}, err
	}
	connection := claudeConnection(input.ID, input.Name, false)
	result := ConnectionSaveResult{ConnectionMetadata: connection.Metadata}
	err = nil
	if input.BeforeSave != nil {
		err = input.BeforeSave(ctx)
	}
	if err == nil {
		if isNew {
			result.CreatedProfiles, err = s.store.SaveConnectionWithProfiles(ctx, owner, connection, StarterProfiles(connection.Metadata, claudeModels))
		} else {
			err = s.store.ReplaceConnection(ctx, owner, connection)
		}
	}
	if err != nil {
		return ConnectionSaveResult{}, errors.Join(err, s.discardClaude(ctx, owner, input.ID, isNew))
	}
	return result, nil
}

// discardClaude ends a sign-in that finished but may not be kept.
func (s *Service) discardClaude(ctx context.Context, owner uuid.UUID, id string, isNew bool) error {
	if isNew {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), claudeSignOutTimeout)
		defer cancel()
		return errors.Join(s.Claude.SignOut(ctx, owner, id), s.Claude.Remove(owner, id))
	}
	return s.SignOutClaude(ctx, owner, id)
}

// SignOutClaude signs the CLI out and keeps the connection and its profiles.
func (s *Service) SignOutClaude(ctx context.Context, owner uuid.UUID, id string) error {
	if s.Claude == nil {
		return ErrProviderUnavailable
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), claudeSignOutTimeout)
	defer cancel()
	connection, err := s.store.GetConnection(ctx, owner, id)
	if err != nil {
		return err
	}
	if connection.Metadata.Provider != ProviderClaude {
		return ErrNotFound
	}
	if err := s.Claude.SignOut(ctx, owner, id); err != nil {
		return err
	}
	return s.store.ReplaceConnection(ctx, owner, claudeConnection(id, "", true))
}

// ProfileLogin returns the login directory a session on the profile needs, or
// "" when the profile does not run on a CLI sign-in.
func (s *Service) ProfileLogin(ctx context.Context, owner uuid.UUID, profileID string) (string, error) {
	if s.Claude == nil || owner == uuid.Nil || !ValidID(profileID) {
		return "", nil
	}
	resolved, err := s.store.ResolveProfile(ctx, owner, profileID)
	if errors.Is(err, ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	connection := resolved.Connection.Metadata
	if connection.AuthType != AuthCLI || connection.NeedsSignIn {
		return "", nil
	}
	return s.Claude.LoginDir(owner, connection.ID)
}
