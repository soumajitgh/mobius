package metrics

import (
	"context"
	"database/sql"
	"fmt"
)

// Store keeps one-minute rollups in SQLite so long ranges survive restarts.
// Use the migrated pool from database.OpenSQLite.
type Store struct {
	db *sql.DB
}

func NewStore(db *sql.DB) *Store { return &Store{db: db} }

type rollup struct {
	key string
	Point
}

func (s *Store) save(ctx context.Context, rows []rollup) error {
	if len(rows) == 0 {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.PrepareContext(ctx, "INSERT OR REPLACE INTO metric_rollups (series, bucket, avg, max, samples) VALUES (?, ?, ?, ?, ?)")
	if err != nil {
		return err
	}
	defer stmt.Close()
	for _, r := range rows {
		if _, err := stmt.ExecContext(ctx, r.key, r.T, r.Avg, r.Max, r.N); err != nil {
			return fmt.Errorf("save metric rollup: %w", err)
		}
	}
	return tx.Commit()
}

// load returns rollups at or after since, oldest first, keyed by series.
func (s *Store) load(ctx context.Context, since int64) (map[string][]Point, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT series, bucket, avg, max, samples FROM metric_rollups WHERE bucket >= ? ORDER BY bucket", since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]Point{}
	for rows.Next() {
		var key string
		var p Point
		if err := rows.Scan(&key, &p.T, &p.Avg, &p.Max, &p.N); err != nil {
			return nil, err
		}
		out[key] = append(out[key], p)
	}
	return out, rows.Err()
}

func (s *Store) prune(ctx context.Context, before int64) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM metric_rollups WHERE bucket < ?", before)
	return err
}
