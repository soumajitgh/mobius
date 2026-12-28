package web_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/soumajitgh/mobius/server/internal/modules/project"
)

func TestDashboardAndSidebar(t *testing.T) {
	f := setup(t, nil)
	page := f.request("GET", "/web/", f.first, nil, false)
	expect(t, page, 200, "<title>Mobius · Dashboard</title>")
	for _, want := range []string{
		`href="/web/" class="admin-nav-link" title="Dashboard" aria-current="page"`,
		`href="/web/monitoring" class="admin-nav-link" title="Monitoring"`,
		`href="/web/settings" class="admin-nav-link admin-nav-settings-link" title="Settings"`,
		`aria-expanded="true" aria-label="Collapse sidebar"`,
		`id="device-pairing"`,
	} {
		expect(t, page, 200, want)
	}
	if strings.Contains(page.Body.String(), `action="/web/logout"`) {
		t.Fatal("sign out is still in the sidebar")
	}
	if strings.Contains(page.Body.String(), `data-sidebar="collapsed"`) {
		t.Fatal("sidebar rendered collapsed without the cookie")
	}
	expect(t, f.request("GET", "/web/monitoring", f.first, nil, false), 200, `href="/web/monitoring" class="admin-nav-link" title="Monitoring" aria-current="page"`)

	more := f.request("GET", "/web/settings", f.first, nil, false)
	expect(t, more, 200, "<title>Mobius · Settings</title>")
	expect(t, more, 200, `href="/web/settings" class="admin-nav-link admin-nav-settings-link" title="Settings" aria-current="page"`)
	for _, link := range []string{"/web/settings/git", "/web/settings/llm", "/web/devices"} {
		expect(t, more, 200, `<a class="settings-row settings-row-link" href="`+link+`"`)
	}
	expect(t, f.request("GET", "/web/settings/llm", f.first, nil, false), 200, `title="Settings" aria-current="page"`)
	expect(t, more, 200, `<nav class="settings-nav" aria-label="Settings sections">`)
	for _, id := range []string{"account", "connections", "danger-zone"} {
		expect(t, more, 200, `href="#`+id+`"`)
		expect(t, more, 200, `<section id="`+id+`" class="settings-group" aria-labelledby="`+id+`-title" tabindex="-1">`)
	}
	expect(t, more, 200, `<h2 id="account-title" class="settings-group-title">Account</h2>`)
	expect(t, more, 200, `value="First Admin"`)
	expect(t, more, 200, `data-dialog-open="account-dialog"`)
	const openAccount = `data-dialog-return="/web/settings#account" open`
	if strings.Contains(more.Body.String(), openAccount) {
		t.Fatal("account dialog opened on initial settings load")
	}
	expect(t, f.request("GET", "/web/settings?edit=account", f.first, nil, false), 200, openAccount)
	expect(t, more, 200, "Danger zone")
	expect(t, more, 200, `<form method="post" action="/web/logout"><button class="btn danger-zone-button"`)

	saved := f.request("POST", "/web/settings/account", f.first, url.Values{
		"name":             {"Ada Lovelace"},
		"git_author_name":  {"Ada Commits"},
		"git_author_email": {"ada@users.noreply.github.com"},
	}, false)
	if saved.Code != http.StatusSeeOther || saved.Header().Get("Location") != "/web/settings?saved=1#account" {
		t.Fatalf("save account settings = %d (%s): %s", saved.Code, saved.Header().Get("Location"), saved.Body.String())
	}
	reloaded := f.request("GET", "/web/settings?saved=1", f.first, nil, false)
	expect(t, reloaded, 200, "Account and Git author settings saved.")
	expect(t, reloaded, 200, `value="Ada Lovelace"`)
	expect(t, reloaded, 200, `value="Ada Commits"`)
	expect(t, reloaded, 200, `value="ada@users.noreply.github.com"`)

	bad := f.request("POST", "/web/settings/account", f.first, url.Values{
		"name":             {"Ada Lovelace"},
		"git_author_email": {"not-an-email"},
	}, false)
	expect(t, bad, http.StatusUnprocessableEntity, "Enter a valid email address or leave blank.")
	expect(t, bad, http.StatusUnprocessableEntity, openAccount)
	if w := f.request("GET", "/settings", f.first, nil, false); w.Code != 307 || w.Header().Get("Location") != "/web/settings" {
		t.Fatal("settings shortcut did not redirect to Settings")
	}

	collapsed := func(value string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/web/", nil)
		r.AddCookie(&http.Cookie{Name: "mobius_access", Value: f.first.token})
		r.AddCookie(&http.Cookie{Name: "mobius_sidebar", Value: value})
		w := httptest.NewRecorder()
		f.router.ServeHTTP(w, r)
		return w
	}
	folded := collapsed("collapsed")
	expect(t, folded, 200, `class="admin-shell" data-sidebar="collapsed"`)
	expect(t, folded, 200, `aria-expanded="false" aria-label="Expand sidebar"`)
	if strings.Contains(collapsed("junk").Body.String(), `data-sidebar="collapsed"`) {
		t.Fatal("an unknown cookie value collapsed the sidebar")
	}
}

func TestDashboardWorkspace(t *testing.T) {
	f := newFixture(t, nil, withProjects)
	home := f.request("GET", "/web/", f.first, nil, false)
	for _, want := range []string{`id="dash-greeting"`, "Connect your phone", `class="dash-sessions"`, `class="dash-projects"`, `class="dash-empty"`, `id="device-pairing"`, `src="/web/assets/dashboard.js"`, `hx-get="/web/partials/dashboard"`,
		`data-expires-in="`, "data-pair-manual", "Connect manually", `href="#app-store"`, `class="admin-nav-history"`,
		`<li class="admin-nav-empty">No projects yet</li>`, `<p class="admin-nav-empty">No sessions yet</p>`} {
		expect(t, home, 200, want)
	}
	for _, image := range []string{"app-monitoring.webp", "app-tasks.webp"} {
		w := f.request("GET", "/web/assets/images/"+image, f.first, nil, false)
		if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/webp" {
			t.Fatalf("GET %s = %d %q", image, w.Code, w.Header().Get("Content-Type"))
		}
	}
	for _, unwanted := range []string{"dash-stats", "dash-welcome", "dash-steps", "dash-showcase", "gsap.min.js", "dash-health", "Server ready", "Host metrics"} {
		if strings.Contains(home.Body.String(), unwanted) {
			t.Errorf("empty dashboard includes %q", unwanted)
		}
	}
	saveProfile(t, f)
	p, err := f.builds.manager.Create(t.Context(), project.CreateRequest{Name: "dashboard example"})
	if err != nil {
		t.Fatal(err)
	}
	projectOnly := f.request("GET", "/web/", f.first, nil, false)
	expect(t, projectOnly, 200, `<p class="admin-nav-empty">No sessions yet</p>`)
	if strings.Contains(projectOnly.Body.String(), "No projects yet") {
		t.Fatal("project placeholder still visible after creating a project")
	}
	location := newSession(t, f, p.ID)
	populated := f.request("GET", "/web/", f.first, nil, false)
	expect(t, populated, 200, `class="dash-stats"`)
	if strings.Contains(populated.Body.String(), "dash-empty") || strings.Contains(populated.Body.String(), "admin-nav-empty") {
		t.Fatal("populated sidebar still contains a placeholder")
	}
	for _, want := range []string{`id="dash-greeting"`, "Connect your phone", `class="dash-sessions"`, `class="dash-projects"`} {
		expect(t, populated, 200, want)
	}
	expect(t, populated, 200, `<a href="/web/projects?project=`+p.ID+`" class="admin-nav-project">`)
	expect(t, populated, 200, `<h2 id="admin-nav-recent-title">Recent sessions</h2>`)
	if strings.Contains(populated.Body.String(), "dash-welcome") || strings.Contains(populated.Body.String(), "dash-health") || strings.Contains(populated.Body.String(), "dash-showcase") {
		t.Fatal("unexpected welcome screen or metrics for populated dashboard")
	}
	fragment := f.request("GET", "/web/partials/dashboard", f.first, nil, false)
	for _, want := range []string{`class="dash-row" href="` + location + `"`, `href="/web/projects?project=` + p.ID + `"`, "dashboard example"} {
		expect(t, fragment, 200, want)
	}
	if strings.Contains(fragment.Body.String(), "<main") {
		t.Fatal("refresh included the page shell")
	}
	failed := f.request("GET", "/web/partials/dashboard?status=failed", f.first, nil, false)
	expect(t, failed, 200, "No matching sessions")
	if strings.Contains(failed.Body.String(), location) {
		t.Fatal("failed filter included a ready session")
	}
}
