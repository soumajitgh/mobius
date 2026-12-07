package environment

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/runner"
)

type Manager struct {
	Store   Store
	docker  Docker
	models  Models
	base    Base
	limits  Limits
	root    context.Context
	stop    context.CancelFunc
	mu      sync.Mutex
	workers map[string]context.CancelFunc
	wg      sync.WaitGroup
	closed  bool
}

func New(ctx context.Context, s Store, d Docker, models Models, base Base, l Limits) (*Manager, error) {
	if !l.Valid() || d == nil || s == nil || models == nil {
		return nil, ErrInvalid
	}
	root, stop := context.WithCancel(ctx)
	m := &Manager{Store: s, docker: d, models: models, base: base, limits: l, root: root, stop: stop, workers: map[string]context.CancelFunc{}}
	if err := m.recover(ctx); err != nil {
		stop()
		return nil, err
	}
	return m, nil
}
func (m *Manager) Close() {
	m.mu.Lock()
	m.closed = true
	m.stop()
	m.mu.Unlock()
	m.wg.Wait()
}

func (m *Manager) Create(ctx context.Context, owner uuid.UUID, parent string, input Input) (Version, error) {
	var v Version
	if err := input.Validate(); err != nil {
		return v, err
	}
	if owner == uuid.Nil {
		return v, ErrInvalid
	}
	base := m.base
	source, group := base.Image, uuid.NewString()
	if parent != "" {
		p, err := m.Store.Get(ctx, owner.String(), parent)
		if err != nil {
			return v, err
		}
		if p.Status != "ready" {
			return v, ErrConflict
		}
		base = Base{Image: p.Base, Checksum: p.Checksum}
		source, group = p.Image, p.EnvironmentID
	}
	agent, err := m.models(ctx, owner, input.ProfileID, m.limits.Iterations)
	if err != nil {
		return v, err
	}
	now := time.Now().UTC()
	v = Version{ID: uuid.NewString(), Owner: owner.String(), EnvironmentID: group, Parent: parent, Input: input, Base: base.Image, Checksum: base.Checksum, Source: source, Suite: Suite, Status: "pending", Created: now, Deadline: now.Add(time.Duration(m.limits.Minutes) * time.Minute)}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || m.root.Err() != nil {
		return Version{}, ErrUnavailable
	}
	if err = m.Store.Insert(ctx, &v); err != nil {
		return Version{}, err
	}
	build, cancel := context.WithDeadline(m.root, v.Deadline)
	m.workers[v.ID] = cancel
	m.wg.Add(1)
	go func(v Version) {
		defer m.wg.Done()
		defer cancel()
		defer func() { m.mu.Lock(); delete(m.workers, v.ID); m.mu.Unlock() }()
		err := m.build(build, &v, agent)
		finish, done := context.WithTimeout(context.Background(), 30*time.Second)
		defer done()
		if e := m.finish(finish, v, build.Err(), err); e != nil {
			slog.Error("environment build requires reconciliation", "build", v.ID, "error", redact(e.Error()))
		}
	}(v)
	return v, nil
}

// Finish uses a fresh context because cancellation and deadlines also require cleanup.
func (m *Manager) finish(ctx context.Context, v Version, cause, buildErr error) error {
	current, err := m.Store.Get(ctx, v.Owner, v.ID)
	if err != nil {
		return err
	}
	if !current.Terminal() {
		switch {
		case current.Status == "validating" && current.Image != "":
			// A crash or lost acknowledgement may have left a successfully applied tag.
			if err = m.docker.Publish(ctx, current.Image, current.Tag()); err == nil {
				if err = m.transition(ctx, &current, "ready"); err != nil {
					return err
				}
			} else {
				buildErr = fmt.Errorf("publish validated image: %w", err)
			}
		case cause != nil:
			buildErr = cause
		}
		if !current.Terminal() {
			if buildErr == nil {
				buildErr = errors.New("build interrupted")
			}
			current.Reason = redact(buildErr.Error())
			if err = m.transition(ctx, &current, "failed"); err != nil {
				// A simultaneous cancel may have committed first.
				if !errors.Is(err, ErrConflict) {
					return err
				}
				current, err = m.Store.Get(ctx, v.Owner, v.ID)
				if err != nil {
					return err
				}
				if !current.Terminal() {
					return ErrConflict
				}
			}
		}
	}
	return m.cleanup(ctx, current)
}

func (m *Manager) Cancel(ctx context.Context, owner, id string) error {
	if err := m.Store.Cancel(ctx, owner, id); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if cancel := m.workers[id]; cancel != nil {
		cancel()
	}
	return nil
}

func (m *Manager) Launch(ctx context.Context, owner, id, project string) (string, error) {
	pid, err := uuid.Parse(project)
	if err != nil || pid == uuid.Nil {
		return "", ErrInvalid
	}
	v, err := m.Store.Get(ctx, owner, id)
	if err != nil {
		return "", err
	}
	if v.Status != "ready" || v.Image == "" {
		return "", ErrConflict
	}
	if err = m.Store.Pin(ctx, owner, pid.String(), v.ID); err != nil {
		return "", err
	}
	return m.docker.LaunchProject(ctx, owner, pid.String(), v.Image)
}

func (m *Manager) transition(ctx context.Context, v *Version, status string) error {
	next := *v
	next.Status = status
	if err := m.Store.Save(ctx, next, v.Status, status); err != nil {
		return err
	}
	*v = next
	return nil
}

func (m *Manager) operation(ctx context.Context, id string, op runner.Operation) (runner.Result, error) {
	if op.Seconds == 0 {
		op.Seconds = m.limits.CommandSeconds
	}
	if op.Seconds < 1 || op.Seconds > m.limits.MaxCommandSeconds {
		return runner.Result{ExitCode: 2, Output: "timeout exceeds configured range"}, nil
	}
	// The runner enforces command timeout. Allow its bounded result to arrive;
	// the parent build deadline and cancellation still take precedence.
	ctx, cancel := context.WithTimeout(ctx, time.Duration(op.Seconds+2)*time.Second)
	defer cancel()
	return m.docker.Operation(ctx, id, op)
}

func (m *Manager) build(ctx context.Context, v *Version, agent AgentRun) error {
	if err := m.transition(ctx, v, "building"); err != nil {
		return err
	}
	f, err := m.validate(ctx, *v, v.Base, nil)
	if err != nil {
		return fmt.Errorf("base precheck: %w", err)
	}
	if len(f) > 0 {
		return errors.New("base precheck failed: " + signature(f))
	}
	id, err := m.docker.Temporary(ctx, v.ID, v.Source, true)
	if err != nil {
		return err
	}
	if err = m.docker.VerifyTemporary(ctx, id, v.ID, v.Source, v.Checksum, true); err != nil {
		return err
	}
	call := func(ctx context.Context, op runner.Operation) (runner.Result, error) {
		summary := op.Tool
		switch op.Tool {
		case "execute_command":
			summary += " " + op.Command
		case "read_file", "write_file":
			summary += " " + op.Path
		case "inspect_environment":
		default:
			return runner.Result{}, ErrInvalid
		}
		if err := m.Store.Log(ctx, v.ID, "tool", redact(summary)); err != nil {
			return runner.Result{}, err
		}
		res, err := m.operation(ctx, id, op)
		if err != nil {
			return res, err
		}
		// Model receives bounded output. The journal retains only redacted summaries.
		if err = m.Store.Log(ctx, v.ID, "result", fmt.Sprintf("%s exited %d: %s", op.Tool, res.ExitCode, redact(strings.TrimSpace(res.Output+"\n"+res.Stderr)))); err != nil {
			return res, err
		}
		return res, nil
	}
	requirements := strings.Join(v.Requirements, ", ")
	prompt := "Configure these required capabilities: " + requirements + "\nUser description: " + v.Description
	suite := slices.Clone(v.Requirements)
	repeated := 0
	last := ""
	for {
		if err = m.docker.Start(ctx, id); err != nil {
			return err
		}
		proposed, err := agent(ctx, prompt, call)
		if err != nil {
			return errors.New("environment agent execution failed")
		}
		for _, name := range proposed {
			if _, ok := checks[name]; ok && !slices.Contains(suite, name) {
				suite = append(suite, name)
			}
		}
		image, err := m.docker.Snapshot(ctx, id, v.ID)
		if err != nil {
			return err
		}
		v.Round++
		if err = m.transition(ctx, v, "validating"); err != nil {
			return err
		}
		failures, err := m.validate(ctx, *v, image, suite)
		if err != nil {
			return fmt.Errorf("candidate infrastructure: %w", err)
		}
		if len(failures) == 0 {
			// Persist the publication claim before touching tags. Cancellation uses the
			// same SQLite write lock and cannot win once this claim exists.
			v.Image = image
			if err = m.Store.Save(ctx, *v, "validating", "publication claimed"); err != nil {
				return err
			}
			return m.publish(ctx, v)
		}
		key := signature(failures)
		if last == key {
			repeated++
		} else {
			repeated = 1
			last = key
		}
		if v.Round >= m.limits.Rounds || v.Repairs >= m.limits.Repairs || repeated >= m.limits.Repeat {
			v.Reason = "validation budget exhausted: " + key
			return m.transition(ctx, v, "unhealthy")
		}
		v.Repairs++
		if err = m.transition(ctx, v, "repairing"); err != nil {
			return err
		}
		diagnostics, _ := json.Marshal(failures)
		prompt = "Repair the existing installation for " + requirements + ". Server validation results: " + string(diagnostics)
	}
}

func (m *Manager) publish(ctx context.Context, v *Version) error {
	if err := m.docker.Publish(ctx, v.Image, v.Tag()); err != nil {
		return err
	}
	return m.transition(ctx, v, "ready")
}
func (m *Manager) cleanup(ctx context.Context, v Version) error {
	keep := ""
	if v.Status == "ready" {
		keep = v.Image
	}
	if err := m.docker.Cleanup(ctx, v.ID, keep); err != nil {
		return err
	}
	return m.Store.Clean(ctx, v.ID)
}
func (m *Manager) recover(ctx context.Context) error {
	versions, err := m.Store.Dirty(ctx)
	if err != nil {
		return err
	}
	for _, v := range versions {
		if err = m.finish(ctx, v, nil, errors.New("server restarted before validation completed")); err != nil {
			return fmt.Errorf("reconcile environment build %s: %w", v.ID, err)
		}
	}
	return nil
}
