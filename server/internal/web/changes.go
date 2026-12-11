package web

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/soumajitgh/mobius/server/internal/gitdiff"
	"github.com/soumajitgh/mobius/server/internal/session"
	"github.com/soumajitgh/mobius/server/internal/web/templates/pages"
)

// sessionChanges reads a session's work from its sandbox; session.Manager
// provides it.
type sessionChanges interface {
	Changes(ctx context.Context, id string) (session.Changes, error)
}

// hiddenLines is how long a file's diff can be before it waits for a click.
const hiddenLines = 400

// generatedFiles are lockfiles and other files tools write, whose diffs are
// rarely read line by line.
var generatedFiles = map[string]bool{
	"go.sum": true, "package-lock.json": true, "pnpm-lock.yaml": true, "yarn.lock": true,
	"bun.lock": true, "bun.lockb": true, "Cargo.lock": true, "poetry.lock": true, "uv.lock": true,
	"Gemfile.lock": true, "composer.lock": true, "Pipfile.lock": true, "flake.lock": true,
}

func (a projectAdmin) changes() sessionChanges {
	c, _ := a.Sessions.(sessionChanges)
	return c
}

// sessionChangesPage is the session's Changes tab. The diff itself loads
// from sessionChangesDiff once the page shows.
func (a projectAdmin) sessionChangesPage(w http.ResponseWriter, r *http.Request) {
	if a.changes() == nil {
		Error(w, r, http.StatusNotFound)
		return
	}
	s, ok := a.loadSession(w, r)
	if !ok {
		return
	}
	view := a.sessionView(r, s)
	view.View = pages.SessionViewChanges
	llmAdmin{logger: a.logger}.render(w, r, http.StatusOK, pages.SessionChanges(view))
}

func (a projectAdmin) sessionChangesDiff(w http.ResponseWriter, r *http.Request) {
	reader := a.changes()
	if reader == nil {
		Error(w, r, http.StatusNotFound)
		return
	}
	s, ok := a.loadSession(w, r)
	if !ok {
		return
	}
	url := sessionURL(s.ProjectID, s.ID) + "/changes/diff"
	changes, err := reader.Changes(r.Context(), s.ID)
	var view pages.ChangesView
	switch {
	case errors.Is(err, session.ErrNotReady):
		view = pages.ChangesView{URL: url, SessionID: s.ID, Problem: "The session has not started, so its sandbox is not running."}
	case err != nil:
		a.logger.Errorw("read session changes", "session", s.ID, "error", err)
		view = pages.ChangesView{URL: url, SessionID: s.ID, Problem: "Git could not read the workspace in the session's sandbox. Try again in a moment."}
	default:
		view = changesView(url, s.ID, changes)
	}
	if a.prService() != nil {
		view.PRURL = sessionURL(s.ProjectID, s.ID) + "/pr"
		view.PR = prBadgeFrom(s.PR)
	}
	llmAdmin{logger: a.logger}.render(w, r, http.StatusOK, pages.ChangesPanel(view))
}

// changesView groups the changed files by directory, root files last, as
// the file list shows them; the diffs follow the same order.
func changesView(url, sessionID string, c session.Changes) pages.ChangesView {
	view := pages.ChangesView{URL: url, SessionID: sessionID, Base: c.Base, Files: len(c.Files), Truncated: c.Truncated}
	files := slices.Clone(c.Files)
	slices.SortStableFunc(files, func(x, y gitdiff.File) int {
		dx, dy := dirOf(x.Path()), dirOf(y.Path())
		if (dx == "") != (dy == "") {
			return cmp.Compare(dy, dx)
		}
		return cmp.Or(strings.Compare(dx, dy), strings.Compare(x.Path(), y.Path()))
	})
	for i, f := range files {
		view.Additions += f.Additions
		view.Deletions += f.Deletions
		dir := dirOf(f.Path())
		if n := len(view.Dirs); n == 0 || view.Dirs[n-1].Path != dir {
			view.Dirs = append(view.Dirs, pages.ChangeDir{Path: dir})
		}
		d := &view.Dirs[len(view.Dirs)-1]
		d.Files = append(d.Files, changeFile(i, f))
	}
	return view
}

func dirOf(p string) string {
	if d := path.Dir(p); d != "." {
		return d
	}
	return ""
}

func changeFile(i int, f gitdiff.File) pages.ChangeFile {
	out := pages.ChangeFile{
		ID:   "file-" + strconv.Itoa(i+1),
		Path: f.Path(), Name: path.Base(f.Path()),
		Status: string(f.Status), Binary: f.Binary, ModeChange: f.ModeChange,
		Additions: f.Additions, Deletions: f.Deletions,
		Truncated: f.Truncated, Fingerprint: f.Fingerprint,
	}
	if f.Status == gitdiff.Renamed || f.Status == gitdiff.Copied {
		out.OldPath = f.OldPath
	}
	for _, h := range f.Hunks {
		hunk := pages.ChangeHunk{Header: h.Header(), Section: h.Section}
		for _, l := range h.Lines {
			hunk.Lines = append(hunk.Lines, pages.ChangeLine{
				Op: string(l.Op), Old: lineNumber(l.Old), New: lineNumber(l.New),
				Text: l.Text, NoNewline: l.NoNewline,
			})
		}
		out.Hunks = append(out.Hunks, hunk)
	}
	switch lines := f.Lines(); {
	case lines == 0:
	case generatedFiles[out.Name]:
		out.Hidden = "Generated files are not shown by default."
	case f.Status == gitdiff.Deleted && lines > 50:
		out.Hidden = fmt.Sprintf("This file was deleted (%d lines).", f.Deletions)
	case lines > hiddenLines:
		out.Hidden = fmt.Sprintf("Large diffs are not shown by default (%d lines).", lines)
	}
	return out
}

func lineNumber(n int) string {
	if n == 0 {
		return ""
	}
	return strconv.Itoa(n)
}
