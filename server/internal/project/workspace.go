package project

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"golang.org/x/sys/unix"
)

// Workspace derives local paths under the configured projects directory.
type Workspace struct{ root string }

func NewWorkspace(projectsDir string) (Workspace, error) {
	if !filepath.IsAbs(projectsDir) || filepath.Dir(filepath.Clean(projectsDir)) == filepath.Clean(projectsDir) {
		return Workspace{}, fmt.Errorf("%w: projects directory must be an absolute non-root path", ErrInvalid)
	}
	return Workspace{root: filepath.Clean(projectsDir)}, nil
}

// The path helpers return an empty string for an invalid project ID.
func (w Workspace) ProjectRoot(projectID string) string { return w.path(projectID) }
func (w Workspace) WorkspacePath(projectID string) string {
	return w.path(projectID, "workspace")
}
func (w Workspace) RepositoryPath(projectID string) string {
	return w.path(projectID, "workspace", "repository")
}
func (w Workspace) WorktreesPath(projectID string) string {
	return w.path(projectID, "workspace", "worktrees")
}

func (w Workspace) SessionsPath(projectID string) string {
	return w.path(projectID, "sessions")
}

func (w Workspace) SessionRoot(projectID, sessionID string) string {
	if !validID(sessionID) {
		return ""
	}
	return w.path(projectID, "sessions", sessionID)
}

func (w Workspace) SessionWorkspace(projectID, sessionID string) string {
	if !validID(sessionID) {
		return ""
	}
	return w.path(projectID, "sessions", sessionID, "workspace")
}

func (w Workspace) SessionState(projectID, sessionID string) string {
	if !validID(sessionID) {
		return ""
	}
	return w.path(projectID, "sessions", sessionID, "state")
}

func (w Workspace) LogsPath(projectID string) string {
	return w.path(projectID, "logs")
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

// Exists checks that the workspace and both of its directories exist.
func (w Workspace) Exists(projectID string) (bool, error) {
	if err := checkID(projectID); err != nil {
		return false, err
	}
	err := w.check(projectID)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

func (w Workspace) check(id string) error {
	root, err := w.open()
	if err != nil {
		return err
	}
	defer root.Close()
	project, err := openDirectory(root, id)
	if err != nil {
		return err
	}
	defer project.Close()
	workspace, err := openDirectory(project, "workspace")
	if err != nil {
		return err
	}
	defer workspace.Close()
	for _, name := range [...]string{"repository", "worktrees"} {
		dir, err := openDirectory(workspace, name)
		if err != nil {
			return err
		}
		dir.Close()
	}
	return nil
}

func populate(root *os.Root, id string) error {
	project, err := openDirectory(root, id)
	if err != nil {
		return err
	}
	defer project.Close()
	if err := project.Mkdir("workspace", 0o700); err != nil {
		return err
	}
	workspace, err := openDirectory(project, "workspace")
	if err != nil {
		return err
	}
	defer workspace.Close()
	if err := workspace.Mkdir("repository", 0o700); err != nil {
		return err
	}
	if err := workspace.Mkdir("worktrees", 0o700); err != nil {
		return err
	}
	return project.Mkdir("logs", 0o700)
}

func readDirectory(root *os.Root) ([]os.DirEntry, error) {
	dir, err := root.Open(".")
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	return dir.ReadDir(-1)
}

// pruneEmpty removes only remnants of the expected directory scaffold. Files,
// links, unexpected directories, and any project containing them are retained.
func pruneEmpty(parent *os.Root, name string) error {
	project, err := openDirectory(parent, name)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, ErrUnsafeWorkspace) {
		return nil
	}
	if err != nil {
		return err
	}
	defer project.Close()
	ok, err := emptyScaffold(project)
	if err != nil || !ok {
		return err
	}

	workspace, err := openDirectory(project, "workspace")
	if err == nil {
		defer workspace.Close()
		for _, name := range [...]string{"repository", "worktrees"} {
			if err := removeDirectory(workspace, name); err != nil {
				return err
			}
		}
		if err := removeDirectory(project, "workspace"); err != nil {
			return err
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := removeDirectory(project, "logs"); err != nil {
		return err
	}
	return removeDirectory(parent, name)
}

func emptyScaffold(project *os.Root) (bool, error) {
	entries, err := readDirectory(project)
	if err != nil || len(entries) == 0 {
		return err == nil, err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			return false, nil
		}
		var empty bool
		switch entry.Name() {
		case "logs":
			empty, err = emptyDirectory(project, "logs")
		case "workspace":
			empty, err = emptyWorkspace(project)
		default:
			return false, nil
		}
		if err != nil || !empty {
			return false, err
		}
	}
	return true, nil
}

func emptyWorkspace(project *os.Root) (bool, error) {
	workspace, err := openDirectory(project, "workspace")
	if err != nil {
		return false, err
	}
	defer workspace.Close()
	entries, err := readDirectory(workspace)
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		if !entry.IsDir() || (entry.Name() != "repository" && entry.Name() != "worktrees") {
			return false, nil
		}
		if empty, err := emptyDirectory(workspace, entry.Name()); err != nil || !empty {
			return false, err
		}
	}
	return true, nil
}

func emptyDirectory(parent *os.Root, name string) (bool, error) {
	dir, err := openDirectory(parent, name)
	if err != nil {
		return false, err
	}
	defer dir.Close()
	entries, err := readDirectory(dir)
	return len(entries) == 0, err
}

func removeDirectory(parent *os.Root, name string) error {
	info, err := parent.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%w: %s is not a directory", ErrUnsafeWorkspace, name)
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
