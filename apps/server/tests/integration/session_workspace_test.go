package integration_test

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	sessionhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/session/httpapi"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
	"github.com/soumajitgh/mobius/apps/server/tests/integration/harness"
)

func sessionPath(id, rest string) string { return "/api/v1/sessions/" + id + rest }

// startSession creates a project without a repository and a running session in it.
func startSession(t *testing.T, app *harness.App) (*harness.Client, sessionhttp.Session) {
	t.Helper()
	owner, _, authed := app.BootstrapAndLogin(t)
	app.SeedLLMProfile(t, owner.Id)
	project := app.CreateProject(t, authed, "engine")
	s := app.CreateSession(t, authed, sessionhttp.CreateSessionInput{ProjectId: project.Id})
	if s.Lifecycle != sessionhttp.SessionLifecycleLive {
		t.Fatalf("session = %+v, want a live one", s)
	}
	return authed, s
}

// execFunc answers the commands a session runs in its sandbox.
type execFunc = func(ctx context.Context, call harness.ExecCall, stdin io.Reader, stdout, stderr io.Writer) (int, error)

func TestSessionFilesListWorkspace(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	authed, s := startSession(t, app)
	app.RunSessionScripts(t)
	dir := app.SeedSessionClone(t, s.Id, harness.NewGitRemote(t, map[string]string{
		".gitignore":       "*.log\n",
		".github/ci.yml":   "on: push\n",
		"README.md":        "# Engine\n",
		"cmd/main.go":      "package main\n",
		"docs/old name.md": "A page that only moves.\n",
	}))
	harness.WriteFiles(t, dir, map[string]string{"cmd/new.go": "package main\n"})
	harness.Git(t, dir, "add", "cmd/new.go")
	harness.Git(t, dir, "commit", "-m", "Add a command")

	harness.WriteFiles(t, dir, map[string]string{
		"README.md":         "# The engine\n",
		".env.example":      "KEY=\n",
		"cmd/staged.go":     "package main\n",
		"notes/ünïcode.txt": "",
		"debug.log":         "ignored\n",
	})
	harness.Git(t, dir, "add", "cmd/staged.go")
	harness.Git(t, dir, "mv", "docs/old name.md", "docs/guide.md")
	modified := time.Date(2026, time.November, 30, 8, 0, 0, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(dir, "README.md"), modified, modified); err != nil {
		t.Fatal(err)
	}

	got := harness.Decode[sessionhttp.SessionFileList](t, authed.Get(t, sessionPath(s.Id, "/workspace/files")), http.StatusOK)
	type file struct {
		path   string
		size   int64
		status sessionhttp.SessionWorkspaceFileGitStatus
	}
	var files []file
	ranks := map[string]int{}
	for _, f := range got.Files {
		item := file{path: f.Path}
		if f.Size != nil {
			item.size = *f.Size
		}
		if f.GitStatus != nil {
			item.status = *f.GitStatus
		}
		if f.RecentRank != nil {
			ranks[f.Path] = *f.RecentRank
		}
		if f.ModifiedAt == nil || f.Path == "README.md" && !f.ModifiedAt.Equal(modified) {
			t.Errorf("%s modified at %v", f.Path, f.ModifiedAt)
		}
		files = append(files, item)
	}
	want := []file{
		{".env.example", 5, "untracked"},
		{".github/ci.yml", 9, ""},
		{".gitignore", 6, ""},
		{"README.md", 13, "modified"},
		{"cmd/main.go", 13, ""},
		{"cmd/new.go", 13, ""},
		{"cmd/staged.go", 13, "added"},
		{"docs/guide.md", 24, "renamed"},
		{"notes/ünïcode.txt", 0, "untracked"},
	}
	if !reflect.DeepEqual(files, want) || got.Truncated {
		t.Errorf("files = %+v, truncated %v\nwant %+v", files, got.Truncated, want)
	}
	// The newest commit comes first, and files without a commit have no rank.
	if ranks["cmd/new.go"] != 1 || ranks["README.md"] <= 1 || ranks["cmd/staged.go"] != 0 {
		t.Errorf("recent ranks = %v", ranks)
	}
}

func TestSessionFilesCapLargeWorkspaces(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	authed, s := startSession(t, app)
	list := func(files int, name string) sessionhttp.SessionFileList {
		t.Helper()
		app.Runner.SetCommandFunc(func(_ context.Context, _ harness.ExecCall, _ io.Reader, stdout, _ io.Writer) (int, error) {
			var out bytes.Buffer
			out.WriteString("===STATUS===\n===RECENT===\n===FILES===\n")
			for i := range files {
				fmt.Fprintf(&out, "1764576000\t1\t%s%06d\n", name, i)
			}
			_, err := stdout.Write(out.Bytes())
			return 0, err
		})
		return harness.Decode[sessionhttp.SessionFileList](t, authed.Get(t, sessionPath(s.Id, "/workspace/files")), http.StatusOK)
	}

	if got := list(8000, "f"); len(got.Files) != 8000 || got.Truncated {
		t.Errorf("8000 files: listed %d, truncated %v", len(got.Files), got.Truncated)
	}
	if got := list(8001, "f"); len(got.Files) != 8000 || !got.Truncated {
		t.Errorf("8001 files: listed %d, truncated %v", len(got.Files), got.Truncated)
	}
	// Output past the size limit is cut, and the path it cuts through is left out.
	long := strings.Repeat("d", 1000)
	got := list(3000, long)
	if len(got.Files) == 0 || len(got.Files) >= 3000 || !got.Truncated {
		t.Errorf("long paths: listed %d, truncated %v", len(got.Files), got.Truncated)
	}
	for _, f := range got.Files {
		if len(f.Path) != len(long)+6 {
			t.Fatalf("listed the cut path %q", f.Path)
		}
	}
}

func TestSessionChangesCompareWithBaseBranch(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	authed, s := startSession(t, app)
	app.RunSessionScripts(t)
	dir := app.SeedSessionClone(t, s.Id, harness.NewGitRemote(t, map[string]string{
		".gitignore":     "*.log\n",
		"README.md":      "one\ntwo\nthree\n",
		"removed.txt":    "gone\n",
		"docs/before.md": "A page that only moves.\nIt keeps its text.\n",
		"run.sh":         "echo run\n",
		"src/calc.go":    "package src\n\nfunc calc() {\n\ta()\n\tb()\n\tc()\n\td()\n\te()\n}\n",
	}))
	// Committed, staged, unstaged and untracked work all count.
	harness.WriteFiles(t, dir, map[string]string{"src/committed.go": "package src\n"})
	harness.Git(t, dir, "add", "--all")
	harness.Git(t, dir, "commit", "-m", "Add a package")
	harness.Git(t, dir, "mv", "docs/before.md", "docs/after.md")
	harness.WriteFiles(t, dir, map[string]string{
		"README.md":    "one\n2\nthree\nfour",
		"go.sum":       "example.com/mod v1.0.0 h1:abc=\n",
		"src/logo.png": "\x89PNG\x00\x01",
		"debug.log":    "ignored\n",
		"src/calc.go":  "package src\n\nfunc calc() {\n\ta()\n\tb()\n\tc()\n\td()\n\tfinish()\n}\n",
	})
	if err := os.Remove(filepath.Join(dir, "removed.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(filepath.Join(dir, "run.sh"), 0o700); err != nil {
		t.Fatal(err)
	}
	status := harness.Git(t, dir, "status", "--porcelain")

	read := func(query url.Values) sessionhttp.SessionChanges {
		t.Helper()
		return harness.Decode[sessionhttp.SessionChanges](t,
			authed.Get(t, sessionPath(s.Id, "/workspace/changes?"+query.Encode())), http.StatusOK)
	}
	all := read(nil)
	type change struct {
		path, dir, old, mode string
		status               sessionhttp.SessionChangeFileStatus
		additions, deletions int
		binary, hidden       bool
	}
	var changes []change
	byPath := map[string]sessionhttp.SessionChangeFile{}
	for _, f := range all.Files {
		c := change{
			path: f.Path, dir: f.Dir, mode: f.ModeChange, status: f.Status,
			additions: f.Additions, deletions: f.Deletions, binary: f.Binary, hidden: f.HiddenReason != nil,
		}
		if f.OldPath != nil {
			c.old = *f.OldPath
		}
		if f.Fingerprint == "" || f.Truncated {
			t.Errorf("%s: fingerprint %q, truncated %v", f.Path, f.Fingerprint, f.Truncated)
		}
		changes = append(changes, c)
		byPath[f.Path] = f
	}
	// Directories come before the files in the root.
	want := []change{
		{path: "docs/after.md", dir: "docs", old: "docs/before.md", status: "renamed"},
		{path: "src/calc.go", dir: "src", status: "modified", additions: 1, deletions: 1},
		{path: "src/committed.go", dir: "src", status: "added", additions: 1},
		{path: "src/logo.png", dir: "src", status: "added", binary: true},
		{path: "README.md", status: "modified", additions: 2, deletions: 1},
		{path: "go.sum", status: "added", additions: 1, hidden: true},
		{path: "removed.txt", status: "deleted", deletions: 1},
		{path: "run.sh", status: "modified", mode: "100644 → 100755"},
	}
	if !reflect.DeepEqual(changes, want) {
		t.Errorf("changes = %+v\nwant %+v", changes, want)
	}
	if all.Base != "main" || all.FileCount != 8 || all.Additions != 5 || all.Deletions != 3 || all.Truncated {
		t.Errorf("summary = base %q, %d files, +%d -%d, truncated %v", all.Base, all.FileCount, all.Additions, all.Deletions, all.Truncated)
	}
	wantHunks := []sessionhttp.SessionChangeHunk{{Header: "@@ -1,3 +1,4 @@", Lines: []sessionhttp.SessionChangeLine{
		{Op: "context", Text: "one", OldLine: new(1), NewLine: new(1)},
		{Op: "remove", Text: "two", OldLine: new(2)},
		{Op: "add", Text: "2", NewLine: new(2)},
		{Op: "context", Text: "three", OldLine: new(3), NewLine: new(3)},
		{Op: "add", Text: "four", NewLine: new(4), NoNewline: new(true)},
	}}}
	if got := byPath["README.md"].Hunks; got == nil || !reflect.DeepEqual(*got, wantHunks) {
		t.Errorf("README.md hunks = %+v", got)
	}
	if got := byPath["src/calc.go"].Hunks; got == nil || len(*got) != 1 || (*got)[0].Section == nil || *(*got)[0].Section != "func calc() {" {
		t.Errorf("src/calc.go hunks = %+v, want one that names its function", got)
	}

	// One file can be read alone, and the summary follows the filter.
	if one := read(url.Values{"path": {"docs/after.md"}}); one.FileCount != 1 || one.Additions != 0 || one.Files[0].Path != "docs/after.md" {
		t.Errorf("filtered changes = %+v", one)
	}
	if none := read(url.Values{"path": {"missing.go"}}); none.FileCount != 0 || none.Files == nil {
		t.Errorf("changes of an unchanged file = %+v", none)
	}
	light := read(url.Values{"include_hunks": {"false"}})
	if light.FileCount != 8 || light.Additions != 5 {
		t.Errorf("light summary = %+v", light)
	}
	for _, f := range light.Files {
		if f.Hunks != nil || f.Fingerprint != byPath[f.Path].Fingerprint {
			t.Errorf("%s without hunks = %+v", f.Path, f)
		}
	}

	// Reading the changes must not stage anything for the agent.
	if after := harness.Git(t, dir, "status", "--porcelain"); after != status {
		t.Errorf("reading changes altered the index:\nbefore %s\nafter  %s", status, after)
	}

	// An edit changes the fingerprint of its file only.
	harness.WriteFiles(t, dir, map[string]string{"README.md": "one\n2\nthree\nfive"})
	for _, f := range read(nil).Files {
		if same := f.Fingerprint == byPath[f.Path].Fingerprint; same == (f.Path == "README.md") {
			t.Errorf("%s keeps its fingerprint: %v", f.Path, same)
		}
	}
}

func TestSessionChangesWithoutBaseBranch(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	authed, s := startSession(t, app)
	app.RunSessionScripts(t)
	read := func() sessionhttp.SessionChanges {
		t.Helper()
		return harness.Decode[sessionhttp.SessionChanges](t, authed.Get(t, sessionPath(s.Id, "/workspace/changes")), http.StatusOK)
	}

	if got := read(); got.Base != "" || got.FileCount != 0 || got.Files == nil {
		t.Errorf("changes of an empty workspace = %+v", got)
	}
	// Without an upstream branch every file is new, committed or not.
	dir := app.Workspace.SessionWorkspace(s.ProjectId, s.Id)
	harness.WriteFiles(t, dir, map[string]string{"committed.txt": "a\n"})
	harness.Git(t, dir, "add", "--all")
	harness.Git(t, dir, "commit", "-m", "Start")
	harness.WriteFiles(t, dir, map[string]string{"draft.txt": "b\n"})
	got := read()
	if got.Base != "" || got.FileCount != 2 || got.Files[0].Status != "added" || got.Files[1].Status != "added" {
		t.Errorf("changes without a base = %+v", got)
	}
}

func TestSessionChangesCutLargeDiffs(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	authed, s := startSession(t, app)
	app.RunSessionScripts(t)
	dir := app.SeedSessionClone(t, s.Id, harness.NewGitRemote(t, map[string]string{"README.md": "# Engine\n"}))
	harness.WriteFiles(t, dir, map[string]string{
		"a-long.txt": strings.Repeat("line\n", 3001),
		"b-huge.txt": strings.Repeat(strings.Repeat("x", 1023)+"\n", 4096),
	})

	got := harness.Decode[sessionhttp.SessionChanges](t, authed.Get(t, sessionPath(s.Id, "/workspace/changes")), http.StatusOK)
	// The file that does not fit is left out rather than shown in part.
	if !got.Truncated || len(got.Files) != 1 || got.Files[0].Path != "a-long.txt" {
		t.Fatalf("got %d files, truncated %v", len(got.Files), got.Truncated)
	}
	// A long file counts every line but shows only the first 3000.
	f := got.Files[0]
	if !f.Truncated || f.Additions != 3001 || len((*f.Hunks)[0].Lines) != 3000 || f.HiddenReason == nil {
		t.Errorf("long file: truncated %v, %d additions, %d lines shown, hidden %v", f.Truncated, f.Additions, len((*f.Hunks)[0].Lines), f.HiddenReason)
	}
}

func TestSessionWorkspaceScriptFailures(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	authed, s := startSession(t, app)
	for name, tc := range map[string]struct {
		run    execFunc
		status int
		code   string
	}{
		"broken repository": {func(_ context.Context, _ harness.ExecCall, _ io.Reader, _, stderr io.Writer) (int, error) {
			_, _ = io.WriteString(stderr, "fatal: bad object HEAD")
			return 128, nil
		}, http.StatusInternalServerError, "internal_error"},
		"timed out sandbox": {func(context.Context, harness.ExecCall, io.Reader, io.Writer, io.Writer) (int, error) {
			return 0, context.DeadlineExceeded
		}, http.StatusServiceUnavailable, "unavailable"},
	} {
		app.Runner.SetCommandFunc(tc.run)
		for _, resp := range []*harness.Response{
			authed.Get(t, sessionPath(s.Id, "/workspace/files")),
			authed.Get(t, sessionPath(s.Id, "/workspace/changes")),
			authed.Post(t, sessionPath(s.Id, "/git/pull-request/draft"), nil),
		} {
			resp.ExpectProblem(t, tc.status, tc.code)
			if bytes.Contains(resp.Body, []byte("bad object")) {
				t.Errorf("%s: %s %s exposes Git's output: %s", name, resp.Method, resp.Path, resp.Body)
			}
		}
	}
	authed.Get(t, sessionPath(s.Id, "/workspace/changes?include_hunks=maybe")).
		ExpectInvalid(t, map[string]string{"include_hunks": "invalid"})
	authed.Get(t, sessionPath(s.Id, "/workspace/changes?path="+strings.Repeat("p", 1025))).
		ExpectInvalid(t, map[string]string{"path": "max"})
}

func TestSessionWorkspaceRoutesCheckAccess(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	authed, s := startSession(t, app)
	title := "Add a page"
	type request struct {
		method, rest string
		body         any
	}
	requests := []request{
		{http.MethodGet, "/workspace/files", nil},
		{http.MethodGet, "/workspace/changes", nil},
		{http.MethodGet, "/metrics", nil},
		{http.MethodGet, "/git/pull-request", nil},
		{http.MethodPost, "/git/push", nil},
		{http.MethodPost, "/git/pull-request", sessionhttp.SubmitPullRequestInput{Title: title}},
		{http.MethodPost, "/git/pull-request/draft", nil},
		{http.MethodPost, "/git/pull-request/sync", nil},
	}
	for _, r := range requests {
		app.Client().Do(t, r.method, sessionPath(s.Id, r.rest), r.body).ExpectProblem(t, http.StatusUnauthorized, "invalid_credentials")
		authed.Do(t, r.method, sessionPath("0123456789ab", r.rest), r.body).ExpectProblem(t, http.StatusNotFound, "not_found")
	}
	other := app.SeedOtherUser(t)
	if err := app.DB.Exec(`UPDATE project_sessions SET owner_id = ? WHERE id = ?`, other.String(), s.Id).Error; err != nil {
		t.Fatal(err)
	}
	for _, r := range requests {
		authed.Do(t, r.method, sessionPath(s.Id, r.rest), r.body).ExpectProblem(t, http.StatusNotFound, "not_found")
	}
	if got := app.Runner.Commands(s.Id, protocol.CommandPrompt); len(got) != 0 {
		t.Errorf("refused requests reached the harness: %+v", got)
	}
}

func TestSessionWorkspaceNeedsStartedSession(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	app.Runner.SetEnsureError(io.ErrUnexpectedEOF)
	owner, _, authed := app.BootstrapAndLogin(t)
	app.SeedLLMProfile(t, owner.Id)
	project := app.CreateProject(t, authed, "engine")
	s := app.CreateSession(t, authed, sessionhttp.CreateSessionInput{ProjectId: project.Id})
	if s.Lifecycle != sessionhttp.SessionLifecycleFailed {
		t.Fatalf("session = %+v, want a failed start", s)
	}

	for _, resp := range []*harness.Response{
		authed.Get(t, sessionPath(s.Id, "/workspace/files")),
		authed.Get(t, sessionPath(s.Id, "/workspace/changes")),
		authed.Post(t, sessionPath(s.Id, "/git/push"), nil),
		authed.Post(t, sessionPath(s.Id, "/git/pull-request"), sessionhttp.SubmitPullRequestInput{Title: "Add a page"}),
		authed.Post(t, sessionPath(s.Id, "/git/pull-request/draft"), nil),
	} {
		resp.ExpectProblem(t, http.StatusServiceUnavailable, "session_not_ready")
	}
	// The pull request dialog still opens, without a history.
	view := harness.Decode[sessionhttp.SessionPullRequestView](t, authed.Get(t, sessionPath(s.Id, "/git/pull-request")), http.StatusOK)
	if view.Branch != s.Branch || view.Commits == nil || len(view.Commits) != 0 || view.HasUncommitted {
		t.Errorf("pull request view = %+v", view)
	}
	if got := app.Runner.ExecCalls(); len(got) != 0 {
		t.Errorf("ran commands in a sandbox that never started: %+v", got)
	}
}
