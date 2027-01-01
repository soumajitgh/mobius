// Package gitprovider connects an owner's Git hosting accounts with access tokens
// and supplies scoped HTTP credentials for repository operations.
//
// Each owner can save one token per provider. Each provider serves one public
// host, and Mobius picks the token for a repository by matching the remote's
// host to a connected provider, so a project names only its repository URL.
package gitprovider

import (
	"context"
	"errors"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/soumajitgh/mobius/apps/server/internal/platform/secretstore"
)

// Kind identifies a Git hosting provider.
type Kind string

const (
	GitHub Kind = "github"
	GitLab Kind = "gitlab"
	Gitea  Kind = "gitea"
)

var (
	ErrUnsupported      = errors.New("unsupported Git provider")
	ErrInvalidToken     = errors.New("invalid access token")
	ErrInvalidHost      = errors.New("invalid Git host")
	ErrTokenType        = errors.New("unsupported access token type")
	ErrMissingScopes    = errors.New("the access token is missing required scopes")
	ErrInvalidRemote    = errors.New("repository URL does not name a provider repository")
	ErrRejected         = errors.New("the provider rejected the access token")
	ErrUnavailable      = errors.New("the provider could not be reached")
	ErrRepositoryAccess = errors.New("the access token cannot read this repository")
	ErrNotConnected     = errors.New("Git provider is not connected")
	ErrManaged          = errors.New("the token is managed by the server environment")
)

// MissingScopesError names the scopes a token must add. It matches ErrMissingScopes.
type MissingScopesError struct{ Scopes []string }

func (e *MissingScopesError) Error() string {
	return ErrMissingScopes.Error() + ": " + strings.Join(e.Scopes, ", ")
}

func (e *MissingScopesError) Is(target error) bool { return target == ErrMissingScopes }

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
// only to their own host and API.
type Provider interface {
	Kind() Kind
	Name() string
	// Host is the Git host whose HTTPS remotes use this provider's token.
	Host() string
	// ParseRepository extracts the provider repository from an HTTPS remote.
	ParseRepository(remote *url.URL) (Repository, error)
	// Verify checks the token and returns the account it belongs to.
	Verify(ctx context.Context, token string) (Account, error)
	// Repository checks that the token can read the repository.
	Repository(ctx context.Context, token string, repo Repository) (RepositoryInfo, error)
	// AuthHeader returns the HTTP header Git sends with each request.
	AuthHeader(token string) string
}

// RepositorySummary describes a repository a token can read.
type RepositorySummary struct {
	Repository
	Description string
	// CloneURL is a credential-free HTTPS remote.
	CloneURL      string
	DefaultBranch string
	Private       bool
	Archived      bool
	Fork          bool
	PushedAt      time.Time
}

// RepositoryBrowser is implemented by providers that can list the
// repositories a token reaches, so the dashboard can offer a picker. Each
// provider chooses its own search strategy.
type RepositoryBrowser interface {
	// Repositories returns repositories matching query, best match first. An
	// empty query lists recently updated repositories.
	Repositories(ctx context.Context, token, query string, limit int) ([]RepositorySummary, error)
	// CloneURL returns the HTTPS remote for a repository on this provider.
	CloneURL(repo Repository) string
}

// Pull request lifecycle states.
const (
	PRStateDraft  = "draft"
	PRStateOpen   = "open"
	PRStateMerged = "merged"
	PRStateClosed = "closed"
)

// PullRequest describes a pull/merge request on a Git hosting provider.
type PullRequest struct {
	Number int
	URL    string
	Title  string
	// State is one of PRStateDraft, PRStateOpen, PRStateMerged, or PRStateClosed.
	State string
	Draft bool
	Base  string
	Head  string
}

// PullRequestReader is optionally implemented by providers that can look up
// pull requests for a repository.
type PullRequestReader interface {
	// PullRequestByBranch returns the latest pull request whose head branch
	// matches branch, or (nil, nil) when none exists.
	PullRequestByBranch(ctx context.Context, token string, repo Repository, branch string) (*PullRequest, error)
	// PullRequest returns the pull request with the given number, or (nil, nil)
	// when it does not exist.
	PullRequest(ctx context.Context, token string, repo Repository, number int) (*PullRequest, error)
}

// GitAuthSpec describes how Git inside a session sandbox authenticates HTTPS
// operations for a provider without writing tokens into .git/config.
type GitAuthSpec struct {
	// Username is the HTTP Basic username GIT_ASKPASS supplies (for example,
	// "x-access-token" on GitHub, "oauth2" on GitLab, "x-token-auth" on Bitbucket).
	Username string
	// TokenEnv is the environment variable name holding the provider's token
	// (for example, "GITHUB_TOKEN" or "GITLAB_TOKEN").
	TokenEnv string
}

// SandboxCredentials is optionally implemented by providers that inject
// credentials and Git HTTPS auth metadata into session sandboxes.
type SandboxCredentials interface {
	// SandboxSecrets returns the environment secrets to inject for token.
	SandboxSecrets(token string) []secretstore.ResolvedSecret
	// GitAuth returns the GIT_ASKPASS username and token variable for HTTPS Git.
	GitAuth() GitAuthSpec
}

// IdentityFormatter is optionally implemented by providers that can derive a
// fallback Git commit author identity from an account login.
type IdentityFormatter interface {
	GitIdentity(login string) (name, email string)
}

// HostConfigurable is optionally implemented by providers that support
// self-hosted instances on a custom HTTPS host (for example, self-hosted
// GitLab or Gitea).
type HostConfigurable interface {
	// WithHost returns a provider scoped to host (hostname or hostname:port,
	// without scheme or path). When host is empty or matches the default host,
	// it returns the receiver.
	WithHost(host string) (Provider, error)
}

// PullRequestPrompt is optionally implemented by providers that supply
// provider-specific instructions to a session agent for opening or updating a
// pull/merge request inside a sandbox.
type PullRequestPrompt interface {
	PRInstructions(repo Repository, existingNumber int, base, branch string, draft bool) string
}

// Registry lists the providers this server supports, in display order.
type Registry struct{ providers []Provider }

func NewRegistry(providers ...Provider) *Registry {
	return &Registry{providers: providers}
}

// DefaultRegistry contains every provider Mobius supports.
func DefaultRegistry() *Registry {
	return NewRegistry(NewGitHub(nil), NewGitLab(nil), NewGitea(nil))
}

func (r *Registry) Providers() []Provider { return append([]Provider(nil), r.providers...) }

func (r *Registry) Get(kind Kind) (Provider, error) {
	for _, p := range r.providers {
		if p.Kind() == kind {
			return p, nil
		}
	}
	return nil, ErrUnsupported
}

// ForHost finds the registered provider matching host (case-insensitive).
func (r *Registry) ForHost(host string) (Provider, bool) {
	host = strings.ToLower(strings.TrimSpace(host))
	for _, p := range r.providers {
		if strings.EqualFold(p.Host(), host) {
			return p, true
		}
	}
	return nil, false
}

// HTTPAuth carries Git configuration that adds an authorization header to
// requests for one repository URL prefix.
type HTTPAuth struct {
	URL    string
	Header string
}

// ValidToken accepts a nonblank printable token without whitespace.
func ValidToken(token string) bool {
	return token != "" && len(token) <= 1024 && !strings.ContainsFunc(token, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || r > unicode.MaxASCII
	})
}

var hostLabelPattern = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

func hostWithoutPort(host string) string {
	if h, _, err := net.SplitHostPort(host); err == nil {
		return h
	}
	return strings.Trim(host, "[]")
}

// NormalizeHost validates and normalizes an optional HTTPS Git host (such as
// "gitlab.example.com", "https://git.example.com", or "gitea.example.com:8443").
// Empty input returns ("", nil). Non-HTTPS schemes, credentials, paths, query
// strings, fragments, and invalid hostnames return ErrInvalidHost.
func NormalizeHost(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if len(raw) > 255 || strings.ContainsFunc(raw, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || r > unicode.MaxASCII
	}) {
		return "", ErrInvalidHost
	}
	candidate := raw
	if strings.Contains(candidate, "://") {
		u, err := url.Parse(candidate)
		if err != nil || !strings.EqualFold(u.Scheme, "https") {
			return "", ErrInvalidHost
		}
		candidate = "https://" + u.Host + u.Path
		if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return "", ErrInvalidHost
		}
	} else {
		candidate = "https://" + candidate
	}
	u, err := url.Parse(candidate)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", ErrInvalidHost
	}
	if u.Path != "" && u.Path != "/" {
		return "", ErrInvalidHost
	}
	hostname := strings.ToLower(u.Hostname())
	if hostname == "" || len(hostname) > 253 {
		return "", ErrInvalidHost
	}
	if net.ParseIP(hostname) == nil {
		labels := strings.Split(hostname, ".")
		for _, label := range labels {
			if !hostLabelPattern.MatchString(label) {
				return "", ErrInvalidHost
			}
		}
	}
	port := u.Port()
	if port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return "", ErrInvalidHost
		}
		if n == 443 {
			port = ""
		}
	}
	if port != "" {
		return net.JoinHostPort(hostname, port), nil
	}
	if strings.Contains(hostname, ":") {
		return "[" + hostname + "]", nil
	}
	return hostname, nil
}
