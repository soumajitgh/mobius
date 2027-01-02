package database_test

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/mattn/go-sqlite3"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/database"
)

func TestSQLiteFileAndReplacementConnection(t *testing.T) {
	name := "data # percent%"
	if runtime.GOOS != "windows" {
		name += "?"
	}
	root := filepath.Join(t.TempDir(), name)
	path := filepath.Join(root, "db", "mobius.db")
	if err := database.PrepareSQLite(path); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(root, "db"))
	if err != nil || !info.IsDir() {
		t.Fatalf("database directory: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
		t.Errorf("database directory mode = %o", info.Mode().Perm())
	}
	db, err := database.OpenSQLite(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Pool.Close() })
	info, err = os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("database file mode = %o", info.Mode().Perm())
	}
	pool, err := db.DB.DB()
	if err != nil || pool != db.Pool || pool.Stats().MaxOpenConnections != 1 {
		t.Fatalf("GORM does not share the single-connection pool: %v", err)
	}
	_, err = pool.ExecContext(t.Context(), `CREATE TABLE parent (id INTEGER PRIMARY KEY);
		CREATE TABLE child (parent_id INTEGER REFERENCES parent (id));`)
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxIdleConns(0)
	pool.SetMaxIdleConns(1)
	var journal string
	var foreignKeys, busyTimeout, synchronous int
	err = pool.QueryRowContext(t.Context(), `SELECT
		(SELECT journal_mode FROM pragma_journal_mode),
		(SELECT foreign_keys FROM pragma_foreign_keys),
		(SELECT timeout FROM pragma_busy_timeout),
		(SELECT synchronous FROM pragma_synchronous)`).Scan(&journal, &foreignKeys, &busyTimeout, &synchronous)
	if err != nil || journal != "wal" || foreignKeys != 1 || busyTimeout != 5000 || synchronous != 2 {
		t.Fatalf("replacement connection settings: %s %d %d %d (%v)", journal, foreignKeys, busyTimeout, synchronous, err)
	}
	_, err = pool.ExecContext(t.Context(), "INSERT INTO child VALUES (42)")
	var constraint sqlite3.Error
	if !errors.As(err, &constraint) || constraint.ExtendedCode != sqlite3.ErrConstraintForeignKey {
		t.Fatalf("foreign key insertion returned %v", err)
	}
}

func TestDataDirReportsFileInsteadOfDirectory(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "db")
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := database.PrepareSQLite(filepath.Join(path, "mobius.db")); err == nil || !strings.Contains(err.Error(), path) {
		t.Fatalf("invalid directory error: %v", err)
	}
}

func TestDataDirReportsUnwritableDirectory(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("requires Unix permissions and an unprivileged account")
	}
	root := t.TempDir()
	path := filepath.Join(root, "db")
	if err := os.Mkdir(path, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o700) })
	if err := database.PrepareSQLite(filepath.Join(path, "mobius.db")); err == nil || !strings.Contains(err.Error(), path) {
		t.Fatalf("unwritable directory error: %v", err)
	}
}

func TestTimestampOrderingAndParsing(t *testing.T) {
	t0 := time.Date(2027, 1, 2, 3, 4, 5, 0, time.UTC)
	t1 := t0.Add(500 * time.Nanosecond)
	t2 := t0.Add(500 * time.Millisecond)

	s0 := database.FormatTimestamp(t0)
	s1 := database.FormatTimestamp(t1)
	s2 := database.FormatTimestamp(t2)

	if !(s0 < s1 && s1 < s2) {
		t.Fatalf("fixed-width timestamps did not sort chronologically: %q < %q < %q", s0, s1, s2)
	}
	if len(s0) != len(s1) || len(s1) != len(s2) {
		t.Fatalf("timestamp widths differ: %q %q %q", s0, s1, s2)
	}
	for i, tc := range []struct {
		raw  string
		want time.Time
	}{
		{s0, t0},
		{s1, t1},
		{s2, t2},
		{"2027-01-02 03:04:05.000000", t0},
		{"2027-01-02T03:04:05Z", t0},
	} {
		got, err := database.ParseTimestamp(tc.raw)
		if err != nil || !got.Equal(tc.want) {
			t.Errorf("case %d: ParseTimestamp(%q) = (%v, %v), want %v", i, tc.raw, got, err, tc.want)
		}
	}
	if got := database.FormatTimestamp(time.Time{}); got != "" {
		t.Errorf("FormatTimestamp(zero) = %q, want empty", got)
	}
}
