package sandbox

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"math"
	"time"

	"github.com/containerd/errdefs"
	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/project"
	"github.com/soumajitgh/mobius/server/internal/sandbox/docker"
)

const (
	projectLabel  = "mobius.project.id"
	resourceLabel = "mobius.resource.type"
)

type Lifecycle struct {
	db        *sql.DB
	workspace project.Workspace
	engine    *docker.Backend
	limits    Limits
}

var _ Manager = (*Lifecycle)(nil)

// New uses the migrated pool from database.OpenSQLite. Its immediate
// transactions serialize lifecycle mutations across server processes.
func New(db *sql.DB, workspace project.Workspace, engine *docker.Backend, limits Limits) (*Lifecycle, error) {
	if err := limits.Validate(); err != nil {
		return nil, err
	}
	return &Lifecycle{db: db, workspace: workspace, engine: engine, limits: limits}, nil
}

func (m *Lifecycle) Initialize(ctx context.Context, projectID string) (*Sandbox, error) {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := activeProject(ctx, tx, projectID); err != nil {
		return nil, err
	}
	s := &Sandbox{ID: uuid.NewString(), ProjectID: projectID, Status: Pending, Health: Unknown, CreatedAt: time.Now().UTC()}
	if err := insert(ctx, tx, s); err != nil {
		return nil, err
	}
	s, err = load(ctx, tx, projectID)
	if err != nil {
		return nil, err
	}
	return s, tx.Commit()
}

func (m *Lifecycle) Get(ctx context.Context, projectID string) (*Sandbox, error) {
	return load(ctx, m.db, projectID)
}

func (m *Lifecycle) EnsureRunning(ctx context.Context, projectID string) error {
	return m.start(ctx, projectID, false)
}

func (m *Lifecycle) Restart(ctx context.Context, projectID string) error {
	return m.start(ctx, projectID, true)
}

func (m *Lifecycle) start(ctx context.Context, projectID string, restart bool) error {
	return m.mutate(ctx, projectID, false, func(ctx context.Context, tx *sql.Tx, s *Sandbox, c docker.Container, spec docker.ContainerSpec) error {
		if err := activeProject(ctx, tx, projectID); err != nil {
			return err
		}
		if s.ImageID == "" {
			return ErrUnprovisioned
		}
		if err := m.checkWorkspace(projectID); err != nil {
			return operationFailed(s, err)
		}
		if c.ID == "" {
			if err := m.engine.Create(ctx, spec); err != nil && !errdefs.IsConflict(err) {
				return operationFailed(s, fmt.Errorf("create runtime: %w", err))
			}
			var err error
			c, err = m.find(ctx, spec)
			if err != nil {
				return operationFailed(s, err)
			}
			if c.ID == "" {
				return operationFailed(s, errors.New("runtime name is occupied or the new container disappeared"))
			}
			setRuntime(s, c)
		}
		if err := m.engine.Verify(ctx, c.ID, spec); err != nil {
			return operationFailed(s, err)
		}
		var err error
		switch {
		case restart && c.Running:
			err = m.engine.Restart(ctx, c.ID)
		case !c.Running:
			err = m.engine.Start(ctx, c.ID)
		default:
			return nil
		}
		if err != nil {
			return operationFailed(s, fmt.Errorf("start runtime: %w", err))
		}
		if err := m.refresh(ctx, s, spec); err != nil {
			return operationFailed(s, err)
		}
		if s.Status != Running {
			return operationFailed(s, ErrNotRunning)
		}
		return nil
	})
}

func (m *Lifecycle) Stop(ctx context.Context, projectID string) error {
	return m.mutate(ctx, projectID, false, func(ctx context.Context, _ *sql.Tx, s *Sandbox, c docker.Container, spec docker.ContainerSpec) error {
		if c.ID == "" {
			return nil
		}
		if err := m.engine.Stop(ctx, c.ID); err != nil {
			return operationFailed(s, fmt.Errorf("stop runtime: %w", err))
		}
		return m.refresh(ctx, s, spec)
	})
}

// Remove removes the runtime and sandbox record. Project workspace data and
// images remain available, including legacy images shared by multiple projects.
func (m *Lifecycle) Remove(ctx context.Context, projectID string) error {
	return m.mutate(ctx, projectID, true, func(ctx context.Context, tx *sql.Tx, s *Sandbox, c docker.Container, _ docker.ContainerSpec) error {
		if c.ID != "" {
			if err := m.engine.Stop(ctx, c.ID); err != nil {
				return operationFailed(s, fmt.Errorf("stop runtime: %w", err))
			}
			if err := m.engine.Remove(ctx, c.ID); err != nil {
				return operationFailed(s, fmt.Errorf("remove runtime: %w", err))
			}
		}
		_, err := tx.ExecContext(ctx, "DELETE FROM sandboxes WHERE id=?", s.ID)
		return err
	})
}

// Exec starts the project runtime when needed and runs argv in it as the
// runtime user, with stdin attached. Callers must close stdin when done.
func (m *Lifecycle) Exec(ctx context.Context, projectID string, argv []string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	if err := m.EnsureRunning(ctx, projectID); err != nil {
		return 0, err
	}
	var id string
	err := m.mutate(ctx, projectID, false, func(ctx context.Context, _ *sql.Tx, s *Sandbox, c docker.Container, spec docker.ContainerSpec) error {
		if !c.Running {
			return ErrNotRunning
		}
		if err := m.engine.Verify(ctx, c.ID, spec); err != nil {
			return operationFailed(s, err)
		}
		id = c.ID
		return nil
	})
	if err != nil {
		return 0, err
	}
	return m.engine.ExecInput(ctx, id, argv, stdin, stdout, stderr)
}

func (m *Lifecycle) HealthCheck(ctx context.Context, projectID string) error {
	return m.mutate(ctx, projectID, false, func(ctx context.Context, _ *sql.Tx, s *Sandbox, c docker.Container, spec docker.ContainerSpec) error {
		if !c.Running {
			return ErrNotRunning
		}
		if err := m.checkWorkspace(projectID); err != nil {
			return operationFailed(s, err)
		}
		if err := m.engine.Verify(ctx, c.ID, spec); err != nil {
			return operationFailed(s, err)
		}
		probe, cancel := context.WithTimeout(ctx, 4*time.Second)
		defer cancel()
		if err := m.engine.CheckRunner(probe, c.ID); err != nil {
			s.Health = Unhealthy
			return fmt.Errorf("check runner: %w", err)
		}
		s.Health = Healthy
		return nil
	})
}

// Recover reconciles persisted sandboxes on server startup without starting any
// containers. Docker discovery also recovers creates that happened before a commit.
func (m *Lifecycle) Recover(ctx context.Context) error {
	ids, err := m.projectIDs(ctx)
	if err != nil {
		return err
	}
	var result error
	for _, id := range ids {
		if ctx.Err() != nil {
			return errors.Join(result, ctx.Err())
		}
		busy, err := m.recoverBuild(ctx, id)
		if err != nil {
			result = errors.Join(result, err)
			continue
		}
		if busy {
			continue
		}
		err = m.mutate(ctx, id, true, func(ctx context.Context, tx *sql.Tx, s *Sandbox, c docker.Container, spec docker.ContainerSpec) error {
			if err := activeProject(ctx, tx, id); errors.Is(err, project.ErrNotFound) {
				if c.ID != "" {
					if err := m.engine.Stop(ctx, c.ID); err != nil {
						return operationFailed(s, err)
					}
					return m.refresh(ctx, s, spec)
				}
				return nil
			} else if err != nil {
				return err
			}
			if c.ID != "" {
				if err := m.checkWorkspace(id); err != nil {
					return operationFailed(s, err)
				}
				if err := m.engine.Verify(ctx, c.ID, spec); err != nil {
					return operationFailed(s, err)
				}
			} else if s.ImageID != "" {
				if _, err := m.engine.InspectImage(ctx, s.ImageID); err != nil {
					return operationFailed(s, fmt.Errorf("inspect project image: %w", err))
				}
			}
			return nil
		})
		if err != nil {
			result = errors.Join(result, fmt.Errorf("recover sandbox for project %s: %w", id, err))
		}
	}
	return result
}

func (m *Lifecycle) projectIDs(ctx context.Context) ([]string, error) {
	rows, err := m.db.QueryContext(ctx, "SELECT project_id FROM sandboxes")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (m *Lifecycle) mutate(ctx context.Context, projectID string, missingOK bool, operation func(context.Context, *sql.Tx, *Sandbox, docker.Container, docker.ContainerSpec) error) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	s, err := load(ctx, tx, projectID)
	if missingOK && errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if activeStage(s.Stage) {
		return errors.New("sandbox provisioning is active")
	}
	before := *s
	spec := m.spec(s)
	var c docker.Container
	if s.ImageID != "" || s.ContainerID != "" {
		c, err = m.find(ctx, spec)
	}
	if err != nil {
		err = operationFailed(s, err)
	} else {
		setRuntime(s, c)
		err = operation(ctx, tx, s, c, spec)
	}
	if *s != before {
		if saveErr := saveRuntime(ctx, tx, s); saveErr != nil {
			return errors.Join(err, saveErr)
		}
	}
	return errors.Join(err, tx.Commit())
}

func (m *Lifecycle) spec(s *Sandbox) docker.ContainerSpec {
	return docker.ContainerSpec{
		Name: "mobius-project-" + s.ProjectID, ImageID: s.ImageID, Workspace: m.workspace.WorkspacePath(s.ProjectID),
		Labels:   map[string]string{docker.ManagedLabel: "true", projectLabel: s.ProjectID, resourceLabel: "runtime"},
		NanoCPUs: int64(math.Round(m.limits.CPUs * 1e9)), MemoryBytes: m.limits.MemoryBytes, PIDs: m.limits.PIDs,
	}
}

func (m *Lifecycle) find(ctx context.Context, spec docker.ContainerSpec) (docker.Container, error) {
	found, err := m.engine.Find(ctx, spec.Labels)
	if err != nil {
		return docker.Container{}, fmt.Errorf("discover runtime: %w", err)
	}
	if len(found) == 0 {
		return docker.Container{}, nil
	}
	if len(found) > 1 {
		return docker.Container{}, errors.New("conflicting project runtime containers")
	}
	return found[0], nil
}

func (m *Lifecycle) refresh(ctx context.Context, s *Sandbox, spec docker.ContainerSpec) error {
	c, err := m.find(ctx, spec)
	if err == nil {
		setRuntime(s, c)
	}
	return err
}

func (m *Lifecycle) checkWorkspace(projectID string) error {
	exists, err := m.workspace.Exists(projectID)
	if err != nil {
		return err
	}
	if !exists {
		return errors.New("project workspace is missing")
	}
	return nil
}

func activeProject(ctx context.Context, tx *sql.Tx, projectID string) error {
	var exists bool
	if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM projects WHERE id=? AND deleted_at IS NULL)", projectID).Scan(&exists); err != nil {
		return err
	}
	if !exists {
		return project.ErrNotFound
	}
	return nil
}

func setRuntime(s *Sandbox, c docker.Container) {
	previousID, previousStatus := s.ContainerID, s.Status
	s.ContainerID, s.Health = c.ID, Unknown
	switch {
	case c.Failed:
		s.Status = Failed
	case c.Running:
		s.Status = Running
		switch c.Health {
		case "healthy":
			s.Health = Healthy
		case "unhealthy":
			s.Health = Unhealthy
		}
	case c.ID != "":
		s.Status = Stopped
	case s.ImageID != "":
		s.Status = Ready
		if s.ProvisionedAt != "" {
			s.Health = Healthy
		}
	case previousID == "" && (previousStatus == Provisioning || previousStatus == Failed):
		s.Status = previousStatus
	default:
		s.Status = Pending
	}
}

func operationFailed(s *Sandbox, err error) error {
	s.Status, s.Health = Failed, Unknown
	return err
}
