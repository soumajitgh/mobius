package identity

import (
	"context"
	"crypto/rand"
	"errors"
	"math/big"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	pairingAlphabet       = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"
	pairingCodeLength     = 8
	pairingTTL            = 5 * time.Minute
	pairingReuseThreshold = 2 * time.Minute
	maxPairingCodes       = 64
)

// PairingCode is a short-lived, single-use code displayed in the admin
// dashboard so a mobile device can pair without typing credentials.
type PairingCode struct {
	Code      string
	ExpiresAt time.Time
}

type pairingEntry struct {
	session   uuid.UUID
	formatted string
	expiresAt time.Time
}

type pairingStore struct {
	mu        sync.Mutex
	byDigest  map[string]pairingEntry
	bySession map[uuid.UUID]string
}

func newPairingStore() *pairingStore {
	return &pairingStore{
		byDigest:  make(map[string]pairingEntry),
		bySession: make(map[uuid.UUID]string),
	}
}

func (ps *pairingStore) pruneLocked(now time.Time) {
	for digest, entry := range ps.byDigest {
		if !now.Before(entry.expiresAt) {
			delete(ps.byDigest, digest)
			if ps.bySession[entry.session] == digest {
				delete(ps.bySession, entry.session)
			}
		}
	}
}

func (ps *pairingStore) issue(session uuid.UUID, rotate bool, now time.Time) (PairingCode, error) {
	ps.mu.Lock()
	defer ps.mu.Unlock()

	ps.pruneLocked(now)

	if !rotate {
		if existingDigest, ok := ps.bySession[session]; ok {
			if entry, exists := ps.byDigest[existingDigest]; exists && entry.expiresAt.Sub(now) > pairingReuseThreshold {
				return PairingCode{Code: entry.formatted, ExpiresAt: entry.expiresAt}, nil
			}
		}
	}

	if oldDigest, ok := ps.bySession[session]; ok {
		delete(ps.byDigest, oldDigest)
		delete(ps.bySession, session)
	}

	// Evict oldest entry if the map is at capacity.
	if len(ps.byDigest) >= maxPairingCodes {
		var oldestDigest string
		var oldestTime time.Time
		for d, e := range ps.byDigest {
			if oldestDigest == "" || e.expiresAt.Before(oldestTime) {
				oldestDigest = d
				oldestTime = e.expiresAt
			}
		}
		if oldestDigest != "" {
			oldEntry := ps.byDigest[oldestDigest]
			delete(ps.byDigest, oldestDigest)
			if ps.bySession[oldEntry.session] == oldestDigest {
				delete(ps.bySession, oldEntry.session)
			}
		}
	}

	raw, err := generatePairingCode()
	if err != nil {
		return PairingCode{}, err
	}
	formatted := formatPairingCode(raw)
	digest := digestToken(raw)
	expiresAt := now.Add(pairingTTL)

	ps.byDigest[digest] = pairingEntry{
		session:   session,
		formatted: formatted,
		expiresAt: expiresAt,
	}
	ps.bySession[session] = digest

	return PairingCode{Code: formatted, ExpiresAt: expiresAt}, nil
}

func (ps *pairingStore) consume(raw string, now time.Time) (uuid.UUID, bool) {
	normalized, ok := normalizePairingCode(raw)
	if !ok {
		return uuid.Nil, false
	}
	digest := digestToken(normalized)

	ps.mu.Lock()
	defer ps.mu.Unlock()

	ps.pruneLocked(now)

	entry, exists := ps.byDigest[digest]
	if !exists {
		return uuid.Nil, false
	}
	delete(ps.byDigest, digest)
	if ps.bySession[entry.session] == digest {
		delete(ps.bySession, entry.session)
	}
	if !now.Before(entry.expiresAt) {
		return uuid.Nil, false
	}
	return entry.session, true
}

func (ps *pairingStore) revokeSession(session uuid.UUID) {
	ps.mu.Lock()
	defer ps.mu.Unlock()

	if digest, ok := ps.bySession[session]; ok {
		delete(ps.byDigest, digest)
		delete(ps.bySession, session)
	}
}

func generatePairingCode() (string, error) {
	limit := big.NewInt(int64(len(pairingAlphabet)))
	var b strings.Builder
	b.Grow(pairingCodeLength)
	for range pairingCodeLength {
		n, err := rand.Int(rand.Reader, limit)
		if err != nil {
			return "", err
		}
		b.WriteByte(pairingAlphabet[n.Int64()])
	}
	return b.String(), nil
}

func formatPairingCode(raw string) string {
	if len(raw) == pairingCodeLength {
		return raw[:4] + "-" + raw[4:]
	}
	return raw
}

func normalizePairingCode(raw string) (string, bool) {
	var b strings.Builder
	b.Grow(pairingCodeLength)
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if ch == '-' || ch == ' ' || ch == '\t' || ch == '\n' || ch == '\r' {
			continue
		}
		if ch >= 'a' && ch <= 'z' {
			ch -= 'a' - 'A'
		}
		if strings.IndexByte(pairingAlphabet, ch) < 0 {
			return "", false
		}
		b.WriteByte(ch)
		if b.Len() > pairingCodeLength {
			return "", false
		}
	}
	if b.Len() != pairingCodeLength {
		return "", false
	}
	return b.String(), true
}

// IssuePairingCode returns an active pairing code for an admin session,
// rotating it when rotate is true or the current code is close to expiry.
func (s *Service) IssuePairingCode(p Principal, rotate bool) (PairingCode, error) {
	if p.User.Role != "admin" || !p.User.IsActive || p.Session == uuid.Nil {
		return PairingCode{}, ErrDenied
	}
	return s.pairing.issue(p.Session, rotate, time.Now())
}

// RedeemPairingCode consumes a single-use pairing code and opens a fresh
// authenticated session for the paired device.
func (s *Service) RedeemPairingCode(ctx context.Context, rawCode, agent, ip string) (pair Pair, err error) {
	defer func() { s.log.Infow("device pairing attempt", "success", err == nil, "ip", ip) }()

	if strings.TrimSpace(rawCode) == "" {
		return Pair{}, Fields{"code": "required"}
	}

	issuingSession, ok := s.pairing.consume(rawCode, time.Now())
	if !ok {
		return Pair{}, ErrDenied
	}

	account, err := s.repo.Current(ctx, issuingSession)
	if err != nil {
		if errors.Is(err, ErrDenied) {
			return Pair{}, ErrDenied
		}
		return Pair{}, err
	}
	if !account.IsActive || account.Role != "admin" {
		return Pair{}, ErrDenied
	}

	creds, err := s.repo.ByEmail(ctx, account.Email)
	if err != nil {
		if errors.Is(err, ErrMissing) {
			return Pair{}, ErrDenied
		}
		return Pair{}, err
	}

	sid := uuid.New()
	token := randomToken()
	if err := s.repo.Open(ctx, creds, sid, digestToken(token), agent, ip, DeviceKindMobile, ""); err != nil {
		return Pair{}, err
	}
	return s.pair(Principal{creds.Account, sid}, token)
}

type ownerLookup interface {
	Owner(context.Context) (Account, error)
}

// DevAutolink opens a session for the sole owner account without a pairing
// code. Callers must only invoke this in development when MOBIUS_DEV_AUTOLINK
// is explicitly enabled.
func (s *Service) DevAutolink(ctx context.Context, agent, ip string) (pair Pair, err error) {
	defer func() { s.log.Infow("dev autolink attempt", "success", err == nil, "ip", ip) }()

	lookup, ok := s.repo.(ownerLookup)
	if !ok {
		return Pair{}, ErrDenied
	}
	account, err := lookup.Owner(ctx)
	if err != nil {
		if errors.Is(err, ErrMissing) {
			return Pair{}, ErrDenied
		}
		return Pair{}, err
	}
	if !account.IsActive || account.Role != "admin" {
		return Pair{}, ErrDenied
	}

	creds, err := s.repo.ByEmail(ctx, account.Email)
	if err != nil {
		if errors.Is(err, ErrMissing) {
			return Pair{}, ErrDenied
		}
		return Pair{}, err
	}

	sid := uuid.New()
	token := randomToken()
	if err := s.repo.Open(ctx, creds, sid, digestToken(token), agent, ip, DeviceKindMobile, ""); err != nil {
		return Pair{}, err
	}
	return s.pair(Principal{creds.Account, sid}, token)
}
