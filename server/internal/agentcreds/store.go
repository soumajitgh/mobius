// Package agentcreds defines the storage contract for agent provider connections.
package agentcreds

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

// Metadata describes a connection without exposing its secret.
type Metadata struct {
	ID       string
	Provider string
	AuthType AuthType
}

// OAuthTokens holds stored OAuth credentials. RefreshToken may be empty and a
// zero ExpiresAt means the provider did not supply an expiry.
type OAuthTokens struct {
	AccessToken  string
	RefreshToken string
	ExpiresAt    time.Time
}

// Connection contains exactly one secret matching Metadata.AuthType.
type Connection struct {
	Metadata Metadata
	APIKey   string       `json:"-"`
	OAuth    *OAuthTokens `json:"-"`
}

// ErrNotFound indicates that the connection does not exist for the given owner.
var ErrNotFound = errors.New("provider connection not found")

// ErrInvalid indicates that a connection or its owner failed validation.
var ErrInvalid = errors.New("invalid provider connection")

// Store scopes all operations to one Mobius account. Callers supply the owner ID
// from a trusted source. Implementations reject a zero owner ID.
type Store interface {
	// Save creates or replaces the owner's connection with the same ID.
	Save(ctx context.Context, ownerID uuid.UUID, connection Connection) error

	// List returns the owner's connection metadata.
	List(ctx context.Context, ownerID uuid.UUID) ([]Metadata, error)

	// Get returns the owner's connection and its secret, or ErrNotFound.
	Get(ctx context.Context, ownerID uuid.UUID, id string) (Connection, error)

	// Delete removes the owner's connection or returns ErrNotFound.
	Delete(ctx context.Context, ownerID uuid.UUID, id string) error
}
