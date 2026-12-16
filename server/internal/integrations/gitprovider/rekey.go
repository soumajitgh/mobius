package gitprovider

import (
	"context"
	"database/sql"
	"errors"
)

// Rekey reseals every stored token with a new server secret inside tx.
func Rekey(ctx context.Context, tx *sql.Tx, old, next []byte) error {
	from, err := tokenCipher(old)
	if err != nil {
		return err
	}
	to, err := tokenCipher(next)
	if err != nil {
		return err
	}
	rows, err := tx.QueryContext(ctx, "SELECT owner_id, provider, sealed_token FROM git_provider_tokens")
	if err != nil {
		return err
	}
	type row struct {
		owner, provider string
		sealed          []byte
	}
	var all []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.owner, &r.provider, &r.sealed); err != nil {
			rows.Close()
			return err
		}
		all = append(all, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, r := range all {
		aad := tokenAAD(r.owner, r.provider)
		plain, err := from.Open(nil, nil, r.sealed, aad)
		if err != nil {
			return errors.New("cannot decrypt Git provider tokens with the current MOBIUS_SECRET_TOKEN")
		}
		sealed := to.Seal(nil, nil, plain, aad)
		clear(plain)
		if _, err := tx.ExecContext(ctx, "UPDATE git_provider_tokens SET sealed_token=? WHERE owner_id=? AND provider=?", sealed, r.owner, r.provider); err != nil {
			return err
		}
	}
	return nil
}
