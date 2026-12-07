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
	connectionsVersion = 1
	catalogVersion     = 2
	chatGPTVersion     = 3
	maxFileSize        = 8 << 20
	// Keep deriving the same key so the SDK can open credential files written before profiles.
	keyPurpose = "mobius/agentcreds/providers/v1"
	catalogAAD = "mobius/llm/catalog/v2"
	chatGPTAAD = "mobius/llm/catalog/v3"
)

var ErrUnreadable = errors.New("cannot decrypt or decode the LLM store")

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

// read returns an empty catalog when the file has never been written.
func (s *Store) read(dir *os.Root) (catalog, error) {
	f, err := openPrivate(dir, filepath.Base(s.path), os.O_RDONLY)
	if errors.Is(err, os.ErrNotExist) {
		return catalog{}, nil
	}
	if err != nil {
		return catalog{}, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxFileSize+1))
	if err != nil {
		return catalog{}, err
	}
	var encoded envelope
	if len(data) > maxFileSize || json.Unmarshal(data, &encoded) != nil {
		return catalog{}, ErrUnreadable
	}
	var aad string
	switch encoded.Version {
	case connectionsVersion:
		aad = keyPurpose
	case catalogVersion:
		aad = catalogAAD
	case chatGPTVersion:
		aad = chatGPTAAD
	default:
		return catalog{}, ErrUnreadable
	}
	plain, err := s.aead.Open(nil, nil, encoded.Sealed, []byte(aad))
	if err != nil {
		return catalog{}, ErrUnreadable
	}
	defer clear(plain)
	var all catalog
	if encoded.Version == connectionsVersion {
		err = json.Unmarshal(plain, &all.Connections)
	} else {
		err = json.Unmarshal(plain, &all)
	}
	if err != nil || all.Connections == nil {
		return catalog{}, ErrUnreadable
	}
	return all, nil
}

func (s *Store) write(dir *os.Root, all catalog, aead cipher.AEAD) error {
	plain, err := json.Marshal(all)
	if err != nil {
		return errors.New("encode the LLM store")
	}
	defer clear(plain)
	version, aad := catalogVersion, catalogAAD
	if all.ChatGPTHostID != "" {
		version, aad = chatGPTVersion, chatGPTAAD
	}
	data, err := json.Marshal(envelope{Version: version, Sealed: aead.Seal(nil, nil, plain, []byte(aad))})
	if err != nil {
		return errors.New("encode the LLM store")
	}
	if len(data) > maxFileSize {
		return errors.New("LLM store is full")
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
