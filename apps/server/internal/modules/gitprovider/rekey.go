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
	return reseal(tx.WithContext(ctx), from, to)
}

func (r gitProviderTokenRecord) aad() []byte {
	return tokenAAD(r.OwnerID, r.Provider+"\x00"+r.ID+"\x00"+r.Host)
}

func reseal(tx *gorm.DB, from, to cipher.AEAD) error {
	var all []gitProviderTokenRecord
	if err := tx.Find(&all).Error; err != nil {
		return err
	}
	for _, r := range all {
		aad := r.aad()
		plain, err := from.Open(nil, nil, r.SealedToken, aad)
		if err != nil {
			return errors.New("cannot decrypt Git provider tokens with the current MOBIUS_SERVER_SECRET_TOKEN")
		}
		sealed := to.Seal(nil, nil, plain, aad)
		clear(plain)
		if err := tx.Model(&gitProviderTokenRecord{}).
			Where("id = ?", r.ID).Update("sealed_token", sealed).Error; err != nil {
			return err
		}
	}
	return nil
}
