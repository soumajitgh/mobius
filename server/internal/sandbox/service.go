package sandbox

import (
	"context"
	"fmt"
	"time"

	"go.uber.org/zap"
)

// Service applies application policy and delegates infrastructure operations.
type Service struct {
	registry  *Registry
	policy    Policy
	timeout   time.Duration
	log       *zap.SugaredLogger
	provision provisionLocks
}

// NewService uses a 30-second operation timeout when timeout is zero.
func NewService(registry *Registry, policy Policy, timeout time.Duration, log *zap.SugaredLogger) (*Service, error) {
	if registry == nil {
		return nil, fmt.Errorf("sandbox provider registry is required")
	}
	switch {
	case timeout < 0:
		return nil, fmt.Errorf("sandbox operation timeout cannot be negative")
	case timeout == 0:
		timeout = 30 * time.Second
	}
	configured, err := policy.configured()
	if err != nil {
		return nil, err
	}
	if log == nil {
		log = zap.NewNop().Sugar()
	}
	return &Service{registry: registry, policy: configured, timeout: timeout, log: log}, nil
}

func (s *Service) Create(ctx context.Context, provider string, spec SandboxSpec) (*Runtime, error) {
	var runtime *Runtime
	err := s.run(ctx, "create", provider, spec.ID, func(ctx context.Context, p Provider) error {
		validated, err := s.policy.Apply(spec)
		if err != nil {
			return err
		}
		runtime, err = p.Create(ctx, validated)
		return err
	})
	return runtime, err
}

func (s *Service) Start(ctx context.Context, provider, id string) error {
	return s.run(ctx, "start", provider, id, func(ctx context.Context, p Provider) error {
		return p.Start(ctx, id)
	})
}

func (s *Service) Stop(ctx context.Context, provider, id string) error {
	return s.run(ctx, "stop", provider, id, func(ctx context.Context, p Provider) error {
		return p.Stop(ctx, id)
	})
}

func (s *Service) Destroy(ctx context.Context, provider, id string) error {
	return s.run(ctx, "destroy", provider, id, func(ctx context.Context, p Provider) error {
		return p.Destroy(ctx, id)
	})
}

func (s *Service) Inspect(ctx context.Context, provider, id string) (*Runtime, error) {
	var runtime *Runtime
	err := s.run(ctx, "inspect", provider, id, func(ctx context.Context, p Provider) error {
		var err error
		runtime, err = p.Inspect(ctx, id)
		return err
	})
	return runtime, err
}

func (s *Service) List(ctx context.Context, provider string) ([]Runtime, error) {
	var runtimes []Runtime
	err := s.run(ctx, "list", provider, "", func(ctx context.Context, p Provider) error {
		var err error
		runtimes, err = p.List(ctx)
		return err
	})
	return runtimes, err
}

func (s *Service) run(ctx context.Context, operation, name, id string, execute func(context.Context, Provider) error) (err error) {
	defer func() {
		s.log.Debugw("sandbox operation", "operation", operation, "provider", name, "sandbox_id", id, "success", err == nil)
	}()
	ctx, cancel := context.WithTimeout(ctx, s.timeout)
	defer cancel()
	if err := ctx.Err(); err != nil {
		return err
	}
	if operation != "list" && !identifier.MatchString(id) {
		return fmt.Errorf("%w: invalid sandbox ID", ErrInvalidSpec)
	}
	provider, err := s.registry.Get(name)
	if err != nil {
		return err
	}
	if err := execute(ctx, provider); err != nil {
		return fmt.Errorf("sandbox %s with provider %q: %w", operation, name, err)
	}
	return nil
}
