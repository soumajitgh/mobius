package app

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	sqlite3 "github.com/mattn/go-sqlite3"
	"github.com/soumajitgh/mobius/server/internal/config"
	"github.com/soumajitgh/mobius/server/internal/database"
	"github.com/soumajitgh/mobius/server/internal/session"
	"github.com/soumajitgh/mobius/server/internal/turn"
	"github.com/soumajitgh/mobius/server/internal/workspace"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestTurnSubmissionConcurrencyAndOwnership(t *testing.T) {
	ctx := t.Context()
	app := openTurnTestApp(t, config.Config{DataDir: t.TempDir()})
	owner := insertProjectUser(t, app.db)
	other := insertProjectUser(t, app.db)
	first := createTurnSession(t, app.Projects, owner)
	second, err := app.Projects.Sessions.Create(ctx, owner, session.CreateInput{WorkspaceID: first.WorkspaceID})
	require.NoError(t, err)

	type submission struct {
		result turn.SubmitResult
		err    error
	}
	race := func(sessionID uuid.UUID, keys [2]uuid.UUID) [2]submission {
		start := make(chan struct{})
		results := make(chan submission, 2)
		for _, key := range keys {
			go func() {
				<-start
				result, err := app.Projects.Turns.SubmitTurn(ctx, owner, sessionID, key, "same prompt")
				results <- submission{result, err}
			}()
		}
		close(start)
		return [2]submission{<-results, <-results}
	}

	key := uuid.New()
	matching := race(first.ID, [2]uuid.UUID{key, key})
	require.NoError(t, matching[0].err)
	require.NoError(t, matching[1].err)
	require.NotEqual(t, matching[0].result.Replayed, matching[1].result.Replayed)
	require.Equal(t, matching[0].result.Turn, matching[1].result.Turn)
	requireTurnCount(t, app, 1)

	for _, request := range []uuid.UUID{key, uuid.New()} {
		result, err := app.Projects.Turns.SubmitTurn(ctx, other, first.ID, request, "same prompt")
		require.ErrorIs(t, err, session.ErrNotFound)
		require.Zero(t, result)
	}
	_, err = app.Projects.Turns.SubmitTurn(ctx, owner, uuid.New(), key, "same prompt")
	require.ErrorIs(t, err, session.ErrNotFound)
	_, err = app.Projects.Turns.SubmitTurn(ctx, owner, first.ID, key, "same prompt ")
	require.ErrorIs(t, err, turn.ErrIdempotencyConflict)
	replayed, err := app.Projects.Turns.SubmitTurn(ctx, owner, first.ID, key, "same prompt")
	require.NoError(t, err)
	require.Equal(t, matching[0].result.Turn, replayed.Turn)
	requireTurnCount(t, app, 1)

	distinct := race(second.ID, [2]uuid.UUID{key, uuid.New()})
	var accepted, conflicts int
	for _, outcome := range distinct {
		switch {
		case outcome.err == nil:
			accepted++
			require.Equal(t, second.ID, outcome.result.Turn.SessionID)
		case errors.Is(outcome.err, turn.ErrTurnAlreadyActive):
			conflicts++
		default:
			t.Fatal(outcome.err)
		}
	}
	require.Equal(t, 1, accepted)
	require.Equal(t, 1, conflicts)
	requireTurnCount(t, app, 2)
}

func TestTurnStatusAndValidation(t *testing.T) {
	ctx := t.Context()
	app := openTurnTestApp(t, config.Config{DataDir: t.TempDir()})
	owner := insertProjectUser(t, app.db)
	owned := createTurnSession(t, app.Projects, owner)
	pool := app.db.Pool

	maxPrompt := strings.Repeat("é", turn.MaxPromptBytes/2)
	for _, prompt := range []string{"", "\n\t\u00a0", "\xff", maxPrompt + "a"} {
		result, err := app.Projects.Turns.SubmitTurn(ctx, owner, owned.ID, uuid.New(), prompt)
		require.ErrorIs(t, err, turn.ErrInvalidInput)
		require.Zero(t, result)
	}
	_, err := app.Projects.Turns.SubmitTurn(ctx, owner, owned.ID, uuid.Nil, "prompt")
	require.ErrorIs(t, err, turn.ErrInvalidInput)
	requireTurnCount(t, app, 0)

	key := uuid.New()
	original, err := app.Projects.Turns.SubmitTurn(ctx, owner, owned.ID, key, maxPrompt)
	require.NoError(t, err)
	require.Equal(t, turn.Queued, original.Turn.Status)

	changeState := func(status turn.Status) time.Time {
		t.Helper()
		at := original.Turn.UpdatedAt.Add(time.Second)
		_, err := pool.ExecContext(ctx, "UPDATE agent_turns SET status = ?, updated_at = ? WHERE id = ?",
			status, at.Format(database.SQLiteTimestamp), original.Turn.ID)
		require.NoError(t, err)
		return at
	}

	for _, status := range []turn.Status{turn.Queued, turn.Dispatching, turn.Running, turn.WaitingApproval, turn.Interrupting, turn.Unknown} {
		changeState(status)
		_, err = app.Projects.Turns.SubmitTurn(ctx, owner, owned.ID, uuid.New(), "different request")
		require.ErrorIs(t, err, turn.ErrTurnAlreadyActive, "status %s", status)
	}

	for _, status := range []turn.Status{turn.Completed, turn.Failed, turn.Cancelled, turn.Interrupted} {
		at := changeState(status)
		replay, err := app.Projects.Turns.SubmitTurn(ctx, owner, owned.ID, key, maxPrompt)
		require.NoError(t, err)
		require.True(t, replay.Replayed)
		require.Equal(t, original.Turn.ID, replay.Turn.ID)
		require.Equal(t, status, replay.Turn.Status)
		require.Equal(t, at, replay.Turn.UpdatedAt)
		require.Equal(t, maxPrompt, replay.Turn.Prompt)
	}

	_, err = pool.ExecContext(ctx, "UPDATE agent_sessions SET provider = 'other' WHERE id = ?", owned.ID)
	require.NoError(t, err)
	replay, err := app.Projects.Turns.SubmitTurn(ctx, owner, owned.ID, key, maxPrompt)
	require.NoError(t, err)
	require.True(t, replay.Replayed)
	_, err = app.Projects.Turns.SubmitTurn(ctx, owner, owned.ID, key, "different prompt")
	require.ErrorIs(t, err, turn.ErrIdempotencyConflict)
	_, err = app.Projects.Turns.SubmitTurn(ctx, owner, owned.ID, uuid.New(), "different request")
	require.ErrorIs(t, err, turn.ErrSessionNotAccepting)
	requireTurnCount(t, app, 1)

	_, err = pool.ExecContext(ctx, "UPDATE agent_sessions SET provider = ? WHERE id = ?", session.OpenCode, owned.ID)
	require.NoError(t, err)
	next, err := app.Projects.Turns.SubmitTurn(ctx, owner, owned.ID, uuid.New(), "next prompt")
	require.NoError(t, err)
	require.Equal(t, turn.Queued, next.Turn.Status)
	require.NotEqual(t, original.Turn.ID, next.Turn.ID)
	requireTurnCount(t, app, 2)

	insert := func(sessionID, requestID uuid.UUID, prompt string, status turn.Status) error {
		_, err := pool.ExecContext(ctx, `INSERT INTO agent_turns
			(id, session_id, client_request_id, prompt, status, created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)`, uuid.New(), sessionID, requestID, prompt, status)
		return err
	}
	checkConstraint := func(err error, code sqlite3.ErrNoExtended) {
		t.Helper()
		var failure sqlite3.Error
		require.ErrorAs(t, err, &failure)
		require.Equal(t, code, failure.ExtendedCode)
	}
	checkConstraint(insert(owned.ID, key, "reused key", turn.Completed), sqlite3.ErrConstraintUnique)
	checkConstraint(insert(owned.ID, uuid.New(), "second writer", turn.Running), sqlite3.ErrConstraintUnique)
	checkConstraint(insert(owned.ID, uuid.New(), "invalid status", "invalid"), sqlite3.ErrConstraintCheck)
	checkConstraint(insert(owned.ID, uuid.New(), maxPrompt+"a", turn.Completed), sqlite3.ErrConstraintCheck)
	checkConstraint(insert(uuid.New(), uuid.New(), "missing session", turn.Completed), sqlite3.ErrConstraintForeignKey)
	// The foreign key retains history even after every turn is terminal.
	_, err = pool.ExecContext(ctx, "UPDATE agent_turns SET status = 'completed' WHERE session_id = ?", owned.ID)
	require.NoError(t, err)
	_, err = pool.ExecContext(ctx, "DELETE FROM agent_sessions WHERE id = ?", owned.ID)
	require.Error(t, err)
	requireTurnCount(t, app, 2)
}

func TestTurnStorageErrors(t *testing.T) {
	ctx := t.Context()
	cfg := config.Config{DataDir: t.TempDir()}
	app := openTurnTestApp(t, cfg)
	owner := insertProjectUser(t, app.db)
	owned := createTurnSession(t, app.Projects, owner)
	other := createTurnSession(t, app.Projects, owner)

	// Hold a write transaction on a second connection to the real database.
	_, err := app.db.Pool.ExecContext(ctx, "PRAGMA busy_timeout = 0")
	require.NoError(t, err)
	writer, err := database.OpenSQLite(ctx, filepath.Join(cfg.DataDir, "db", "mobius.db"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, writer.Pool.Close()) })
	lock, err := writer.Pool.BeginTx(ctx, nil)
	require.NoError(t, err)
	defer lock.Rollback()
	_, err = lock.ExecContext(ctx, "UPDATE agent_sessions SET updated_at = CURRENT_TIMESTAMP WHERE id = ?", owned.ID)
	require.NoError(t, err)

	key := uuid.New()
	_, err = app.Projects.Turns.SubmitTurn(ctx, owner, owned.ID, key, "prompt")
	require.ErrorIs(t, err, turn.ErrStorageBusy)
	require.NotErrorIs(t, err, turn.ErrTurnAlreadyActive)
	require.NotErrorIs(t, err, turn.ErrIdempotencyConflict)
	requireTurnCount(t, app, 0)
	require.NoError(t, lock.Rollback())
	stored, err := app.Projects.Turns.SubmitTurn(ctx, owner, owned.ID, key, "prompt")
	require.NoError(t, err)
	require.False(t, stored.Replayed)

	_, err = app.db.Pool.ExecContext(ctx, "CREATE UNIQUE INDEX turn_test_unrelated_unique ON agent_turns (prompt)")
	require.NoError(t, err)
	_, err = app.Projects.Turns.SubmitTurn(ctx, owner, other.ID, uuid.New(), "prompt")
	require.ErrorIs(t, err, turn.ErrInsertCollision)
	require.NotErrorIs(t, err, turn.ErrTurnAlreadyActive)
	require.NotErrorIs(t, err, turn.ErrStorageBusy)
	requireTurnCount(t, app, 1)

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	_, err = app.Projects.Turns.SubmitTurn(cancelled, owner, other.ID, uuid.New(), "another prompt")
	require.ErrorIs(t, err, context.Canceled)
}

func turnTestEnv(string) (string, bool) { return "", false }

func openTurnTestApp(t *testing.T, cfg config.Config) *Application {
	t.Helper()
	app, err := Open(t.Context(), cfg, turnTestEnv, zap.NewNop().Sugar())
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, app.Close()) })
	return app
}

func createTurnSession(t *testing.T, projects *Projects, owner uuid.UUID) session.Session {
	t.Helper()
	project, err := projects.Workspaces.Create(t.Context(), owner, workspace.CreateInput{Name: "Turn test"})
	require.NoError(t, err)
	record, err := projects.Sessions.Create(t.Context(), owner, session.CreateInput{WorkspaceID: project.ID})
	require.NoError(t, err)
	return record
}

func requireTurnCount(t *testing.T, app *Application, want int) {
	t.Helper()
	var count int
	require.NoError(t, app.db.Pool.QueryRowContext(t.Context(), "SELECT count(*) FROM agent_turns").Scan(&count))
	require.Equal(t, want, count)
}
