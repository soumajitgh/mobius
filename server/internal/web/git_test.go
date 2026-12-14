package web_test

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/soumajitgh/mobius/server/internal/gitprovider"
)

const gitToken = "ghp_example1234567890"

// gitStub stands in for GitHub without network access.
type gitStub struct{}

func (gitStub) Kind() gitprovider.Kind { return gitprovider.GitHub }
func (gitStub) Name() string           { return "GitHub" }
func (gitStub) Host() string           { return "github.com" }
func (gitStub) ParseRepository(u *url.URL) (gitprovider.Repository, error) {
	owner, name, _ := strings.Cut(strings.Trim(u.Path, "/"), "/")
	return gitprovider.Repository{Owner: owner, Name: name}, nil
}
func (gitStub) Verify(_ context.Context, token string) (gitprovider.Account, error) {
	if token == "unreachable-token" {
		return gitprovider.Account{}, gitprovider.ErrUnavailable
	}
	switch token {
	case gitToken:
		return gitprovider.Account{Login: "octocat", Scopes: []string{"repo", "workflow"}}, nil
	case "github_pat_example":
		return gitprovider.Account{}, gitprovider.ErrTokenType
	case "ghp_readonly":
		return gitprovider.Account{}, &gitprovider.MissingScopesError{Scopes: []string{"repo"}}
	}
	return gitprovider.Account{}, gitprovider.ErrRejected
}
func (gitStub) Repository(_ context.Context, _ string, repo gitprovider.Repository) (gitprovider.RepositoryInfo, error) {
	if repo.Name == "hidden" {
		return gitprovider.RepositoryInfo{}, gitprovider.ErrRepositoryAccess
	}
	return gitprovider.RepositoryInfo{DefaultBranch: "main"}, nil
}
func (gitStub) AuthHeader(token string) string { return "Authorization: Bearer " + token }

func TestAdminGitProviders(t *testing.T) {
	f := setup(t, nil)
	const settings = "/web/settings/git"
	const add, connect = settings + "/new", settings + "/connect"
	const replace, disconnect = settings + "/github/replace", settings + "/github/disconnect"

	page := f.request("GET", settings, f.first, nil, false)
	expect(t, page, 200, "<title>Mobius · Git providers</title>")
	expect(t, page, 200, `href="/web/settings/git" class="admin-nav-link" title="Git providers" aria-current="page"`)
	expect(t, page, 200, "No Git providers connected")
	expect(t, page, 200, `data-dialog-open="git-provider-dialog"`)
	expect(t, page, 200, `<dialog id="git-provider-dialog" class="dialog"`)
	expect(t, page, 200, `<script src="/web/assets/dialog.js" defer></script>`)
	if strings.Contains(page.Body.String(), `class="dialog" aria-labelledby="git-provider-dialog-title" data-dialog-return="/web/settings/git" open`) {
		t.Fatal("dialog rendered open on the Git providers page")
	}
	expect(t, f.request("GET", "/web/assets/dialog.js", f.first, nil, false), 200, "showModal")

	// HTMX loads only the form into the dialog; the fallback page renders it open.
	fragment := f.request("GET", add, f.first, nil, true)
	expect(t, fragment, 200, "Add Git provider")
	expect(t, fragment, 200, `value="github" class="sr-only" checked`)
	expect(t, fragment, 200, "Coming soon")
	expect(t, fragment, 200, "Classic personal access token")
	expect(t, fragment, 200, `href="https://github.com/settings/tokens/new?description=Mobius&amp;scopes=repo"`)
	if strings.Contains(fragment.Body.String(), `name="host"`) {
		t.Fatal("dialog still offers a host field")
	}
	if strings.Contains(fragment.Body.String(), "<html") {
		t.Fatal("HTMX request received a full page")
	}
	expect(t, f.request("GET", add, f.first, nil, false), 200, `data-dialog-return="/web/settings/git" open`)
	expect(t, f.request("GET", replace, f.first, nil, false), 404, "")

	expect(t, f.request("POST", connect, f.first, url.Values{"provider": {"gitlab"}, "token": {gitToken}}, true), 200, "Choose a supported provider.")
	rejected := f.request("POST", connect, f.first, url.Values{"provider": {"github"}, "token": {"wrong-token"}}, false)
	expect(t, rejected, 422, "GitHub rejected this token.")
	expect(t, rejected, 422, `data-dialog-return="/web/settings/git" open`)
	if strings.Contains(rejected.Body.String(), "wrong-token") {
		t.Fatal("rejected token was echoed back")
	}
	expect(t, f.request("POST", connect, f.first, url.Values{"provider": {"github"}, "token": {"unreachable-token"}}, true), 200, "could not verify the token")
	expect(t, f.request("POST", connect, f.first, url.Values{"provider": {"github"}, "token": {"has space"}}, true), 200, "Enter a valid access token.")
	expect(t, f.request("POST", connect, f.first, url.Values{"provider": {"github"}, "token": {"github_pat_example"}}, true), 200, "Use a classic personal access token.")
	expect(t, f.request("POST", connect, f.first, url.Values{"provider": {"github"}, "token": {"ghp_readonly"}}, true), 200, "This token is missing the repo scope.")

	saved := f.request("POST", connect, f.first, url.Values{"provider": {"github"}, "token": {gitToken}}, true)
	if saved.Code != 200 || saved.Header().Get("HX-Redirect") != settings+"?git=github" {
		t.Fatalf("connect returned %d %q", saved.Code, saved.Header().Get("HX-Redirect"))
	}

	page = f.request("GET", settings+"?git=github", f.first, nil, false)
	expect(t, page, 200, `<span class="font-medium text-foreground">@octocat</span> on github.com`)
	expect(t, page, 200, `<dt>Token</dt><dd>Ending <span class="font-mono">7890</span>`)
	expect(t, page, 200, `<span class="badge font-mono" data-variant="outline">workflow</span>`)
	expect(t, page, 200, "No expiry reported")
	expect(t, page, 200, "Saved in Mobius, encrypted")
	expect(t, page, 200, "Token verified and saved.")
	expect(t, page, 200, "Replace token")
	if strings.Contains(page.Body.String(), gitToken) {
		t.Fatal("Git providers page exposed the token")
	}
	if strings.Contains(page.Body.String(), "Add provider") {
		t.Fatal("offered to add a provider when every supported provider is connected")
	}

	replacing := f.request("GET", replace, f.first, nil, true)
	expect(t, replacing, 200, "Replace GitHub token")
	expect(t, replacing, 200, `name="replace" value="true"`)
	if w := f.request("POST", connect, f.first, url.Values{"provider": {"github"}, "replace": {"true"}, "token": {gitToken}}, false); w.Code != 303 {
		t.Fatalf("replace returned %d", w.Code)
	}

	if w := f.request("POST", disconnect, f.first, nil, false); w.Code != 303 || w.Header().Get("Location") != settings {
		t.Fatalf("disconnect returned %d %q", w.Code, w.Header().Get("Location"))
	}
	expect(t, f.request("GET", settings, f.first, nil, false), 200, "No Git providers connected")
	expect(t, f.request("POST", settings+"/gitlab/disconnect", f.first, nil, false), 404, "")
}

func TestAdminGitProvidersManagedByEnvironment(t *testing.T) {
	f := setup(t, nil)
	const settings = "/web/settings/git"
	sync := func(value string) {
		t.Helper()
		if _, err := f.git.SyncEnvironment(t.Context(), f.first.owner, gitprovider.EnvironmentTokens{gitprovider.GitHub: value}); err != nil {
			t.Fatal(err)
		}
	}

	sync(gitToken)
	page := f.request("GET", settings, f.first, nil, false)
	expect(t, page, 200, "Managed by environment")
	expect(t, page, 200, `<dt>Source</dt><dd><code class="font-mono">MOBIUS_GITHUB_TOKEN</code>`)
	if strings.Contains(page.Body.String(), "Replace token") || strings.Contains(page.Body.String(), "Add provider") {
		t.Fatal("offered to edit a managed token")
	}
	expect(t, f.request("GET", settings+"/github/replace", f.first, nil, true), 404, "")
	expect(t, f.request("POST", settings+"/github/disconnect", f.first, nil, false), 409, "")
	expect(t, f.request("POST", settings+"/connect", f.first, url.Values{"provider": {"github"}, "token": {gitToken}}, true), 200, "GitHub is managed by MOBIUS_GITHUB_TOKEN.")

	sync("github_pat_example")
	page = f.request("GET", settings, f.first, nil, false)
	expect(t, page, 200, "Token invalid")
	expect(t, page, 200, "Use a classic personal access token. Fine-grained and app tokens are not supported. Update MOBIUS_GITHUB_TOKEN and restart the server.")
	if strings.Contains(page.Body.String(), ">@<") {
		t.Fatal("rendered an empty account login")
	}
}
