package identity

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
)

type Account struct {
	ID                uuid.UUID
	Name, Email, Role string
	IsActive          bool
	LastLoginAt       *time.Time
}

type Credentials struct {
	Account
	PasswordHash string `json:"-"`
}

// Changes contains validated account attributes. PasswordHash holds a PHC string.
type Changes struct {
	Name, Email, PasswordHash *string
}

func newCredentials(email, hash string) Credentials {
	return Credentials{Account: Account{ID: uuid.New(), Name: "Administrator", Email: email, Role: "admin", IsActive: true}, PasswordHash: hash}
}

func (s *Service) Update(c context.Context, id uuid.UUID, i UpdateAccountInput) error {
	if i.Email != nil {
		*i.Email = normalizeEmail(*i.Email)
	}
	if i.Name != nil {
		*i.Name = strings.TrimSpace(*i.Name)
	}
	if e := validate(s.v, i); e != nil {
		return e
	}
	changes := Changes{Name: i.Name, Email: i.Email}
	if i.Password != nil {
		hash := s.passwords.Hash(*i.Password)
		changes.PasswordHash = &hash
	}
	e := s.repo.Update(c, id, changes)
	if e == nil {
		s.log.Infow("account updated", "user", id, "sessions_revoked", changes.PasswordHash != nil)
	}
	return e
}
