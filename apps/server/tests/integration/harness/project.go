package harness

import (
	"os"
	"sync/atomic"
	"testing"
)

// GitLookupHook is a FakeGitProvider that runs a function while the server reads
// an account's Git connections. Tests use it to change a project in the middle
// of another request.
type GitLookupHook struct {
	FakeGitProvider
	next atomic.Pointer[func()]
}

// RunOnNextLookup runs fn once, at the next read of a GitHub connection.
func (h *GitLookupHook) RunOnNextLookup(fn func()) { h.next.Store(&fn) }

// Name is called for every stored connection after the database query finished,
// so fn can use the database itself.
func (h *GitLookupHook) Name() string {
	if fn := h.next.Swap(nil); fn != nil {
		(*fn)()
	}
	return h.FakeGitProvider.Name()
}

// RejectWrites makes one kind of write fail until allow is called. The write is
// the event of an SQLite trigger, such as "DELETE ON project_sessions".
func (a *App) RejectWrites(t *testing.T, write string) (allow func()) {
	t.Helper()
	exec := func(statement string) {
		t.Helper()
		if err := a.DB.WithContext(t.Context()).Exec(statement).Error; err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	exec("CREATE TRIGGER reject_writes BEFORE " + write + " BEGIN SELECT RAISE(ABORT, 'forced by test'); END")
	return func() {
		t.Helper()
		exec("DROP TRIGGER reject_writes")
	}
}

// ProjectDirectories returns the names in the projects directory.
func (a *App) ProjectDirectories(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir(a.DataDir.ProjectsPath())
	if err != nil {
		t.Fatalf("read projects directory: %v", err)
	}
	names := make([]string, len(entries))
	for i, entry := range entries {
		names[i] = entry.Name()
	}
	return names
}
