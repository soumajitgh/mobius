package llm

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
)

// AuthType identifies how a provider connection authenticates.
type AuthType string

const (
	AuthAPIKey AuthType = "api_key"
	AuthOAuth  AuthType = "oauth"
	AuthNone   AuthType = "none"
	// AuthCLI connections hold no secret: a provider's CLI keeps its own sign-in.
	AuthCLI AuthType = "cli"
)

const (
	ProviderOllama           = "ollama"
	ProviderOpenAICompatible = "openai-compatible"
)

// ConnectionMetadata describes a connection without exposing its secret.
type ConnectionMetadata struct {
	ID                 string
	Name               string
	Provider           string
	AuthType           AuthType
	NeedsSignIn        bool
	EnvironmentManaged bool
	Disabled           bool
}

// RunsSessions reports whether sessions can currently authenticate with the
// connection. Whether a harness supports its provider is a separate question.
func (c ConnectionMetadata) RunsSessions() bool {
	return (c.AuthType == AuthAPIKey || c.AuthType == AuthCLI) && !c.Disabled && !c.NeedsSignIn
}

// OAuthTokens holds stored OAuth credentials. RefreshToken may be empty and a
// zero ExpiresAt means the provider did not supply an expiry.
type OAuthTokens struct {
	AccessToken  string
	RefreshToken string
	ExpiresAt    time.Time

	ClientID          string    `json:",omitempty"`
	Subject           string    `json:",omitempty"`
	Email             string    `json:",omitempty"`
	IDToken           string    `json:",omitempty"`
	Scope             string    `json:",omitempty"`
	EarliestRefreshAt time.Time `json:",omitzero"`
}

// Connection carries provider configuration and the secret required by its authentication type.
type Connection struct {
	Metadata ConnectionMetadata
	// BaseURL is set by trusted server code for OpenAI-compatible or Ollama connections.
	BaseURL string       `json:"-"`
	APIKey  string       `json:"-"`
	OAuth   *OAuthTokens `json:"-"`
}

// ErrNotFound indicates that the resource does not exist for the given owner.
var ErrNotFound = errors.New("LLM resource not found")

// ErrInvalidConnection indicates that a connection or its owner failed validation.
var ErrInvalidConnection = errors.New("invalid provider connection")

var ErrConnectionManaged = errors.New("provider connection is managed by server environment variables")

var ErrConnectionActive = errors.New("sign out of the provider before removing the connection")

// Store scopes all operations to one Mobius account. Callers supply the owner ID
// from a trusted source. Implementations reject a zero owner ID.
type Store interface {
	ProfileStore
	SaveSelectedModel(ctx context.Context, owner uuid.UUID, profile Profile) error
	ChatGPTStore

	// SaveConnection creates or replaces the owner's connection. A referenced connection
	// cannot change provider or authentication type. ChatGPT sessions use UpdateChatGPT.
	SaveConnection(ctx context.Context, ownerID uuid.UUID, connection Connection) error

	// SaveConnectionWithProfiles also inserts starter profiles when the connection is new.
	// The count reflects profiles committed with this connection.
	SaveConnectionWithProfiles(ctx context.Context, ownerID uuid.UUID, connection Connection, starters []Profile) (int, error)

	// SyncEnvironmentKeysWithProfiles atomically reconciles server-managed connections and
	// inserts starter profiles for newly created environment connections.
	SyncEnvironmentKeysWithProfiles(ctx context.Context, ownerID uuid.UUID, desired []Connection, starters map[string][]Profile) error

	ReplaceConnection(ctx context.Context, ownerID uuid.UUID, connection Connection) error

	// ListConnections returns the owner's connection metadata.
	ListConnections(ctx context.Context, ownerID uuid.UUID) ([]ConnectionMetadata, error)

	// GetConnection returns the owner's connection and its secret, or ErrNotFound.
	GetConnection(ctx context.Context, ownerID uuid.UUID, id string) (Connection, error)

	// DeleteConnection removes an unreferenced connection or returns ErrNotFound or ErrConnectionInUse.
	DeleteConnection(ctx context.Context, ownerID uuid.UUID, id string) error
}
