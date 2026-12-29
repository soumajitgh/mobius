package sandbox

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

const (
	loginLabel           = "mobius.login.id"
	loginContainerPrefix = "mobius-login-"
)

// Logins locates the directories where provider CLIs keep their sign-ins.
type Logins struct {
	// Roots contain every login directory, one root per CLI.
	Roots []string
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

// RunLogin runs use in a throwaway container with only the login directory
// mounted for writing. A later call for the same directory replaces the
// container of an earlier one.
func (m *Lifecycle) RunLogin(ctx context.Context, dir string, use TaskFunc) error {
	return m.runTask(ctx, task{kind: "login", label: loginLabel, prefix: loginContainerPrefix, dir: dir}, use)
}
