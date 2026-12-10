package sandbox

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"time"

	"github.com/containerd/errdefs"
	"github.com/soumajitgh/mobius/server/internal/nanoid"
	"github.com/soumajitgh/mobius/server/internal/project"
	"github.com/soumajitgh/mobius/server/internal/sandbox/docker"
)

const (
	projectLabel  = "mobius.project.id"
	sessionLabel  = "mobius.session.id"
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
	s := &Sandbox{ID: nanoid.New(), ProjectID: projectID, Status: Pending, Health: Unknown, CreatedAt: time.Now().UTC()}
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

func (m *Lifecycle) EnsureSessionRunning(ctx context.Context, projectID, sessionID string) error {
	return m.startSession(ctx, projectID, sessionID, false)
}

func (m *Lifecycle) RestartSession(ctx context.Context, projectID, sessionID string) error {
	return m.startSession(ctx, projectID, sessionID, true)
}

func (m *Lifecycle) startSession(ctx context.Context, projectID, sessionID string, restart bool) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := activeProject(ctx, tx, projectID); err != nil {
		return err
	}
	s, err := load(ctx, tx, projectID)
	if err != nil {
		return err
	}
	if activeStage(s.Stage) {
		return errors.New("sandbox provisioning is active")
	}
	if s.ImageID == "" {
		return ErrUnprovisioned
	}
	spec, err := m.sessionSpec(s, sessionID)
	if err != nil {
		return err
	}
	if err := checkDir(spec.Workspace, "session workspace"); err != nil {
		return err
	}
	if err := checkDir(spec.SessionState, "session state"); err != nil {
		return err
	}
	c, err := m.find(ctx, spec.Labels)
	if err != nil {
		return err
	}
	// If the project image was rebuilt, replace the stale session container.
	if c.ID != "" && c.ImageID != spec.ImageID {
		if err := m.engine.Discard(ctx, c.ID); err != nil {
			return fmt.Errorf("replace stale session container: %w", err)
		}
		c = docker.Container{}
	}
	if c.ID == "" {
		if err := m.engine.Create(ctx, spec); err != nil && !errdefs.IsConflict(err) {
			return fmt.Errorf("create session container: %w", err)
		}
		c, err = m.find(ctx, spec.Labels)
		if err != nil {
			return err
		}
		if c.ID == "" {
			return errors.New("session container name is occupied or disappeared")
		}
	}
	if err := m.engine.Verify(ctx, c.ID, spec); err != nil {
		return err
	}
	switch {
	case restart && c.Running:
		err = m.engine.Restart(ctx, c.ID)
	case !c.Running:
		err = m.engine.Start(ctx, c.ID)
	}
	if err != nil {
		return fmt.Errorf("start session container: %w", err)
	}
	c, err = m.find(ctx, spec.Labels)
	if err != nil {
		return err
	}
	if !c.Running {
		return ErrNotRunning
	}
	if _, err := tx.ExecContext(ctx, "UPDATE project_sessions SET container_id=? WHERE id=?", c.ID, sessionID); err != nil {
		return err
	}
	return tx.Commit()
}

func (m *Lifecycle) StopSession(ctx context.Context, projectID, sessionID string) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	c, err := m.find(ctx, sessionLabels(projectID, sessionID))
	if err != nil {
		return err
	}
	if c.ID == "" {
		return nil
	}
	return m.engine.Stop(ctx, c.ID)
}

func (m *Lifecycle) RemoveSession(ctx context.Context, projectID, sessionID string) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	c, err := m.find(ctx, sessionLabels(projectID, sessionID))
	if err != nil {
		return err
	}
	if c.ID != "" {
		if err := m.engine.Stop(ctx, c.ID); err != nil {
			return fmt.Errorf("stop session container: %w", err)
		}
		if err := m.engine.Discard(ctx, c.ID); err != nil {
			return fmt.Errorf("remove session container: %w", err)
		}
	}
	_, _ = m.db.ExecContext(ctx, "UPDATE project_sessions SET container_id='' WHERE id=?", sessionID)
	return nil
}

// ExecSession ensures the session's isolated container is running and runs argv
// in it as the runtime user, with stdin attached.
func (m *Lifecycle) ExecSession(ctx context.Context, projectID, sessionID string, argv []string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	if err := m.EnsureSessionRunning(ctx, projectID, sessionID); err != nil {
		return 0, err
	}
	s, err := m.loadReadyImage(ctx, projectID)
	if err != nil {
		return 0, err
	}
	spec, err := m.sessionSpec(s, sessionID)
	if err != nil {
		return 0, err
	}
	c, err := m.find(ctx, spec.Labels)
	if err != nil {
		return 0, err
	}
	if !c.Running {
		return 0, ErrNotRunning
	}
	if err := m.engine.Verify(ctx, c.ID, spec); err != nil {
		return 0, err
	}
	return m.engine.ExecInput(ctx, c.ID, argv, stdin, stdout, stderr)
}

func (m *Lifecycle) HealthCheckSession(ctx context.Context, projectID, sessionID string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	s, err := m.loadReadyImage(ctx, projectID)
	if err != nil {
		return err
	}
	spec, err := m.sessionSpec(s, sessionID)
	if err != nil {
		return err
	}
	c, err := m.find(ctx, spec.Labels)
	if err != nil {
		return err
	}
	if !c.Running {
		return ErrNotRunning
	}
	if err := m.engine.Verify(ctx, c.ID, spec); err != nil {
		return err
	}
	probe, cancelProbe := context.WithTimeout(ctx, 4*time.Second)
	defer cancelProbe()
	if err := m.engine.CheckRunner(probe, c.ID); err != nil {
		return fmt.Errorf("check runner: %w", err)
	}
	return nil
}

// SessionContainer returns the Docker container summary for a session, or an
// empty Container if no container currently exists.
func (m *Lifecycle) SessionContainer(ctx context.Context, projectID, sessionID string) (docker.Container, error) {
	return m.find(ctx, sessionLabels(projectID, sessionID))
}

// Remove stops and removes all session containers for the project and deletes
// its sandbox record. Project workspace data and images remain available.
func (m *Lifecycle) Remove(ctx context.Context, projectID string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if m.engine != nil {
		for _, kind := range []string{"session", "runtime"} {
			found, err := m.engine.Find(ctx, map[string]string{docker.ManagedLabel: "true", projectLabel: projectID, resourceLabel: kind})
			if err != nil {
				return err
			}
			for _, c := range found {
				if err := m.engine.Stop(ctx, c.ID); err != nil {
					return fmt.Errorf("stop container %s: %w", c.Name, err)
				}
				if err := m.engine.Discard(ctx, c.ID); err != nil {
					return fmt.Errorf("remove container %s: %w", c.Name, err)
				}
			}
		}
	}
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	s, err := load(ctx, tx, projectID)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if activeStage(s.Stage) {
		return errors.New("sandbox provisioning is active")
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM sandboxes WHERE id=?", s.ID); err != nil {
		return err
	}
	return tx.Commit()
}

// Recover reconciles persisted sandboxes and session containers on server
// startup without starting any containers.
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
		if err := m.recoverProjectImage(ctx, id); err != nil {
			result = errors.Join(result, fmt.Errorf("recover sandbox for project %s: %w", id, err))
		}
	}
	// Reconcile orphan session containers whose session or project no longer exists.
	if err := m.recoverSessionContainers(ctx); err != nil {
		result = errors.Join(result, err)
	}
	return result
}

func (m *Lifecycle) recoverProjectImage(ctx context.Context, projectID string) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	s, err := load(ctx, tx, projectID)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if activeStage(s.Stage) {
		return nil
	}
	before := *s
	if err := activeProject(ctx, tx, projectID); errors.Is(err, project.ErrNotFound) {
		// Stop and remove any containers left behind for a deleted project.
		found, findErr := m.engine.Find(ctx, map[string]string{docker.ManagedLabel: "true", projectLabel: projectID})
		if findErr != nil {
			return findErr
		}
		for _, c := range found {
			_ = m.engine.Stop(ctx, c.ID)
			_ = m.engine.Discard(ctx, c.ID)
		}
		return tx.Commit()
	} else if err != nil {
		return err
	}
	if s.ImageID != "" {
		if _, err := m.engine.InspectImage(ctx, s.ImageID); err != nil {
			s.Status, s.Health = Failed, Unknown
		} else {
			s.Status, s.Health, s.ContainerID = Ready, Healthy, ""
		}
	}
	if *s != before {
		if err := saveRuntime(ctx, tx, s); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (m *Lifecycle) recoverSessionContainers(ctx context.Context) error {
	found, err := m.engine.Find(ctx, map[string]string{docker.ManagedLabel: "true", resourceLabel: "session"})
	if err != nil {
		return err
	}
	var result error
	for _, c := range found {
		sessionID := ""
		// Extract session ID from container name "mobius-session-<id>".
		if len(c.Name) > len("mobius-session-") {
			sessionID = c.Name[len("mobius-session-"):]
		}
		var exists bool
		if sessionID != "" {
			err := m.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM project_sessions s JOIN projects p ON p.id = s.project_id WHERE s.id=? AND p.deleted_at IS NULL)`, sessionID).Scan(&exists)
			if err != nil {
				result = errors.Join(result, err)
				continue
			}
		}
		if !exists {
			if err := m.engine.Stop(ctx, c.ID); err != nil {
				result = errors.Join(result, err)
			}
			if err := m.engine.Discard(ctx, c.ID); err != nil {
				result = errors.Join(result, err)
			}
		}
	}
	return result
}

func (m *Lifecycle) loadReadyImage(ctx context.Context, projectID string) (*Sandbox, error) {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if err := activeProject(ctx, tx, projectID); err != nil {
		return nil, err
	}
	s, err := load(ctx, tx, projectID)
	if err != nil {
		return nil, err
	}
	if activeStage(s.Stage) {
		return nil, errors.New("sandbox provisioning is active")
	}
	if s.ImageID == "" {
		return nil, ErrUnprovisioned
	}
	return s, nil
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

func sessionLabels(projectID, sessionID string) map[string]string {
	return map[string]string{
		docker.ManagedLabel: "true",
		projectLabel:        projectID,
		sessionLabel:        sessionID,
		resourceLabel:       "session",
	}
}

func (m *Lifecycle) sessionSpec(s *Sandbox, sessionID string) (docker.ContainerSpec, error) {
	ws := m.workspace.SessionWorkspace(s.ProjectID, sessionID)
	state := m.workspace.SessionState(s.ProjectID, sessionID)
	if ws == "" || state == "" {
		return docker.ContainerSpec{}, project.ErrInvalid
	}
	return docker.ContainerSpec{
		Name:         "mobius-session-" + sessionID,
		ImageID:      s.ImageID,
		Workspace:    ws,
		SessionState: state,
		Labels:       sessionLabels(s.ProjectID, sessionID),
		NanoCPUs:     int64(math.Round(m.limits.CPUs * 1e9)),
		MemoryBytes:  m.limits.MemoryBytes,
		PIDs:         m.limits.PIDs,
	}, nil
}

func (m *Lifecycle) find(ctx context.Context, labels map[string]string) (docker.Container, error) {
	found, err := m.engine.Find(ctx, labels)
	if err != nil {
		return docker.Container{}, fmt.Errorf("discover runtime: %w", err)
	}
	if len(found) == 0 {
		return docker.Container{}, nil
	}
	if len(found) > 1 {
		return docker.Container{}, errors.New("conflicting runtime containers")
	}
	return found[0], nil
}

func checkDir(path, label string) error {
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("%s is missing", label)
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
