package gitprovider

import (
	"context"
	"crypto/cipher"
	"errors"

	"gorm.io/gorm"
)

// Rekey reseals every stored token with a new server secret inside tx.
func Rekey(ctx context.Context, tx *gorm.DB, old, next []byte) error {
	from, err := tokenCipher(old)
	if err != nil {
		return err
	}
	to, err := tokenCipher(next)
	if err != nil {
		return err
	}
	return reseal(tx.WithContext(ctx), from, to, false)
}

func (r gitProviderTokenRecord) aad() []byte {
	return tokenAAD(r.OwnerID, r.Provider+"\x00"+r.ID+"\x00"+r.Host)
}

// The standalone SQL migrator has no server key. Upgrade old seals atomically
// when the server opens the database or the operator rotates its secret.
func reseal(tx *gorm.DB, from, to cipher.AEAD, legacyOnly bool) error {
	var all []gitProviderTokenRecord
	q := tx
	if legacyOnly {
		q = q.Where("legacy_seal=1")
	}
	if err := q.Find(&all).Error; err != nil {
		return err
	}
	for _, r := range all {
		aad := r.aad()
		if r.LegacySeal {
			aad = tokenAAD(r.OwnerID, r.Provider)
		}
		plain, err := from.Open(nil, nil, r.SealedToken, aad)
		if err != nil {
			return errors.New("cannot decrypt Git provider tokens with the current MOBIUS_SERVER_SECRET_TOKEN")
		}
		sealed := to.Seal(nil, nil, plain, r.aad())
		clear(plain)
		if err := tx.Model(&gitProviderTokenRecord{}).
			Where("id=?", r.ID).Updates(map[string]any{"sealed_token": sealed, "legacy_seal": false}).Error; err != nil {
			return err
		}
	}
	return nil
}
