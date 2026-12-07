package llm

import (
	"context"
	"errors"

	"github.com/google/uuid"
)

var (
	ErrUnsupportedProvider = errors.New("unsupported API key provider")
	ErrProviderRejected    = errors.New("provider rejected the API key")
	ErrProviderUnavailable = errors.New("provider credential validation unavailable")
)

type APIKeyValidator interface {
	ValidateAPIKey(ctx context.Context, provider, key string) error
}

// APIKeyInput identifies the connection and supplies its new secret.
type APIKeyInput struct {
	ID       string
	Name     string
	Provider string
	Replace  bool
	Key      string `json:"-"`
}

// Service is the internal SDK for managing and resolving an account's LLM configuration.
// Callers pass the owner ID from a trusted source, such as an authenticated principal.
type Service struct {
	store     Store
	validator APIKeyValidator
	chatGPT   ChatGPTAuthenticator
}

var _ ProfileResolver = (*Service)(nil)

func NewService(store Store, validator APIKeyValidator, chatGPT ChatGPTAuthenticator) *Service {
	return &Service{store: store, validator: validator, chatGPT: chatGPT}
}

// SaveAPIKey validates a key before changing the saved connection.
func (s *Service) SaveAPIKey(ctx context.Context, owner uuid.UUID, input APIKeyInput) (ConnectionMetadata, error) {
	if owner == uuid.Nil || !ValidID(input.ID) || !ValidToken(input.Key) || (input.Name != "" && !ValidName(input.Name)) {
		return ConnectionMetadata{}, ErrInvalidConnection
	}
	if s.validator == nil {
		return ConnectionMetadata{}, ErrProviderUnavailable
	}
	if err := s.validator.ValidateAPIKey(ctx, input.Provider, input.Key); err != nil {
		return ConnectionMetadata{}, err
	}
	metadata := ConnectionMetadata{ID: input.ID, Name: input.Name, Provider: input.Provider, AuthType: AuthAPIKey}
	save := s.store.SaveConnection
	if input.Replace {
		save = s.store.ReplaceConnection
	}
	if err := save(ctx, owner, Connection{Metadata: metadata, APIKey: input.Key}); err != nil {
		return ConnectionMetadata{}, err
	}
	return metadata, nil
}

func (s *Service) ListConnections(ctx context.Context, owner uuid.UUID) ([]ConnectionMetadata, error) {
	return s.store.ListConnections(ctx, owner)
}

func (s *Service) DeleteConnection(ctx context.Context, owner uuid.UUID, id string) error {
	return s.store.DeleteConnection(ctx, owner, id)
}

func (s *Service) SaveProfile(ctx context.Context, owner uuid.UUID, profile Profile) error {
	return s.store.SaveProfile(ctx, owner, profile)
}

func (s *Service) UpdateProfile(ctx context.Context, owner uuid.UUID, profile Profile) error {
	return s.store.UpdateProfile(ctx, owner, profile)
}

func (s *Service) ListProfiles(ctx context.Context, owner uuid.UUID) ([]Profile, error) {
	return s.store.ListProfiles(ctx, owner)
}

func (s *Service) GetProfile(ctx context.Context, owner uuid.UUID, id string) (Profile, error) {
	return s.store.GetProfile(ctx, owner, id)
}

func (s *Service) DeleteProfile(ctx context.Context, owner uuid.UUID, id string) error {
	return s.store.DeleteProfile(ctx, owner, id)
}

// ResolveProfile reads the saved model settings and resolves a credential for the run.
func (s *Service) ResolveProfile(ctx context.Context, owner uuid.UUID, id string) (ResolvedProfile, error) {
	resolved, err := s.store.ResolveProfile(ctx, owner, id)
	if err == nil && resolved.Connection.Metadata.Provider == ProviderChatGPT {
		resolved.Connection, err = s.ChatGPTConnection(ctx, owner, resolved.Connection.Metadata.ID)
	}
	if err != nil {
		return ResolvedProfile{}, err
	}
	return resolved, nil
}
