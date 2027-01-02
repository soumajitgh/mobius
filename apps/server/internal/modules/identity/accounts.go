package identity

import (
	"context"
	"strings"
	"time"

	"github.com/google/uuid"
)

type Account struct {
	ID                            uuid.UUID
	Name, Email, Role             string
	GitAuthorName, GitAuthorEmail string
	IsActive                      bool
	LastLoginAt                   *time.Time
}

// GitIdentity returns the effective Git author name and email for commits made
// on behalf of this account, falling back to the account's name and email when
// no explicit override is configured.
func (a Account) GitIdentity() (name, email string) {
	name = a.GitAuthorName
	if name == "" {
		name = a.Name
	}
	email = a.GitAuthorEmail
	if email == "" {
		email = a.Email
	}
	return name, email
}

type Credentials struct {
	Account
	PasswordHash string `json:"-"`
}

// Changes contains validated account attributes. PasswordHash holds a PHC string.
type Changes struct {
	Name, Email, PasswordHash     *string
	GitAuthorName, GitAuthorEmail *string
}

func newCredentials(name, email, hash string) Credentials {
	return Credentials{Account: Account{ID: uuid.New(), Name: name, Email: email, Role: "admin", IsActive: true}, PasswordHash: hash}
}

// Owner returns the installation's sole active account.
func (s *Service) Owner(c context.Context) (Account, error) {
	return s.repo.Owner(c)
}

func (s *Service) Update(c context.Context, id uuid.UUID, i UpdateAccountInput) error {
	if i.Email != nil {
		*i.Email = normalizeEmail(*i.Email)
	}
	if i.Name != nil {
		*i.Name = strings.TrimSpace(*i.Name)
	}
	if i.GitAuthorName != nil {
		*i.GitAuthorName = strings.TrimSpace(*i.GitAuthorName)
	}
	if i.GitAuthorEmail != nil {
		*i.GitAuthorEmail = normalizeEmail(*i.GitAuthorEmail)
	}
	if e := validate(s.v, i); e != nil {
		return e
	}
	changes := Changes{
		Name:           i.Name,
		Email:          i.Email,
		GitAuthorName:  i.GitAuthorName,
		GitAuthorEmail: i.GitAuthorEmail,
	}
	if i.Password != nil {
		hash := s.passwords.Hash(*i.Password)
		changes.PasswordHash = &hash
	}
	e := s.repo.Update(c, id, changes)
	if e == nil {
		if changes.PasswordHash != nil {
			s.pairing.clear()
			s.recovery.clear()
			s.activity.clear()
		}
		s.log.Infow("account updated", "user", id, "sessions_revoked", changes.PasswordHash != nil)
	}
	return e
}
