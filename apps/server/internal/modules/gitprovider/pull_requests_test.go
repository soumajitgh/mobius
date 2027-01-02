package gitprovider_test

import (
	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider/github"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/gitprovider"
)

func TestGitHubPullRequests(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/user":
			w.Header().Set("X-OAuth-Scopes", "repo")
			_, _ = w.Write([]byte(`{"login":"octocat"}`))
		case "/repos/octocat/app/pulls":
			switch r.URL.Query().Get("head") {
			case "octocat:mobius/session/open1":
				_, _ = w.Write([]byte(`[{"number":12,"html_url":"https://github.com/octocat/app/pull/12","title":"Fix auth","state":"open","draft":false,"base":{"ref":"main"},"head":{"ref":"mobius/session/open1"}}]`))
			case "octocat:mobius/session/draft1":
				_, _ = w.Write([]byte(`[{"number":13,"html_url":"https://github.com/octocat/app/pull/13","title":"WIP feature","state":"open","draft":true,"base":{"ref":"main"},"head":{"ref":"mobius/session/draft1"}}]`))
			case "octocat:mobius/session/merged1":
				_, _ = w.Write([]byte(`[{"number":14,"html_url":"https://github.com/octocat/app/pull/14","title":"Ship it","state":"closed","draft":false,"merged_at":"2026-12-11T00:00:00Z","base":{"ref":"main"},"head":{"ref":"mobius/session/merged1"}}]`))
			case "octocat:mobius/session/closed1":
				_, _ = w.Write([]byte(`[{"number":15,"html_url":"https://github.com/octocat/app/pull/15","title":"Abandoned","state":"closed","draft":false,"base":{"ref":"main"},"head":{"ref":"mobius/session/closed1"}}]`))
			default:
				_, _ = w.Write([]byte(`[]`))
			}
		case "/repos/octocat/app/pulls/14":
			_, _ = w.Write([]byte(`{"number":14,"html_url":"https://github.com/octocat/app/pull/14","title":"Ship it","state":"closed","draft":false,"merged_at":"2026-12-11T00:00:00Z","base":{"ref":"main"},"head":{"ref":"mobius/session/merged1"}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	gh := github.New(srv.Client())
	gh.APIBase = srv.URL

	db, owner := openDB(t)
	svc, err := gitprovider.New(db, secret(9), gitprovider.NewRegistry(gh))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Connect(t.Context(), owner, gitprovider.GitHub, token); err != nil {
		t.Fatal(err)
	}

	remote := "https://github.com/octocat/app.git"
	cases := []struct {
		branch    string
		wantNum   int
		wantState string
		wantDraft bool
		wantNil   bool
	}{
		{"mobius/session/open1", 12, gitprovider.PRStateOpen, false, false},
		{"mobius/session/draft1", 13, gitprovider.PRStateDraft, true, false},
		{"mobius/session/merged1", 14, gitprovider.PRStateMerged, false, false},
		{"mobius/session/closed1", 15, gitprovider.PRStateClosed, false, false},
		{"mobius/session/none", 0, "", false, true},
	}
	for _, tc := range cases {
		pr, err := svc.PullRequestByBranch(t.Context(), owner, remote, tc.branch)
		if err != nil {
			t.Fatalf("PullRequestByBranch(%s): %v", tc.branch, err)
		}
		if tc.wantNil {
			if pr != nil {
				t.Fatalf("expected nil PR for %s, got %+v", tc.branch, pr)
			}
			continue
		}
		if pr == nil || pr.Number != tc.wantNum || pr.State != tc.wantState || pr.Draft != tc.wantDraft {
			t.Fatalf("PullRequestByBranch(%s) = %+v, want num=%d state=%s draft=%t", tc.branch, pr, tc.wantNum, tc.wantState, tc.wantDraft)
		}
	}

	pr, err := svc.PullRequest(t.Context(), owner, remote, 14)
	if err != nil || pr == nil || pr.State != gitprovider.PRStateMerged || pr.Base != "main" {
		t.Fatalf("PullRequest(14) = %+v, err=%v", pr, err)
	}
}
