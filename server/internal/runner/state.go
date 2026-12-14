package runner

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/soumajitgh/mobius/server/internal/nanoid"
	"github.com/soumajitgh/mobius/server/internal/runner/protocol"
	"golang.org/x/sys/unix"
)

// sessionPaths locates a session's files inside its sandbox container.
type sessionPaths struct {
	ID, Workspace, State string
}

func pathsFor(id string) (sessionPaths, error) {
	if !nanoid.Valid(id) {
		return sessionPaths{}, errors.New("session ID must be a 12-character nano ID")
	}
	return sessionPaths{
		ID:        id,
		Workspace: protocol.WorkspaceRoot,
		State:     protocol.SessionStatePath,
	}, nil
}

func (p sessionPaths) home() string { return filepath.Join(p.State, "home") }

func (p sessionPaths) harnessID() string { return filepath.Join(p.State, "harness-session") }

// lockSession keeps two commands from sharing one harness state directory.
func lockSession(paths sessionPaths) (func(), error) {
	f, err := os.OpenFile(filepath.Join(paths.State, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		f.Close()
		if errors.Is(err, unix.EWOULDBLOCK) {
			return nil, errors.New("another turn is running in this session")
		}
		return nil, err
	}
	return func() { f.Close() }, nil
}

func writeFileAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
