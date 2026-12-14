package session

import (
	"context"
	"fmt"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	filesTimeout = 20 * time.Second
	// maxFilesBytes bounds the raw file-listing output read from the sandbox.
	maxFilesBytes = 2 << 20
	// maxWorkspaceFiles bounds how many workspace files a single listing returns.
	maxWorkspaceFiles = 8000
)

// WorkspaceFile describes one file in a session's sandbox workspace, enriched
// with Git status and recency signals for client-side explorer and suggestions.
type WorkspaceFile struct {
	Path       string
	Size       int64
	GitStatus  string
	ModifiedAt time.Time
	RecentRank int
}

// WorkspaceFiles is a bounded listing of files in a session's workspace.
type WorkspaceFiles struct {
	Files     []WorkspaceFile
	Truncated bool
}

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
	return parseWorkspaceFiles(out.buf.String(), out.over), nil
}

func parseWorkspaceFiles(raw string, cut bool) WorkspaceFiles {
	var statusSection, recentSection, filesSection string
	const (
		markStatus = "===STATUS==="
		markRecent = "===RECENT==="
		markFiles  = "===FILES==="
	)
	if _, afterStatus, ok := strings.Cut(raw, markStatus); ok {
		if beforeRecent, afterRecent, ok := strings.Cut(afterStatus, markRecent); ok {
			statusSection = beforeRecent
			if beforeFiles, afterFiles, ok := strings.Cut(afterRecent, markFiles); ok {
				recentSection = beforeFiles
				filesSection = afterFiles
			} else {
				recentSection = afterRecent
			}
		}
	}

	statusByPath := parseGitStatusSection(statusSection)
	recentRank := parseRecentCommitsSection(recentSection)

	lines := strings.Split(filesSection, "\n")
	if cut && len(lines) > 0 {
		// Drop a potentially truncated trailing line.
		lines = lines[:len(lines)-1]
	}

	files := make([]WorkspaceFile, 0, min(len(lines), maxWorkspaceFiles))
	seen := make(map[string]struct{}, min(len(lines), maxWorkspaceFiles))
	truncated := cut
	for _, line := range lines {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			continue
		}
		mtimeStr, rest, ok := strings.Cut(line, "\t")
		if !ok {
			continue
		}
		sizeStr, relPath, ok := strings.Cut(rest, "\t")
		if !ok {
			continue
		}
		clean, ok := cleanWorkspacePath(relPath)
		if !ok || strings.HasPrefix(clean, ".git/") || clean == ".git" {
			continue
		}
		if _, dup := seen[clean]; dup {
			continue
		}
		if len(files) >= maxWorkspaceFiles {
			truncated = true
			break
		}
		seen[clean] = struct{}{}
		entry := WorkspaceFile{
			Path:       clean,
			GitStatus:  statusByPath[clean],
			RecentRank: recentRank[clean],
		}
		if sec, err := strconv.ParseInt(strings.TrimSpace(mtimeStr), 10, 64); err == nil && sec > 0 {
			entry.ModifiedAt = time.Unix(sec, 0).UTC()
		}
		if sz, err := strconv.ParseInt(strings.TrimSpace(sizeStr), 10, 64); err == nil && sz >= 0 {
			entry.Size = sz
		}
		files = append(files, entry)
	}

	sort.Slice(files, func(i, j int) bool {
		return files[i].Path < files[j].Path
	})
	return WorkspaceFiles{Files: files, Truncated: truncated}
}

func parseGitStatusSection(section string) map[string]string {
	out := map[string]string{}
	for _, line := range strings.Split(section, "\n") {
		line = strings.TrimRight(line, "\r")
		if len(line) < 4 {
			continue
		}
		code := line[:2]
		rawPath := strings.TrimSpace(line[3:])
		if _, renamedTo, ok := strings.Cut(rawPath, " -> "); ok {
			rawPath = renamedTo
		}
		clean, ok := cleanWorkspacePath(rawPath)
		if !ok {
			continue
		}
		switch {
		case code == "??":
			out[clean] = "untracked"
		case strings.Contains(code, "R"):
			out[clean] = "renamed"
		case strings.Contains(code, "A"):
			out[clean] = "added"
		case strings.Contains(code, "D"):
			out[clean] = "deleted"
		case strings.Contains(code, "M"), strings.Contains(code, "U"):
			out[clean] = "modified"
		}
	}
	return out
}

func parseRecentCommitsSection(section string) map[string]int {
	out := map[string]int{}
	rank := 0
	for _, line := range strings.Split(section, "\n") {
		clean, ok := cleanWorkspacePath(line)
		if !ok {
			continue
		}
		if _, exists := out[clean]; exists {
			continue
		}
		rank++
		out[clean] = rank
	}
	return out
}

func cleanWorkspacePath(raw string) (string, bool) {
	raw = strings.TrimSpace(strings.ReplaceAll(raw, "\\", "/"))
	raw = strings.TrimPrefix(raw, "./")
	raw = strings.TrimSuffix(raw, "/")
	if raw == "" || len(raw) > 1024 || strings.HasPrefix(raw, "/") || strings.ContainsRune(raw, 0) {
		return "", false
	}
	cleaned := path.Clean(raw)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", false
	}
	return cleaned, true
}
