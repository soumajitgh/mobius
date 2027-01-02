package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider"
	sessionhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/session/httpapi"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/database"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
	"github.com/soumajitgh/mobius/apps/server/tests/integration/harness"
)

func (e lifecycleEnv) list(t *testing.T, query string) sessionhttp.SessionList {
	t.Helper()
	return harness.Decode[sessionhttp.SessionList](t, e.authed.Get(t, sessionsPath+"?"+query), http.StatusOK)
}

// setColumns overwrites columns of a settled session.
func (e lifecycleEnv) setColumns(t *testing.T, id string, values map[string]any) {
	t.Helper()
	if err := e.DB.WithContext(t.Context()).Table("project_sessions").Where("id = ?", id).Updates(values).Error; err != nil {
		t.Fatalf("update session %s: %v", id, err)
	}
}

func TestSessionListSortsAndPaginates(t *testing.T) {
	t.Parallel()

	env := newLifecycleEnv(t)
	zoo := env.CreateProject(t, env.authed, "Zoo")
	// Each order puts the sessions in a different sequence.
	base := time.Date(2026, time.March, 1, 9, 0, 0, 0, time.UTC)
	letters := map[string]string{}
	for _, s := range []struct {
		letter, project, title string
		created, updated       int
	}{
		{"a", zoo.Id, "banana", 1, 2},
		{"b", env.project.Id, "Cherry", 2, 3},
		{"c", env.project.Id, "apple", 3, 1},
	} {
		created := env.CreateSession(t, env.authed, sessionhttp.CreateSessionInput{ProjectId: s.project})
		letters[created.Id] = s.letter
		env.setColumns(t, created.Id, map[string]any{
			"title":      s.title,
			"created_at": database.FormatTimestamp(base.Add(time.Duration(s.created) * time.Hour)),
			"updated_at": database.FormatTimestamp(base.Add(time.Duration(s.updated) * time.Hour)),
		})
	}
	order := func(list sessionhttp.SessionList) string {
		var out strings.Builder
		for _, s := range list.Sessions {
			out.WriteString(letters[s.Id])
		}
		return out.String()
	}

	for query, want := range map[string]string{
		"": "bac", "sort=recent": "bac", "sort=recent_asc": "cab", "sort=newest": "cba", "sort=oldest": "abc", "sort=title": "cab",
	} {
		if got := order(env.list(t, query)); got != want {
			t.Errorf("list %q = %s, want %s", query, got, want)
		}
	}
	// Sessions of one project keep an order by ID, which is random.
	if got := order(env.list(t, "sort=project")); got != "bca" && got != "cba" {
		t.Errorf("sort by project = %s, want the lifecycle project before Zoo", got)
	}

	for query, all := range map[string]string{"sort=recent": "bac", "sort=title": "cab"} {
		first := env.list(t, query+"&limit=2")
		if order(first) != all[:2] || first.NextCursor == nil || *first.Total != 3 {
			t.Fatalf("first page of %s = %s, total %d, want %s of 3", query, order(first), *first.Total, all[:2])
		}
		last := env.list(t, query+"&limit=2&cursor="+*first.NextCursor)
		if order(last) != all[2:] || last.NextCursor != nil || *last.Total != 3 {
			t.Fatalf("last page of %s = %s, want %s and no cursor", query, order(last), all[2:])
		}
		// A cursor means a place in one order only.
		env.authed.Get(t, sessionsPath+"?sort=newest&cursor="+*first.NextCursor).ExpectProblem(t, http.StatusBadRequest, "invalid_cursor")
	}
}

func TestSessionListFilters(t *testing.T) {
	t.Parallel()

	env := newLifecycleEnv(t)
	zoo := env.CreateProject(t, env.authed, "Zoo")
	names := map[string]string{}
	create := func(name, project string) string {
		t.Helper()
		s := env.CreateSession(t, env.authed, sessionhttp.CreateSessionInput{ProjectId: project})
		names[s.Id] = name
		return s.Id
	}

	live := create("live", env.project.Id)
	env.authed.Patch(t, sessionsPath+"/"+live, map[string]any{"title": "Fix Login", "starred": true}).ExpectStatus(t, http.StatusOK)
	idle := create("idle", zoo.Id)
	env.authed.Delete(t, sessionsPath+"/"+idle+"/runtime").ExpectStatus(t, http.StatusNoContent)
	env.setColumns(t, idle, map[string]any{"pr_number": 7, "pr_url": "https://github.com/o/r/pull/7", "pr_state": gitprovider.PRStateOpen, "pr_title": "Add login"})
	env.setColumns(t, live, map[string]any{"pr_number": 6, "pr_url": "https://github.com/o/r/pull/6", "pr_state": gitprovider.PRStateMerged})
	started := env.holdTurns()
	working := create("working", env.project.Id)
	env.SendTurn(t, env.authed, working, "work")
	harness.Receive(t, "the turn to start", started)
	env.Runner.SetScript(func(context.Context, protocol.StartRequest, *json.Encoder) (int, error) { return 1, nil })
	create("failed", zoo.Id)
	env.Runner.SetScript(nil)
	held, _ := env.Runner.HoldStarts(t)
	starting := harness.Decode[sessionhttp.Session](t,
		env.authed.Post(t, sessionsPath, sessionhttp.CreateSessionInput{ProjectId: zoo.Id}), http.StatusCreated)
	names[starting.Id] = "starting"
	harness.Receive(t, "the host to start", held)

	everything := sessionhttp.SessionLifecycleCounts{All: 5, Running: 2, Idle: 1, Starting: 1, Failed: 1}
	inZoo := sessionhttp.SessionLifecycleCounts{All: 3, Idle: 1, Starting: 1, Failed: 1}
	for _, tc := range []struct {
		query  string
		want   []string
		counts sessionhttp.SessionLifecycleCounts
	}{
		{"", []string{"failed", "idle", "live", "starting", "working"}, everything},
		{"filter=active", []string{"starting", "working"}, everything},
		{"filter=stopped", []string{"failed", "idle", "live"}, everything},
		{"filter=running", []string{"live", "working"}, everything},
		{"filter=starting", []string{"starting"}, everything},
		{"filter=idle", []string{"idle"}, everything},
		{"filter=failed", []string{"failed"}, everything},
		{"filter=starred", []string{"live"}, everything},
		{"filter=pull_request", []string{"idle"}, everything},
		// The query matches titles and project names, in any case, and narrows the counts.
		{"query=LOGIN", []string{"live"}, sessionhttp.SessionLifecycleCounts{All: 1, Running: 1}},
		{"query=zoo", []string{"failed", "idle", "starting"}, inZoo},
		{"query=nothing", nil, sessionhttp.SessionLifecycleCounts{}},
		{"project_id=" + zoo.Id, []string{"failed", "idle", "starting"}, inZoo},
		{"project_id=" + zoo.Id + "&filter=running", nil, inZoo},
	} {
		list := env.list(t, tc.query)
		var got []string
		for _, s := range list.Sessions {
			got = append(got, names[s.Id])
		}
		slices.Sort(got)
		if !slices.Equal(got, tc.want) || *list.Total != len(tc.want) || *list.Counts != tc.counts {
			t.Errorf("list %q = %v, total %d, counts %+v; want %v with counts %+v", tc.query, got, *list.Total, *list.Counts, tc.want, tc.counts)
		}
		if list.Sessions == nil {
			t.Errorf("list %q has null items, want an array", tc.query)
		}
	}

	// Listed sessions carry the same details as a single read.
	for _, s := range env.list(t, "filter=idle").Sessions {
		if s.ProjectName == nil || *s.ProjectName != "Zoo" || s.Lifecycle != sessionhttp.SessionLifecycleIdle || s.PullRequest == nil ||
			s.PullRequest.Number != 7 || s.PullRequest.Title != "Add login" || s.HarnessVersion == "" {
			t.Errorf("listed session = %+v", s)
		}
	}
}

func TestSessionListRejectsInvalidQueries(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	_, _, authed := app.BootstrapAndLogin(t)
	for query, fields := range map[string]map[string]string{
		"limit=0":                            {"limit": "invalid"},
		"limit=101":                          {"limit": "invalid"},
		"sort=size":                          {"sort": "invalid"},
		"filter=archived":                    {"filter": "invalid"},
		"project_id=Not-An-ID":               {"project_id": "invalid"},
		"query=" + strings.Repeat("a", 201):  {"query": "max"},
		"status=ready":                       {"status": "unknown"},
		"limit=ten&sort=size&project_id=abc": {"limit": "invalid", "sort": "invalid"},
	} {
		authed.Get(t, sessionsPath+"?"+query).ExpectInvalid(t, fields)
	}
	for _, cursor := range []string{"%21", "bm90LWEtY3Vyc29y"} {
		authed.Get(t, sessionsPath+"?cursor="+cursor).ExpectProblem(t, http.StatusBadRequest, "invalid_cursor")
	}
	authed.Get(t, sessionsPath+"?project_id=abcdefghijkl").ExpectProblem(t, http.StatusNotFound, "not_found")
}
