package llm

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
)

// Subscriptions used through the provider's own CLI. The CLI signs in and keeps
// its credentials, so a connection holds no secret.
const (
	// ProviderClaude is a Claude plan used through the Claude Code CLI.
	ProviderClaude = "claude-subscription"
	// ProviderAntigravity is a Google account used through the Antigravity CLI.
	ProviderAntigravity = "antigravity-subscription"
)

// ErrCLISignInFailed reports a sign-in the provider's CLI did not finish.
var ErrCLISignInFailed = errors.New("the provider's CLI could not finish sign-in")

// SignInRequiredError reports a connection whose CLI is signed out.
type SignInRequiredError struct{ Provider string }

func (e SignInRequiredError) Error() string {
	return "sign in to " + e.Name() + " to use this connection"
}

// Name is the provider's display name.
func (e SignInRequiredError) Name() string { return cliProviders[e.Provider].name }

// cliSignOutTimeout bounds signing out, which finishes even when its caller
// goes away so that the saved state matches the CLI's.
const cliSignOutTimeout = 30 * time.Second

// cliProviders are the providers that sign in through their CLI, with the
// models each CLI runs.
var cliProviders = map[string]struct {
	name   string
	models []string
}{
	ProviderClaude:      {"Claude", []string{"claude-sonnet-5-5", "claude-haiku-4-5", "claude-opus-5-5"}},
	ProviderAntigravity: {"Antigravity", antigravityModels},
}

// CodePrompt shows the authorization URL to the account's owner and returns
// the one-time code the page gives them.
type CodePrompt func(ctx context.Context, authorizationURL string) (code string, err error)

// CLILogin signs in through a provider's CLI. Each connection has a login
// directory that holds the credentials the CLI wrote; the server never reads them.
type CLILogin interface {
	SignIn(ctx context.Context, owner uuid.UUID, id string, prompt CodePrompt) error
	SignOut(ctx context.Context, owner uuid.UUID, id string) error
	// LoginDir returns the connection's login directory, creating it if needed.
	LoginDir(owner uuid.UUID, id string) (string, error)
	// Remove deletes the connection's login directory.
	Remove(owner uuid.UUID, id string) error
}

type CLIConnectInput struct {
	ID       string
	Name     string
	Provider string
	Prompt   CodePrompt
	// BeforeSave is a final caller authorization check.
	BeforeSave func(context.Context) error
}

func cliConnection(provider, id, name string, needsSignIn bool) Connection {
	return Connection{Metadata: ConnectionMetadata{
		ID: id, Name: name, Provider: provider, AuthType: AuthCLI, NeedsSignIn: needsSignIn,
	}}
}

// ConnectCLI signs in to a new connection, or again to an existing one.
func (s *Service) ConnectCLI(ctx context.Context, owner uuid.UUID, input CLIConnectInput) (ConnectionSaveResult, error) {
	if owner == uuid.Nil || !ValidID(input.ID) || input.Prompt == nil || (input.Name != "" && !ValidName(input.Name)) {
		return ConnectionSaveResult{}, ErrInvalidConnection
	}
	cli := s.CLIs[input.Provider]
	if cli == nil {
		return ConnectionSaveResult{}, ErrProviderUnavailable
	}
	existing, err := s.store.GetConnection(ctx, owner, input.ID)
	isNew := errors.Is(err, ErrNotFound)
	switch {
	case err != nil && !isNew:
		return ConnectionSaveResult{}, err
	case !isNew && existing.Metadata.Provider != input.Provider:
		return ConnectionSaveResult{}, ErrConnectionConflict
	}

	if err := cli.SignIn(ctx, owner, input.ID, input.Prompt); err != nil {
		if isNew {
			err = errors.Join(err, cli.Remove(owner, input.ID))
		}
		return ConnectionSaveResult{}, err
	}
	connection := cliConnection(input.Provider, input.ID, input.Name, false)
	result := ConnectionSaveResult{ConnectionMetadata: connection.Metadata}
	err = nil
	if input.BeforeSave != nil {
		err = input.BeforeSave(ctx)
	}
	if err == nil {
		if isNew {
			result.CreatedProfiles, err = s.store.SaveConnectionWithProfiles(ctx, owner, connection, StarterProfiles(connection.Metadata, cliProviders[input.Provider].models))
		} else {
			err = s.store.ReplaceConnection(ctx, owner, connection)
		}
	}
	if err != nil {
		return ConnectionSaveResult{}, errors.Join(err, s.discardCLI(ctx, cli, owner, input.ID, isNew))
	}
	return result, nil
}

// discardCLI ends a sign-in that finished but may not be kept.
func (s *Service) discardCLI(ctx context.Context, cli CLILogin, owner uuid.UUID, id string, isNew bool) error {
	if isNew {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cliSignOutTimeout)
		defer cancel()
		return errors.Join(cli.SignOut(ctx, owner, id), cli.Remove(owner, id))
	}
	return s.SignOutCLI(ctx, owner, id)
}

// SignOutCLI signs the connection's CLI out and keeps the connection and its
// profiles.
func (s *Service) SignOutCLI(ctx context.Context, owner uuid.UUID, id string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cliSignOutTimeout)
	defer cancel()
	connection, err := s.store.GetConnection(ctx, owner, id)
	if err != nil {
		return err
	}
	if connection.Metadata.AuthType != AuthCLI {
		return ErrNotFound
	}
	cli := s.CLIs[connection.Metadata.Provider]
	if cli == nil {
		return ErrProviderUnavailable
	}
	if err := cli.SignOut(ctx, owner, id); err != nil {
		return err
	}
	return s.store.ReplaceConnection(ctx, owner, cliConnection(connection.Metadata.Provider, id, "", true))
}

// ProfileLogin returns the login directory a session on the profile needs, or
// "" when the profile does not run on a CLI sign-in.
func (s *Service) ProfileLogin(ctx context.Context, owner uuid.UUID, profileID string) (string, error) {
	if len(s.CLIs) == 0 || owner == uuid.Nil || !ValidID(profileID) {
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
	cli := s.CLIs[connection.Provider]
	if cli == nil || connection.NeedsSignIn {
		return "", nil
	}
	return cli.LoginDir(owner, connection.ID)
}
