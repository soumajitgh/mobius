package web

import (
	"fmt"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/soumajitgh/mobius/server/internal/modules/project"
	"github.com/soumajitgh/mobius/server/internal/modules/session"
)

func TestSidebarPagesFollowCursor(t *testing.T) {
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	var entries []sessionEntry
	for i := range 2*sidebarPageSize + 5 {
		// Pairs of sessions share a time, so the ID breaks ties.
		entries = append(entries, sessionEntry{
			Session:  session.Session{ID: fmt.Sprintf("s%03d", i)},
			Activity: base.Add(time.Duration(i/2) * time.Minute),
		})
	}
	slices.SortFunc(entries, recentFirst)

	var seen []string
	page, more := sidebarPage(entries, nil)
	for {
		for _, e := range page {
			seen = append(seen, e.ID)
		}
		if more == "" {
			break
		}
		u, err := url.Parse(more)
		if err != nil || u.Path != sidebarPagePath {
			t.Fatalf("next page = %q", more)
		}
		cursor, ok := parseSidebarCursor(u.Query())
		if !ok {
			t.Fatalf("next page %q has no cursor", more)
		}
		page, more = sidebarPage(entries, &cursor)
	}
	if len(seen) != len(entries) {
		t.Fatalf("pages held %d sessions, want %d", len(seen), len(entries))
	}
	for i, e := range entries {
		if seen[i] != e.ID {
			t.Fatalf("session %d = %s, want %s", i, seen[i], e.ID)
		}
	}
}

func TestPageSection(t *testing.T) {
	for page, want := range map[string]string{
		"/web/projects/p1/sessions/s1":         "session/s1",
		"/web/projects/p1/sessions/s1/changes": "session/s1",
		"/web/projects/p1/sessions":            "",
		"/web/projects?project=p1":             "",
		"/web/":                                "",
	} {
		if got := pageSection(page); got != want {
			t.Errorf("pageSection(%q) = %q, want %q", page, got, want)
		}
	}
}

func TestProjectTablePaging(t *testing.T) {
	var entries []sessionEntry
	var projects []project.Project
	names := map[string]string{}
	for i := range projectPageSize + 2 {
		id := fmt.Sprintf("p%03d", i)
		names[id] = id
		projects = append(projects, project.Project{ID: id, Name: id})
		entries = append(entries, sessionEntry{Session: session.Session{ID: id, ProjectID: id, Title: id}})
	}
	admin := projectAdmin{}
	for _, directory := range []bool{false, true} {
		filter := sessionFilter{Query: "p", Directory: directory, Sort: "title"}
		first := admin.projectResults(projects, names, entries, filter)
		u, err := url.Parse(first.More)
		if err != nil || u.Path != projectsPath || len(first.Rows)+len(first.Projects) != projectPageSize {
			t.Fatalf("invalid first page: %q", first.More)
		}
		next := readSessionFilter(u.Query(), names)
		if next.Query != filter.Query || next.Directory != directory || next.Sort != filter.Sort {
			t.Fatalf("lost filters: %+v", next)
		}
		last := admin.projectResults(projects, names, entries, next)
		if last.More != "" || len(last.Rows)+len(last.Projects) != 2 {
			t.Fatal("invalid last page")
		}
	}
}
