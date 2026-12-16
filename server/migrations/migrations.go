// Package migrations provides the SQL migrations embedded in the server.
package migrations

import (
	"database/sql"
	"embed"
	"errors"
	"io/fs"

	"github.com/pressly/goose/v3"
)

//go:embed *.sql
var files embed.FS

// Provider uses the embedded migrations unless a custom source is supplied.
func Provider(db *sql.DB, source fs.FS) (*goose.Provider, error) {
	if source == nil {
		// Legacy Goose versions overlap the pre-release development period.
		var exists bool
		if err := db.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='goose_db_version')").Scan(&exists); err != nil {
			return nil, err
		}
		if exists {
			var legacy bool
			if err := db.QueryRow("SELECT EXISTS(SELECT 1 FROM goose_db_version WHERE version_id=20261205000000)").Scan(&legacy); err != nil {
				return nil, err
			}
			if legacy {
				return nil, errors.New("pre-release database requires offline conversion (see server/migrations/README.md)")
			}
		}
		source = files
	}
	return goose.NewProvider(goose.DialectSQLite3, db, source)
}
