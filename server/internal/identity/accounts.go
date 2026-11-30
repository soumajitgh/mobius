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
	Name, Email, Role, PasswordHash *string
	Active                          *bool
	Delete                          bool
}

func (c Changes) RevokesSessions() bool {
	return c.Delete || c.PasswordHash != nil || c.Role != nil || c.Active != nil
}

func newCredentials(i AccountInput, role, hash string) Credentials {
	return Credentials{Account: Account{ID: uuid.New(), Name: i.Name, Email: i.Email, Role: role, IsActive: true}, PasswordHash: hash}
}
func (s *Service) Create(c context.Context, i CreateAccountInput) error {
	i.normalize()
	if e := validate(s.v, i); e != nil {
		return e
	}
	u := newCredentials(i.AccountInput, i.Role, s.passwords.Hash(i.Password))
	e := s.repo.Create(c, u)
	if e == nil {
		s.log.Infow("account created", "user", u.ID, "role", u.Role)
	}
	return e
}
func (s *Service) List(c context.Context, limit, offset int) ([]Account, error) {
	return s.repo.List(c, limit, offset)
}
func (s *Service) Get(c context.Context, id uuid.UUID) (Account, error) {
	return s.repo.Get(c, id)
}
func (s *Service) Update(c context.Context, id uuid.UUID, i UpdateAccountInput, del bool) error {
	if i.Email != nil {
		*i.Email = normalizeEmail(*i.Email)
	}
	if i.Name != nil {
		*i.Name = strings.TrimSpace(*i.Name)
	}
	if e := validate(s.v, i); e != nil {
		return e
	}
	changes := Changes{Name: i.Name, Email: i.Email, Role: i.Role, Active: i.Active, Delete: del}
	if i.Password != nil {
		hash := s.passwords.Hash(*i.Password)
		changes.PasswordHash = &hash
	}
	e := s.repo.Update(c, id, changes)
	if e == nil {
		s.log.Infow("account updated", "user", id, "role_change", i.Role != nil, "active_change", i.Active != nil, "deleted", del, "sessions_revoked", changes.RevokesSessions())
	}
	return e
}
