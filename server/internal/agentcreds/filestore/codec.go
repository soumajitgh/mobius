package filestore

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
)

const (
	fileVersion = 1
	maxFileSize = 8 << 20
	keyPurpose  = "mobius/agentcreds/providers/v1"
)

var ErrUnreadable = errors.New("cannot decrypt or decode provider credentials")

type envelope struct {
	Version int    `json:"version"`
	Sealed  []byte `json:"sealed"`
}

func credentialCipher(secret []byte) (cipher.AEAD, error) {
	if len(secret) < 32 {
		return nil, errors.New("provider credentials require at least 32 bytes of key material")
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

// read returns a nil map when the file has never been written.
func (s *Store) read(dir *os.Root) (connections, error) {
	f, err := openPrivate(dir, filepath.Base(s.path), os.O_RDONLY)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxFileSize+1))
	if err != nil {
		return nil, err
	}
	var encoded envelope
	if len(data) > maxFileSize || json.Unmarshal(data, &encoded) != nil || encoded.Version != fileVersion {
		return nil, ErrUnreadable
	}
	plain, err := s.aead.Open(nil, nil, encoded.Sealed, []byte(keyPurpose))
	if err != nil {
		return nil, ErrUnreadable
	}
	defer clear(plain)
	var all connections
	if err := json.Unmarshal(plain, &all); err != nil || all == nil {
		return nil, ErrUnreadable
	}
	return all, nil
}

func (s *Store) write(dir *os.Root, all connections, aead cipher.AEAD) error {
	plain, err := json.Marshal(all)
	if err != nil {
		return errors.New("encode provider credentials")
	}
	defer clear(plain)
	data, err := json.Marshal(envelope{Version: fileVersion, Sealed: aead.Seal(nil, nil, plain, []byte(keyPurpose))})
	if err != nil {
		return errors.New("encode provider credentials")
	}
	if len(data) > maxFileSize {
		return errors.New("provider credential store is full")
	}

	name := ".providers-" + rand.Text()
	f, err := dir.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer dir.Remove(name)
	_, writeErr := f.Write(data)
	if err := errors.Join(writeErr, f.Sync(), f.Close()); err != nil {
		return err
	}
	if err := dir.Rename(name, filepath.Base(s.path)); err != nil {
		return err
	}
	d, err := dir.Open(".")
	if err != nil {
		return err
	}
	defer d.Close()
	return d.Sync()
}
