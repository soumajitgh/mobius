package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/soumajitgh/mobius/server/internal/database"
	"github.com/soumajitgh/mobius/server/internal/identity"
)

type identityExport struct {
	InstanceState []struct {
		ID            int        `json:"id"`
		Initialized   bool       `json:"initialized"`
		InitializedAt *time.Time `json:"initialized_at"`
		CreatedAt     time.Time  `json:"created_at"`
		UpdatedAt     time.Time  `json:"updated_at"`
	} `json:"instance_state"`
	Users []struct {
		ID                string     `json:"id"`
		Name              string     `json:"name"`
		Email             string     `json:"email"`
		PasswordHash      string     `json:"password_hash"`
		Role              string     `json:"role"`
		IsActive          bool       `json:"is_active"`
		LastLoginAt       *time.Time `json:"last_login_at"`
		PasswordChangedAt time.Time  `json:"password_changed_at"`
		CreatedAt         time.Time  `json:"created_at"`
		UpdatedAt         time.Time  `json:"updated_at"`
		DeletedAt         *time.Time `json:"deleted_at"`
	} `json:"users"`
	Sessions []struct {
		ID               string     `json:"id"`
		UserID           string     `json:"user_id"`
		TokenFamilyID    string     `json:"token_family_id"`
		RefreshTokenHash string     `json:"refresh_token_hash"`
		UserAgent        string     `json:"user_agent"`
		IPAddress        *string    `json:"ip_address"`
		ExpiresAt        time.Time  `json:"expires_at"`
		LastUsedAt       time.Time  `json:"last_used_at"`
		RevokedAt        *time.Time `json:"revoked_at"`
		CreatedAt        time.Time  `json:"created_at"`
	} `json:"sessions"`
	RefreshHistory []struct {
		Hash      string `json:"hash"`
		SessionID string `json:"session_id"`
	} `json:"refresh_history"`
}

func importPostgres(ctx context.Context, pool *sql.DB, filename string) error {
	data, err := os.ReadFile(filename)
	if err != nil {
		return err
	}
	var source identityExport
	if err := json.Unmarshal(data, &source); err != nil {
		return fmt.Errorf("decode the PostgreSQL identity export: %w", err)
	}
	if len(source.InstanceState) != 1 || source.InstanceState[0].ID != 1 ||
		source.Users == nil || source.Sessions == nil || source.RefreshHistory == nil {
		return fmt.Errorf("export must contain instance_state row 1 and arrays for users, sessions, and refresh_history")
	}
	for i, user := range source.Users {
		if user.Email == "" || user.Email != identity.NormalizeEmail(user.Email) {
			return fmt.Errorf("user row %d has a noncanonical email", i+1)
		}
	}

	tx, err := pool.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var empty bool
	err = tx.QueryRowContext(ctx, `SELECT id = 1 AND NOT initialized
		AND NOT EXISTS (SELECT 1 FROM users)
		AND NOT EXISTS (SELECT 1 FROM sessions)
		AND NOT EXISTS (SELECT 1 FROM refresh_history) FROM instance_state`).Scan(&empty)
	if err != nil {
		return fmt.Errorf("inspect the SQLite baseline, run migrate up first: %w", err)
	}
	if !empty {
		return fmt.Errorf("import requires a fresh, uninitialized SQLite database")
	}

	for _, user := range source.Users {
		_, err := tx.ExecContext(ctx, `INSERT INTO users (id, name, email, password_hash, role, is_active,
			last_login_at, password_changed_at, created_at, updated_at, deleted_at) VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
			user.ID, user.Name, user.Email, user.PasswordHash, user.Role, user.IsActive, nullableTimestamp(user.LastLoginAt),
			utcTimestamp(user.PasswordChangedAt), utcTimestamp(user.CreatedAt), utcTimestamp(user.UpdatedAt), nullableTimestamp(user.DeletedAt))
		if err != nil {
			return fmt.Errorf("import users: %w", err)
		}
	}
	for _, session := range source.Sessions {
		_, err := tx.ExecContext(ctx, `INSERT INTO sessions (id, user_id, token_family_id, refresh_token_hash, user_agent,
			ip_address, expires_at, last_used_at, revoked_at, created_at) VALUES (?,?,?,?,?,?,?,?,?,?)`,
			session.ID, session.UserID, session.TokenFamilyID, session.RefreshTokenHash, session.UserAgent, session.IPAddress,
			utcTimestamp(session.ExpiresAt), utcTimestamp(session.LastUsedAt), nullableTimestamp(session.RevokedAt), utcTimestamp(session.CreatedAt))
		if err != nil {
			return fmt.Errorf("import sessions: %w", err)
		}
	}
	for _, history := range source.RefreshHistory {
		if _, err := tx.ExecContext(ctx, `INSERT INTO refresh_history (hash, session_id) VALUES (?,?)`, history.Hash, history.SessionID); err != nil {
			return fmt.Errorf("import refresh history: %w", err)
		}
	}
	state := source.InstanceState[0]
	if _, err := tx.ExecContext(ctx, `UPDATE instance_state SET initialized=?, initialized_at=?, created_at=?, updated_at=? WHERE id=1`,
		state.Initialized, nullableTimestamp(state.InitializedAt), utcTimestamp(state.CreatedAt), utcTimestamp(state.UpdatedAt)); err != nil {
		return fmt.Errorf("import instance state: %w", err)
	}
	var stateCount, userCount, sessionCount, historyCount, foreignKeyErrors int
	err = tx.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM instance_state), (SELECT count(*) FROM users),
		(SELECT count(*) FROM sessions), (SELECT count(*) FROM refresh_history), (SELECT count(*) FROM pragma_foreign_key_check)`).
		Scan(&stateCount, &userCount, &sessionCount, &historyCount, &foreignKeyErrors)
	if err != nil {
		return fmt.Errorf("verify the SQLite import: %w", err)
	}
	if stateCount != 1 || userCount != len(source.Users) || sessionCount != len(source.Sessions) ||
		historyCount != len(source.RefreshHistory) || foreignKeyErrors != 0 {
		return fmt.Errorf("SQLite import failed row count or foreign key verification")
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit the SQLite import: %w", err)
	}
	fmt.Printf("Imported %d instance state, %d users, %d sessions, and %d refresh history rows.\n", stateCount, userCount, sessionCount, historyCount)
	return nil
}

func utcTimestamp(value time.Time) string {
	return value.UTC().Format(database.SQLiteTimestamp)
}

func nullableTimestamp(value *time.Time) any {
	if value == nil {
		return nil
	}
	return utcTimestamp(*value)
}
