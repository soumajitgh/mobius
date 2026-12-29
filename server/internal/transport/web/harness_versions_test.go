package web_test

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/soumajitgh/mobius/server/internal/modules/harness"
	"github.com/soumajitgh/mobius/server/internal/modules/system"
	"github.com/soumajitgh/mobius/server/internal/platform/config"
	"github.com/soumajitgh/mobius/server/internal/platform/event"
	"github.com/soumajitgh/mobius/server/internal/transport/api"
	"github.com/soumajitgh/mobius/server/internal/transport/httpserver"
	"go.uber.org/zap"
)

type fakeHarnesses struct {
	statuses map[string]harness.Status
	calls    []string
}

func (f *fakeHarnesses) Statuses() map[string]harness.Status { return f.statuses }

func (f *fakeHarnesses) call(kind, call string) error {
	if _, ok := f.statuses[kind]; !ok {
		return harness.ErrUnknown
	}
	f.calls = append(f.calls, kind+" "+call)
	return nil
}

func (f *fakeHarnesses) Update(kind string) error {
	if f.statuses[kind].Updating {
		return harness.ErrBusy
	}
	return f.call(kind, "update")
}

func (f *fakeHarnesses) UsePrevious(_ context.Context, kind string) error {
	return f.call(kind, "previous")
}

func (f *fakeHarnesses) SetAutoUpdate(_ context.Context, kind string, on bool) error {
	if on {
		return f.call(kind, "on")
	}
	return f.call(kind, "off")
}

func TestHarnessVersions(t *testing.T) {
	versions := &fakeHarnesses{statuses: map[string]harness.Status{
		"opencode": {Version: "2.6.7", Bundled: true, Latest: "2.6.8", Newer: true, AutoUpdate: true, CheckedAt: time.Now().Add(-3 * time.Hour)},
		"codex":    {Version: "2.18.0", Previous: "2.17.0", CanRevert: true, Latest: "2.18.0"},
		"claude":   {Version: "0.120.1", Bundled: true, AutoUpdate: true, Error: "Version 0.121.0: the check failed: <unknown> mode"},
	}}
	f := newFixture(t, nil, withProjects)
	services := f.builds.admin()
	services.Harnesses = versions
	journal := event.New(50)
	f.router = httpserver.Router(t.Context(), system.New(journal, time.Now), journal, httpserver.NewStream(journal, api.WriteProblem), f.ids, f.sdk, f.git, services, nil, config.Config{}, zap.NewNop().Sugar())
	page := f.request("GET", "/web/settings/llm", f.first, nil, false)
	for _, want := range []string{
		`id="harness-versions"`, "Included in the sandbox image · Updates automatically · Checked 3h ago",
		"Version 2.6.8 is available. It installs automatically a day after its release.",
		`action="/web/settings/harness/codex/previous"`, "Use previous version (2.17.0)", "Automatic updates off",
		`action="/web/settings/harness/codex/auto-update/on"`, `action="/web/settings/harness/claude/auto-update/off"`,
		"the check failed: &lt;unknown&gt; mode",
	} {
		expect(t, page, 200, want)
	}
	for _, unwanted := range []string{`action="/web/settings/harness/claude/previous"`, `hx-get="/web/settings/harness/versions`} {
		if strings.Contains(page.Body.String(), unwanted) {
			t.Errorf("page contains %s", unwanted)
		}
	}

	post := func(path string) *httptest.ResponseRecorder {
		return f.request("POST", "/web/settings/harness/"+path, f.first, nil, false)
	}
	for _, path := range []string{"codex/update", "codex/previous", "codex/auto-update/on", "claude/auto-update/off"} {
		if w := post(path); w.Code != 303 || w.Header().Get("Location") != "/web/settings/llm#harness-versions" {
			t.Errorf("%s returned %d %q", path, w.Code, w.Header().Get("Location"))
		}
	}
	if got := strings.Join(versions.calls, ", "); got != "codex update, codex previous, codex on, claude off" {
		t.Errorf("calls = %s", got)
	}
	if w := post("unknown/update"); w.Code != 404 {
		t.Errorf("unknown harness returned %d", w.Code)
	}

	// While a harness updates, the section polls and hides its actions.
	codex := versions.statuses["codex"]
	codex.Updating = true
	versions.statuses["codex"] = codex
	page = f.request("GET", "/web/settings/llm", f.first, nil, false)
	expect(t, page, 200, `hx-get="/web/settings/harness/versions?updating=codex"`)
	if strings.Contains(page.Body.String(), `action="/web/settings/harness/codex/update"`) {
		t.Error("offers to update a harness that is updating")
	}
	if w := post("codex/update"); w.Code != 303 {
		t.Errorf("busy harness returned %d", w.Code)
	}
	if w := f.request("GET", "/web/settings/harness/versions?updating=codex", f.first, nil, true); w.Code != 204 {
		t.Errorf("unchanged poll returned %d", w.Code)
	}
	codex.Updating = false
	versions.statuses["codex"] = codex
	page = f.request("GET", "/web/settings/harness/versions?updating=codex", f.first, nil, true)
	expect(t, page, 200, `id="harness-versions"`)
	if strings.Contains(page.Body.String(), "<html") || strings.Contains(page.Body.String(), "hx-get") {
		t.Error("the finished poll is not a fragment that stops polling")
	}
}
