package secretstore

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"github.com/google/uuid"
)

// ResolveRequest identifies the execution context for which secrets should be
// resolved (for example, starting a session sandbox).
type ResolveRequest struct {
	OwnerID       uuid.UUID
	ProjectID     string
	SessionID     string
	RepositoryURL string
}

// ResolvedSecret is a single secret ready to be injected into a runtime
// environment and registered for output redaction.
type ResolvedSecret struct {
	Name        string
	Value       string
	Description string
	// Origin names where the secret came from, such as "user", "project",
	// "session", or "gitprovider".
	Origin string
	// Redact marks whether Value must be masked in logs and tool output.
	Redact bool
}

func (r ResolvedSecret) String() string {
	return fmt.Sprintf("ResolvedSecret{Name:%q Origin:%q Redact:%t Value:%s}", r.Name, r.Origin, r.Redact, Redacted)
}

func (r ResolvedSecret) GoString() string { return r.String() }

// Source supplies secrets for an execution context. Implementations may read
// from SQLite (Store), Git providers, OAuth token refreshers, or external
// secret managers.
type Source interface {
	Resolve(ctx context.Context, req ResolveRequest) ([]ResolvedSecret, error)
}

// SourceFunc adapts a plain function to the Source interface.
type SourceFunc func(ctx context.Context, req ResolveRequest) ([]ResolvedSecret, error)

func (f SourceFunc) Resolve(ctx context.Context, req ResolveRequest) ([]ResolvedSecret, error) {
	return f(ctx, req)
}

// Registry composes ordered secret Sources into one resolved Bundle.
// Later sources take precedence over earlier sources when two sources emit the
// same secret Name.
type Registry struct {
	sources []Source
}

// NewRegistry returns a Registry that queries sources in order. Nil sources are
// ignored.
func NewRegistry(sources ...Source) *Registry {
	filtered := make([]Source, 0, len(sources))
	for _, src := range sources {
		if src != nil {
			filtered = append(filtered, src)
		}
	}
	return &Registry{sources: filtered}
}

// Resolve queries every registered Source in order, validates emitted names and
// values, merges overrides, and returns a Bundle.
func (r *Registry) Resolve(ctx context.Context, req ResolveRequest) (*Bundle, error) {
	if req.OwnerID == uuid.Nil {
		return nil, ErrInvalidOwner
	}
	byName := make(map[string]ResolvedSecret)
	var extraRedact []string

	for _, src := range r.sources {
		items, err := src.Resolve(ctx, req)
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			if err := ValidateName(item.Name); err != nil {
				return nil, fmt.Errorf("source %q secret %q: %w", item.Origin, item.Name, err)
			}
			if err := ValidateValue(item.Value); err != nil {
				return nil, fmt.Errorf("source %q secret %q: %w", item.Origin, item.Name, err)
			}
			// If an earlier source's secret is overridden, still keep the
			// overridden value in the redaction list if it was marked Redact.
			if prev, exists := byName[item.Name]; exists && prev.Redact && prev.Value != item.Value {
				extraRedact = append(extraRedact, prev.Value)
			}
			byName[item.Name] = item
		}
	}

	secrets := make([]ResolvedSecret, 0, len(byName))
	for _, s := range byName {
		secrets = append(secrets, s)
	}
	slices.SortFunc(secrets, func(a, b ResolvedSecret) int {
		return cmp.Compare(a.Name, b.Name)
	})

	return &Bundle{
		byName:      byName,
		secrets:     secrets,
		extraRedact: extraRedact,
	}, nil
}

// Bundle is the immutable result of resolving secrets for one execution context.
type Bundle struct {
	byName      map[string]ResolvedSecret
	secrets     []ResolvedSecret
	extraRedact []string
}

// Len reports how many secrets are in the bundle.
func (b *Bundle) Len() int {
	if b == nil {
		return 0
	}
	return len(b.secrets)
}

// Get returns the resolved secret with the given name.
func (b *Bundle) Get(name string) (ResolvedSecret, bool) {
	if b == nil {
		return ResolvedSecret{}, false
	}
	s, ok := b.byName[name]
	return s, ok
}

// Secrets returns a sorted copy of all resolved secrets in the bundle.
func (b *Bundle) Secrets() []ResolvedSecret {
	if b == nil || len(b.secrets) == 0 {
		return nil
	}
	return slices.Clone(b.secrets)
}

// Env returns a fresh Name -> Value map suitable for sandbox environment
// injection.
func (b *Bundle) Env() map[string]string {
	if b == nil || len(b.secrets) == 0 {
		return nil
	}
	env := make(map[string]string, len(b.secrets))
	for _, s := range b.secrets {
		env[s.Name] = s.Value
	}
	return env
}

// Values returns all unique secret values marked for redaction.
func (b *Bundle) Values() []string {
	if b == nil {
		return nil
	}
	seen := make(map[string]struct{}, len(b.secrets)+len(b.extraRedact))
	out := make([]string, 0, len(b.secrets)+len(b.extraRedact))
	for _, s := range b.secrets {
		if !s.Redact || s.Value == "" {
			continue
		}
		if _, dup := seen[s.Value]; !dup {
			seen[s.Value] = struct{}{}
			out = append(out, s.Value)
		}
	}
	for _, v := range b.extraRedact {
		if v == "" {
			continue
		}
		if _, dup := seen[v]; !dup {
			seen[v] = struct{}{}
			out = append(out, v)
		}
	}
	return out
}

// Redactor builds a thread-safe Redactor covering every redactable secret in
// the bundle plus any extra runtime secrets (such as MOBIUS_MODEL_KEY).
func (b *Bundle) Redactor(extra ...string) *Redactor {
	vals := b.Values()
	vals = append(vals, extra...)
	return NewRedactor(vals...)
}
