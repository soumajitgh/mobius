// Package migrations provides the SQL migrations embedded in the server.
package migrations

import (
	"database/sql"
	"embed"
	"io/fs"

	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"
)

//go:embed *.sql
var files embed.FS

// Provider uses the embedded migrations unless a custom source is supplied.
func Provider(db *sql.DB, source fs.FS) (*goose.Provider, error) {
	if source == nil {
		source = files
	}
	locker, err := lock.NewPostgresSessionLocker()
	if err != nil {
		return nil, err
	}
	return goose.NewProvider(goose.DialectPostgres, db, source, goose.WithSessionLocker(locker))
}
