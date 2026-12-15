package web_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestDashboardAndSidebar(t *testing.T) {
	f := setup(t, nil)
	page := f.request("GET", "/web/", f.first, nil, false)
	expect(t, page, 200, "<title>Mobius · Dashboard</title>")
	for _, want := range []string{
		`href="/web/" class="admin-nav-link" title="Dashboard" aria-current="page"`,
		`href="/web/monitoring" class="admin-nav-link" title="Monitoring"`,
		`href="/web/settings/git" class="admin-nav-link" title="Git providers"`,
		`href="/web/settings/llm" class="admin-nav-link" title="LLM configuration"`,
		`href="/web/settings" class="admin-nav-link" title="More settings"`,
		`aria-expanded="true" aria-label="Collapse sidebar"`,
		`data-pair-toggle aria-expanded="true" aria-controls="sidebar-pair-body"`,
	} {
		expect(t, page, 200, want)
	}
	if strings.Contains(page.Body.String(), `action="/web/logout"`) {
		t.Fatal("sign out is still in the sidebar")
	}
	if strings.Contains(page.Body.String(), `data-sidebar="collapsed"`) {
		t.Fatal("sidebar rendered collapsed without the cookie")
	}
	if strings.Contains(page.Body.String(), `data-pair-collapsed`) {
		t.Fatal("pairing QR card rendered collapsed without the cookie")
	}
	expect(t, f.request("GET", "/web/monitoring", f.first, nil, false), 200, `href="/web/monitoring" class="admin-nav-link" title="Monitoring" aria-current="page"`)

	more := f.request("GET", "/web/settings", f.first, nil, false)
	expect(t, more, 200, "<title>Mobius · More settings</title>")
	expect(t, more, 200, `href="/web/settings" class="admin-nav-link" title="More settings" aria-current="page"`)
	expect(t, more, 200, "Account and Git author identity")
	expect(t, more, 200, `value="First Admin"`)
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
	if w := f.request("GET", "/settings", f.first, nil, false); w.Code != 307 || w.Header().Get("Location") != "/web/settings" {
		t.Fatal("settings shortcut did not redirect to More settings")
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

	pairCollapsed := func(value string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/web/", nil)
		r.AddCookie(&http.Cookie{Name: "mobius_access", Value: f.first.token})
		r.AddCookie(&http.Cookie{Name: "mobius_sidebar_pair", Value: value})
		w := httptest.NewRecorder()
		f.router.ServeHTTP(w, r)
		return w
	}
	pairFolded := pairCollapsed("collapsed")
	expect(t, pairFolded, 200, `id="sidebar-pairing-card" class="admin-sidebar-pair" aria-labelledby="sidebar-pair-title" data-pair-collapsed`)
	expect(t, pairFolded, 200, `data-pair-toggle aria-expanded="false" aria-controls="sidebar-pair-body"`)
	expect(t, pairFolded, 200, `id="sidebar-pair-body" class="admin-pair-body" hidden`)
	if strings.Contains(pairCollapsed("junk").Body.String(), `data-pair-collapsed`) {
		t.Fatal("an unknown cookie value collapsed the pairing QR card")
	}
}
