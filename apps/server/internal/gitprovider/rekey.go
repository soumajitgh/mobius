package gitprovider

import (
	"context"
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
	var all []gitProviderTokenRecord
	if err := tx.WithContext(ctx).
		Select("owner_id, provider, sealed_token").
		Find(&all).Error; err != nil {
		return err
	}
	for _, r := range all {
		aad := tokenAAD(r.OwnerID, r.Provider)
		plain, err := from.Open(nil, nil, r.SealedToken, aad)
		if err != nil {
			return errors.New("cannot decrypt Git provider tokens with the current MOBIUS_SERVER_SECRET_TOKEN")
		}
		sealed := to.Seal(nil, nil, plain, aad)
		clear(plain)
		if err := tx.WithContext(ctx).
			Model(&gitProviderTokenRecord{}).
			Where("owner_id = ? AND provider = ?", r.OwnerID, r.Provider).
			Update("sealed_token", sealed).Error; err != nil {
			return err
		}
	}
	return nil
}
