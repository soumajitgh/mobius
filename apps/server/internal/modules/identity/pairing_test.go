package identity

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"
)

type stubPairingRepo struct {
	account       Account
	creds         Credentials
	activeSession uuid.UUID
	opened        int
	closed        int
}

func (r *stubPairingRepo) Initialized(context.Context) (bool, error) { return true, nil }
func (r *stubPairingRepo) OnboardingCompleted(context.Context) (bool, error) {
	return true, nil
}
func (r *stubPairingRepo) CompleteOnboarding(context.Context) error { return nil }
func (r *stubPairingRepo) Bootstrap(context.Context, Credentials) error {
	return nil
}
func (r *stubPairingRepo) SyncRoot(context.Context, string, string, func() string, func(string) (bool, bool)) (SyncAction, error) {
	return SyncUnchanged, nil
}
func (r *stubPairingRepo) Update(context.Context, uuid.UUID, Changes) error { return nil }
func (r *stubPairingRepo) ByEmail(_ context.Context, email string) (Credentials, error) {
	if email != r.creds.Email {
		return Credentials{}, ErrMissing
	}
	return r.creds, nil
}
func (r *stubPairingRepo) Open(context.Context, Credentials, uuid.UUID, string, string, string, string, string) error {
	r.opened++
	return nil
}
func (r *stubPairingRepo) Current(_ context.Context, session uuid.UUID) (Account, error) {
	if session != r.activeSession {
		return Account{}, ErrDenied
	}
	return r.account, nil
}
func (r *stubPairingRepo) Owner(context.Context) (Account, error) {
	return r.account, nil
}
func (r *stubPairingRepo) Rotate(context.Context, string, string) (Principal, error) {
	return Principal{}, ErrDenied
}
func (r *stubPairingRepo) Close(_ context.Context, session uuid.UUID) error {
	if session == r.activeSession {
		r.activeSession = uuid.Nil
	}
	r.closed++
	return nil
}
func (r *stubPairingRepo) ListSessions(context.Context, uuid.UUID) ([]Device, error) {
	return nil, nil
}
func (r *stubPairingRepo) RenameSession(context.Context, uuid.UUID, uuid.UUID, string) error {
	return nil
}
func (r *stubPairingRepo) RevokeSession(context.Context, uuid.UUID, uuid.UUID) error {
	return nil
}
func (r *stubPairingRepo) SetDeviceModel(context.Context, uuid.UUID, string) error {
	return nil
}
func (r *stubPairingRepo) TouchSession(context.Context, uuid.UUID, time.Time, string) error {
	return nil
}

func TestPairingLifecycle(t *testing.T) {
	adminSession := uuid.New()
	account := Account{
		ID:       uuid.New(),
		Name:     "Admin",
		Email:    "admin@example.com",
		Role:     "admin",
		IsActive: true,
	}
	repo := &stubPairingRepo{
		account:       account,
		creds:         Credentials{Account: account, PasswordHash: "hash"},
		activeSession: adminSession,
	}
	svc := New(repo, []byte(randomToken()), zap.NewNop().Sugar())
	principal := Principal{User: account, Session: adminSession}

	first, err := svc.IssuePairingCode(principal, false)
	if err != nil {
		t.Fatalf("IssuePairingCode: %v", err)
	}
	if len(first.Code) != 9 || first.Code[4] != '-' {
		t.Fatalf("unexpected pairing code format: %q", first.Code)
	}

	// Reuses fresh code when rotate is false.
	reused, err := svc.IssuePairingCode(principal, false)
	if err != nil {
		t.Fatalf("IssuePairingCode reuse: %v", err)
	}
	if reused.Code != first.Code {
		t.Fatalf("expected reused code %q, got %q", first.Code, reused.Code)
	}

	// Rotates when rotate is true and invalidates the old code.
	rotated, err := svc.IssuePairingCode(principal, true)
	if err != nil {
		t.Fatalf("IssuePairingCode rotate: %v", err)
	}
	if rotated.Code == first.Code {
		t.Fatalf("expected rotated code to differ from %q", first.Code)
	}
	if _, err := svc.RedeemPairingCode(context.Background(), first.Code, "Mobius-iOS", "127.0.0.1"); !errors.Is(err, ErrDenied) {
		t.Fatalf("expected old code to be rejected, got %v", err)
	}

	// Redeeming works with lowercase and without dashes.
	normalizedInput := strings.ToLower(strings.ReplaceAll(rotated.Code, "-", " "))
	pair, err := svc.RedeemPairingCode(context.Background(), normalizedInput, "Mobius-iOS", "127.0.0.1")
	if err != nil {
		t.Fatalf("RedeemPairingCode: %v", err)
	}
	if pair.Access == "" || pair.Refresh == "" {
		t.Fatal("expected non-empty token pair")
	}
	if repo.opened != 1 {
		t.Fatalf("expected 1 opened session, got %d", repo.opened)
	}

	// Single-use: second redemption must fail.
	if _, err := svc.RedeemPairingCode(context.Background(), rotated.Code, "Mobius-iOS", "127.0.0.1"); !errors.Is(err, ErrDenied) {
		t.Fatalf("expected consumed code to be rejected, got %v", err)
	}

	// Logout revokes pending pairing code.
	pending, err := svc.IssuePairingCode(principal, false)
	if err != nil {
		t.Fatalf("IssuePairingCode before logout: %v", err)
	}
	if err := svc.Logout(context.Background(), principal); err != nil {
		t.Fatalf("Logout: %v", err)
	}
	if _, err := svc.RedeemPairingCode(context.Background(), pending.Code, "Mobius-iOS", "127.0.0.1"); !errors.Is(err, ErrDenied) {
		t.Fatalf("expected code after logout to be rejected, got %v", err)
	}
}

func TestPairingStoreExpiry(t *testing.T) {
	ps := newPairingStore()
	session := uuid.New()
	now := time.Now()

	issued, err := ps.issue(session, false, now)
	if err != nil {
		t.Fatalf("issue: %v", err)
	}
	if _, ok := ps.consume(issued.Code, now.Add(pairingTTL+time.Second)); ok {
		t.Fatal("expected expired pairing code to be rejected")
	}
}

func TestDevAutolink(t *testing.T) {
	account := Account{
		ID:       uuid.New(),
		Name:     "Admin",
		Email:    "admin@example.com",
		Role:     "admin",
		IsActive: true,
	}
	repo := &stubPairingRepo{
		account: account,
		creds:   Credentials{Account: account, PasswordHash: "hash"},
	}
	svc := New(repo, []byte(randomToken()), zap.NewNop().Sugar())

	pair, err := svc.DevAutolink(context.Background(), "Mobius-iOS", "127.0.0.1")
	if err != nil {
		t.Fatalf("DevAutolink: %v", err)
	}
	if pair.Access == "" || pair.Refresh == "" {
		t.Fatal("expected non-empty token pair")
	}
	if repo.opened != 1 {
		t.Fatalf("expected 1 opened session, got %d", repo.opened)
	}
}
