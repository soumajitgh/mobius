package secretstore

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
)

const keyPurpose = "mobius/secretstore/v1"

func newCipher(secret []byte) (cipher.AEAD, error) {
	if len(secret) < 32 {
		return nil, ErrInvalidKey
	}
	key, err := hkdf.Key(sha256.New, secret, nil, keyPurpose, 32)
	if err != nil {
		return nil, err
	}
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

// rowAAD binds a sealed secret ciphertext to its exact owner, scope, scope ID,
// and name so rows cannot be transplanted across buckets.
func rowAAD(ownerID string, scope Scope, scopeID, name string) []byte {
	return []byte(keyPurpose + "\x00" + ownerID + "\x00" + string(scope) + "\x00" + scopeID + "\x00" + name)
}
