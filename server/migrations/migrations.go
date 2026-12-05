// Package migrations provides the SQL migrations embedded in the server.
package migrations

import (
	"database/sql"
	"embed"
	"io/fs"

	"github.com/pressly/goose/v3"
)

//go:embed *.sql
var files embed.FS

// Provider uses the embedded migrations unless a custom source is supplied.
func Provider(db *sql.DB, source fs.FS) (*goose.Provider, error) {
	if source == nil {
		source = files
	}
	return goose.NewProvider(goose.DialectSQLite3, db, source)
}
