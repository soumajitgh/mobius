package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

type SQLite struct {
	DB      *gorm.DB
	Pool    *sql.DB
	Version string
}

// SQLiteTimestamp is the UTC representation used for stored identity timestamps.
const SQLiteTimestamp = "2006-01-02 15:04:05.000000"

// PrepareDataDir creates the storage layout and returns the database path.
func PrepareDataDir(root string) (string, error) {
	if !filepath.IsAbs(root) {
		return "", fmt.Errorf("data directory must be an absolute path, got %q", root)
	}
	dbDir := filepath.Join(root, "db")
	for _, dir := range []string{root, dbDir, filepath.Join(root, "workspaces"), filepath.Join(root, "sessions")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return "", fmt.Errorf("create data directory %q: %w", dir, err)
		}
		// MkdirAll succeeds for an existing directory even if it is unwritable.
		probe, err := os.CreateTemp(dir, ".mobius-write-*")
		if err != nil {
			return "", fmt.Errorf("write to data directory %q: %w", dir, err)
		}
		if err := errors.Join(probe.Close(), os.Remove(probe.Name())); err != nil {
			return "", fmt.Errorf("clean up write check in data directory %q: %w", dir, err)
		}
	}
	return filepath.Join(dbDir, "mobius.db"), nil
}

func OpenSQLite(ctx context.Context, path string) (_ *SQLite, err error) {
	uriPath := filepath.ToSlash(path)
	if !strings.HasPrefix(uriPath, "/") {
		uriPath = "/" + uriPath
	}
	options := url.Values{
		"mode":          {"rwc"},
		"_journal_mode": {"WAL"},
		"_foreign_keys": {"on"},
		"_busy_timeout": {"5000"},
		"_synchronous":  {"FULL"},
	}
	dsn := url.URL{Scheme: "file", Path: uriPath, RawQuery: options.Encode()}
	pool, err := sql.Open(sqlite.DriverName, dsn.String())
	if err != nil {
		return nil, fmt.Errorf("open SQLite %q: %w", path, err)
	}
	defer func() {
		if err != nil {
			_ = pool.Close()
		}
	}()
	pool.SetMaxOpenConns(1)
	pool.SetMaxIdleConns(1)

	startup, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := pool.PingContext(startup); err != nil {
		return nil, fmt.Errorf("connect to SQLite %q: %w", path, err)
	}
	var version, journal string
	var foreignKeys, busyTimeout, synchronous int
	if err := pool.QueryRowContext(startup, `SELECT sqlite_version(),
			(SELECT journal_mode FROM pragma_journal_mode),
			(SELECT foreign_keys FROM pragma_foreign_keys),
			(SELECT timeout FROM pragma_busy_timeout),
			(SELECT synchronous FROM pragma_synchronous)`).
		Scan(&version, &journal, &foreignKeys, &busyTimeout, &synchronous); err != nil {
		return nil, fmt.Errorf("read SQLite settings for %q: %w", path, err)
	}
	var major, minor, patch int
	if _, err := fmt.Sscanf(version, "%d.%d.%d", &major, &minor, &patch); err != nil ||
		major*1_000_000+minor*1_000+patch < 3_051_003 {
		return nil, fmt.Errorf("SQLite %q reports version %q, need 3.51.3 or later", path, version)
	}
	if journal != "wal" || foreignKeys != 1 || busyTimeout != 5000 || synchronous != 2 {
		return nil, fmt.Errorf("unexpected SQLite settings for %q: journal_mode=%s foreign_keys=%d busy_timeout=%d synchronous=%d", path, journal, foreignKeys, busyTimeout, synchronous)
	}
	db, err := gorm.Open(sqlite.New(sqlite.Config{Conn: pool}), &gorm.Config{
		DisableAutomaticPing: true,
		Logger:               logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		return nil, fmt.Errorf("configure GORM for SQLite %q: %w", path, err)
	}
	return &SQLite{DB: db, Pool: pool, Version: version}, nil
}
