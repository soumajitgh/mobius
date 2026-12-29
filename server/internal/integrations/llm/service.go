package llm

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"
)

var (
	ErrUnsupportedProvider = errors.New("unsupported API key provider")
	ErrProviderRejected    = errors.New("provider rejected the API key")
	ErrProviderUnavailable = errors.New("provider credential validation unavailable")
)

type APIKeyValidator interface {
	ValidateAPIKey(ctx context.Context, provider, key string) ([]string, error)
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
	// ClearSessionModel detaches a removed model from sessions owned by this account.
	ClearSessionModel func(context.Context, uuid.UUID, string) error
	// CLIs signs in to subscriptions, by provider; a provider without one is
	// unavailable.
	CLIs      map[string]CLILogin
	catalogs  sync.Map // modelCacheKey -> *modelCacheEntry
	store     Store
	validator APIKeyValidator
	chatGPT   ChatGPTAuthenticator
}

var (
	_ ProfileResolver        = (*Service)(nil)
	_ DefaultProfileResolver = (*Service)(nil)
)

func NewService(store Store, validator APIKeyValidator, chatGPT ChatGPTAuthenticator) *Service {
	return &Service{store: store, validator: validator, chatGPT: chatGPT}
}

// SaveAPIKey validates a key before changing the saved connection.
func (s *Service) SaveAPIKey(ctx context.Context, owner uuid.UUID, input APIKeyInput) (ConnectionSaveResult, error) {
	if owner == uuid.Nil || !ValidID(input.ID) || !ValidToken(input.Key) || (input.Name != "" && !ValidName(input.Name)) {
		return ConnectionSaveResult{}, ErrInvalidConnection
	}
	if s.validator == nil {
		return ConnectionSaveResult{}, ErrProviderUnavailable
	}
	models, err := s.validator.ValidateAPIKey(ctx, input.Provider, input.Key)
	if err != nil {
		return ConnectionSaveResult{}, err
	}
	metadata := ConnectionMetadata{ID: input.ID, Name: input.Name, Provider: input.Provider, AuthType: AuthAPIKey}
	connection := Connection{Metadata: metadata, APIKey: input.Key}
	result := ConnectionSaveResult{ConnectionMetadata: metadata}
	if input.Replace {
		err = s.store.ReplaceConnection(ctx, owner, connection)
	} else {
		result.CreatedProfiles, err = s.store.SaveConnectionWithProfiles(ctx, owner, connection, StarterProfiles(metadata, models))
	}
	if err != nil {
		return ConnectionSaveResult{}, err
	}
	// Key validation may return only a partial catalog.
	s.catalogs.Delete(modelCacheKey{owner, input.ID})
	return result, nil
}

func (s *Service) ListConnections(ctx context.Context, owner uuid.UUID) ([]ConnectionMetadata, error) {
	return s.store.ListConnections(ctx, owner)
}

func (s *Service) DeleteConnection(ctx context.Context, owner uuid.UUID, id string) error {
	connection, err := s.store.GetConnection(ctx, owner, id)
	if err != nil {
		return err
	}
	if err := s.store.DeleteConnection(ctx, owner, id); err != nil {
		return err
	}
	s.catalogs.Delete(modelCacheKey{owner, id})
	if cli := s.CLIs[connection.Metadata.Provider]; cli != nil {
		return cli.Remove(owner, id)
	}
	return nil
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
	if err := s.store.DeleteProfile(ctx, owner, id); err != nil {
		return err
	}
	if s.ClearSessionModel != nil {
		return s.ClearSessionModel(ctx, owner, id)
	}
	return nil
}

func (s *Service) SetThinking(ctx context.Context, owner uuid.UUID, id, model string, index int) error {
	return s.store.SetThinking(ctx, owner, id, model, index)
}

func (s *Service) DefaultProfile(ctx context.Context, owner uuid.UUID) (string, error) {
	return s.store.DefaultProfile(ctx, owner)
}

func (s *Service) SetDefaultProfile(ctx context.Context, owner uuid.UUID, id string) error {
	err := s.store.SetDefaultProfile(ctx, owner, id)
	if !errors.Is(err, ErrNotFound) {
		return err
	}
	if err = s.saveSelectedModel(ctx, owner, id); err != nil {
		return err
	}
	return s.store.SetDefaultProfile(ctx, owner, id)
}

// SyncEnvironmentKeys reconciles server-managed connections and auto-seeds starter
// profiles for each newly added environment connection that passes provider validation.
func (s *Service) SyncEnvironmentKeys(ctx context.Context, owner uuid.UUID, desired []Connection) error {
	var starters map[string][]Profile
	if owner != uuid.Nil && len(desired) > 0 && s.validator != nil {
		existing, err := s.store.ListConnections(ctx, owner)
		if err != nil {
			return err
		}
		known := make(map[string]bool, len(existing))
		for _, c := range existing {
			known[c.ID] = true
		}
		var pending []Connection
		for _, c := range desired {
			if !known[c.Metadata.ID] {
				pending = append(pending, c)
			}
		}
		if len(pending) > 0 {
			starters = s.discoverEnvironmentStarters(ctx, pending)
		}
	}
	return s.store.SyncEnvironmentKeysWithProfiles(ctx, owner, desired, starters)
}

func (s *Service) discoverEnvironmentStarters(ctx context.Context, pending []Connection) map[string][]Profile {
	probeCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var (
		mu       sync.Mutex
		wg       sync.WaitGroup
		starters = make(map[string][]Profile, len(pending))
	)
	for _, c := range pending {
		wg.Add(1)
		go func(c Connection) {
			defer wg.Done()
			models, err := s.validateConnection(probeCtx, c)
			if err != nil {
				return
			}
			profiles := StarterProfiles(c.Metadata, models)
			if len(profiles) == 0 {
				return
			}
			mu.Lock()
			starters[c.Metadata.ID] = profiles
			mu.Unlock()
		}(c)
	}
	wg.Wait()
	return starters
}

func (s *Service) validateConnection(ctx context.Context, c Connection) ([]string, error) {
	if c.Metadata.Provider == ProviderOllama || c.Metadata.Provider == ProviderOpenAICompatible {
		if catalog, ok := s.validator.(interface {
			ListConnectionModels(context.Context, Connection) ([]string, error)
		}); ok {
			return catalog.ListConnectionModels(ctx, c)
		}
		return nil, ErrUnsupportedProvider
	}
	return s.validator.ValidateAPIKey(ctx, c.Metadata.Provider, c.APIKey)
}

func (s *Service) SetModelStar(ctx context.Context, owner uuid.UUID, id string, starred bool) error {
	err := s.store.SetModelStar(ctx, owner, id, starred)
	if !errors.Is(err, ErrNotFound) {
		return err
	}
	if err = s.saveSelectedModel(ctx, owner, id); err != nil {
		return err
	}
	return s.store.SetModelStar(ctx, owner, id, starred)
}
