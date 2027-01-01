package config

import (
	"fmt"
	"os"
	"path/filepath"
)

// DataDir holds the absolute paths of the stores under an instance data directory.
type DataDir struct {
	databasePath    string
	llmStorePath    string
	projectsPath    string
	claudePath      string
	antigravityPath string
	harnessPath     string
}

// NewDataDir resolves the store paths under root without creating anything on disk.
func NewDataDir(root string) (DataDir, error) {
	if !filepath.IsAbs(root) {
		return DataDir{}, fmt.Errorf("MOBIUS_SERVER_DATA_DIR must be an absolute path, got %q", root)
	}
	return DataDir{
		databasePath:    filepath.Join(root, "db", "mobius.db"),
		llmStorePath:    filepath.Join(root, "credentials", "providers.json"),
		projectsPath:    filepath.Join(root, "projects"),
		claudePath:      filepath.Join(root, "credentials", "claude"),
		antigravityPath: filepath.Join(root, "credentials", "antigravity"),
		harnessPath:     filepath.Join(root, "harnesses"),
	}, nil
}

// LoadDataDir resolves MOBIUS_SERVER_DATA_DIR or defaults to .mobius in the user's home directory.
func LoadDataDir(lookup func(string) (string, bool)) (DataDir, error) {
	if root, explicit := lookup("MOBIUS_SERVER_DATA_DIR"); explicit {
		return NewDataDir(root)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return DataDir{}, fmt.Errorf("set MOBIUS_SERVER_DATA_DIR: resolve home directory: %w", err)
	}
	return NewDataDir(filepath.Join(home, ".mobius"))
}

// DatabasePath returns the SQLite database path. SQLite keeps its sidecars beside it.
func (d DataDir) DatabasePath() string { return d.databasePath }

// LLMStorePath returns the path to the encrypted profiles and connections store.
func (d DataDir) LLMStorePath() string { return d.llmStorePath }

// ProjectsPath returns the directory for persistent project workspaces.
func (d DataDir) ProjectsPath() string { return d.projectsPath }

// ClaudeLoginsPath returns the directory where the Claude Code CLI keeps the
// sign-in of each Claude subscription connection.
func (d DataDir) ClaudeLoginsPath() string { return d.claudePath }

// AntigravityLoginsPath returns the directory that holds the Google sign-in of
// each Antigravity subscription connection.
func (d DataDir) AntigravityLoginsPath() string { return d.antigravityPath }

// HarnessesPath returns the directory of the harness versions the server
// installs. It can be deleted: sessions then run the versions in the image.
func (d DataDir) HarnessesPath() string { return d.harnessPath }
