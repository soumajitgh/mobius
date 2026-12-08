package admin_test

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/soumajitgh/mobius/server/internal/gitprovider"
)

const gitToken = "github_pat_example1234567890"

// gitStub stands in for GitHub without network access.
type gitStub struct{}

func (gitStub) Kind() gitprovider.Kind { return gitprovider.GitHub }
func (gitStub) Name() string           { return "GitHub" }
func (gitStub) DefaultHost() string    { return "github.com" }
func (gitStub) ParseRepository(u *url.URL) (gitprovider.Repository, error) {
	owner, name, _ := strings.Cut(strings.Trim(u.Path, "/"), "/")
	return gitprovider.Repository{Owner: owner, Name: name}, nil
}
func (gitStub) Verify(_ context.Context, host, token string) (gitprovider.Account, error) {
	if host == "unreachable.example" {
		return gitprovider.Account{}, gitprovider.ErrUnavailable
	}
	if token != gitToken {
		return gitprovider.Account{}, gitprovider.ErrRejected
	}
	return gitprovider.Account{Login: "octocat"}, nil
}
func (gitStub) Repository(context.Context, string, string, gitprovider.Repository) (gitprovider.RepositoryInfo, error) {
	return gitprovider.RepositoryInfo{}, nil
}
func (gitStub) AuthHeader(token string) string { return "Authorization: Bearer " + token }

func TestAdminGitProviders(t *testing.T) {
	f := setup(t, nil)
	const settings = "/admin/settings"
	const connect, disconnect = settings + "/git/github/connect", settings + "/git/github/disconnect"

	page := f.request("GET", settings, f.first, nil, false)
	expect(t, page, 200, "Git providers")
	expect(t, page, 200, "Not connected")
	expect(t, page, 200, `href="/admin/settings/git/github/connect#git-providers"`)
	expect(t, f.request("GET", settings+"/git/gitlab/connect", f.first, nil, false), 404, "")

	form := f.request("GET", connect, f.first, nil, false)
	expect(t, form, 200, "Connect GitHub")
	expect(t, form, 200, `placeholder="github.com"`)

	rejected := f.request("POST", connect, f.first, url.Values{"token": {"wrong-token"}}, false)
	expect(t, rejected, 422, "GitHub rejected this token.")
	if strings.Contains(rejected.Body.String(), "wrong-token") {
		t.Fatal("rejected token was echoed back")
	}
	expect(t, f.request("POST", connect, f.first, url.Values{"token": {gitToken}, "host": {"https://github.com"}}, true), 200, "Enter a host name")
	expect(t, f.request("POST", connect, f.first, url.Values{"token": {gitToken}, "host": {"unreachable.example"}}, true), 200, "could not verify the token")
	if w := f.request("POST", connect, f.first, url.Values{"token": {gitToken}}, false); w.Code != 303 || w.Header().Get("Location") != settings+"?git=github#git-providers" {
		t.Fatalf("connect returned %d %q", w.Code, w.Header().Get("Location"))
	}

	page = f.request("GET", settings+"?git=github", f.first, nil, false)
	expect(t, page, 200, "Signed in as @octocat on github.com · token ending 7890")
	expect(t, page, 200, "Token saved.")
	expect(t, page, 200, "Replace token")
	if strings.Contains(page.Body.String(), gitToken) {
		t.Fatal("settings page exposed the token")
	}
	expect(t, f.request("GET", connect, f.first, nil, false), 200, "Replace GitHub token")

	if w := f.request("POST", disconnect, f.first, nil, false); w.Code != 303 {
		t.Fatalf("disconnect returned %d", w.Code)
	}
	expect(t, f.request("GET", settings, f.first, nil, false), 200, "Not connected")
}
