package session

import (
	"context"
	"fmt"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/session/workspace"
)

const (
	filesTimeout = 20 * time.Second
	// maxFilesBytes bounds the raw file-listing output read from the sandbox.
	maxFilesBytes = 2 << 20
)

type WorkspaceFile = workspace.WorkspaceFile
type WorkspaceFiles = workspace.WorkspaceFiles

// filesScript lists tracked and non-ignored untracked files inside the session
// container along with Git status and recent-commit ordering. Running inside
// the sandbox preserves the same boundary as Changes(): the host never runs
// Git against the harness's workspace.
const filesScript = `set -eu
export GIT_CONFIG_COUNT=2 GIT_CONFIG_KEY_0=safe.directory GIT_CONFIG_VALUE_0='*' GIT_CONFIG_KEY_1=core.quotePath GIT_CONFIG_VALUE_1=false
cd /workspace
printf '===STATUS===\n'
if git rev-parse --is-inside-work-tree >/dev/null 2>&1; then
	git status --porcelain=v1 -uall 2>/dev/null || true
	printf '===RECENT===\n'
	git log -n 20 --name-only --pretty=format: 2>/dev/null || true
	printf '===FILES===\n'
	git ls-files -z --cached --others --exclude-standard 2>/dev/null | xargs -0 -r stat -c '%Y	%s	%n' 2>/dev/null || true
else
	printf '===RECENT===\n'
	printf '===FILES===\n'
	find . -maxdepth 8 -not -path '*/.*' -type f -print0 2>/dev/null | xargs -0 -r stat -c '%Y	%s	%n' 2>/dev/null || true
fi`

// Files lists workspace files inside the session's sandbox. It returns
// ErrNotReady until the session has started.
func (m *Manager) Files(ctx context.Context, id string) (WorkspaceFiles, error) {
	s, err := m.Get(ctx, id)
	if err != nil {
		return WorkspaceFiles{}, err
	}
	if s.Status != Ready {
		return WorkspaceFiles{}, ErrNotReady
	}
	ctx, cancel := context.WithTimeout(ctx, filesTimeout)
	defer cancel()
	out := &capped{limit: maxFilesBytes}
	var stderr tail
	code, err := m.runtime.ExecSession(ctx, s.ProjectID, s.ID, []string{"bash", "-c", filesScript}, nil, out, &stderr)
	if err != nil {
		return WorkspaceFiles{}, fmt.Errorf("list session files: %w", err)
	}
	if code != 0 {
		return WorkspaceFiles{}, fmt.Errorf("list session files: exit %d: %s", code, stderr.String())
	}
	return workspace.ParseFiles(out.buf.String(), out.over), nil
}
