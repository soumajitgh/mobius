package llm

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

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
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	ConnectionID    string   `json:"connection_id"`
	Model           string   `json:"model"`
	Temperature     *float64 `json:"temperature,omitempty"`
	MaxOutputTokens int      `json:"max_output_tokens,omitempty"`
}

func (p Profile) Valid() bool {
	return ValidID(p.ID) && ValidID(p.ConnectionID) && modelID.MatchString(p.Model) &&
		len(p.Name) <= 128 && p.Name != "" && utf8.ValidString(p.Name) && strings.TrimSpace(p.Name) == p.Name &&
		strings.IndexFunc(p.Name, unicode.IsControl) == -1 && p.MaxOutputTokens >= 0 &&
		(p.Temperature == nil || *p.Temperature >= 0 && *p.Temperature <= 2)
}

// ResolvedProfile is for trusted runtime callers that need the selected secret.
type ResolvedProfile struct {
	Profile    Profile
	Connection Connection `json:"-"`
}

// ProfileResolver is the read-only capability handed to a runtime that selects profiles.
type ProfileResolver interface {
	ResolveProfile(ctx context.Context, ownerID uuid.UUID, id string) (ResolvedProfile, error)
}

type ProfileStore interface {
	ProfileResolver
	SaveProfile(ctx context.Context, ownerID uuid.UUID, profile Profile) error
	ListProfiles(ctx context.Context, ownerID uuid.UUID) ([]Profile, error)
	GetProfile(ctx context.Context, ownerID uuid.UUID, id string) (Profile, error)
	DeleteProfile(ctx context.Context, ownerID uuid.UUID, id string) error
}
