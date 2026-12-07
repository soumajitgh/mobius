package llm

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
)

// AuthType identifies the secret carried by a provider connection.
type AuthType string

const (
	AuthAPIKey AuthType = "api_key"
	AuthOAuth  AuthType = "oauth"
)

// ConnectionMetadata describes a connection without exposing its secret.
type ConnectionMetadata struct {
	ID          string
	Name        string
	Provider    string
	AuthType    AuthType
	NeedsSignIn bool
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

// Connection contains exactly one secret matching Metadata.AuthType.
type Connection struct {
	Metadata ConnectionMetadata
	APIKey   string       `json:"-"`
	OAuth    *OAuthTokens `json:"-"`
}

// ErrNotFound indicates that the resource does not exist for the given owner.
var ErrNotFound = errors.New("LLM resource not found")

// ErrInvalidConnection indicates that a connection or its owner failed validation.
var ErrInvalidConnection = errors.New("invalid provider connection")

var ErrConnectionActive = errors.New("sign out of the provider before removing the connection")

// Store scopes all operations to one Mobius account. Callers supply the owner ID
// from a trusted source. Implementations reject a zero owner ID.
type Store interface {
	ProfileStore
	ChatGPTStore

	// SaveConnection creates or replaces the owner's connection. A referenced connection
	// cannot change provider or authentication type. ChatGPT sessions use UpdateChatGPT.
	SaveConnection(ctx context.Context, ownerID uuid.UUID, connection Connection) error

	ReplaceConnection(ctx context.Context, ownerID uuid.UUID, connection Connection) error

	// ListConnections returns the owner's connection metadata.
	ListConnections(ctx context.Context, ownerID uuid.UUID) ([]ConnectionMetadata, error)

	// GetConnection returns the owner's connection and its secret, or ErrNotFound.
	GetConnection(ctx context.Context, ownerID uuid.UUID, id string) (Connection, error)

	// DeleteConnection removes an unreferenced connection or returns ErrNotFound or ErrConnectionInUse.
	DeleteConnection(ctx context.Context, ownerID uuid.UUID, id string) error
}
