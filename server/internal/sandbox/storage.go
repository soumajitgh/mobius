package sandbox

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// PrepareDirectories creates just the two writable leaves for a reserved sandbox.
// The deployment must map the Runner's user or group to these directories.
func PrepareDirectories(dataDir string, spec SandboxSpec) error {
	if !spec.HasManagedStorage() {
		return fmt.Errorf("%w: invalid managed storage assignment", ErrInvalidSpec)
	}
	if !filepath.IsAbs(dataDir) || filepath.Clean(dataDir) != dataDir || filepath.Dir(dataDir) == dataDir {
		return fmt.Errorf("sandbox data directory must be a clean absolute directory below the filesystem root")
	}
	resolved, err := filepath.EvalSymlinks(dataDir)
	if err != nil {
		return fmt.Errorf("resolve sandbox data directory %q: %w", dataDir, err)
	}
	if resolved != dataDir {
		return fmt.Errorf("sandbox data directory %q must use its canonical, symlink-free path", dataDir)
	}
	root, err := os.OpenRoot(dataDir)
	if err != nil {
		return fmt.Errorf("open sandbox data directory %q: %w", dataDir, err)
	}
	defer root.Close()

	for _, name := range []string{".", "workspaces", "sessions"} {
		info, err := root.Lstat(name)
		if err != nil {
			return fmt.Errorf("inspect sandbox storage parent %q: %w", name, err)
		}
		if !info.IsDir() || info.Mode().Perm()&0o022 != 0 {
			return fmt.Errorf("sandbox storage parent %q must be a directory writable only by its owner", name)
		}
	}
	for _, name := range []string{filepath.Join("workspaces", spec.WorkspaceID), filepath.Join("sessions", spec.SessionID)} {
		if err := prepareDirectory(root, name); err != nil {
			return fmt.Errorf("prepare sandbox storage %q: %w", name, err)
		}
	}
	return nil
}

func prepareDirectory(root *os.Root, name string) error {
	err := root.Mkdir(name, 0o770)
	if err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	info, statErr := root.Lstat(name)
	if statErr != nil {
		return statErr
	}
	if !info.IsDir() || info.Mode().Perm()&0o002 != 0 {
		return fmt.Errorf("expected a directory without public write access")
	}
	if err == nil {
		mode := os.FileMode(0o770) | info.Mode()&os.ModeSetgid
		if err := root.Chmod(name, mode); err != nil {
			return err
		}
	}
	return nil
}
