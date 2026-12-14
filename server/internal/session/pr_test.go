package session

import (
	"context"
	"database/sql"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/config"
	"github.com/soumajitgh/mobius/server/internal/database"
	"github.com/soumajitgh/mobius/server/internal/gitdiff"
	"github.com/soumajitgh/mobius/server/internal/gitprovider"
	"github.com/soumajitgh/mobius/server/internal/llm"
	"github.com/soumajitgh/mobius/server/internal/project"
	"github.com/soumajitgh/mobius/server/internal/runner/protocol"
	"github.com/soumajitgh/mobius/server/migrations"
)

func TestParsePRDraft(t *testing.T) {
	fenced := "```json\n{\"title\":\"feat: add PR management\",\"body\":\"## Summary\\n- Add PR support\",\"commit_message\":\"feat(pr): add PR management\"}\n```"
	draft, err := parsePRDraft(fenced)
	if err != nil {
		t.Fatal(err)
	}
	if draft.Title != "feat: add PR management" || draft.CommitMessage != "feat(pr): add PR management" || !strings.Contains(draft.Body, "## Summary") {
		t.Fatalf("unexpected parsed draft: %+v", draft)
	}

	noCommit, err := parsePRDraft(`{"title":"Fix login","body":"Fixes a nil pointer."}`)
	if err != nil {
		t.Fatal(err)
	}
	if noCommit.CommitMessage != "Fix login" {
		t.Fatalf("expected commit_message fallback to title, got %q", noCommit.CommitMessage)
	}

	if _, err := parsePRDraft(`{"title":"","body":"x"}`); err == nil {
		t.Fatal("expected error for empty title")
	}
}

func TestFallbackPRDraft(t *testing.T) {
	changes := Changes{
		Base: "main",
		Files: []gitdiff.File{
			{NewPath: "a.go", Status: gitdiff.Modified, Additions: 10, Deletions: 2},
			{NewPath: "b.go", Status: gitdiff.Added, Additions: 5, Deletions: 0},
		},
	}
	d := fallbackPRDraft("Fix auth bug", "mobius/session/abc", "main", changes, 15, 2, true)
	if d.Title != "Fix auth bug" || d.Base != "main" || d.Files != 2 || !d.HasUncommitted {
		t.Fatalf("unexpected fallback draft: %+v", d)
	}
	if !strings.Contains(d.Body, "`a.go`") || !strings.Contains(d.Body, "+15 / -2") {
		t.Fatalf("unexpected fallback body:\n%s", d.Body)
	}
}

type noopRuntime struct{}

func (noopRuntime) EnsureSessionRunning(context.Context, string, string) error { return nil }
func (noopRuntime) StopSession(context.Context, string, string) error          { return nil }
func (noopRuntime) RemoveSession(context.Context, string, string) error        { return nil }
func (noopRuntime) ExecSession(context.Context, string, string, []string, io.Reader, io.Writer, io.Writer) (int, error) {
	return 0, nil
}

type noopProfiles struct{}

func (noopProfiles) ResolveProfile(context.Context, uuid.UUID, string) (llm.ResolvedProfile, error) {
	return llm.ResolvedProfile{}, errors.New("unused")
}

type stubPRGit struct {
	pr *gitprovider.PullRequest
}

func (s stubPRGit) RepositoryAuth(context.Context, uuid.UUID, string) (*gitprovider.HTTPAuth, error) {
	return nil, nil
}

func (s stubPRGit) PullRequestByBranch(context.Context, uuid.UUID, string, string) (*gitprovider.PullRequest, error) {
	return s.pr, nil
}

type stubProjects struct{ p *project.Project }

func (s stubProjects) Get(context.Context, string) (*project.Project, error) { return s.p, nil }

func openTestPRDB(t *testing.T) (*sql.DB, uuid.UUID, string) {
	t.Helper()
	data, err := config.NewDataDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := database.PrepareSQLite(data.DatabasePath()); err != nil {
		t.Fatal(err)
	}
	db, err := database.OpenSQLite(t.Context(), data.DatabasePath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Pool.Close() })
	prov, err := migrations.Provider(db.Pool, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := prov.Up(t.Context()); err != nil {
		t.Fatal(err)
	}
	owner := uuid.New()
	if _, err := db.Pool.ExecContext(t.Context(),
		"INSERT INTO users(id,name,email,password_hash,role) VALUES(?,'Owner','owner@example.org','unused','admin')",
		owner.String(),
	); err != nil {
		t.Fatal(err)
	}
	projMgr, err := project.New(t.Context(), db.Pool, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p, err := projMgr.Create(t.Context(), project.CreateRequest{
		Name:          "App",
		RepositoryURL: "https://github.com/octocat/app.git",
	})
	if err != nil {
		t.Fatal(err)
	}
	return db.Pool, owner, p.ID
}

func TestSyncPRPersistsMetadata(t *testing.T) {
	db, owner, projectID := openTestPRDB(t)
	mgr, err := New(t.Context(), db, Options{
		Runtime:  noopRuntime{},
		Projects: stubProjects{p: &project.Project{ID: projectID, RepositoryURL: "https://github.com/octocat/app.git"}},
		Git: stubPRGit{pr: &gitprovider.PullRequest{
			Number: 42,
			URL:    "https://github.com/octocat/app/pull/42",
			Title:  "Add secret store",
			State:  gitprovider.PRStateOpen,
			Base:   "main",
		}},
		Profiles: noopProfiles{},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mgr.Close)

	now := time.Now().UTC()
	s := &Session{
		ID:        "abc123def456",
		ProjectID: projectID,
		OwnerID:   owner,
		ProfileID: "prof-1",
		Title:     "Add secret store",
		Status:    Ready,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := insertSession(t.Context(), db, s); err != nil {
		t.Fatal(err)
	}

	pr, err := mgr.SyncPR(t.Context(), s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if pr == nil || pr.Number != 42 || pr.State != gitprovider.PRStateOpen {
		t.Fatalf("SyncPR = %+v", pr)
	}

	reloaded, err := mgr.Get(t.Context(), s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if reloaded.PR == nil || reloaded.PR.Number != 42 || reloaded.PR.URL != "https://github.com/octocat/app/pull/42" || reloaded.PR.Base != "main" {
		t.Fatalf("reloaded.PR = %+v", reloaded.PR)
	}

	if err := mgr.CreateOrUpdatePR(t.Context(), s.ID, PRRequest{Title: "   "}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("expected ErrInvalid for empty PR title, got %v", err)
	}
}

func TestParseGitMeta(t *testing.T) {
	raw := "DIRTY=1\nBRANCH\x1fa1b2c3d\x1fdocs: update README\x1f2 minutes ago\nBASE\x1f969dc8d\x1fMerge PR #53\x1f1 hour ago\n"
	dirty, commits, log := parseGitMeta(raw)
	if !dirty {
		t.Fatal("expected dirty=true")
	}
	if len(commits) != 2 {
		t.Fatalf("commits len = %d, want 2", len(commits))
	}
	if commits[0].Hash != "a1b2c3d" || commits[0].Base || commits[0].RelativeTime != "2 minutes ago" {
		t.Fatalf("unexpected branch commit: %+v", commits[0])
	}
	if commits[1].Hash != "969dc8d" || !commits[1].Base {
		t.Fatalf("unexpected base commit: %+v", commits[1])
	}
	if log != "a1b2c3d docs: update README" {
		t.Fatalf("commitLog = %q", log)
	}
}

type stubIdentityGit struct {
	name, email string
}

func (s stubIdentityGit) RepositoryAuth(context.Context, uuid.UUID, string) (*gitprovider.HTTPAuth, error) {
	return nil, nil
}

func (s stubIdentityGit) GitIdentity(context.Context, uuid.UUID, string) (string, string) {
	return s.name, s.email
}

func TestAttachSecretsGitIdentityPrecedence(t *testing.T) {
	db, owner, projectID := openTestPRDB(t)
	sess := Session{ID: "sess-id", ProjectID: projectID, OwnerID: owner}

	t.Run("user identity overrides provider identity", func(t *testing.T) {
		mgr, err := New(t.Context(), db, Options{
			Runtime:  noopRuntime{},
			Profiles: noopProfiles{},
			Projects: stubProjects{p: &project.Project{ID: projectID, RepositoryURL: "https://github.com/octocat/app.git"}},
			Git:      stubIdentityGit{name: "octocat", email: "octocat@users.noreply.github.com"},
			GitIdentity: func(context.Context, uuid.UUID) (string, string) {
				return "Ada Lovelace", "ada@example.org"
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		defer mgr.Close()

		var launch protocol.StartRequest
		mgr.attachSecrets(t.Context(), sess, &launch)
		if launch.GitUser == nil || launch.GitUser.Name != "Ada Lovelace" || launch.GitUser.Email != "ada@example.org" {
			t.Fatalf("GitUser = %+v", launch.GitUser)
		}
	})

	t.Run("user identity works without repository URL", func(t *testing.T) {
		mgr, err := New(t.Context(), db, Options{
			Runtime:  noopRuntime{},
			Profiles: noopProfiles{},
			Projects: stubProjects{p: &project.Project{ID: projectID, RepositoryURL: ""}},
			GitIdentity: func(context.Context, uuid.UUID) (string, string) {
				return "Ada Lovelace", "ada@example.org"
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		defer mgr.Close()

		var launch protocol.StartRequest
		mgr.attachSecrets(t.Context(), sess, &launch)
		if launch.GitUser == nil || launch.GitUser.Name != "Ada Lovelace" || launch.GitUser.Email != "ada@example.org" {
			t.Fatalf("GitUser = %+v", launch.GitUser)
		}
	})

	t.Run("falls back to provider identity when user identity is absent", func(t *testing.T) {
		mgr, err := New(t.Context(), db, Options{
			Runtime:  noopRuntime{},
			Profiles: noopProfiles{},
			Projects: stubProjects{p: &project.Project{ID: projectID, RepositoryURL: "https://github.com/octocat/app.git"}},
			Git:      stubIdentityGit{name: "octocat", email: "octocat@users.noreply.github.com"},
		})
		if err != nil {
			t.Fatal(err)
		}
		defer mgr.Close()

		var launch protocol.StartRequest
		mgr.attachSecrets(t.Context(), sess, &launch)
		if launch.GitUser == nil || launch.GitUser.Name != "octocat" || launch.GitUser.Email != "octocat@users.noreply.github.com" {
			t.Fatalf("GitUser = %+v", launch.GitUser)
		}
	})
}

func TestSummarizeChangesForDraftIncludesDiffLines(t *testing.T) {
	summary := summarizeChangesForDraft(Changes{
		Files: []gitdiff.File{{
			NewPath:   "main.go",
			Status:    gitdiff.Modified,
			Additions: 1,
			Deletions: 1,
			Hunks: []gitdiff.Hunk{{
				OldStart: 1, OldLines: 2, NewStart: 1, NewLines: 2,
				Lines: []gitdiff.Line{
					{Op: gitdiff.Context, Text: "package main"},
					{Op: gitdiff.Remove, Text: "oldLine()"},
					{Op: gitdiff.Add, Text: "newLine()"},
				},
			}},
		}},
	})
	if !strings.Contains(summary, "  -oldLine()\n") || !strings.Contains(summary, "  +newLine()\n") {
		t.Fatalf("summarizeChangesForDraft omitted diff lines:\n%s", summary)
	}
}

func TestBuildPRPromptUsesProviderInstructions(t *testing.T) {
	db, owner, projectID := openTestPRDB(t)
	key := make([]byte, 32)
	for i := range key {
		key[i] = byte(i + 1)
	}
	gitSvc, err := gitprovider.New(db, key, gitprovider.DefaultRegistry())
	if err != nil {
		t.Fatal(err)
	}
	sess := &Session{ID: "sess1234", ProjectID: projectID, OwnerID: owner}

	cases := []struct {
		name      string
		repoURL   string
		wantParts []string
	}{
		{
			name:      "github",
			repoURL:   "https://github.com/octocat/app.git",
			wantParts: []string{"gh pr create --base main --head mobius/session/sess1234"},
		},
		{
			name:      "gitlab nested subgroup",
			repoURL:   "https://gitlab.com/org/team/api.git",
			wantParts: []string{"https://gitlab.com/api/v4/projects/org%2Fteam%2Fapi/merge_requests", "GITLAB_TOKEN"},
		},
		{
			name:      "gitea",
			repoURL:   "https://gitea.com/acme/repo.git",
			wantParts: []string{"https://gitea.com/api/v1/repos/acme/repo/pulls", "GITEA_TOKEN"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mgr, err := New(t.Context(), db, Options{
				Runtime:  noopRuntime{},
				Profiles: noopProfiles{},
				Projects: stubProjects{p: &project.Project{ID: projectID, RepositoryURL: tc.repoURL}},
				Git:      gitSvc,
			})
			if err != nil {
				t.Fatal(err)
			}
			defer mgr.Close()

			prompt, err := mgr.buildPRPrompt(t.Context(), sess, PRRequest{Title: "Add feature", Body: "Details", Base: "main"})
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range tc.wantParts {
				if !strings.Contains(prompt, want) {
					t.Fatalf("prompt for %s missing %q:\n%s", tc.name, want, prompt)
				}
			}
		})
	}
}
