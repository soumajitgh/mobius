package api

import (
	"cmp"
	"net/http"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/gitdiff"
)

const maxChangePathFilter = 1024

func (h sessionHandlers) changes(w http.ResponseWriter, r *http.Request) {
	if h.changesRead == nil {
		WriteProblem(w, http.StatusServiceUnavailable, "unavailable")
		return
	}
	s, ok := h.loadOwnedSession(w, r)
	if !ok {
		return
	}
	values, ok := queryValues(w, r)
	if !ok {
		return
	}
	fields := fieldErrors{}
	includeHunks := true
	if values.Has("include_hunks") {
		raw := values.Get("include_hunks")
		if len(values["include_hunks"]) > 1 || (raw != "true" && raw != "false") {
			fields["include_hunks"] = "invalid"
		} else {
			includeHunks = raw == "true"
		}
	}
	filterPath := ""
	if values.Has("path") {
		if len(values["path"]) > 1 {
			fields["path"] = "invalid"
		} else {
			filterPath = strings.TrimSpace(values.Get("path"))
			if utf8.RuneCountInString(filterPath) > maxChangePathFilter {
				fields["path"] = "max"
			}
		}
	}
	if len(fields) > 0 {
		writeFieldErrors(w, fields)
		return
	}

	changes, err := h.changesRead.Changes(r.Context(), s.ID)
	if err != nil {
		h.fail(w, "read session changes", err)
		return
	}
	writeJSON(w, sessionChangesView(changes, includeHunks, filterPath))
}

func sessionChangesView(c session.Changes, includeHunks bool, filterPath string) SessionChanges {
	files := slices.Clone(c.Files)
	slices.SortStableFunc(files, func(x, y gitdiff.File) int {
		dx, dy := changeDirOf(x.Path()), changeDirOf(y.Path())
		if (dx == "") != (dy == "") {
			return cmp.Compare(dy, dx)
		}
		return cmp.Or(strings.Compare(dx, dy), strings.Compare(x.Path(), y.Path()))
	})

	out := SessionChanges{
		Base:      c.Base,
		Truncated: c.Truncated,
		Files:     make([]SessionChangeFile, 0, len(files)),
	}
	for _, f := range files {
		if filterPath != "" && f.Path() != filterPath {
			continue
		}
		out.FileCount++
		out.Additions += f.Additions
		out.Deletions += f.Deletions
		out.Files = append(out.Files, sessionChangeFileView(f, includeHunks))
	}
	return out
}

func changeDirOf(p string) string {
	if d := path.Dir(p); d != "." {
		return d
	}
	return ""
}

func sessionChangeFileView(f gitdiff.File, includeHunks bool) SessionChangeFile {
	p := f.Path()
	name := path.Base(p)
	out := SessionChangeFile{
		Path:        p,
		Name:        name,
		Dir:         changeDirOf(p),
		Status:      SessionChangeFileStatus(f.Status),
		Binary:      f.Binary,
		ModeChange:  f.ModeChange,
		Additions:   f.Additions,
		Deletions:   f.Deletions,
		Truncated:   f.Truncated,
		Fingerprint: f.Fingerprint,
	}
	if f.Status == gitdiff.Renamed || f.Status == gitdiff.Copied {
		old := f.OldPath
		out.OldPath = &old
	}
	if reason := gitdiff.HiddenReason(f); reason != "" {
		out.HiddenReason = &reason
	}
	if includeHunks {
		hunks := make([]SessionChangeHunk, 0, len(f.Hunks))
		for _, hk := range f.Hunks {
			lines := make([]SessionChangeLine, 0, len(hk.Lines))
			for _, l := range hk.Lines {
				line := SessionChangeLine{
					Op:   SessionChangeLineOp(l.Op),
					Text: l.Text,
				}
				if l.Old > 0 {
					old := l.Old
					line.OldLine = &old
				}
				if l.New > 0 {
					nw := l.New
					line.NewLine = &nw
				}
				if l.NoNewline {
					nn := true
					line.NoNewline = &nn
				}
				lines = append(lines, line)
			}
			hunk := SessionChangeHunk{
				Header: hk.Header(),
				Lines:  lines,
			}
			if hk.Section != "" {
				sec := hk.Section
				hunk.Section = &sec
			}
			hunks = append(hunks, hunk)
		}
		out.Hunks = &hunks
	}
	return out
}
