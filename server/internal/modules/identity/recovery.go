package identity

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"strings"
	"sync"
	"time"
)

const RecoveryTTL = 5 * time.Minute

// One owner per installation. Only the latest verified request can reset it.
type passwordRecovery struct {
	mu      sync.Mutex
	digest  string
	expires time.Time
}

func (p *passwordRecovery) clear() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.digest = ""
}

func (s *Service) BeginRecovery(secret string) (string, error) {
	expected := base64.StdEncoding.EncodeToString(s.tokens.key)
	if expected == "" || subtle.ConstantTimeCompare([]byte(expected), []byte(strings.TrimSpace(secret))) != 1 {
		return "", ErrDenied
	}
	ticket := randomToken()
	p := &s.recovery
	p.mu.Lock()
	defer p.mu.Unlock()
	p.digest = digestToken(ticket)
	p.expires = time.Now().Add(RecoveryTTL)
	return ticket, nil
}

func (p *passwordRecovery) check(ticket string, consume bool) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !time.Now().Before(p.expires) || subtle.ConstantTimeCompare([]byte(p.digest), []byte(digestToken(ticket))) != 1 {
		return false
	}
	if consume {
		p.digest = ""
	}
	return true
}

func (s *Service) CanResetPassword(ticket string) bool {
	return s.recovery.check(ticket, false)
}

func (s *Service) ResetPassword(ctx context.Context, ticket, password, confirmation string) error {
	if !s.CanResetPassword(ticket) {
		return ErrDenied
	}
	if password != confirmation {
		return Fields{"password_confirmation": "eqfield"}
	}
	input := UpdateAccountInput{Password: &password}
	if err := validate(s.v, input); err != nil {
		return err
	}
	owner, err := s.Owner(ctx)
	if err != nil {
		return err
	}
	if !s.recovery.check(ticket, true) {
		return ErrDenied
	}
	return s.Update(ctx, owner.ID, input)
}
