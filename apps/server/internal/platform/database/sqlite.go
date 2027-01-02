package database

import (
	"context"
	"database/sql"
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

// TimestampFormat is the fixed-width UTC RFC3339 format used for SQLite
// timestamps so lexicographical ordering matches chronological order while
// preserving full nanosecond precision.
const TimestampFormat = "2006-01-02T15:04:05.000000000Z"

// FormatTimestamp formats t as a fixed-width UTC RFC3339 timestamp, or "" if
// t is zero.
func FormatTimestamp(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(TimestampFormat)
}

// ParseTimestamp parses a stored SQLite timestamp in RFC3339/RFC3339Nano or
// legacy space-separated UTC DATETIME layouts.
func ParseTimestamp(raw string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t.UTC(), nil
	}
	for _, layout := range []string{
		"2006-01-02 15:04:05.000000",
		"2006-01-02 15:04:05",
	} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC(), nil
		}
	}
	return time.Time{}, fmt.Errorf("parse SQLite timestamp %q", raw)
}

// PrepareSQLite creates the database directory and file if needed.
func PrepareSQLite(path string) error {
	if !filepath.IsAbs(path) {
		return fmt.Errorf("SQLite database path must be absolute, got %q", path)
	}
	dbDir := filepath.Dir(path)
	if err := os.MkdirAll(dbDir, 0o700); err != nil {
		return fmt.Errorf("create database directory %q: %w", dbDir, err)
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return fmt.Errorf("open database file %q: %w", path, err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close database file %q: %w", path, err)
	}
	return nil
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
		"_txlock":       {"immediate"},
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
	if _, err := pool.ExecContext(startup, "PRAGMA temp_store = MEMORY"); err != nil {
		return nil, fmt.Errorf("configure SQLite temp_store for %q: %w", path, err)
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

// Close runs SQLite query-planner optimization and closes the underlying pool.
func (s *SQLite) Close() error {
	if s == nil || s.Pool == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	_, _ = s.Pool.ExecContext(ctx, "PRAGMA optimize")
	cancel()
	return s.Pool.Close()
}
