package sessionapi

import (
	"cmp"
	"context"
	"net/http"
	"path"
	"slices"
	"strings"

	"github.com/soumajitgh/mobius/apps/server/internal/platform/gitdiff"
	"github.com/soumajitgh/mobius/apps/server/internal/session"
	"github.com/soumajitgh/mobius/apps/server/internal/transport/rest"
)

type getSessionChangesRequest struct {
	SessionPath
	IncludeHunks rest.OnByDefault `query:"include_hunks" doc:"When false, omits diff hunks to return a lightweight file summary."`
	Path         string           `query:"path" maxLength:"1024" doc:"Optional repository-relative file path to filter results to a single file."`
}

func (h sessionHandlers) changes(ctx context.Context, in *getSessionChangesRequest) (*rest.Response[SessionChanges], error) {
	if h.changesRead == nil {
		return nil, rest.NewProblem(http.StatusServiceUnavailable, "unavailable")
	}
	s, err := h.loadOwnedSession(ctx, in.SessionID)
	if err != nil {
		return nil, err
	}
	changes, err := h.changesRead.Changes(ctx, s.ID)
	if err != nil {
		return nil, h.fail("read session changes", err)
	}
	return rest.Respond(sessionChangesView(changes, in.IncludeHunks.On(), strings.TrimSpace(in.Path))), nil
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
