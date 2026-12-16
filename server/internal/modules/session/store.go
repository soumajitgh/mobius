package session

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

var columns = []string{
	"id", "project_id", "owner_id", "profile_id", "title", "status", "last_error",
	"harness", "harness_session_id", "container_id", "approval", "started_at", "starred_at",
	"pr_number", "pr_url", "pr_state", "pr_title", "pr_base", "pr_synced_at",
	"created_at", "updated_at", "harness_kind",
	"commands_json", "prompt_capabilities_json",
}

func selectColumns(prefix string) string {
	return prefix + strings.Join(columns, ", "+prefix)
}

type scanner interface{ Scan(...any) error }

func scanSession(row scanner) (*Session, error) {
	var s Session
	var owner, started, starred, created, updated string
	var prNumber int
	var prURL, prState, prTitle, prBase, prSynced string
	var commandsJSON, capsJSON string
	err := row.Scan(&s.ID, &s.ProjectID, &owner, &s.ProfileID, &s.Title, &s.Status, &s.LastError,
		&s.Harness, &s.HarnessSessionID, &s.ContainerID, &s.Approval, &started, &starred,
		&prNumber, &prURL, &prState, &prTitle, &prBase, &prSynced,
		&created, &updated, &s.HarnessKind,
		&commandsJSON, &capsJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if s.OwnerID, err = uuid.Parse(owner); err != nil {
		return nil, fmt.Errorf("session %s owner: %w", s.ID, err)
	}
	if started != "" {
		if s.StartedAt, err = time.Parse(time.RFC3339Nano, started); err != nil {
			return nil, err
		}
	}
	if starred != "" {
		if s.StarredAt, err = time.Parse(time.RFC3339Nano, starred); err != nil {
			return nil, err
		}
	}
	if prNumber > 0 {
		pr := &PullRequest{
			Number: prNumber,
			URL:    prURL,
			State:  prState,
			Title:  prTitle,
			Base:   prBase,
		}
		if prSynced != "" {
			if pr.SyncedAt, err = time.Parse(time.RFC3339Nano, prSynced); err != nil {
				return nil, err
			}
		}
		s.PR = pr
	}
	if commandsJSON != "" {
		_ = json.Unmarshal([]byte(commandsJSON), &s.Commands)
	}
	if capsJSON != "" {
		_ = json.Unmarshal([]byte(capsJSON), &s.PromptCapabilities)
	}
	if s.CreatedAt, err = time.Parse(time.RFC3339Nano, created); err != nil {
		return nil, err
	}
	if s.UpdatedAt, err = time.Parse(time.RFC3339Nano, updated); err != nil {
		return nil, err
	}
	return &s, nil
}

func formatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339Nano)
}

func getSession(ctx context.Context, q queryer, id string) (*Session, error) {
	return scanSession(q.QueryRowContext(ctx, "SELECT "+selectColumns("")+" FROM project_sessions WHERE id=?", id))
}

// listSessions returns a project's sessions, or the sessions of every active
// project when projectID is empty. Starred sessions come first (most recently
// starred first), followed by unstarred sessions oldest first.
func listSessions(ctx context.Context, q queryer, projectID string) ([]Session, error) {
	query := "SELECT " + selectColumns("s.") + " FROM project_sessions s JOIN projects p ON p.id = s.project_id WHERE p.deleted_at IS NULL"
	var args []any
	if projectID != "" {
		query += " AND s.project_id=?"
		args = append(args, projectID)
	}
	rows, err := q.QueryContext(ctx, query+" ORDER BY (s.starred_at != '') DESC, s.starred_at DESC, s.created_at, s.id", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Session
	for rows.Next() {
		s, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *s)
	}
	return out, rows.Err()
}

// LastActivity returns when each session's conversation last changed: the
// time of its latest stored event, keyed by session ID. Sessions without
// events are left out.
func (m *Manager) LastActivity(ctx context.Context) (map[string]time.Time, error) {
	// The primary key (session_id, seq) finds each session's latest event.
	rows, err := m.db.QueryContext(ctx, `SELECT s.id,
		(SELECT e.created_at FROM session_events e WHERE e.session_id = s.id ORDER BY e.seq DESC LIMIT 1)
		FROM project_sessions s`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]time.Time{}
	for rows.Next() {
		var id string
		var at sql.NullString
		if err := rows.Scan(&id, &at); err != nil {
			return nil, err
		}
		if !at.Valid || at.String == "" {
			continue
		}
		t, err := time.Parse(time.RFC3339Nano, at.String)
		if err != nil {
			return nil, fmt.Errorf("session %s activity: %w", id, err)
		}
		out[id] = t
	}
	return out, rows.Err()
}

func insertSession(ctx context.Context, q queryer, s *Session) error {
	if s.Approval == "" {
		s.Approval = ApprovalAuto
	}
	if s.HarnessKind == "" {
		s.HarnessKind = DefaultHarness
	}
	var prNumber int
	var prURL, prState, prTitle, prBase, prSynced string
	if s.PR != nil {
		prNumber, prURL, prState, prTitle, prBase, prSynced = s.PR.Number, s.PR.URL, s.PR.State, s.PR.Title, s.PR.Base, formatTime(s.PR.SyncedAt)
	}
	commandsJSON := marshalJSONOr(s.Commands, "[]")
	capsJSON := marshalJSONOr(s.PromptCapabilities, "{}")
	_, err := q.ExecContext(ctx, "INSERT INTO project_sessions ("+selectColumns("")+") VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
		s.ID, s.ProjectID, s.OwnerID.String(), s.ProfileID, s.Title, s.Status, s.LastError,
		s.Harness, s.HarnessSessionID, s.ContainerID, s.Approval, formatTime(s.StartedAt), formatTime(s.StarredAt),
		prNumber, prURL, prState, prTitle, prBase, prSynced,
		formatTime(s.CreatedAt), formatTime(s.UpdatedAt), s.HarnessKind,
		commandsJSON, capsJSON)
	return err
}

func marshalJSONOr(v any, fallback string) string {
	b, err := json.Marshal(v)
	if err != nil || len(b) == 0 || string(b) == "null" {
		return fallback
	}
	return string(b)
}

func updateSessionPR(ctx context.Context, q queryer, id string, pr *PullRequest, now time.Time) error {
	var prNumber int
	var prURL, prState, prTitle, prBase, prSynced string
	if pr != nil {
		prNumber, prURL, prState, prTitle, prBase, prSynced = pr.Number, pr.URL, pr.State, pr.Title, pr.Base, formatTime(pr.SyncedAt)
	}
	_, err := q.ExecContext(ctx,
		"UPDATE project_sessions SET pr_number=?, pr_url=?, pr_state=?, pr_title=?, pr_base=?, pr_synced_at=?, updated_at=? WHERE id=?",
		prNumber, prURL, prState, prTitle, prBase, prSynced, formatTime(now), id,
	)
	return err
}

func updateSession(ctx context.Context, q queryer, s *Session) error {
	_, err := q.ExecContext(ctx, "UPDATE project_sessions SET title=?, status=?, last_error=?, harness=?, harness_session_id=?, started_at=?, commands_json=?, prompt_capabilities_json=?, updated_at=? WHERE id=?",
		s.Title, s.Status, s.LastError, s.Harness, s.HarnessSessionID, formatTime(s.StartedAt),
		marshalJSONOr(s.Commands, "[]"), marshalJSONOr(s.PromptCapabilities, "{}"),
		formatTime(s.UpdatedAt), s.ID)
	return err
}

func updateSessionCommands(ctx context.Context, q queryer, id string, cmds []AvailableCommand, now time.Time) error {
	_, err := q.ExecContext(ctx, "UPDATE project_sessions SET commands_json=?, updated_at=? WHERE id=?",
		marshalJSONOr(cmds, "[]"), formatTime(now), id)
	return err
}

func hasUserMessages(ctx context.Context, q queryer, sessionID string) (bool, error) {
	var ok bool
	err := q.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM session_events WHERE session_id=? AND type=?)", sessionID, EventUserMessage).Scan(&ok)
	return ok, err
}

func activeProject(ctx context.Context, q queryer, id string) error {
	var ok bool
	err := q.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM projects WHERE id=? AND deleted_at IS NULL)", id).Scan(&ok)
	if err == nil && !ok {
		return fmt.Errorf("%w: project not found", ErrInvalid)
	}
	return err
}
