// Package sqlite persists environment versions and their owner-scoped event log.
package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	env "github.com/soumajitgh/mobius/server/internal/agent/environment"
	"time"
)

type Store struct{ DB *sql.DB }

func stamp(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }
func now() string              { return stamp(time.Now()) }

type execer interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}

func logEvent(ctx context.Context, db execer, id, kind, msg string) error {
	_, err := db.ExecContext(ctx, "INSERT INTO environment_events(build_id,timestamp,kind,message) VALUES(?,?,?,?)", id, now(), kind, msg)
	return err
}
func (s Store) Log(ctx context.Context, id, kind, msg string) error {
	return logEvent(ctx, s.DB, id, kind, msg)
}
func (s Store) Insert(ctx context.Context, v *env.Version) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = tx.QueryRowContext(ctx, "SELECT COALESCE(MAX(version),0)+1 FROM environment_versions WHERE environment_id=?", v.EnvironmentID).Scan(&v.Number); err != nil {
		return err
	}
	input, err := json.Marshal(v.Input)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO environment_versions(id,owner_id,environment_id,version,parent_id,input,base_image,runner_checksum,source_image,suite,status,created,deadline) VALUES(?,?,?,?,NULLIF(?,''),?,?,?,?,?,?,?,?)`, v.ID, v.Owner, v.EnvironmentID, v.Number, v.Parent, string(input), v.Base, v.Checksum, v.Source, v.Suite, v.Status, stamp(v.Created), stamp(v.Deadline))
	if err != nil {
		return err
	}
	if err = logEvent(ctx, tx, v.ID, "state", v.Status); err != nil {
		return err
	}
	return tx.Commit()
}

const columns = "id,owner_id,environment_id,version,coalesce(parent_id,''),input,base_image,runner_checksum,source_image,suite,status,round,repairs,image_id,reason,created,deadline"

type scanner interface{ Scan(...any) error }

func scan(row scanner) (env.Version, error) {
	var v env.Version
	var data, created, deadline string
	err := row.Scan(&v.ID, &v.Owner, &v.EnvironmentID, &v.Number, &v.Parent, &data, &v.Base, &v.Checksum, &v.Source, &v.Suite, &v.Status, &v.Round, &v.Repairs, &v.Image, &v.Reason, &created, &deadline)
	if err != nil {
		return v, err
	}
	if err = json.Unmarshal([]byte(data), &v.Input); err != nil {
		return v, err
	}
	if v.Created, err = time.Parse(time.RFC3339Nano, created); err != nil {
		return v, err
	}
	v.Deadline, err = time.Parse(time.RFC3339Nano, deadline)
	return v, err
}
func (s Store) Get(ctx context.Context, owner, id string) (env.Version, error) {
	return scan(s.DB.QueryRowContext(ctx, "SELECT "+columns+" FROM environment_versions WHERE owner_id=? AND id=?", owner, id))
}
func (s Store) versions(ctx context.Context, where string, args ...any) ([]env.Version, error) {
	rows, err := s.DB.QueryContext(ctx, "SELECT "+columns+" FROM environment_versions WHERE "+where+" ORDER BY created DESC", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []env.Version{}
	for rows.Next() {
		v, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func (s Store) List(ctx context.Context, owner string) ([]env.Version, error) {
	return s.versions(ctx, "owner_id=?", owner)
}
func (s Store) Dirty(ctx context.Context) ([]env.Version, error) { return s.versions(ctx, "dirty=1") }
func (s Store) Clean(ctx context.Context, id string) error {
	_, err := s.DB.ExecContext(ctx, "UPDATE environment_versions SET dirty=0 WHERE id=? AND status IN ('ready','unhealthy','failed','cancelled')", id)
	return err
}
func (s Store) Save(ctx context.Context, v env.Version, previous, message string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE environment_versions SET status=?,round=?,repairs=?,image_id=?,reason=? WHERE id=? AND status=?`, v.Status, v.Round, v.Repairs, v.Image, v.Reason, v.ID, previous)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return env.ErrConflict
	}
	if err = logEvent(ctx, tx, v.ID, "state", message); err != nil {
		return err
	}
	return tx.Commit()
}
func (s Store) Cancel(ctx context.Context, owner, id string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	v, err := scan(tx.QueryRowContext(ctx, "SELECT "+columns+" FROM environment_versions WHERE owner_id=? AND id=?", owner, id))
	if err != nil {
		return err
	}
	if v.Status == "cancelled" {
		return nil
	}
	if v.Terminal() || v.Image != "" {
		return env.ErrConflict
	}
	if _, err = tx.ExecContext(ctx, "UPDATE environment_versions SET status='cancelled' WHERE id=?", id); err != nil {
		return err
	}
	if err = logEvent(ctx, tx, id, "state", "cancelled"); err != nil {
		return err
	}
	return tx.Commit()
}
func (s Store) Events(ctx context.Context, owner, id string, after int64) ([]env.Event, error) {
	if _, err := s.Get(ctx, owner, id); err != nil {
		return nil, err
	}
	rows, err := s.DB.QueryContext(ctx, "SELECT seq,timestamp,kind,message FROM environment_events WHERE build_id=? AND seq>? ORDER BY seq LIMIT 128", id, after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []env.Event{}
	for rows.Next() {
		var e env.Event
		var ts string
		if err = rows.Scan(&e.Sequence, &ts, &e.Kind, &e.Message); err != nil {
			return nil, err
		}
		if e.Timestamp, err = time.Parse(time.RFC3339Nano, ts); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// Pin establishes the project's immutable version even if its container is later recreated.
func (s Store) Pin(ctx context.Context, owner, project, version string) error {
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `INSERT INTO environment_projects(owner_id,project_id,version_id)
 SELECT owner_id,?,id FROM environment_versions WHERE owner_id=? AND id=? AND status='ready'
 ON CONFLICT(owner_id,project_id) DO NOTHING`, project, owner, version)
	if err != nil {
		return err
	}
	var pinned string
	if err = tx.QueryRowContext(ctx, "SELECT version_id FROM environment_projects WHERE owner_id=? AND project_id=?", owner, project).Scan(&pinned); err != nil {
		return err
	}
	if pinned != version {
		return env.ErrConflict
	}
	return tx.Commit()
}
