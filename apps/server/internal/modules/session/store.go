package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/database"
	"gorm.io/gorm"
)

type sessionRecord struct {
	GitConnectionID        string `gorm:"column:git_connection_id;default:null"`
	RepositoryURL          string `gorm:"column:repository_url"`
	ID                     string `gorm:"column:id;primaryKey"`
	ProjectID              string `gorm:"column:project_id"`
	OwnerID                string `gorm:"column:owner_id"`
	ProfileID              string `gorm:"column:profile_id"`
	Title                  string `gorm:"column:title"`
	Status                 string `gorm:"column:status"`
	LastError              string `gorm:"column:last_error"`
	Harness                string `gorm:"column:harness"`
	HarnessSessionID       string `gorm:"column:harness_session_id"`
	ContainerID            string `gorm:"column:container_id"`
	Approval               string `gorm:"column:approval"`
	StartedAt              string `gorm:"column:started_at"`
	StarredAt              string `gorm:"column:starred_at"`
	PRNumber               int    `gorm:"column:pr_number"`
	PRURL                  string `gorm:"column:pr_url"`
	PRState                string `gorm:"column:pr_state"`
	PRTitle                string `gorm:"column:pr_title"`
	PRBase                 string `gorm:"column:pr_base"`
	PRSyncedAt             string `gorm:"column:pr_synced_at"`
	CreatedAt              string `gorm:"column:created_at"`
	UpdatedAt              string `gorm:"column:updated_at"`
	HarnessKind            string `gorm:"column:harness_kind"`
	CommandsJSON           string `gorm:"column:commands_json"`
	PromptCapabilitiesJSON string `gorm:"column:prompt_capabilities_json"`
}

func (sessionRecord) TableName() string { return "project_sessions" }

type sessionEventRecord struct {
	SessionID string `gorm:"column:session_id;primaryKey"`
	Seq       int64  `gorm:"column:seq;primaryKey"`
	Type      string `gorm:"column:type"`
	ItemID    string `gorm:"column:item_id"`
	Data      string `gorm:"column:data"`
	CreatedAt string `gorm:"column:created_at"`
}

func (sessionEventRecord) TableName() string { return "session_events" }

func (r sessionRecord) toSession() (*Session, error) {
	s := Session{
		GitConnectionID:  r.GitConnectionID,
		RepositoryURL:    r.RepositoryURL,
		ID:               r.ID,
		ProjectID:        r.ProjectID,
		ProfileID:        r.ProfileID,
		Title:            r.Title,
		Status:           Status(r.Status),
		LastError:        r.LastError,
		Harness:          r.Harness,
		HarnessSessionID: r.HarnessSessionID,
		ContainerID:      r.ContainerID,
		Approval:         Approval(r.Approval),
		HarnessKind:      r.HarnessKind,
	}
	var err error
	if s.OwnerID, err = uuid.Parse(r.OwnerID); err != nil {
		return nil, fmt.Errorf("session %s owner: %w", s.ID, err)
	}
	if r.StartedAt != "" {
		if s.StartedAt, err = database.ParseTimestamp(r.StartedAt); err != nil {
			return nil, err
		}
	}
	if r.StarredAt != "" {
		if s.StarredAt, err = database.ParseTimestamp(r.StarredAt); err != nil {
			return nil, err
		}
	}
	if r.PRNumber > 0 {
		pr := &PullRequest{
			Number: r.PRNumber,
			URL:    r.PRURL,
			State:  r.PRState,
			Title:  r.PRTitle,
			Base:   r.PRBase,
		}
		if r.PRSyncedAt != "" {
			if pr.SyncedAt, err = database.ParseTimestamp(r.PRSyncedAt); err != nil {
				return nil, err
			}
		}
		s.PR = pr
	}
	if r.CommandsJSON != "" {
		if err := json.Unmarshal([]byte(r.CommandsJSON), &s.Commands); err != nil {
			return nil, fmt.Errorf("session %s commands: %w", s.ID, err)
		}
	}
	if r.PromptCapabilitiesJSON != "" {
		if err := json.Unmarshal([]byte(r.PromptCapabilitiesJSON), &s.PromptCapabilities); err != nil {
			return nil, fmt.Errorf("session %s prompt capabilities: %w", s.ID, err)
		}
	}
	if s.CreatedAt, err = database.ParseTimestamp(r.CreatedAt); err != nil {
		return nil, err
	}
	if s.UpdatedAt, err = database.ParseTimestamp(r.UpdatedAt); err != nil {
		return nil, err
	}
	return &s, nil
}

func formatTime(t time.Time) string {
	return database.FormatTimestamp(t)
}

func getSession(ctx context.Context, db *gorm.DB, id string) (*Session, error) {
	var rec sessionRecord
	if err := db.WithContext(ctx).Where("id = ?", id).Take(&rec).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return rec.toSession()
}

// listSessions returns a project's sessions, or the sessions of every active
// project when projectID is empty. Starred sessions come first (most recently
// starred first), followed by unstarred sessions oldest first.
func listSessions(ctx context.Context, db *gorm.DB, projectID string) ([]Session, error) {
	q := db.WithContext(ctx).
		Table("project_sessions s").
		Select("s.*").
		Joins("JOIN projects p ON p.id = s.project_id").
		Where("p.deleted_at IS NULL")
	if projectID != "" {
		q = q.Where("s.project_id = ?", projectID)
	}
	var recs []sessionRecord
	if err := q.Order("(s.starred_at != '') DESC, s.starred_at DESC, s.created_at, s.id").Find(&recs).Error; err != nil {
		return nil, err
	}
	var out []Session
	for _, rec := range recs {
		s, err := rec.toSession()
		if err != nil {
			return nil, err
		}
		out = append(out, *s)
	}
	return out, nil
}

// LastActivity returns when each session's conversation last changed: the
// time of its latest stored event, keyed by session ID. Sessions without
// events are left out.
func (m *Manager) LastActivity(ctx context.Context) (map[string]time.Time, error) {
	// The primary key (session_id, seq) finds each session's latest event.
	var rows []struct {
		ID string  `gorm:"column:id"`
		At *string `gorm:"column:at"`
	}
	if err := m.db.WithContext(ctx).
		Table("project_sessions s").
		Select("s.id, (SELECT e.created_at FROM session_events e WHERE e.session_id = s.id ORDER BY e.seq DESC LIMIT 1) AS at").
		Joins("JOIN projects p ON p.id = s.project_id").
		Where("p.deleted_at IS NULL").
		Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := map[string]time.Time{}
	for _, r := range rows {
		if r.At == nil || *r.At == "" {
			continue
		}
		t, err := database.ParseTimestamp(*r.At)
		if err != nil {
			return nil, fmt.Errorf("session %s activity: %w", r.ID, err)
		}
		out[r.ID] = t
	}
	return out, nil
}

func insertSession(ctx context.Context, db *gorm.DB, s *Session) error {
	// Snapshot both fields in the same transaction as the session insert.
	var binding struct {
		GitConnectionID string `gorm:"column:git_connection_id"`
		RepositoryURL   string `gorm:"column:repository_url"`
	}
	if err := db.WithContext(ctx).Table("projects").Select("git_connection_id,repository_url").Where("id=? AND deleted_at IS NULL", s.ProjectID).Take(&binding).Error; err != nil {
		return err
	}
	s.GitConnectionID, s.RepositoryURL = binding.GitConnectionID, binding.RepositoryURL

	if s.Approval == "" {
		s.Approval = ApprovalAuto
	}
	if s.HarnessKind == "" {
		s.HarnessKind = DefaultHarness
	}
	rec := sessionRecord{
		GitConnectionID:        s.GitConnectionID,
		RepositoryURL:          s.RepositoryURL,
		ID:                     s.ID,
		ProjectID:              s.ProjectID,
		OwnerID:                s.OwnerID.String(),
		ProfileID:              s.ProfileID,
		Title:                  s.Title,
		Status:                 string(s.Status),
		LastError:              s.LastError,
		Harness:                s.Harness,
		HarnessSessionID:       s.HarnessSessionID,
		ContainerID:            s.ContainerID,
		Approval:               string(s.Approval),
		StartedAt:              formatTime(s.StartedAt),
		StarredAt:              formatTime(s.StarredAt),
		CreatedAt:              formatTime(s.CreatedAt),
		UpdatedAt:              formatTime(s.UpdatedAt),
		HarnessKind:            s.HarnessKind,
		CommandsJSON:           marshalJSONOr(s.Commands, "[]"),
		PromptCapabilitiesJSON: marshalJSONOr(s.PromptCapabilities, "{}"),
	}
	if s.PR != nil {
		rec.PRNumber = s.PR.Number
		rec.PRURL = s.PR.URL
		rec.PRState = s.PR.State
		rec.PRTitle = s.PR.Title
		rec.PRBase = s.PR.Base
		rec.PRSyncedAt = formatTime(s.PR.SyncedAt)
	}
	return db.WithContext(ctx).Create(&rec).Error
}

func marshalJSONOr(v any, fallback string) string {
	b, err := json.Marshal(v)
	if err != nil || len(b) == 0 || string(b) == "null" {
		return fallback
	}
	return string(b)
}

func updateSessionPR(ctx context.Context, db *gorm.DB, id string, pr *PullRequest, now time.Time) error {
	var prNumber int
	var prURL, prState, prTitle, prBase, prSynced string
	if pr != nil {
		prNumber, prURL, prState, prTitle, prBase, prSynced = pr.Number, pr.URL, pr.State, pr.Title, pr.Base, formatTime(pr.SyncedAt)
	}
	return db.WithContext(ctx).
		Model(&sessionRecord{}).
		Where("id = ?", id).
		Updates(map[string]any{
			"pr_number":    prNumber,
			"pr_url":       prURL,
			"pr_state":     prState,
			"pr_title":     prTitle,
			"pr_base":      prBase,
			"pr_synced_at": prSynced,
			"updated_at":   formatTime(now),
		}).Error
}

func updateSession(ctx context.Context, db *gorm.DB, s *Session) error {
	return db.WithContext(ctx).
		Model(&sessionRecord{}).
		Where("id = ?", s.ID).
		Updates(map[string]any{
			"title":                    s.Title,
			"status":                   string(s.Status),
			"last_error":               s.LastError,
			"harness":                  s.Harness,
			"harness_session_id":       s.HarnessSessionID,
			"started_at":               formatTime(s.StartedAt),
			"commands_json":            marshalJSONOr(s.Commands, "[]"),
			"prompt_capabilities_json": marshalJSONOr(s.PromptCapabilities, "{}"),
			"updated_at":               formatTime(s.UpdatedAt),
		}).Error
}

func updateSessionCommands(ctx context.Context, db *gorm.DB, id string, cmds []AvailableCommand, now time.Time) error {
	return db.WithContext(ctx).
		Model(&sessionRecord{}).
		Where("id = ?", id).
		Updates(map[string]any{
			"commands_json": marshalJSONOr(cmds, "[]"),
			"updated_at":    formatTime(now),
		}).Error
}

func hasUserMessages(ctx context.Context, db *gorm.DB, sessionID string) (bool, error) {
	var count int64
	err := db.WithContext(ctx).
		Model(&sessionEventRecord{}).
		Where("session_id = ? AND type = ?", sessionID, EventUserMessage).
		Limit(1).
		Count(&count).Error
	return count > 0, err
}

func activeProject(ctx context.Context, db *gorm.DB, id string) error {
	var count int64
	err := db.WithContext(ctx).
		Table("projects").
		Where("id = ? AND deleted_at IS NULL", id).
		Limit(1).
		Count(&count).Error
	if err == nil && count == 0 {
		return fmt.Errorf("%w: project not found", ErrInvalid)
	}
	return err
}
