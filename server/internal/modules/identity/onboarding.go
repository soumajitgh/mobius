package identity

import (
	"context"
	"strings"
)

func (s *Service) Initialized(ctx context.Context) (bool, error) { return s.repo.Initialized(ctx) }

// OnboardingCompleted reports whether the owner finished or skipped the setup
// steps that follow account creation.
func (s *Service) OnboardingCompleted(ctx context.Context) (bool, error) {
	if s.onboarded.Load() {
		return true, nil
	}
	completed, err := s.repo.OnboardingCompleted(ctx)
	if err == nil && completed {
		s.onboarded.Store(true)
	}
	return completed, err
}

// CompleteOnboarding opens the dashboard to the owner. Repeating it is harmless.
func (s *Service) CompleteOnboarding(ctx context.Context) error {
	if err := s.repo.CompleteOnboarding(ctx); err != nil {
		return err
	}
	s.onboarded.Store(true)
	s.log.Info("onboarding completed")
	return nil
}

// Bootstrap creates the installation's account, the first onboarding step.
func (s *Service) Bootstrap(c context.Context, i BootstrapInput) (Account, error) {
	initialized, e := s.Initialized(c)
	if e != nil {
		return Account{}, e
	}
	if initialized {
		return Account{}, ErrConflict
	}
	i.Name = strings.TrimSpace(i.Name)
	i.Email = normalizeEmail(i.Email)
	if e := validate(s.v, i); e != nil {
		return Account{}, e
	}
	creds := newCredentials(i.Name, i.Email, s.passwords.Hash(i.Password))
	if e = s.repo.Bootstrap(c, creds); e != nil {
		return Account{}, e
	}
	s.log.Info("administrator account created")
	if e = s.afterBootstrap(c); e != nil {
		return Account{}, e
	}
	return creds.Account, nil
}

// SyncRootUser ensures the configured root administrator exists, is active with admin role,
// and matches the provided password, marking the instance initialized if needed.
func (s *Service) SyncRootUser(c context.Context, i BootstrapInput) (SyncAction, error) {
	i.Name = strings.TrimSpace(i.Name)
	if i.Name == "" {
		i.Name = "Administrator"
	}
	i.Email = normalizeEmail(i.Email)
	if e := validate(s.v, i); e != nil {
		return SyncUnchanged, e
	}
	action, e := s.repo.SyncRoot(
		c,
		i.Email,
		i.Name,
		func() string { return s.passwords.Hash(i.Password) },
		func(existingHash string) (bool, bool) { return s.passwords.Verify(i.Password, existingHash) },
	)
	if e == nil {
		switch action {
		case SyncCreated:
			s.log.Infow("root user created", "email", i.Email)
		case SyncUpdated:
			s.log.Infow("root user synced", "email", i.Email)
		}
	}
	return action, e
}
