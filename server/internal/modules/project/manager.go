package project

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/soumajitgh/mobius/server/internal/platform/nanoid"
)

type manager struct {
	store     store
	workspace Workspace
}

// New initializes the project manager and recovers empty directories left by an
// interrupted creation. Use the migrated pool from database.OpenSQLite, whose
// immediate transactions serialize workspace mutations across server instances.
func New(ctx context.Context, db *sql.DB, projectsDir string) (Manager, error) {
	workspace, err := NewWorkspace(projectsDir)
	if err != nil {
		return nil, err
	}
	if err := workspace.prepare(); err != nil {
		return nil, fmt.Errorf("prepare projects directory: %w", err)
	}
	m := &manager{store: store{db}, workspace: workspace}
	if err := m.recover(ctx); err != nil {
		return nil, fmt.Errorf("recover project workspaces: %w", err)
	}
	return m, nil
}

func (m *manager) Create(ctx context.Context, req CreateRequest) (_ *Project, err error) {
	p := &Project{
		Name: req.Name, Description: req.Description, RepositoryURL: req.RepositoryURL,
		DefaultBranch: req.DefaultBranch, SetupInstructions: req.SetupInstructions, SandboxImage: req.SandboxImage,
	}
	if err := p.validate(); err != nil {
		return nil, err
	}
	tx, err := m.store.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	p.ID = nanoid.New()
	p.CreatedAt = time.Now().UTC()
	p.UpdatedAt = p.CreatedAt

	root, err := m.workspace.open()
	if err != nil {
		return nil, fmt.Errorf("open projects directory: %w", err)
	}
	defer root.Close()
	if err := root.Mkdir(p.ID, 0o700); err != nil {
		return nil, fmt.Errorf("create project directory: %w", err)
	}
	defer func() {
		if err != nil {
			if cleanupErr := pruneEmpty(root, p.ID); cleanupErr != nil {
				err = errors.Join(err, fmt.Errorf("clean up project workspace %s: %w", p.ID, cleanupErr))
			}
		}
	}()
	if err := m.workspace.RuntimeOwnership(p.ID, m.workspace.ProjectRoot(p.ID)); err != nil {
		return nil, err
	}
	if err := insertProject(ctx, tx, p); err != nil {
		return nil, fmt.Errorf("insert project: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit project: %w", err)
	}
	return p, nil
}

func (m *manager) Get(ctx context.Context, id string) (*Project, error) {
	if err := checkID(id); err != nil {
		return nil, err
	}
	return getProject(ctx, m.store.db, id)
}

func (m *manager) List(ctx context.Context) ([]Project, error) {
	return m.store.list(ctx)
}

func (m *manager) Update(ctx context.Context, id string, req UpdateRequest) error {
	if err := checkID(id); err != nil {
		return err
	}
	tx, err := m.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	p, err := getProject(ctx, tx, id)
	if err != nil {
		return err
	}
	original := *p
	for _, field := range [...]struct {
		dst *string
		src *string
	}{
		{&p.Name, req.Name}, {&p.Description, req.Description},
		{&p.RepositoryURL, req.RepositoryURL}, {&p.DefaultBranch, req.DefaultBranch},
		{&p.SetupInstructions, req.SetupInstructions}, {&p.SandboxImage, req.SandboxImage},
	} {
		if field.src != nil {
			*field.dst = *field.src
		}
	}
	if err := p.validate(); err != nil {
		return err
	}
	if *p == original {
		return nil
	}
	p.UpdatedAt = time.Now().UTC()
	if err := updateProject(ctx, tx, p); err != nil {
		return fmt.Errorf("update project: %w", err)
	}
	return tx.Commit()
}

func (m *manager) SetStarred(ctx context.Context, id string, starred bool) error {
	if err := checkID(id); err != nil {
		return err
	}
	return m.store.setStarred(ctx, id, starred)
}

func (m *manager) Delete(ctx context.Context, id string) error {
	if err := checkID(id); err != nil {
		return err
	}
	return m.store.delete(ctx, id)
}

func (m *manager) recover(ctx context.Context) error {
	tx, err := m.store.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	root, err := m.workspace.open()
	if err != nil {
		return err
	}
	defer root.Close()
	entries, err := readDirectory(root)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		id := entry.Name()
		if !entry.IsDir() || !validID(id) {
			continue
		}
		var registered bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM projects WHERE id=?)", id).Scan(&registered); err != nil {
			return err
		}
		if !registered {
			if err := pruneEmpty(root, id); err != nil {
				return fmt.Errorf("prune interrupted workspace %s: %w", id, err)
			}
		}
	}
	return tx.Commit()
}
