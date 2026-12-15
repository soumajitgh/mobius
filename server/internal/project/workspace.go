package project

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// Workspace derives local paths under the configured projects directory. A
// project's directory holds its sessions and its tool cache:
//
//	<projects>/<project>/sessions/<session>/workspace  the session's clone
//	<projects>/<project>/sessions/<session>/state      harness state and home
//	<projects>/<project>/tools                         toolchains its sessions share
type Workspace struct{ root string }

func NewWorkspace(projectsDir string) (Workspace, error) {
	if !filepath.IsAbs(projectsDir) || filepath.Dir(filepath.Clean(projectsDir)) == filepath.Clean(projectsDir) {
		return Workspace{}, fmt.Errorf("%w: projects directory must be an absolute non-root path", ErrInvalid)
	}
	return Workspace{root: filepath.Clean(projectsDir)}, nil
}

// Root is the projects directory.
func (w Workspace) Root() string { return w.root }

// The path helpers return an empty string for an invalid ID.
func (w Workspace) ProjectRoot(projectID string) string { return w.path(projectID) }

// ProjectTools is the project's tool cache, shared by its sessions.
func (w Workspace) ProjectTools(projectID string) string { return w.path(projectID, "tools") }

func (w Workspace) SessionRoot(projectID, sessionID string) string {
	return w.sessionPath(projectID, sessionID)
}

func (w Workspace) SessionWorkspace(projectID, sessionID string) string {
	return w.sessionPath(projectID, sessionID, "workspace")
}

func (w Workspace) SessionState(projectID, sessionID string) string {
	return w.sessionPath(projectID, sessionID, "state")
}

func (w Workspace) sessionPath(projectID, sessionID string, parts ...string) string {
	if !validID(sessionID) {
		return ""
	}
	return w.path(projectID, append([]string{"sessions", sessionID}, parts...)...)
}

func (w Workspace) path(id string, parts ...string) string {
	if !validID(id) || w.root == "" {
		return ""
	}
	return filepath.Join(append([]string{w.root, id}, parts...)...)
}

func (w Workspace) open() (*os.Root, error) {
	parentPath, name := filepath.Split(w.root)
	parent, err := os.OpenRoot(parentPath)
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	return openDirectory(parent, name)
}

func (w Workspace) prepare() error {
	if err := os.MkdirAll(filepath.Dir(w.root), 0o700); err != nil {
		return err
	}
	if err := os.Mkdir(w.root, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return nil
}

// openDirectory checks one component and pins the verified directory handle.
func openDirectory(parent *os.Root, name string) (*os.Root, error) {
	info, err := parent.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%w: %s is not a directory", ErrUnsafeWorkspace, name)
	}
	child, err := parent.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	opened, err := child.Stat(".")
	if err != nil {
		child.Close()
		return nil, err
	}
	if !os.SameFile(info, opened) {
		child.Close()
		return nil, fmt.Errorf("%w: %s was replaced", ErrUnsafeWorkspace, name)
	}
	return child, nil
}

// Exists checks that the project's directory exists and is a real directory.
func (w Workspace) Exists(projectID string) (bool, error) {
	if err := checkID(projectID); err != nil {
		return false, err
	}
	root, err := w.open()
	if err != nil {
		return false, err
	}
	defer root.Close()
	project, err := openDirectory(root, projectID)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	project.Close()
	return true, nil
}

func readDirectory(root *os.Root) ([]os.DirEntry, error) {
	dir, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	return dir.ReadDir(-1)
}

// pruneEmpty removes a project directory left empty by an interrupted
// creation. A directory with anything in it, or that is not a real directory,
// is kept.
func pruneEmpty(parent *os.Root, name string) error {
	project, err := openDirectory(parent, name)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, ErrUnsafeWorkspace) {
		return nil
	}
	if err != nil {
		return err
	}
	entries, err := readDirectory(project)
	project.Close()
	if err != nil || len(entries) > 0 {
		return err
	}
	dir, err := parent.Open(".")
	if err != nil {
		return err
	}
	defer dir.Close()
	// Directory-only removal cannot unlink a file or symlink swapped into place.
	err = unix.Unlinkat(int(dir.Fd()), name, unix.AT_REMOVEDIR)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}
