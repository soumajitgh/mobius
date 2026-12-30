package session

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/platform/gitdiff"
)

const (
	changesTimeout = 30 * time.Second
	// maxChangesBytes bounds the diff read from the sandbox; files past it
	// are left out.
	maxChangesBytes = 4 << 20
	// maxChangeLines bounds the lines one file shows.
	maxChangeLines = 3000
)

// Changes is the session's work: its workspace, committed or not, against
// the commit its branch started from.
type Changes struct {
	// Base names the branch the session branched from; empty for a
	// repository without one, where every file is new.
	Base  string
	Files []gitdiff.File
	// Truncated reports files left out to keep the diff small.
	Truncated bool
}

// changesScript prints the branch the session started from on its first
// line, then the diff of the workspace against it. Untracked files count,
// ignored ones do not. It stages into a throwaway index, so the session's
// own index stays as the harness left it. It runs in the session's sandbox:
// the repository is the harness's to change, so Git never reads it on the
// host.
const changesScript = `set -eu
export GIT_CONFIG_COUNT=2 GIT_CONFIG_KEY_0=safe.directory GIT_CONFIG_VALUE_0='*' GIT_CONFIG_KEY_1=core.quotePath GIT_CONFIG_VALUE_1=false
cd /workspace
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
index=$(git rev-parse --path-format=absolute --git-path index)
[ -f "$index" ] && cp "$index" "$tmp/index"
export GIT_INDEX_FILE="$tmp/index"
base=$(git hash-object -t tree /dev/null)
upstream=$(git for-each-ref --format='%(refname)' refs/remotes/origin | grep -v '/HEAD$' | head -n 1 || true)
if git rev-parse -q --verify 'HEAD^{commit}' >/dev/null; then
	[ -f "$GIT_INDEX_FILE" ] || git read-tree HEAD
	if [ -n "$upstream" ]; then
		base=$(git merge-base HEAD "$upstream" || git rev-parse "$upstream^{commit}")
	fi
fi
git add --all --ignore-errors -- . >/dev/null 2>&1 || true
printf '%s\n' "${upstream#refs/remotes/origin/}"
exec git diff --cached --no-color --no-ext-diff --no-textconv --no-relative --find-renames --unified=3 --src-prefix=a/ --dst-prefix=b/ "$base" --`

// Changes reads the session's changes from its sandbox, starting the
// sandbox if it stopped. It returns ErrNotReady until the session started.
func (m *Manager) Changes(ctx context.Context, id string) (Changes, error) {
	s, err := m.Get(ctx, id)
	if err != nil {
		return Changes{}, err
	}
	if s.Status != Ready {
		return Changes{}, ErrNotReady
	}
	ctx, cancel := context.WithTimeout(ctx, changesTimeout)
	defer cancel()
	out := &capped{limit: maxChangesBytes}
	var stderr tail
	code, err := m.runtime.ExecSession(ctx, s.ProjectID, s.ID, []string{"bash", "-c", changesScript}, nil, out, &stderr)
	if err != nil {
		return Changes{}, fmt.Errorf("read session changes: %w", err)
	}
	if code != 0 {
		return Changes{}, fmt.Errorf("read session changes: exit %d: %s", code, stderr.String())
	}
	return parseChanges(out.buf.String(), out.over), nil
}

func parseChanges(out string, cut bool) Changes {
	base, diff, _ := strings.Cut(out, "\n")
	if cut {
		// The last file is incomplete: drop it.
		if i := strings.LastIndex(diff, "\ndiff --git "); i >= 0 {
			diff = diff[:i+1]
		} else {
			diff = ""
		}
	}
	return Changes{Base: base, Files: gitdiff.Parse(diff, maxChangeLines), Truncated: cut}
}

// capped keeps the first limit bytes written to it and drops the rest, so a
// large diff ends cleanly instead of failing the exec.
type capped struct {
	buf   bytes.Buffer
	limit int
	over  bool
}

func (c *capped) Write(p []byte) (int, error) {
	if room := c.limit - c.buf.Len(); room < len(p) {
		c.over = true
		c.buf.Write(p[:max(room, 0)])
		return len(p), nil
	}
	return c.buf.Write(p)
}
