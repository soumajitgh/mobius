package identity

import "context"

func (s *Service) Initialized(ctx context.Context) (bool, error) { return s.repo.Initialized(ctx) }
func (s *Service) Bootstrap(c context.Context, i BootstrapInput) error {
	initialized, e := s.Initialized(c)
	if e != nil {
		return e
	}
	if initialized {
		return ErrConflict
	}
	i.Email = normalizeEmail(i.Email)
	if e := validate(s.v, i); e != nil {
		return e
	}
	account := AccountInput{Name: "Administrator", Email: i.Email}
	e = s.repo.Bootstrap(c, newCredentials(account, "admin", s.passwords.Hash(i.Password)))
	if e == nil {
		s.log.Info("onboarding completed")
	}
	return e
}

// SyncRootUser ensures the configured root administrator exists, is active with admin role,
// and matches the provided password, marking the instance initialized if needed.
func (s *Service) SyncRootUser(c context.Context, i BootstrapInput) (SyncAction, error) {
	i.Email = normalizeEmail(i.Email)
	if e := validate(s.v, i); e != nil {
		return SyncUnchanged, e
	}
	action, e := s.repo.SyncRoot(
		c,
		i.Email,
		"Administrator",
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
