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
