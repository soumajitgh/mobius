package llm

import (
	"context"
	"errors"
	"regexp"
	"slices"

	"github.com/google/uuid"
)

var (
	ErrInvalidProfile  = errors.New("invalid LLM profile")
	ErrConnectionInUse = errors.New("provider connection is used by an LLM profile")
	modelID            = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._:/@-]{0,255}$`)
)

// Profile selects a model and a provider connection owned by the same account.
// A nil temperature and zero output limit let the provider use its defaults.
type Profile struct {
	Starred         bool     `json:"starred,omitempty"`
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	ConnectionID    string   `json:"connection_id"`
	Model           string   `json:"model"`
	Thinking        string   `json:"thinking,omitempty"`
	Temperature     *float64 `json:"temperature,omitempty"`
	MaxOutputTokens int      `json:"max_output_tokens,omitempty"`
}

func (p Profile) Valid() bool {
	return ValidID(p.ID) && ValidID(p.ConnectionID) && ValidModelID(p.Model) &&
		(ValidName(p.Name) || p.Name == p.Model) && (p.Thinking == "" || slices.Contains([]string{"low", "medium", "high", "xhigh"}, p.Thinking)) && p.MaxOutputTokens >= 0 &&
		(p.Temperature == nil || *p.Temperature >= 0 && *p.Temperature <= 2)
}

func ValidModelID(id string) bool { return modelID.MatchString(id) }

// ResolvedProfile is for trusted runtime callers that need the selected secret.
type ResolvedProfile struct {
	Profile    Profile
	Connection Connection `json:"-"`
}

// ProfileResolver is the read-only capability handed to a runtime that selects profiles.
type ProfileResolver interface {
	ResolveProfile(ctx context.Context, ownerID uuid.UUID, id string) (ResolvedProfile, error)
}

// DefaultProfileResolver reports an account's default LLM profile ID, or ""
// when none is configured.
type DefaultProfileResolver interface {
	DefaultProfile(ctx context.Context, ownerID uuid.UUID) (string, error)
}

type ProfileStore interface {
	PatchProfile(context.Context, uuid.UUID, string, ProfilePatch) error
	SetModelStar(context.Context, uuid.UUID, string, bool) error
	ProfileResolver
	DefaultProfileResolver
	SetDefaultProfile(ctx context.Context, ownerID uuid.UUID, id string) error
	SetThinking(ctx context.Context, owner uuid.UUID, id, model string, index int) error
	SaveProfile(ctx context.Context, ownerID uuid.UUID, profile Profile) error
	UpdateProfile(ctx context.Context, ownerID uuid.UUID, profile Profile) error
	ListProfiles(ctx context.Context, ownerID uuid.UUID) ([]Profile, error)
	GetProfile(ctx context.Context, ownerID uuid.UUID, id string) (Profile, error)
	DeleteProfile(ctx context.Context, ownerID uuid.UUID, id string) error
}

type ProfilePatch struct {
	Name, Thinking *string
	Starred        *bool
}

func (s *Service) PatchProfile(ctx context.Context, owner uuid.UUID, id string, p ProfilePatch) error {
	return s.store.PatchProfile(ctx, owner, id, p)
}
