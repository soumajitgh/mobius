package integration_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	identityhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/identity/httpapi"
	projecthttp "github.com/soumajitgh/mobius/apps/server/internal/modules/project/httpapi"
	providerhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/provider/httpapi"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	sessionhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/session/httpapi"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
	"github.com/soumajitgh/mobius/apps/server/tests/integration/harness"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"
)

// gitProviders are the hosted providers, with the scopes their tokens need.
var gitProviders = []struct{ kind, host, scope string }{
	{"github", "github.com", "repo"}, {"gitlab", "gitlab.com", "api"}, {"gitea", "gitea.com", ""},
}

// startRepositorySession starts a session on ada/app at provider, which server
// answers for, with a connected account that can read it.
func startRepositorySession(t *testing.T, app *harness.App, server *harness.GitServer, kind, host, scope string) (*harness.Client, sessionhttp.Session) {
	t.Helper()
	setPullRequests(server, scope)
	authed, s := startSession(t, app)
	conn := connectGit(t, authed, kind, adaToken)
	app.SeedSessionRepository(t, s.Id, "https://"+host+"/ada/app.git", conn.ID)
	return authed, s
}

// setPullRequests replaces the pull requests of ada/app.
func setPullRequests(server *harness.GitServer, scope string, prs ...harness.GitPullRequest) {
	server.SetAccount(adaToken, harness.GitAccount{ID: 1, Login: "ada", Scopes: []string{scope}, Repositories: []harness.GitRepository{{
		Owner: "ada", Name: "app", DefaultBranch: "main", Private: true, UpdatedAt: time.Now(), PullRequests: prs,
	}}})
}

func syncPullRequest(t *testing.T, client *harness.Client, id string) *sessionhttp.SessionPullRequest {
	t.Helper()
	return harness.Decode[sessionhttp.SessionPullRequestSync](t,
		client.Post(t, sessionPath(id, "/git/pull-request/sync"), nil), http.StatusOK).PullRequest
}

func readPullRequest(t *testing.T, client *harness.Client, id string) sessionhttp.SessionPullRequestView {
	t.Helper()
	return harness.Decode[sessionhttp.SessionPullRequestView](t,
		client.Get(t, sessionPath(id, "/git/pull-request")), http.StatusOK)
}

// lastPrompt returns the latest prompt a session's harness received, once its
// turn ended.
func lastPrompt(t *testing.T, app *harness.App, id string) string {
	t.Helper()
	app.WaitSessionIdle(t, id)
	prompts := app.Runner.Commands(id, protocol.CommandPrompt)
	if len(prompts) == 0 {
		t.Fatal("the harness received no prompt")
	}
	return prompts[len(prompts)-1].Text
}

func expectContains(t *testing.T, what, text string, parts ...string) {
	t.Helper()
	for _, part := range parts {
		if !strings.Contains(text, part) {
			t.Errorf("%s lacks %q:\n%s", what, part, text)
		}
	}
}

func TestSessionPushSendsWorkToRemote(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	authed, s := startSession(t, app)
	app.RunSessionScripts(t)
	remote := harness.NewGitRemote(t, map[string]string{"README.md": "# Engine\n"})
	dir := app.SeedSessionClone(t, s.Id, remote)
	harness.WriteFiles(t, dir, map[string]string{"main.go": "package main\n"})
	base := harness.Git(t, dir, "rev-parse", "--short", "HEAD")

	before := readPullRequest(t, authed, s.Id)
	if !before.HasUncommitted || before.Busy || before.GitConnected || before.Base != "main" || before.Branch != s.Branch || before.PullRequest != nil {
		t.Errorf("before the push = %+v", before)
	}
	if len(before.Commits) != 1 || !before.Commits[0].Base || before.Commits[0].Hash != base {
		t.Errorf("commits before the push = %+v, want only the base %s", before.Commits, base)
	}

	// The scripted agent does what the prompt asks, and holds the turn open.
	pushed, finish := make(chan struct{}), make(chan struct{})
	app.Runner.SetTurn(func(turn *harness.Turn) error {
		for _, args := range [][]string{{"add", "--all"}, {"commit", "-m", "Add main"}, {"push", "-u", "origin", s.Branch}} {
			if _, err := harness.RunGit(dir, args...); err != nil {
				return err
			}
		}
		close(pushed)
		<-finish
		return nil
	})
	message := "  Add main  "
	resp := authed.Post(t, sessionPath(s.Id, "/git/push"), sessionhttp.PushBranchInput{CommitMessage: &message})
	turn := harness.Decode[sessionhttp.SessionTurn](t, resp, http.StatusAccepted)
	resp.ExpectHeader(t, "Location", sessionPath(s.Id, "/turns/"+turn.ID))
	if turn.Status != "running" || turn.SessionID != s.Id {
		t.Errorf("turn = %+v", turn)
	}
	harness.Receive(t, "the push", pushed)

	// Only one turn runs at a time.
	authed.Post(t, sessionPath(s.Id, "/git/push"), nil).ExpectProblem(t, http.StatusConflict, "session_busy")
	authed.Post(t, sessionPath(s.Id, "/git/pull-request"), sessionhttp.SubmitPullRequestInput{Title: "Add main"}).
		ExpectProblem(t, http.StatusConflict, "session_busy")
	if view := readPullRequest(t, authed, s.Id); !view.Busy {
		t.Error("the session is not busy during the push")
	}
	close(finish)

	expectContains(t, "push prompt", lastPrompt(t, app, s.Id),
		"`git push -u origin "+s.Branch+"`", `commit with the message: "Add main"`, "do NOT open or update a pull request")
	if got := harness.Git(t, remote, "log", "--format=%s", s.Branch); got != "Add main\nInitial commit" {
		t.Errorf("commits on the remote branch = %q", got)
	}
	after := readPullRequest(t, authed, s.Id)
	if after.HasUncommitted || after.Busy || len(after.Commits) != 2 || after.Commits[0].Subject != "Add main" || after.Commits[0].Base ||
		after.Commits[0].RelativeTime == "" || after.Commits[1].Subject != "Initial commit" || !after.Commits[1].Base {
		t.Errorf("after the push = %+v", after)
	}
	if got := harness.Decode[sessionhttp.SessionTurn](t, authed.Get(t, sessionPath(s.Id, "/turns/"+turn.ID)), http.StatusOK); got.Status != "completed" {
		t.Errorf("turn = %+v, want completed", got)
	}
}

func TestSessionPushLeavesMessageToAgent(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	authed, s := startSession(t, app)
	blank := "  "
	for _, body := range []any{nil, sessionhttp.PushBranchInput{CommitMessage: &blank}} {
		authed.Post(t, sessionPath(s.Id, "/git/push"), body).ExpectStatus(t, http.StatusAccepted)
		expectContains(t, "push prompt", lastPrompt(t, app, s.Id), "commit with a clear, concise commit message")
	}
	authed.Post(t, sessionPath(s.Id, "/git/push"), map[string]any{"commit_message": strings.Repeat("m", 501)}).
		ExpectInvalid(t, map[string]string{"commit_message": "max"})
	if got := app.Runner.Commands(s.Id, protocol.CommandPrompt); len(got) != 2 {
		t.Errorf("harness received %d prompts, want 2", len(got))
	}
}

func TestSessionGitRetriesStartOneTurn(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	authed, s := startSession(t, app)
	for i, tc := range []struct {
		path        string
		body, other any
	}{
		{"/git/push", sessionhttp.PushBranchInput{CommitMessage: new("Add main")}, sessionhttp.PushBranchInput{CommitMessage: new("Add more")}},
		{"/git/pull-request", sessionhttp.SubmitPullRequestInput{Title: "Add main"}, sessionhttp.SubmitPullRequestInput{Title: "Add more"}},
	} {
		keyed := authed.WithIdempotencyKey("retry-key-1")
		first := keyed.Post(t, sessionPath(s.Id, tc.path), tc.body).ExpectStatus(t, http.StatusAccepted)
		app.WaitSessionIdle(t, s.Id)
		again := keyed.Post(t, sessionPath(s.Id, tc.path), tc.body).ExpectStatus(t, http.StatusAccepted)
		if !bytes.Equal(again.Body, first.Body) || again.Header.Get("Location") != first.Header.Get("Location") {
			t.Errorf("%s: retry = %s, first answer %s", tc.path, again.Body, first.Body)
		}
		keyed.Post(t, sessionPath(s.Id, tc.path), tc.other).ExpectProblem(t, http.StatusConflict, "idempotency_conflict")
		authed.WithIdempotencyKey("short").Post(t, sessionPath(s.Id, tc.path), tc.body).
			ExpectInvalid(t, map[string]string{"Idempotency-Key": "invalid"})
		app.WaitSessionIdle(t, s.Id)
		if got := len(app.Runner.Commands(s.Id, protocol.CommandPrompt)); got != i+1 {
			t.Errorf("%s: harness received %d prompts, want %d", tc.path, got, i+1)
		}
	}
}

func TestSessionPullRequestValidation(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	authed, s := startSession(t, app)
	for _, tc := range []struct {
		name   string
		body   any
		fields map[string]string
	}{
		{"missing title", map[string]any{"body": "x"}, map[string]string{"title": "required"}},
		{"blank title", map[string]any{"title": "  "}, map[string]string{"title": "required"}},
		{"long title", map[string]any{"title": strings.Repeat("t", 201)}, map[string]string{"title": "max"}},
		{"long body", map[string]any{"title": "x", "body": strings.Repeat("b", 16385)}, map[string]string{"body": "max"}},
		{"long base", map[string]any{"title": "x", "base": strings.Repeat("b", 256)}, map[string]string{"base": "max"}},
		{"long commit message", map[string]any{"title": "x", "commit_message": strings.Repeat("c", 501)}, map[string]string{"commit_message": "max"}},
		{"unknown field", map[string]any{"title": "x", "reviewers": "bob"}, map[string]string{"body": "invalid"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			authed.Post(t, sessionPath(s.Id, "/git/pull-request"), tc.body).ExpectInvalid(t, tc.fields)
		})
	}
	if got := app.Runner.Commands(s.Id, protocol.CommandPrompt); len(got) != 0 {
		t.Errorf("rejected input reached the harness: %+v", got)
	}
}

func TestSessionPullRequestIsOpenedAndUpdated(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		provider      int
		create, edit  string
		readyToReview string
	}{
		{0, "gh pr create --base develop --head %s --draft", "gh pr edit 7", "gh pr create --base main --head %s`"},
		{
			1, "`POST https://gitlab.com/api/v4/projects/ada%%2Fapp/merge_requests` with header `PRIVATE-TOKEN: $GITLAB_TOKEN` and JSON fields `source_branch`: \"%s\", `target_branch`: \"develop\", `title`, and `description` below (prefix the title with \"Draft: \"",
			"`PUT https://gitlab.com/api/v4/projects/ada%2Fapp/merge_requests/7`", "`target_branch`: \"main\", `title`, and `description` below;",
		},
		{
			2, "`POST https://gitea.com/api/v1/repos/ada/app/pulls` with header `Authorization: token $GITEA_TOKEN` and JSON fields `head`: \"%s\", `base`: \"develop\", `title`, and `body` below (prefix the title with \"WIP: \"",
			"`PATCH https://gitea.com/api/v1/repos/ada/app/pulls/7`", "`base`: \"main\", `title`, and `body` below;",
		},
	} {
		provider := gitProviders[tc.provider]
		t.Run(provider.kind, func(t *testing.T) {
			t.Parallel()
			server := harness.NewGitServer(t)
			app := harness.New(t, harness.WithGitProviders(server.Providers()...))
			authed, s := startRepositorySession(t, app, server, provider.kind, provider.host, provider.scope)
			submit := func(in sessionhttp.SubmitPullRequestInput) string {
				t.Helper()
				authed.Post(t, sessionPath(s.Id, "/git/pull-request"), in).ExpectStatus(t, http.StatusAccepted)
				return lastPrompt(t, app, s.Id)
			}
			named := func(format string) string {
				if strings.Contains(format, "%s") {
					return fmt.Sprintf(format, s.Branch)
				}
				return format
			}

			// Without options, the request targets main and is ready for review.
			// This turn fails, so no lookup for it is left to overwrite the next one.
			app.Runner.SetTurn(func(turn *harness.Turn) error {
				turn.Fail("no access")
				return nil
			})
			prompt := submit(sessionhttp.SubmitPullRequestInput{Title: " Add a page "})
			expectContains(t, "default prompt", prompt, "open a Pull Request targeting `main`", named(tc.readyToReview),
				`commit with message: "Add a page"`, "\nTitle: Add a page")
			if strings.Contains(prompt, "Body:") {
				t.Errorf("prompt without a body has one:\n%s", prompt)
			}

			// The agent opens it, and the server finds it when the turn ends.
			opened := harness.GitPullRequest{Number: 7, Title: "Add a page", State: "draft", Head: s.Branch, Base: "develop"}
			app.Runner.SetTurn(func(*harness.Turn) error {
				setPullRequests(server, provider.scope, opened)
				return nil
			})
			in := sessionhttp.SubmitPullRequestInput{
				Title: "Add a page", Body: new("It says hello."), Base: new("develop"), CommitMessage: new("feat: page"), Draft: new(true),
			}
			expectContains(t, "create prompt", submit(in), "open a Draft Pull Request targeting `develop`", named(tc.create),
				"git push -u origin "+s.Branch, `commit with message: "feat: page"`, "\nTitle: Add a page\n\nBody:\nIt says hello.")
			harness.Eventually(t, "the pull request to be recorded", func() bool {
				stored, err := app.Sessions.Get(t.Context(), s.Id)
				return err == nil && stored.PR != nil
			})
			view := readPullRequest(t, authed, s.Id)
			if !view.GitConnected || view.Base != "develop" || view.PullRequest == nil || view.PullRequest.Number != 7 || view.PullRequest.State != "draft" {
				t.Errorf("pull request view = %+v, pull request %+v", view, view.PullRequest)
			}

			// From now on the same request updates it.
			in.Title = "Add a better page"
			expectContains(t, "update prompt", submit(in), "#7", tc.edit, "\nTitle: Add a better page\n")
		})
	}
}

func TestSessionPullRequestSyncFollowsProvider(t *testing.T) {
	t.Parallel()

	for _, provider := range gitProviders {
		t.Run(provider.kind, func(t *testing.T) {
			t.Parallel()
			server := harness.NewGitServer(t)
			app := harness.New(t, harness.WithGitProviders(server.Providers()...))
			authed, s := startRepositorySession(t, app, server, provider.kind, provider.host, provider.scope)

			// Pull requests of other branches never count, however many there are.
			others := make([]harness.GitPullRequest, 60)
			for i := range others {
				others[i] = harness.GitPullRequest{Number: 100 + i, Title: "Other", State: "open", Head: fmt.Sprintf("other-%d", i), Base: "main"}
			}
			setPullRequests(server, provider.scope, others...)
			if got := syncPullRequest(t, authed, s.Id); got != nil {
				t.Errorf("found %+v for a branch without a pull request", got)
			}

			for _, state := range []string{"draft", "open", "merged", "closed"} {
				started := time.Now().Add(-time.Second)
				setPullRequests(server, provider.scope, append(slices.Clone(others),
					harness.GitPullRequest{Number: 9, Title: "Add a page (" + state + ")", State: state, Head: s.Branch, Base: "develop"},
					harness.GitPullRequest{Number: 3, Title: "First try", State: "closed", Head: s.Branch, Base: "main"},
				)...)
				got := syncPullRequest(t, authed, s.Id)
				if got == nil {
					t.Fatalf("%s pull request not found", state)
				}
				if got.Number != 9 || got.State != state || got.Title != "Add a page ("+state+")" || *got.Base != "develop" ||
					!strings.HasPrefix(got.Url, "https://") || !strings.HasSuffix(got.Url, "/9") || got.SyncedAt == nil || got.SyncedAt.Before(started) {
					t.Errorf("%s pull request = %+v", state, got)
				}
				// The session keeps what the provider said.
				stored := harness.Decode[sessionhttp.Session](t, authed.Get(t, sessionPath(s.Id, "")), http.StatusOK)
				if !reflect.DeepEqual(stored.PullRequest, got) {
					t.Errorf("stored pull request = %+v, synced %+v", stored.PullRequest, got)
				}
			}

			// A pull request that is gone is forgotten.
			setPullRequests(server, provider.scope)
			if got := syncPullRequest(t, authed, s.Id); got != nil {
				t.Errorf("pull request after its removal = %+v", got)
			}
			if got := readPullRequest(t, authed, s.Id); got.PullRequest != nil || got.Base != "main" {
				t.Errorf("view after the removal = %+v", got)
			}
		})
	}
}

func TestSessionPullRequestSurvivesFailedSync(t *testing.T) {
	t.Parallel()

	core, logs := observer.New(zapcore.DebugLevel)
	server := harness.NewGitServer(t)
	app := harness.New(t, harness.WithGitProviders(server.Providers()...), harness.WithLogger(zap.New(core).Sugar()))
	authed, s := startRepositorySession(t, app, server, "github", "github.com", "repo")
	setPullRequests(server, "repo", harness.GitPullRequest{Number: 9, Title: "Add a page", State: "open", Head: s.Branch, Base: "main"})
	want := syncPullRequest(t, authed, s.Id)

	for name, fail := range map[string]func(){
		"provider outage": func() { server.FailWith(http.StatusBadGateway) },
		"revoked token":   func() { server.FailWith(0); server.Revoke(adaToken) },
	} {
		fail()
		resp := authed.Post(t, sessionPath(s.Id, "/git/pull-request/sync"), nil)
		if resp.StatusCode < 400 || bytes.Contains(resp.Body, []byte(adaToken)) {
			t.Errorf("%s: sync = %d %s", name, resp.StatusCode, resp.Body)
		}
		if got := readPullRequest(t, authed, s.Id).PullRequest; !reflect.DeepEqual(got, want) {
			t.Errorf("%s: stored pull request = %+v, want %+v", name, got, want)
		}
	}
	if logs.Len() == 0 {
		t.Error("the failed syncs were not logged")
	}
	expectNoToken(t, logs, adaToken)
}

// expectNoToken checks that no log entry contains token.
func expectNoToken(t *testing.T, logs *observer.ObservedLogs, token string) {
	t.Helper()
	for _, entry := range logs.All() {
		if text := fmt.Sprint(entry.Message, entry.ContextMap()); strings.Contains(text, token) {
			t.Errorf("a log entry contains the token: %s", text)
		}
	}
}

func TestSessionPullRequestWithoutConnection(t *testing.T) {
	t.Parallel()

	server := harness.NewGitServer(t)
	app := harness.New(t, harness.WithGitProviders(server.Providers()...))
	authed, s := startRepositorySession(t, app, server, "github", "github.com", "repo")
	setPullRequests(server, "repo", harness.GitPullRequest{Number: 9, Title: "Add a page", State: "open", Head: s.Branch, Base: "main"})
	// The session uses the repository anonymously, although the account has a
	// connection that could read it.
	app.SeedSessionRepository(t, s.Id, "https://github.com/ada/app.git", "")
	before := len(server.Requests(""))

	if view := readPullRequest(t, authed, s.Id); view.GitConnected || view.PullRequest != nil {
		t.Errorf("view without a connection = %+v", view)
	}
	if got := syncPullRequest(t, authed, s.Id); got != nil {
		t.Errorf("sync without a connection found %+v", got)
	}
	// The agent may still have its own access, so it is asked either way.
	authed.Post(t, sessionPath(s.Id, "/git/pull-request"), sessionhttp.SubmitPullRequestInput{Title: "Add a page"}).ExpectStatus(t, http.StatusAccepted)
	expectContains(t, "prompt", lastPrompt(t, app, s.Id), "gh pr create --base main --head "+s.Branch)
	if got := server.Requests("")[before:]; len(got) != 0 {
		t.Errorf("used the account's connection: %+v", got)
	}
}

func TestSessionPullRequestUsesProjectBranch(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	authed, s := startSession(t, app)
	authed.Patch(t, "/api/v1/projects/"+s.ProjectId, map[string]any{"default_branch": "release"}).ExpectStatus(t, http.StatusOK)
	if view := readPullRequest(t, authed, s.Id); view.Base != "release" {
		t.Errorf("base = %q, want the project's default branch", view.Base)
	}
}

func TestSessionPullRequestDraft(t *testing.T) {
	t.Parallel()

	var inputs []session.PRDraftInput
	var failure error
	app := harness.New(t, harness.WithPRDrafter(func(_ context.Context, _ uuid.UUID, in session.PRDraftInput) (session.PRDraft, error) {
		inputs = append(inputs, in)
		return session.PRDraft{Title: "Say hello", Body: "Adds a greeting.", CommitMessage: "feat: greet"}, failure
	}))
	authed, s := startSession(t, app)
	app.RunSessionScripts(t)
	dir := app.SeedSessionClone(t, s.Id, harness.NewGitRemote(t, map[string]string{"README.md": "one\n"}))
	draft := func() sessionhttp.SessionPRDraft {
		t.Helper()
		return harness.Decode[sessionhttp.SessionPRDraft](t, authed.Post(t, sessionPath(s.Id, "/git/pull-request/draft"), nil), http.StatusOK)
	}

	// Without changes there is nothing to describe, so no model is asked.
	got := draft()
	if got.Generated || got.Files != 0 || got.Title != "Update "+s.Branch || !strings.Contains(got.Body, "No file changes detected yet.") || len(inputs) != 0 {
		t.Errorf("draft without changes = %+v, %d generator calls", got, len(inputs))
	}

	harness.WriteFiles(t, dir, map[string]string{"hello.go": "package hello\n"})
	harness.Git(t, dir, "add", "--all")
	harness.Git(t, dir, "commit", "-m", "Add hello")
	harness.WriteFiles(t, dir, map[string]string{"README.md": "two words\n"})
	authed.Patch(t, sessionPath(s.Id, ""), map[string]any{"title": "Greeting"}).ExpectStatus(t, http.StatusOK)

	got = draft()
	commits := got.Commits
	got.Commits = nil
	want := sessionhttp.SessionPRDraft{
		Title: "Say hello", Body: "Adds a greeting.", CommitMessage: "feat: greet", Generated: true,
		Base: "main", Branch: s.Branch, Files: 2, Additions: 2, Deletions: 1, HasUncommitted: true,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("generated draft = %+v\nwant %+v", got, want)
	}
	if len(commits) != 2 || commits[0].Subject != "Add hello" || !commits[1].Base {
		t.Errorf("draft commits = %+v", commits)
	}
	if len(inputs) != 1 || inputs[0].SessionTitle != "Greeting" || inputs[0].Base != "main" || inputs[0].Branch != s.Branch {
		t.Fatalf("generator inputs = %+v", inputs)
	}
	expectContains(t, "commit log", inputs[0].CommitLog, "Add hello")
	if strings.Contains(inputs[0].CommitLog, "Initial commit") {
		t.Errorf("the commit log includes the base commit: %s", inputs[0].CommitLog)
	}
	expectContains(t, "diff summary", inputs[0].DiffSummary, "file: hello.go (added, +1 -0)", "+package hello", "-one", "+two words")

	// A large diff is cut before it reaches the model.
	harness.WriteFiles(t, dir, map[string]string{"large.txt": strings.Repeat("a line of text\n", 2000)})
	draft()
	if n := len(inputs[1].DiffSummary); n < session.MaxPRDraftInput || n > session.MaxPRDraftInput+100 {
		t.Errorf("diff summary has %d bytes, limit %d", n, session.MaxPRDraftInput)
	}

	// When the model fails, the user still gets a plain summary to edit.
	if err := os.Remove(filepath.Join(dir, "large.txt")); err != nil {
		t.Fatal(err)
	}
	failure = errors.New("model unavailable")
	got = draft()
	if got.Generated || got.Title != "Greeting" || got.CommitMessage != "Greeting" || got.Files != 2 || len(got.Commits) != 2 {
		t.Errorf("fallback draft = %+v", got)
	}
	expectContains(t, "fallback body", got.Body, "- Updated 2 file(s) (+2 / -1)", "- `hello.go` (added)", "- `README.md` (modified)")

	// The summary names the first 15 files only.
	for i := range 16 {
		harness.WriteFiles(t, dir, map[string]string{fmt.Sprintf("page-%02d.txt", i): "x\n"})
	}
	if body := draft().Body; strings.Count(body, "\n- `") != 15 || !strings.HasSuffix(body, "- ...and 3 more file(s)") {
		t.Errorf("fallback body for 18 files:\n%s", body)
	}
}

func TestSessionSandboxGetsGitCredentials(t *testing.T) {
	t.Parallel()

	for i, want := range []struct {
		secrets map[string]string
		auth    protocol.GitAuth
	}{
		{map[string]string{"GITHUB_TOKEN": adaToken, "GH_TOKEN": adaToken}, protocol.GitAuth{Username: "x-access-token", TokenEnv: "GITHUB_TOKEN"}},
		{map[string]string{"GITLAB_TOKEN": adaToken, "GL_TOKEN": adaToken}, protocol.GitAuth{Username: "oauth2", TokenEnv: "GITLAB_TOKEN"}},
		{map[string]string{"GITEA_TOKEN": adaToken}, protocol.GitAuth{Username: "x-access-token", TokenEnv: "GITEA_TOKEN"}},
	} {
		provider := gitProviders[i]
		t.Run(provider.kind, func(t *testing.T) {
			t.Parallel()
			core, logs := observer.New(zapcore.DebugLevel)
			server := harness.NewGitServer(t)
			app := harness.New(t, harness.WithGitProviders(server.Providers()...), harness.WithLogger(zap.New(core).Sugar()))
			authed, s := startRepositorySession(t, app, server, provider.kind, provider.host, provider.scope)
			restart := func() protocol.StartRequest {
				t.Helper()
				restartSession(t, app, authed, s.Id)
				return app.Runner.WaitForRequest(t, s.Id)
			}

			// The session started without a repository, so it got no token, even
			// though commits already carry the account's name.
			ada := harness.DefaultOwner()
			first := app.Runner.WaitForRequest(t, s.Id)
			if len(first.Secrets) != 0 || len(first.Redact) != 0 || first.GitAuth != nil {
				t.Errorf("session without a repository got %v, auth %+v", first.Secrets, first.GitAuth)
			}
			if first.GitUser == nil || *first.GitUser != (protocol.GitIdentity{Name: ada.Name, Email: ada.Email}) {
				t.Errorf("Git identity = %+v, want the account's", first.GitUser)
			}

			got := restart()
			if !reflect.DeepEqual(got.Secrets, want.secrets) || got.GitAuth == nil || *got.GitAuth != want.auth {
				t.Errorf("sandbox got %v, auth %+v\nwant %v, %+v", got.Secrets, got.GitAuth, want.secrets, want.auth)
			}
			if !slices.Contains(got.Redact, adaToken) {
				t.Errorf("the token is not redacted from events: %v", got.Redact)
			}

			// The author set in the account settings wins over the sign-in name.
			authed.Patch(t, "/api/v1/account", identityhttp.UpdateAccountInput{
				GitAuthorName: new("Ada L."), GitAuthorEmail: new("ada@git.example.com"),
			}).ExpectStatus(t, http.StatusOK)
			if got := restart().GitUser; got == nil || *got != (protocol.GitIdentity{Name: "Ada L.", Email: "ada@git.example.com"}) {
				t.Errorf("Git identity = %+v, want the account's Git author", got)
			}

			// The token goes to the sandbox only.
			for _, path := range []string{"", "/git/pull-request", "/events"} {
				if resp := authed.Get(t, sessionPath(s.Id, path)).ExpectStatus(t, http.StatusOK); bytes.Contains(resp.Body, []byte(adaToken)) {
					t.Errorf("GET %s returns the token", path)
				}
			}
			expectNoStoredToken(t, app, adaToken)
			expectNoToken(t, logs, adaToken)
		})
	}
}

// restartSession stops a session's sandbox and starts it again.
func restartSession(t *testing.T, app *harness.App, client *harness.Client, id string) {
	t.Helper()
	client.Delete(t, sessionPath(id, "/runtime")).ExpectStatus(t, http.StatusNoContent)
	client.Put(t, sessionPath(id, "/runtime"), nil).ExpectStatus(t, http.StatusAccepted)
	app.WaitSessionSettled(t, id)
}

// expectNoStoredToken checks that no table with session data contains token.
func expectNoStoredToken(t *testing.T, app *harness.App, token string) {
	t.Helper()
	for _, table := range []string{"projects", "project_sessions", "session_events"} {
		var rows []map[string]any
		if err := app.DB.Table(table).Find(&rows).Error; err != nil {
			t.Fatalf("read %s: %v", table, err)
		}
		if strings.Contains(fmt.Sprintf("%s", rows), token) {
			t.Errorf("table %s stores the token", table)
		}
	}
}

func TestSessionRefusesUnusableGitConnection(t *testing.T) {
	t.Parallel()

	server := harness.NewGitServer(t)
	app := harness.New(t, harness.WithGitProviders(server.Providers()...))
	authed, s := startRepositorySession(t, app, server, "github", "github.com", "repo")
	// The token expires while the session still refers to its connection.
	if err := app.DB.Exec(`UPDATE git_connections SET expires_at = '2026-01-01T00:00:00Z'`).Error; err != nil {
		t.Fatal(err)
	}
	restartSession(t, app, authed, s.Id)

	got := harness.Decode[sessionhttp.Session](t, authed.Get(t, sessionPath(s.Id, "")), http.StatusOK)
	if got.Lifecycle != sessionhttp.SessionLifecycleFailed || got.LastError != "The selected Git connection is unavailable." {
		t.Errorf("session = %s, %q", got.Lifecycle, got.LastError)
	}
	if view := readPullRequest(t, authed, s.Id); view.GitConnected {
		t.Error("an expired token counts as connected")
	}
	if got := len(app.Runner.Requests()); got != 1 {
		t.Errorf("started the harness %d times, want only the first start", got)
	}
}

func TestSessionExplainsRepositoryAccess(t *testing.T) {
	t.Parallel()

	repo := harness.GitRepository{Owner: "ada", Name: "app", DefaultBranch: "main", Private: true}
	unreadable := repo
	unreadable.Unreadable = true
	for _, tc := range []struct {
		name, provider, path string
		repo                 harness.GitRepository
		breakServer          func(*harness.GitServer)
		want                 string
	}{
		{name: "unknown GitHub repository", provider: "github", path: "ada/other", want: "the saved GitHub token cannot read ada/other"},
		{name: "unreadable GitHub repository", provider: "github", path: "ada/app", repo: unreadable, want: "the saved GitHub token cannot read ada/app"},
		{name: "unknown GitLab project", provider: "gitlab", path: "ada/tools/other", want: "the saved GitLab token cannot read ada/tools/other"},
		{name: "unreadable Gitea repository", provider: "gitea", path: "ada/app", repo: unreadable, want: "the saved Gitea token cannot read ada/app"},
		{name: "URL that names no repository", provider: "github", path: "ada", want: "GitHub: repository URL does not name a provider repository"},
		{
			name: "revoked token", provider: "gitlab", path: "ada/app", repo: repo,
			breakServer: func(s *harness.GitServer) { s.Revoke(adaToken) },
			want:        "GitLab rejected the saved token; replace it under Settings > Git providers",
		},
		{
			name: "provider outage", provider: "gitea", path: "ada/app", repo: repo,
			breakServer: func(s *harness.GitServer) { s.FailWith(http.StatusBadGateway) },
			want:        "check Gitea access to ada/app: the provider could not be reached",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			server := harness.NewGitServer(t)
			account := harness.GitAccount{ID: 1, Login: "ada", Repositories: []harness.GitRepository{tc.repo}}
			host, in := server.Host(), providerhttp.CreateProviderConnectionInput{Token: new(adaToken)}
			if tc.provider == "github" {
				host, account.Scopes = "github.com", []string{"repo"}
			} else {
				in.Host = &host
			}
			server.SetAccount(adaToken, account)
			core, logs := observer.New(zapcore.DebugLevel)
			app := harness.New(t, harness.WithGitProviders(server.Providers()...), harness.WithLogger(zap.New(core).Sugar()))
			owner, _, authed := app.BootstrapAndLogin(t)
			app.SeedLLMProfile(t, owner.Id)
			authed.Post(t, connectionsPath(tc.provider), in).ExpectStatus(t, http.StatusCreated)
			project := harness.Decode[projecthttp.Project](t, authed.Post(t, "/api/v1/projects", map[string]any{
				"repository_url": "https://" + host + "/" + tc.path,
			}), http.StatusCreated)
			if tc.breakServer != nil {
				tc.breakServer(server)
			}

			s := app.CreateSession(t, authed, sessionhttp.CreateSessionInput{ProjectId: project.Id})
			if s.Lifecycle != sessionhttp.SessionLifecycleFailed || !strings.HasPrefix(s.LastError, "The repository could not be cloned: "+tc.want) {
				t.Errorf("session = %s, %q", s.Lifecycle, s.LastError)
			}
			if strings.Contains(s.LastError, adaToken) {
				t.Error("the error contains the token")
			}
			expectNoToken(t, logs, adaToken)
			if got := app.Runner.Requests(); len(got) != 0 {
				t.Error("the harness started without a workspace")
			}
		})
	}
}

// TestSessionClonesRepository runs alone, because it puts a git on PATH that
// trusts the local server's certificate. The server gives Git a fixed
// environment, so there is no other way to tell it.
func TestSessionClonesRepository(t *testing.T) {
	server := harness.NewGitServer(t)
	git, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	certificate := filepath.Join(bin, "ca.pem")
	harness.WriteFiles(t, bin, map[string]string{"ca.pem": server.Certificate()})
	script := fmt.Sprintf("#!/bin/sh\nexec '%s' -c 'http.sslCAInfo=%s' \"$@\"\n", git, certificate)
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	remote := harness.NewGitRemote(t, map[string]string{"README.md": "# App\n"})
	private := harness.GitRepository{Owner: "ada", Name: "app", DefaultBranch: "main", Private: true, Dir: remote}
	public := harness.GitRepository{Owner: "ada", Name: "site", DefaultBranch: "main", Dir: remote}
	server.SetAccount(adaToken, harness.GitAccount{ID: 1, Login: "ada", Repositories: []harness.GitRepository{private, public}})
	server.SetAccount("", harness.GitAccount{Repositories: []harness.GitRepository{public}})

	core, logs := observer.New(zapcore.DebugLevel)
	app := harness.New(t, harness.WithGitProviders(server.Providers()...), harness.WithLogger(zap.New(core).Sugar()))
	owner, _, authed := app.BootstrapAndLogin(t)
	app.SeedLLMProfile(t, owner.Id)
	conn := harness.Decode[providerhttp.ProviderConnection](t, authed.Post(t, connectionsPath("gitlab"), providerhttp.CreateProviderConnectionInput{
		Token: new(adaToken), Host: new(server.Host()),
	}), http.StatusCreated)

	for _, tc := range []struct {
		repo       string
		connection any
		token      string
	}{{"app", conn.ID, adaToken}, {"site", nil, ""}} {
		url := "https://" + server.Host() + "/ada/" + tc.repo + ".git"
		project := harness.Decode[projecthttp.Project](t, authed.Post(t, "/api/v1/projects", map[string]any{
			"repository_url": url, "git_connection_id": tc.connection,
		}), http.StatusCreated)
		s := app.CreateSession(t, authed, sessionhttp.CreateSessionInput{ProjectId: project.Id})
		if s.Lifecycle != sessionhttp.SessionLifecycleLive || s.RepositoryURL != url {
			t.Fatalf("%s: session = %s %q, %s", tc.repo, s.Lifecycle, s.LastError, s.RepositoryURL)
		}

		dir := app.Workspace.SessionWorkspace(s.ProjectId, s.Id)
		if content, err := os.ReadFile(filepath.Join(dir, "README.md")); err != nil || string(content) != "# App\n" {
			t.Errorf("%s: cloned README.md = %q, %v", tc.repo, content, err)
		}
		if branch, origin := harness.Git(t, dir, "branch", "--show-current"), harness.Git(t, dir, "remote", "get-url", "origin"); branch != s.Branch || origin != url {
			t.Errorf("%s: clone is on %q from %q", tc.repo, branch, origin)
		}
		requests := server.Requests("/ada/" + tc.repo + ".git/info/refs")
		if len(requests) != 1 || requests[0].Token != tc.token {
			t.Errorf("%s: clone requests = %+v", tc.repo, requests)
		}
		config, err := os.ReadFile(filepath.Join(dir, ".git", "config"))
		if err != nil || bytes.Contains(bytes.ToLower(config), []byte("authorization")) || bytes.Contains(config, []byte(adaToken)) {
			t.Errorf("%s: the clone keeps the credentials: %s, %v", tc.repo, config, err)
		}
	}
	// Git sends the token encoded, so neither form may be left behind.
	for _, secret := range []string{adaToken, base64.StdEncoding.EncodeToString([]byte("oauth2:" + adaToken))} {
		expectNoStoredToken(t, app, secret)
		expectNoToken(t, logs, secret)
	}
}
