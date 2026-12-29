package sandbox

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"math"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/runtime/sandbox/docker"
	"gorm.io/gorm"
)

const (
	loginLabel           = "mobius.login.id"
	loginContainerPrefix = "mobius-login-"
	loginRemoveTimeout   = 20 * time.Second
)

// Logins locates the directories where provider CLIs keep their sign-ins.
type Logins struct {
	// Root contains every login directory.
	Root string
	// ForProfile returns the login directory a session on the owner's LLM
	// profile mounts, or "" for none.
	ForProfile func(ctx context.Context, owner uuid.UUID, profileID string) (string, error)
}

// UseLogins lets sessions mount CLI sign-ins. Call it before any container starts.
func (m *Lifecycle) UseLogins(logins Logins) { m.logins = logins }

// sessionLogin returns the login directory of the session's current profile.
func (m *Lifecycle) sessionLogin(ctx context.Context, sessionID string) (string, error) {
	if m.logins.ForProfile == nil {
		return "", nil
	}
	var row struct{ OwnerID, ProfileID string }
	err := m.db.WithContext(ctx).Table("project_sessions").Select("owner_id, profile_id").Where("id = ?", sessionID).Take(&row).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	owner, err := uuid.Parse(row.OwnerID)
	if err != nil {
		return "", fmt.Errorf("parse session owner: %w", err)
	}
	return m.logins.ForProfile(ctx, owner, row.ProfileID)
}

// RunLogin starts a container from the base image with only the login
// directory mounted, passes use a way to run commands in it and the
// directory's path there, and removes the container afterwards. A later call
// for the same directory replaces the container of an earlier one.
func (m *Lifecycle) RunLogin(ctx context.Context, dir string, use func(exec func(ctx context.Context, argv []string, stdin io.Reader, stdout io.Writer) (int, error), target string) error) (err error) {
	image, err := m.imageID(ctx, "")
	if err != nil {
		return err
	}
	id := fmt.Sprintf("%x", sha256.Sum256([]byte(dir)))[:24]
	labels := map[string]string{docker.ManagedLabel: "true", resourceLabel: "login", loginLabel: id}
	stale, err := m.find(ctx, labels)
	if err != nil {
		return err
	}
	if stale.ID != "" {
		if err := m.engine.Discard(ctx, stale.ID); err != nil {
			return fmt.Errorf("replace login container: %w", err)
		}
	}
	if err := m.engine.Create(ctx, docker.ContainerSpec{
		Name: loginContainerPrefix + id, ImageID: image, Workspace: dir, Labels: labels,
		NanoCPUs: int64(math.Round(m.limits.CPUs * 1e9)), MemoryBytes: m.limits.MemoryBytes, PIDs: m.limits.PIDs,
	}); err != nil {
		return fmt.Errorf("create login container: %w", err)
	}
	c, err := m.find(ctx, labels)
	if err != nil {
		return err
	}
	if c.ID == "" {
		return errors.New("login container disappeared")
	}
	defer func() {
		// Removing the container also ends a command that outlived ctx.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), loginRemoveTimeout)
		defer cancel()
		if removeErr := m.engine.Discard(ctx, c.ID); removeErr != nil {
			err = errors.Join(err, fmt.Errorf("remove login container: %w", removeErr))
		}
	}()
	if err := m.engine.Start(ctx, c.ID); err != nil {
		return fmt.Errorf("start login container: %w", err)
	}
	return use(func(ctx context.Context, argv []string, stdin io.Reader, stdout io.Writer) (int, error) {
		return m.engine.ExecInput(ctx, c.ID, argv, stdin, stdout, io.Discard)
	}, docker.WorkspaceTarget)
}
