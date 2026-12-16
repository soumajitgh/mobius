// Package sandbox runs each session in its own container. A container starts
// from the shared Mobius base image, or from the sandbox image its project
// chose; a session's repository is cloned on the host and mounted at
// /workspace, and the project's tool cache at /var/lib/mobius-tools. The
// session host installs the toolchains the repository pins with mise and runs
// the repository's own .mobius/setup.sh when the session starts.
package sandbox

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/containerd/errdefs"
	"github.com/soumajitgh/mobius/server/internal/modules/project"
	"github.com/soumajitgh/mobius/server/internal/runtime/sandbox/docker"
)

const (
	projectLabel    = "mobius.project.id"
	sessionLabel    = "mobius.session.id"
	resourceLabel   = "mobius.resource.type"
	containerPrefix = "mobius-session-"
)

// Lifecycle starts, stops and removes session containers.
type Lifecycle struct {
	db        *sql.DB
	workspace project.Workspace
	engine    *docker.Backend
	limits    Limits
	images    Images
}

// New uses the migrated pool from database.OpenSQLite. Its immediate
// transactions serialize lifecycle mutations across server processes. images
// are the sandbox images projects may choose; it may be nil.
func New(db *sql.DB, workspace project.Workspace, engine *docker.Backend, limits Limits, images Images) (*Lifecycle, error) {
	if err := limits.Validate(); err != nil {
		return nil, err
	}
	if err := images.Validate(); err != nil {
		return nil, err
	}
	return &Lifecycle{db: db, workspace: workspace, engine: engine, limits: limits, images: maps.Clone(images)}, nil
}

// EnsureSessionRunning creates and starts the session's container if needed.
// A container from another image than its project's is replaced, so
// rebuilding an image, or choosing another for the project, reaches every
// session the next time it starts.
func (m *Lifecycle) EnsureSessionRunning(ctx context.Context, projectID, sessionID string) error {
	_, err := m.running(ctx, projectID, sessionID)
	return err
}

func (m *Lifecycle) running(ctx context.Context, projectID, sessionID string) (docker.Container, error) {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return docker.Container{}, err
	}
	defer tx.Rollback()
	image, err := activeProject(ctx, tx, projectID)
	if err != nil {
		return docker.Container{}, err
	}
	spec, err := m.sessionSpec(ctx, projectID, sessionID, image)
	if err != nil {
		return docker.Container{}, err
	}
	if err := checkDir(spec.Workspace, "session workspace"); err != nil {
		return docker.Container{}, err
	}
	if err := checkDir(spec.SessionState, "session state"); err != nil {
		return docker.Container{}, err
	}
	// A container also starts outside a session start, for a terminal or the
	// editor, so the cache may not exist yet, or was removed to free space.
	if err := m.workspace.PrepareToolCache(projectID); err != nil {
		return docker.Container{}, err
	}
	c, err := m.find(ctx, spec.Labels)
	if err != nil {
		return docker.Container{}, err
	}
	// Replace a container built from another image, or created under other
	// resource caps or another layout of mounts and environment: Docker fixes
	// them when it creates a container.
	if c.ID != "" && (c.ImageID != spec.ImageID || c.NanoCPUs != spec.NanoCPUs || c.MemoryBytes != spec.MemoryBytes ||
		c.Labels[docker.LayoutLabel] != docker.Layout) {
		if err := m.engine.Discard(ctx, c.ID); err != nil {
			return docker.Container{}, fmt.Errorf("replace stale session container: %w", err)
		}
		c = docker.Container{}
	}
	if c.ID == "" {
		if err := m.engine.Create(ctx, spec); err != nil && !errdefs.IsConflict(err) {
			return docker.Container{}, fmt.Errorf("create session container: %w", err)
		}
		if c, err = m.find(ctx, spec.Labels); err != nil {
			return docker.Container{}, err
		}
		if c.ID == "" {
			return docker.Container{}, errors.New("session container name is occupied or disappeared")
		}
	}
	if err := m.engine.Verify(ctx, c.ID, spec); err != nil {
		return docker.Container{}, err
	}
	if !c.Running {
		if err := m.engine.Start(ctx, c.ID); err != nil {
			return docker.Container{}, fmt.Errorf("start session container: %w", err)
		}
		if c, err = m.find(ctx, spec.Labels); err != nil {
			return docker.Container{}, err
		}
		if !c.Running {
			return docker.Container{}, ErrNotRunning
		}
	}
	if _, err := tx.ExecContext(ctx, "UPDATE project_sessions SET container_id=? WHERE id=?", c.ID, sessionID); err != nil {
		return docker.Container{}, err
	}
	return c, tx.Commit()
}

// ExecSession starts the session's container if needed and runs argv in it as
// the runtime user, with stdin attached.
func (m *Lifecycle) ExecSession(ctx context.Context, projectID, sessionID string, argv []string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	c, err := m.running(ctx, projectID, sessionID)
	if err != nil {
		return 0, err
	}
	return m.engine.ExecInput(ctx, c.ID, argv, stdin, stdout, stderr)
}

// StopSession stops the session's container and keeps it for the next start.
func (m *Lifecycle) StopSession(ctx context.Context, projectID, sessionID string) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	c, err := m.find(ctx, sessionLabels(projectID, sessionID))
	if err != nil || c.ID == "" {
		return err
	}
	return m.engine.Stop(ctx, c.ID)
}

// RemoveSession stops and deletes the session's container.
func (m *Lifecycle) RemoveSession(ctx context.Context, projectID, sessionID string) error {
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	c, err := m.find(ctx, sessionLabels(projectID, sessionID))
	if err != nil {
		return err
	}
	if err := m.discard(ctx, c); err != nil {
		return err
	}
	_, _ = m.db.ExecContext(ctx, "UPDATE project_sessions SET container_id='' WHERE id=?", sessionID)
	return nil
}

// SessionContainer returns the session's container, or an empty Container if
// it has none.
func (m *Lifecycle) SessionContainer(ctx context.Context, projectID, sessionID string) (docker.Container, error) {
	return m.find(ctx, sessionLabels(projectID, sessionID))
}

// ownedContainers returns every Mobius-managed container whose workspace lies
// in this server's projects directory, so servers sharing a Docker engine
// leave each other's containers alone.
func (m *Lifecycle) ownedContainers(ctx context.Context) ([]docker.Container, error) {
	root, err := filepath.EvalSymlinks(m.workspace.Root())
	if err != nil {
		return nil, fmt.Errorf("resolve projects directory: %w", err)
	}
	found, err := m.engine.Find(ctx, map[string]string{docker.ManagedLabel: "true"})
	if err != nil {
		return nil, err
	}
	var owned []docker.Container
	for _, c := range found {
		if rel, err := filepath.Rel(root, c.Workspace); c.Workspace == "" || err != nil || !filepath.IsLocal(rel) {
			continue
		}
		owned = append(owned, c)
	}
	return owned, nil
}

// StopAll stops every running Mobius container belonging to this server while
// keeping the containers for the next server start.
func (m *Lifecycle) StopAll(ctx context.Context) error {
	owned, err := m.ownedContainers(ctx)
	if err != nil {
		return err
	}
	var running []docker.Container
	for _, c := range owned {
		if c.Running {
			running = append(running, c)
		}
	}
	if len(running) == 0 {
		return nil
	}
	errs := make([]error, len(running))
	var wg sync.WaitGroup
	for i, c := range running {
		wg.Add(1)
		go func(idx int, id string) {
			defer wg.Done()
			if err := m.engine.Stop(ctx, id); err != nil {
				errs[idx] = fmt.Errorf("stop container %s: %w", id, err)
			}
		}(i, c.ID)
	}
	wg.Wait()
	return errors.Join(errs...)
}

// Recover removes every Mobius container of this server that is not a live
// session's container: those of deleted sessions or projects, and any left by
// older versions. A container belongs to this server when its workspace lies
// in this server's projects directory, so servers sharing a Docker engine
// leave each other's containers alone. It runs on server startup and never
// starts a container.
func (m *Lifecycle) Recover(ctx context.Context) error {
	owned, err := m.ownedContainers(ctx)
	if err != nil {
		return err
	}
	var result error
	for _, c := range owned {
		exists := false
		if c.Labels[resourceLabel] == "session" {
			err = m.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM project_sessions s JOIN projects p ON p.id = s.project_id
				WHERE s.id=? AND p.id=? AND p.deleted_at IS NULL)`, c.Labels[sessionLabel], c.Labels[projectLabel]).Scan(&exists)
		}
		if err == nil && !exists {
			err = m.discard(ctx, c)
		}
		result = errors.Join(result, err)
	}
	return result
}

func (m *Lifecycle) discard(ctx context.Context, c docker.Container) error {
	if c.ID == "" {
		return nil
	}
	if err := m.engine.Stop(ctx, c.ID); err != nil {
		return fmt.Errorf("stop session container: %w", err)
	}
	if err := m.engine.Discard(ctx, c.ID); err != nil {
		return fmt.Errorf("remove session container: %w", err)
	}
	return nil
}

func sessionLabels(projectID, sessionID string) map[string]string {
	return map[string]string{
		docker.ManagedLabel: "true",
		projectLabel:        projectID,
		sessionLabel:        sessionID,
		resourceLabel:       "session",
	}
}

// sessionSpec describes the session's container. It pins the current ID of
// the project's image, so a rebuilt image replaces older containers.
func (m *Lifecycle) sessionSpec(ctx context.Context, projectID, sessionID, image string) (docker.ContainerSpec, error) {
	ws := m.workspace.SessionWorkspace(projectID, sessionID)
	state := m.workspace.SessionState(projectID, sessionID)
	tools := m.workspace.ProjectTools(projectID)
	if ws == "" || state == "" || tools == "" {
		return docker.ContainerSpec{}, project.ErrInvalid
	}
	id, err := m.imageID(ctx, image)
	if err != nil {
		return docker.ContainerSpec{}, err
	}
	return docker.ContainerSpec{
		Name:         containerPrefix + sessionID,
		ImageID:      id,
		Workspace:    ws,
		SessionState: state,
		Tools:        tools,
		Labels:       sessionLabels(projectID, sessionID),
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
	switch len(found) {
	case 0:
		return docker.Container{}, nil
	case 1:
		return found[0], nil
	}
	return docker.Container{}, errors.New("conflicting runtime containers")
}

func checkDir(path, label string) error {
	info, err := os.Stat(path)
	if err != nil || !info.IsDir() {
		return fmt.Errorf("%s is missing", label)
	}
	return nil
}

// activeProject returns the sandbox image an active project chose, empty for
// the base image.
func activeProject(ctx context.Context, tx *sql.Tx, projectID string) (string, error) {
	var image string
	err := tx.QueryRowContext(ctx, "SELECT sandbox_image FROM projects WHERE id=? AND deleted_at IS NULL", projectID).Scan(&image)
	if errors.Is(err, sql.ErrNoRows) {
		return "", project.ErrNotFound
	}
	return image, err
}
