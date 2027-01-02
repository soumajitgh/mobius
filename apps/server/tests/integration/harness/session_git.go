package harness

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
)

// gitEnv keeps Git away from the machine's configuration and gives commits a
// fixed author. A server run as root gives workspaces to another user, which Git
// accepts only for a safe directory.
func gitEnv() []string {
	return append(os.Environ(),
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C",
		"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=safe.directory", "GIT_CONFIG_VALUE_0=*",
		"GIT_AUTHOR_NAME=Ada Lovelace", "GIT_AUTHOR_EMAIL=ada@example.com",
		"GIT_COMMITTER_NAME=Ada Lovelace", "GIT_COMMITTER_EMAIL=ada@example.com")
}

// RunGit runs Git in dir and returns its trimmed output. Scripted turns use it,
// because they run outside the test's goroutine.
func RunGit(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir, cmd.Env = dir, gitEnv()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, stderr.String())
	}
	return strings.TrimSpace(string(out)), nil
}

// Git runs Git in dir and fails the test if it fails.
func Git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := RunGit(dir, args...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// WriteFiles writes files, by path relative to dir.
func WriteFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// NewGitRemote creates a bare repository whose main branch has one commit,
// "Initial commit", with files. It returns its directory.
func NewGitRemote(t *testing.T, files map[string]string) string {
	t.Helper()
	remote, work := t.TempDir(), t.TempDir()
	Git(t, remote, "init", "--bare", "-b", "main")
	Git(t, work, "init", "-b", "main")
	WriteFiles(t, work, files)
	Git(t, work, "add", "--all")
	Git(t, work, "commit", "-m", "Initial commit")
	Git(t, work, "push", remote, "main")
	// GitServer serves plain files, which needs this index of them.
	Git(t, remote, "update-server-info")
	return remote
}

// SeedSessionClone turns the empty workspace of a session without a repository
// into a clone of remote, and returns its directory.
func (a *App) SeedSessionClone(t *testing.T, sessionID, remote string) string {
	t.Helper()
	s, err := a.Sessions.Get(t.Context(), sessionID)
	if err != nil {
		t.Fatalf("read session %s: %v", sessionID, err)
	}
	dir := a.Workspace.SessionWorkspace(s.ProjectID, s.ID)
	Git(t, dir, "remote", "add", "origin", remote)
	Git(t, dir, "fetch", "origin")
	Git(t, dir, "remote", "set-head", "origin", "main")
	Git(t, dir, "reset", "--hard", "origin/main")
	return dir
}

// SeedSessionRepository gives a started session the repository and connection
// that a project on a hosted provider would. Creating it through the API would
// make the server clone from that provider over the network.
func (a *App) SeedSessionRepository(t *testing.T, sessionID, repositoryURL, connectionID string) {
	t.Helper()
	err := a.DB.WithContext(t.Context()).Exec(
		`UPDATE project_sessions SET repository_url = ?, git_connection_id = NULLIF(?, '') WHERE id = ?`,
		repositoryURL, connectionID, sessionID).Error
	if err != nil {
		t.Fatalf("seed repository of session %s: %v", sessionID, err)
	}
}

// RunSessionScripts runs the server's sandbox scripts for real, in the session's
// workspace on this machine instead of a container.
func (a *App) RunSessionScripts(t *testing.T) {
	t.Helper()
	path := os.Getenv("PATH")
	if runtime.GOOS == "darwin" {
		// The scripts call GNU stat, as the sandbox image has. Translate its
		// "-c format" for the stat that macOS has.
		bin := t.TempDir()
		stat := "#!/bin/sh\nshift 2\nexec /usr/bin/stat -f '%m\t%z\t%N' \"$@\"\n"
		if err := os.WriteFile(filepath.Join(bin, "stat"), []byte(stat), 0o700); err != nil {
			t.Fatal(err)
		}
		path = bin + string(os.PathListSeparator) + path
	}
	a.Runner.SetCommandFunc(func(ctx context.Context, call ExecCall, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
		if len(call.Argv) != 3 || call.Argv[0] != "bash" {
			return 0, fmt.Errorf("unexpected command %q", call.Argv)
		}
		dir := a.Workspace.SessionWorkspace(call.ProjectID, call.SessionID)
		script := strings.ReplaceAll(call.Argv[2], "cd "+protocol.WorkspaceRoot, "cd '"+dir+"'")
		cmd := exec.CommandContext(ctx, "bash", "-c", script)
		cmd.Dir, cmd.Env = dir, append(gitEnv(), "PATH="+path)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
		err := cmd.Run()
		if cmd.ProcessState != nil && cmd.ProcessState.Exited() {
			return cmd.ProcessState.ExitCode(), nil
		}
		return 0, err
	})
}

// PRDrafterFunc writes pull request drafts in place of an LLM.
type PRDrafterFunc func(ctx context.Context, owner uuid.UUID, input session.PRDraftInput) (session.PRDraft, error)

func (f PRDrafterFunc) GeneratePRDraft(ctx context.Context, owner uuid.UUID, input session.PRDraftInput) (session.PRDraft, error) {
	return f(ctx, owner, input)
}

// WithPRDrafter sets how pull request drafts are generated. Without it, sessions
// have no generator and use their built-in summary.
func WithPRDrafter(generate PRDrafterFunc) Option {
	return func(o *options) { o.prDrafter = generate }
}
