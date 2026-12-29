package identity

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"github.com/go-playground/validator/v10"
	"github.com/google/uuid"
	"go.uber.org/zap"
)

type Principal struct {
	User    Account
	Session uuid.UUID
}
type Pair struct {
	Access  string
	Refresh string
}

// SyncAction describes how SyncRoot reconciled a root account in storage.
type SyncAction uint8

const (
	SyncUnchanged SyncAction = iota
	SyncCreated
	SyncUpdated
)

type Repository interface {
	Initialized(context.Context) (bool, error)
	OnboardingCompleted(context.Context) (bool, error)
	CompleteOnboarding(context.Context) error
	Bootstrap(context.Context, Credentials) error
	SyncRoot(context.Context, string, string, func() string, func(string) (bool, bool)) (SyncAction, error)
	Update(context.Context, uuid.UUID, Changes) error
	ByEmail(context.Context, string) (Credentials, error)
	Open(context.Context, Credentials, uuid.UUID, string, string, string, string, string) error
	Owner(context.Context) (Account, error)
	Current(context.Context, uuid.UUID) (Account, error)
	Rotate(context.Context, string, string) (Principal, error)
	Close(context.Context, uuid.UUID) error
	ListSessions(context.Context, uuid.UUID) ([]Device, error)
	SetDeviceModel(context.Context, uuid.UUID, string) error
	RenameSession(context.Context, uuid.UUID, uuid.UUID, string) error
	RevokeSession(context.Context, uuid.UUID, uuid.UUID) error
	TouchSession(context.Context, uuid.UUID, time.Time, string) error
}
type Service struct {
	recovery       passwordRecovery
	repo           Repository
	passwords      *passwordHasher
	tokens         tokens
	dummy          string
	v              *validator.Validate
	log            *zap.SugaredLogger
	pairing        *pairingStore
	activity       *activityTracker
	afterBootstrap func(context.Context) error
	// onboarded caches the completed state, which never reverts.
	onboarded atomic.Bool
}

func New(r Repository, key []byte, log *zap.SugaredLogger, afterBootstrap ...func(context.Context) error) *Service {
	passwords := newPasswordHasher()
	return &Service{
		repo:      r,
		passwords: passwords,
		tokens:    tokens{key: key},
		dummy:     passwords.Hash(randomToken()),
		v:         newValidator(),
		log:       log,
		pairing:   newPairingStore(),
		activity:  newActivityTracker(),
		afterBootstrap: func(ctx context.Context) error {
			for _, hook := range afterBootstrap {
				if err := hook(ctx); err != nil {
					return err
				}
			}
			return nil
		},
	}
}
func (s *Service) Login(c context.Context, i LoginInput, agent, ip string, admin bool) (pair Pair, err error) {
	defer func() { s.log.Infow("sign-in attempt", "success", err == nil, "ip", ip, "admin_interface", admin) }()
	i.Email = normalizeEmail(i.Email)
	if e := validate(s.v, i); e != nil {
		return Pair{}, e
	}
	u, e := s.repo.ByEmail(c, i.Email)
	hash := u.PasswordHash
	if errors.Is(e, ErrMissing) {
		hash = s.dummy
	} else if e != nil {
		return Pair{}, e
	}
	valid, rehash := s.passwords.Verify(i.Password, hash)
	if !valid || !u.IsActive || admin && u.Role != "admin" {
		return Pair{}, ErrDenied
	}
	replacement := ""
	if rehash {
		replacement = s.passwords.Hash(i.Password)
	}
	sid := uuid.New()
	token := randomToken()
	kind := DeviceKindAPI
	if admin {
		kind = DeviceKindWeb
	}
	if e = s.repo.Open(c, u, sid, digestToken(token), agent, ip, kind, replacement); e != nil {
		return Pair{}, e
	}
	return s.pair(Principal{u.Account, sid}, token)
}
func (s *Service) pair(p Principal, refresh string) (Pair, error) {
	access, e := s.tokens.Sign(p.User.ID, p.Session, p.User.Role)
	return Pair{access, refresh}, e
}
func (s *Service) Refresh(c context.Context, raw string) (Pair, error) {
	next := randomToken()
	p, e := s.repo.Rotate(c, digestToken(raw), digestToken(next))
	if e != nil {
		if errors.Is(e, ErrReuse) {
			s.log.Warn("session revoked after refresh reuse")
			return Pair{}, ErrDenied
		}
		return Pair{}, e
	}
	return s.pair(p, next)
}

func (s *Service) Authenticate(c context.Context, raw string) (Principal, error) {
	claims, e := s.tokens.Parse(raw)
	if e != nil {
		return Principal{}, ErrDenied
	}
	u, e := s.repo.Current(c, claims.Session)
	if e != nil {
		return Principal{}, e
	}
	if !u.IsActive || u.ID.String() != claims.Subject || u.Role != claims.Role {
		return Principal{}, ErrDenied
	}
	return Principal{u, claims.Session}, nil
}

// CheckSession revalidates a principal for work that outlives its HTTP request.
func (s *Service) CheckSession(ctx context.Context, p Principal) error {
	u, err := s.repo.Current(ctx, p.Session)
	if err != nil {
		return err
	}
	if !u.IsActive || u.ID != p.User.ID || u.Role != p.User.Role {
		return ErrDenied
	}
	return nil
}
func (s *Service) Logout(c context.Context, p Principal) error {
	s.pairing.revokeSession(p.Session)
	s.activity.forget(p.Session)
	e := s.repo.Close(c, p.Session)
	if e == nil {
		s.log.Infow("logout and session revocation", "user", p.User.ID)
	}
	return e
}
