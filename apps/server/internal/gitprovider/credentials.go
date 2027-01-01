package gitprovider

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
)

type connectionKey struct{}

// WithConnection pins every Git lookup for this operation, including sandbox
// secrets and PR lookups. An explicitly empty ID means anonymous access.
func WithConnection(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, connectionKey{}, id)
}

func (c Connection) Usable(now time.Time) bool {
	return c.Status != StatusInvalid && (c.ExpiresAt == nil || c.ExpiresAt.After(now))
}

// SelectConnection resolves an omitted ID once, before persisting a project.
// An explicit selection can never fall back to another matching account.
func (s *Service) SelectConnection(ctx context.Context, owner uuid.UUID, remote string, selection *string) (string, error) {
	if selection != nil && *selection == "" {
		return "", nil
	}
	if remote == "" && selection == nil {
		return "", nil
	}
	u, err := url.Parse(remote)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return "", ErrInvalidHost
	}
	c, err := s.selectAccount(ctx, owner, u.Host, "", selection)
	if selection == nil && errors.Is(err, ErrNotConnected) {
		return "", nil
	}
	return c.ID, err
}

func (s *Service) selectAccount(ctx context.Context, owner uuid.UUID, host string, kind Kind, selection *string) (Connection, error) {
	if selection != nil && *selection == "" {
		return Connection{}, ErrNotConnected
	}
	list, err := s.Connections(ctx, owner)
	if err != nil {
		return Connection{}, err
	}
	var match Connection
	n := 0
	for _, c := range list {
		if selection != nil && *selection != c.ID {
			continue
		}
		if kind != "" && c.Provider != kind || host != "" && !strings.EqualFold(c.Host, host) {
			continue
		}
		if !c.Usable(s.now()) {
			continue
		}
		if c.Default || selection != nil {
			return c, nil
		}
		n++
		match = c
	}
	if selection != nil {
		return Connection{}, ErrUnavailableConnection
	}
	if n == 0 {
		return Connection{}, ErrNotConnected
	}
	if n > 1 {
		return Connection{}, ErrAmbiguous
	}
	return match, nil
}

func (s *Service) selected(ctx context.Context, owner uuid.UUID, host string, kind Kind) (Connection, error) {
	if id, ok := ctx.Value(connectionKey{}).(string); ok {
		return s.selectAccount(ctx, owner, host, kind, &id)
	}
	return s.selectAccount(ctx, owner, host, kind, nil)
}

func (s *Service) token(ctx context.Context, owner uuid.UUID, host string) (Provider, string, bool, error) {
	if host == "" {
		return nil, "", false, ErrNotConnected
	}
	return s.credential(ctx, owner, host, "")
}

func (s *Service) tokenFor(ctx context.Context, owner uuid.UUID, p Provider) (Provider, string, bool, error) {
	return s.credential(ctx, owner, "", p.Kind())
}

func (s *Service) credential(ctx context.Context, owner uuid.UUID, host string, kind Kind) (Provider, string, bool, error) {
	c, err := s.selected(ctx, owner, host, kind)
	if err != nil {
		return nil, "", false, err
	}
	r, err := s.record(ctx, owner, c.Provider, c.ID)
	if err != nil || r.Status == StatusInvalid || r.Host != c.Host {
		return nil, "", false, ErrUnavailableConnection
	}
	p, err := s.registry.Get(c.Provider)
	if err != nil {
		return nil, "", false, err
	}
	scoped, _, err := scopeProvider(p, r.Host)
	if err != nil {
		return nil, "", false, err
	}
	plain, err := s.aead.Open(nil, nil, r.SealedToken, r.aad())
	if err != nil {
		return nil, "", false, fmt.Errorf("decrypt %s token: check MOBIUS_SERVER_SECRET_TOKEN", scoped.Name())
	}
	return scoped, string(plain), r.Managed, nil
}
