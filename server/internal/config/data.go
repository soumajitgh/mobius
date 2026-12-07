package config

import (
	"fmt"
	"os"
	"path/filepath"
)

// DataDir holds the absolute paths of the stores under an instance data directory.
type DataDir struct {
	databasePath            string
	providerCredentialsPath string
}

// NewDataDir resolves the store paths under root without creating anything on disk.
func NewDataDir(root string) (DataDir, error) {
	if !filepath.IsAbs(root) {
		return DataDir{}, fmt.Errorf("MOBIUS_DATA_DIR must be an absolute path, got %q", root)
	}
	return DataDir{
		databasePath:            filepath.Join(root, "db", "mobius.db"),
		providerCredentialsPath: filepath.Join(root, "credentials", "providers.json"),
	}, nil
}

// LoadDataDir resolves MOBIUS_DATA_DIR or defaults to .mobius in the user's home directory.
func LoadDataDir(lookup func(string) (string, bool)) (DataDir, error) {
	if root, explicit := lookup("MOBIUS_DATA_DIR"); explicit {
		return NewDataDir(root)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return DataDir{}, fmt.Errorf("set MOBIUS_DATA_DIR: resolve home directory: %w", err)
	}
	return NewDataDir(filepath.Join(home, ".mobius"))
}

// DatabasePath returns the SQLite database path. SQLite keeps its sidecars beside it.
func (d DataDir) DatabasePath() string { return d.databasePath }

// ProviderCredentialsPath returns the path reserved for the provider credential store.
func (d DataDir) ProviderCredentialsPath() string { return d.providerCredentialsPath }
