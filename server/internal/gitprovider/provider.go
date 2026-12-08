// Package gitprovider connects an owner's Git hosting accounts with access tokens
// and supplies scoped HTTP credentials for repository operations.
//
// Each owner can save one token per provider. Mobius picks the token for a
// repository by matching the remote's host against the saved connections, so a
// project names only its repository URL.
package gitprovider

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"
	"unicode"
)

// Kind identifies a Git hosting provider.
type Kind string

const GitHub Kind = "github"

var (
	ErrUnsupported      = errors.New("unsupported Git provider")
	ErrInvalidHost      = errors.New("invalid Git provider host")
	ErrInvalidToken     = errors.New("invalid access token")
	ErrInvalidRemote    = errors.New("repository URL does not name a provider repository")
	ErrRejected         = errors.New("the provider rejected the access token")
	ErrUnavailable      = errors.New("the provider could not be reached")
	ErrRepositoryAccess = errors.New("the access token cannot read this repository")
	ErrNotConnected     = errors.New("Git provider is not connected")
)

// Account describes the identity behind a verified token.
type Account struct {
	Login     string
	Scopes    []string
	ExpiresAt *time.Time
}

// Repository is a provider-relative repository path, such as owner/name on GitHub.
type Repository struct{ Owner, Name string }

func (r Repository) String() string { return r.Owner + "/" + r.Name }

// RepositoryInfo reports what the token may do with a repository.
type RepositoryInfo struct {
	DefaultBranch string
	Private       bool
	CanPush       bool
}

// Provider adapts one Git hosting service. Implementations must send the token
// only to the host they are given.
type Provider interface {
	Kind() Kind
	Name() string
	DefaultHost() string
	// ParseRepository extracts the provider repository from an HTTPS remote.
	ParseRepository(remote *url.URL) (Repository, error)
	// Verify checks the token and returns the account it belongs to.
	Verify(ctx context.Context, host, token string) (Account, error)
	// Repository checks that the token can read the repository.
	Repository(ctx context.Context, host, token string, repo Repository) (RepositoryInfo, error)
	// AuthHeader returns the HTTP header Git sends with each request.
	AuthHeader(token string) string
}

// Registry lists the providers this server supports, in display order.
type Registry struct{ providers []Provider }

func NewRegistry(providers ...Provider) *Registry {
	return &Registry{providers: providers}
}

// DefaultRegistry contains every provider Mobius supports.
func DefaultRegistry() *Registry { return NewRegistry(NewGitHub(nil)) }

func (r *Registry) Providers() []Provider { return append([]Provider(nil), r.providers...) }

func (r *Registry) Get(kind Kind) (Provider, error) {
	for _, p := range r.providers {
		if p.Kind() == kind {
			return p, nil
		}
	}
	return nil, ErrUnsupported
}

// HTTPAuth carries Git configuration that adds an authorization header to
// requests for one repository URL prefix.
type HTTPAuth struct {
	URL    string
	Header string
}

// NormalizeHost returns a lowercase host with an optional port, or the
// fallback when raw is blank.
func NormalizeHost(raw, fallback string) (string, error) {
	raw = strings.ToLower(strings.TrimSpace(raw))
	if raw == "" {
		return fallback, nil
	}
	if len(raw) > 253 || strings.ContainsFunc(raw, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return "", ErrInvalidHost
	}
	u, err := url.Parse("https://" + raw)
	if err != nil || u.Host != raw || u.User != nil || u.Path != "" || u.Hostname() == "" {
		return "", ErrInvalidHost
	}
	return raw, nil
}

// ValidToken accepts a nonblank printable token without whitespace.
func ValidToken(token string) bool {
	return token != "" && len(token) <= 1024 && !strings.ContainsFunc(token, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || r > unicode.MaxASCII
	})
}
