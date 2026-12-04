package sandbox

import (
	"fmt"
	"maps"
	"slices"
)

// Registry maps provider names to implementations. The zero value is ready to
// use. Complete registration at startup before sharing the registry with callers.
type Registry struct {
	providers map[string]Provider
}

func (r *Registry) Register(provider Provider) error {
	if provider == nil {
		return fmt.Errorf("sandbox provider is required")
	}
	name := provider.Name()
	if !identifier.MatchString(name) {
		return fmt.Errorf("invalid sandbox provider name %q", name)
	}
	if _, exists := r.providers[name]; exists {
		return fmt.Errorf("sandbox provider %q: %w", name, ErrAlreadyExists)
	}
	if r.providers == nil {
		r.providers = make(map[string]Provider)
	}
	r.providers[name] = provider
	return nil
}

func (r *Registry) Get(name string) (Provider, error) {
	provider, ok := r.providers[name]
	if !ok {
		return nil, fmt.Errorf("unknown sandbox provider %q: %w", name, ErrUnsupported)
	}
	return provider, nil
}

func (r *Registry) List() []string {
	return slices.Sorted(maps.Keys(r.providers))
}
