package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/httpkit"
	harnessmod "github.com/soumajitgh/mobius/apps/server/internal/modules/harness"
	harnesshttp "github.com/soumajitgh/mobius/apps/server/internal/modules/harness/httpapi"
	identityhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/identity/httpapi"
	sessionhttp "github.com/soumajitgh/mobius/apps/server/internal/modules/session/httpapi"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/database"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
	"github.com/soumajitgh/mobius/apps/server/tests/integration/harness"
)

const (
	harnessesPath = "/api/v1/harnesses"
	claudePath    = harnessesPath + "/claude"
	// claudePackage is the npm package of the Claude Code harness, which the
	// fake sandbox image bundles as version 1.0.0.
	claudePackage = "@agentclientprotocol/claude-agent-acp"

	switchedBack = "You switched back from this version."
)

// bundledHarness is the status of a harness that was never updated.
func bundledHarness(kind httpkit.SessionHarness, name, version string) harnesshttp.HarnessStatus {
	return harnesshttp.HarnessStatus{Id: kind, Name: name, Version: version, Bundled: true, AutoUpdate: true}
}

func bundledClaude() harnesshttp.HarnessStatus {
	return bundledHarness(httpkit.Claude, "Claude Code", "1.0.0")
}

// expectHarness compares a status. Previous only has a meaning when the harness
// can go back, so it is ignored otherwise.
func expectHarness(t *testing.T, got, want harnesshttp.HarnessStatus) {
	t.Helper()
	if !got.CanRevert {
		got.Previous = nil
	}
	if !reflect.DeepEqual(got, want) {
		gotJSON, _ := json.Marshal(got)
		wantJSON, _ := json.Marshal(want)
		t.Fatalf("harness status = %s\nwant %s", gotJSON, wantJSON)
	}
}

func readHarness(t *testing.T, client *harness.Client, kind httpkit.SessionHarness) harnesshttp.HarnessStatus {
	t.Helper()
	return harness.Decode[harnesshttp.HarnessStatus](t, client.Get(t, harnessesPath+"/"+string(kind)), http.StatusOK)
}

// startHarnessUpdate starts a manual update and checks the accepted response.
func startHarnessUpdate(t *testing.T, app *harness.App, client *harness.Client, kind httpkit.SessionHarness) harnesshttp.HarnessUpdate {
	t.Helper()
	path := harnessesPath + "/" + string(kind) + "/updates"
	resp := client.Post(t, path, nil)
	update := harness.Decode[harnesshttp.HarnessUpdate](t, resp, http.StatusAccepted)
	resp.ExpectHeader(t, "Location", path+"/"+update.ID)
	want := harnesshttp.HarnessUpdate{ID: update.ID, HarnessID: string(kind), Status: "running", CreatedAt: app.Clock.Now()}
	if update.ID == "" || update != want {
		t.Fatalf("started update = %+v, want %+v", update, want)
	}
	return update
}

// finishHarnessUpdate waits for an update and checks how it ended through the API.
func finishHarnessUpdate(t *testing.T, app *harness.App, client *harness.Client, update harnesshttp.HarnessUpdate, status string) {
	t.Helper()
	harness.Eventually(t, "the "+update.HarnessID+" update to finish", func() bool {
		item, ok := app.Harnesses.UpdateInfo(update.HarnessID, update.ID)
		return ok && item.Status != "running"
	})
	got := harness.Decode[harnesshttp.HarnessUpdate](t,
		client.Get(t, harnessesPath+"/"+update.HarnessID+"/updates/"+update.ID), http.StatusOK)
	if update.Status = status; got != update {
		t.Fatalf("finished update = %+v, want %+v", got, update)
	}
}

func updateHarness(t *testing.T, app *harness.App, client *harness.Client, kind httpkit.SessionHarness) {
	t.Helper()
	finishHarnessUpdate(t, app, client, startHarnessUpdate(t, app, client, kind), "completed")
}

// publishClaude publishes versions of Claude Code, newest first. They are two days old.
func publishClaude(t *testing.T, app *harness.App, versions ...string) {
	t.Helper()
	var releases []harnessmod.Release
	for _, version := range versions {
		releases = append(releases, harnessmod.Release{Version: version, Published: app.Clock.Now().Add(-48 * time.Hour)})
	}
	app.HarnessSource.SetReleases(t, protocol.HarnessClaude, releases...)
}

// harnessRow is a stored row of harness_versions.
type harnessRow struct {
	AutoUpdate                    bool
	CurrentVersion, LatestVersion string
	PreviousVersion, LastError    string
	CheckedAt                     string
}

func expectHarnessRow(t *testing.T, app *harness.App, kind string, want harnessRow) {
	t.Helper()
	var got harnessRow
	if err := app.DB.WithContext(t.Context()).Table("harness_versions").Where("harness = ?", kind).Take(&got).Error; err != nil {
		t.Fatalf("read stored %s versions: %v", kind, err)
	}
	if got != want {
		t.Fatalf("stored %s versions = %+v, want %+v", kind, got, want)
	}
}

// expectRejected checks the stored rejections of Claude Code versions by reason.
func expectRejected(t *testing.T, app *harness.App, want map[string]string) {
	t.Helper()
	var rows []struct{ Version, Reason string }
	if err := app.DB.WithContext(t.Context()).Table("harness_rejected_versions").Where("harness = 'claude'").Find(&rows).Error; err != nil {
		t.Fatalf("read rejected versions: %v", err)
	}
	got := map[string]string{}
	for _, row := range rows {
		got[row.Version] = row.Reason
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("rejected versions = %v, want %v", got, want)
	}
}

// installedVersions lists a harness's version directories, or the unfinished
// installs for ".staging".
func installedVersions(t *testing.T, app *harness.App, kind string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(app.DataDir.HarnessesPath(), kind))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("list installed %s versions: %v", kind, err)
	}
	names := []string{}
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	return names
}

func expectInstalled(t *testing.T, app *harness.App, kind string, want ...string) {
	t.Helper()
	if got := installedVersions(t, app, kind); !slices.Equal(got, want) {
		t.Fatalf("installed %s versions = %q, want %q", kind, got, want)
	}
}

// waitInstalled waits for the worker to remove old versions of Claude Code, which
// it does after each update.
func waitInstalled(t *testing.T, app *harness.App, want ...string) {
	t.Helper()
	harness.Eventually(t, "old versions to be removed", func() bool {
		return slices.Equal(installedVersions(t, app, protocol.HarnessClaude), want)
	})
}

// holdDownloads makes downloads report on downloading and then wait until proceed
// is closed.
func holdDownloads(installs *harness.HarnessInstalls) (downloading <-chan struct{}, proceed chan<- struct{}) {
	started, release := make(chan struct{}, 4), make(chan struct{})
	installs.SetDownload(func(ctx context.Context, _ harness.HarnessDownload) error {
		started <- struct{}{}
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	return started, release
}

func TestHarnessesReportBundledVersions(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	_, _, authed := app.BootstrapAndLogin(t)
	app.RunHarnessUpdates(t)

	want := []harnesshttp.HarnessStatus{
		bundledHarness(httpkit.Opencode, "OpenCode", "2.4.5"),
		bundledHarness(httpkit.Codex, "Codex", "0.11.0"),
		bundledClaude(),
		bundledHarness(httpkit.Antigravity, "Antigravity", "1.0.0"),
	}
	list := harness.Decode[harnesshttp.HarnessList](t, authed.Get(t, harnessesPath), http.StatusOK)
	if list.DefaultHarness != httpkit.Opencode || len(list.Harnesses) != len(want) {
		t.Fatalf("harnesses = %+v, want %d with opencode as the default", list, len(want))
	}
	for i, status := range want {
		expectHarness(t, list.Harnesses[i], status)
		expectHarness(t, readHarness(t, authed, status.Id), status)
	}

	// The list names the account's own default.
	authed.Patch(t, preferencesPath, identityhttp.UpdateAccountPreferencesInput{DefaultHarness: new(httpkit.Claude)}).
		ExpectStatus(t, http.StatusOK)
	list = harness.Decode[harnesshttp.HarnessList](t, authed.Get(t, harnessesPath), http.StatusOK)
	if list.DefaultHarness != httpkit.Claude {
		t.Fatalf("default harness = %q, want claude", list.DefaultHarness)
	}
}

func TestHarnessRoutesRequireSignIn(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	app.BootstrapOwner(t, harness.DefaultOwner())
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, harnessesPath},
		{http.MethodGet, claudePath},
		{http.MethodPatch, claudePath},
		{http.MethodPost, claudePath + "/updates"},
		{http.MethodGet, claudePath + "/updates/any"},
		{http.MethodPost, claudePath + "/rollback"},
	} {
		app.Client().Do(t, tc.method, tc.path, nil).ExpectProblem(t, http.StatusUnauthorized, "invalid_credentials")
	}
	if app.Harnesses.Statuses()[protocol.HarnessClaude].Updating {
		t.Fatal("an unauthenticated request started an update")
	}
}

func TestHarnessUnknownResourcesAreNotFound(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	_, _, authed := app.BootstrapAndLogin(t)
	app.RunHarnessUpdates(t)
	publishClaude(t, app, "1.0.0")
	update := startHarnessUpdate(t, app, authed, httpkit.Claude)
	finishHarnessUpdate(t, app, authed, update, "completed")

	for _, tc := range []struct {
		name, method, path string
		body               any
	}{
		{"harness", http.MethodGet, harnessesPath + "/vim", nil},
		{"settings", http.MethodPatch, harnessesPath + "/vim", harnesshttp.UpdateHarnessSettingsInput{AutoUpdate: true}},
		{"update of an unknown harness", http.MethodPost, harnessesPath + "/vim/updates", nil},
		{"rollback", http.MethodPost, harnessesPath + "/vim/rollback", nil},
		{"update status of an unknown harness", http.MethodGet, harnessesPath + "/vim/updates/" + update.ID, nil},
		{"unknown update", http.MethodGet, claudePath + "/updates/missing", nil},
		{"update of another harness", http.MethodGet, harnessesPath + "/codex/updates/" + update.ID, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			authed.Do(t, tc.method, tc.path, tc.body).ExpectProblem(t, http.StatusNotFound, "not_found")
		})
	}
}

func TestHarnessAutoUpdateSettingPersists(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	_, _, authed := app.BootstrapAndLogin(t)
	app.RunHarnessUpdates(t)

	want := bundledClaude()
	for _, on := range []bool{false, true, true} {
		want.AutoUpdate = on
		expectHarness(t, harness.Decode[harnesshttp.HarnessStatus](t,
			authed.Patch(t, claudePath, harnesshttp.UpdateHarnessSettingsInput{AutoUpdate: on}), http.StatusOK), want)
		expectHarness(t, readHarness(t, authed, httpkit.Claude), want)
		expectHarnessRow(t, app, protocol.HarnessClaude, harnessRow{AutoUpdate: on})
		// Each harness has its own setting.
		expectHarness(t, readHarness(t, authed, httpkit.Codex), bundledHarness(httpkit.Codex, "Codex", "0.11.0"))
	}
}

func TestHarnessSettingsRejectMalformedBodies(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	_, _, authed := app.BootstrapAndLogin(t)
	authed.Patch(t, claudePath, harnesshttp.UpdateHarnessSettingsInput{AutoUpdate: false}).ExpectStatus(t, http.StatusOK)

	invalid := map[string]string{"body": "invalid"}
	for _, tc := range []struct{ name, body string }{
		{"broken JSON", `{"auto_update":`},
		{"null", `null`},
		{"array", `[{"auto_update":true}]`},
		{"text instead of a boolean", `{"auto_update":"true"}`},
		{"number instead of a boolean", `{"auto_update":1}`},
		{"unknown field", `{"auto_update":true,"version":"1.1.0"}`},
		{"trailing data", `{"auto_update":true}{}`},
		{"empty", ``},
	} {
		t.Run(tc.name, func(t *testing.T) {
			authed.Patch(t, claudePath, tc.body).ExpectInvalid(t, invalid)
			expectHarnessRow(t, app, protocol.HarnessClaude, harnessRow{})
		})
	}
	if readHarness(t, authed, httpkit.Claude).AutoUpdate {
		t.Fatal("a rejected body turned automatic updates on")
	}
}

func TestHarnessUpdateInstallsNewestVersion(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	_, _, authed := app.BootstrapAndLogin(t)
	installs := app.RunHarnessUpdates(t)
	publishClaude(t, app, "1.2.0", "1.1.0")

	downloading, proceed := holdDownloads(installs)
	update := startHarnessUpdate(t, app, authed, httpkit.Claude)
	harness.Receive(t, "the download", downloading)

	// The harness is busy but keeps its version until the install finished.
	want := bundledClaude()
	want.Updating = true
	expectHarness(t, readHarness(t, authed, httpkit.Claude), want)
	running := harness.Decode[harnesshttp.HarnessUpdate](t, authed.Get(t, claudePath+"/updates/"+update.ID), http.StatusOK)
	if running != update {
		t.Fatalf("running update = %+v, want %+v", running, update)
	}
	authed.Post(t, claudePath+"/updates", nil).ExpectProblem(t, http.StatusConflict, "harness_update_in_progress")
	authed.Post(t, claudePath+"/rollback", nil).ExpectProblem(t, http.StatusConflict, "harness_update_in_progress")
	// Settings can change meanwhile, and the update must not undo that.
	authed.Patch(t, claudePath, harnesshttp.UpdateHarnessSettingsInput{AutoUpdate: false}).ExpectStatus(t, http.StatusOK)

	app.Clock.Advance(time.Minute)
	close(proceed)
	finishHarnessUpdate(t, app, authed, update, "completed")
	checkedAt := app.Clock.Now()
	expectHarness(t, readHarness(t, authed, httpkit.Claude), harnesshttp.HarnessStatus{
		Id: httpkit.Claude, Name: "Claude Code", Version: "1.2.0", CanRevert: true,
		Previous: new("1.0.0"), Latest: new("1.2.0"), CheckedAt: &checkedAt,
	})
	expectHarnessRow(t, app, protocol.HarnessClaude, harnessRow{
		CurrentVersion: "1.2.0", LatestVersion: "1.2.0", CheckedAt: database.FormatTimestamp(checkedAt),
	})
	expectInstalled(t, app, protocol.HarnessClaude, "1.2.0")
	expectInstalled(t, app, ".staging")
	source, err := os.ReadFile(filepath.Join(app.DataDir.HarnessesPath(), "claude", "1.2.0", "bin", "source"))
	if err != nil || string(source) != claudePackage+"@1.2.0" {
		t.Fatalf("installed files come from %q: %v", source, err)
	}

	// The version was checked before sessions got it.
	if checks := installs.Checks(); len(checks) != 1 || checks[0].Harness != protocol.HarnessClaude || checks[0].HarnessVersion != "1.2.0" {
		t.Fatalf("checks = %+v, want one of claude 1.2.0", checks)
	}
	// Other harnesses stay as they were.
	expectHarness(t, readHarness(t, authed, httpkit.Codex), bundledHarness(httpkit.Codex, "Codex", "0.11.0"))
}

func TestHarnessUpdateVerifiesWhatItDownloads(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	_, _, authed := app.BootstrapAndLogin(t)
	installs := app.RunHarnessUpdates(t)
	now := app.Clock.Now()

	// GitHub archives are pinned by checksum. npm dependencies may be no newer
	// than a day, unless the version itself is, which only a manual update takes.
	app.HarnessSource.SetReleases(t, protocol.HarnessOpenCode, harnessmod.Release{
		Version: "2.5.0", Published: now.Add(-48 * time.Hour), URL: "https://example.com/opencode.tar.gz", SHA256: "abc123",
	})
	publishClaude(t, app, "1.1.0")
	app.HarnessSource.SetReleases(t, protocol.HarnessCodex, harnessmod.Release{Version: "0.12.0", Published: now.Add(-time.Hour)})
	for _, kind := range []httpkit.SessionHarness{httpkit.Opencode, httpkit.Claude, httpkit.Codex} {
		updateHarness(t, app, authed, kind)
	}
	want := []harness.HarnessDownload{
		{Path: "/var/lib/mobius-harnesses/opencode/2.5.0", Source: "https://example.com/opencode.tar.gz", Pin: "abc123"},
		{Path: "/var/lib/mobius-harnesses/claude/1.1.0", Source: claudePackage + "@1.1.0", Pin: now.Add(-24 * time.Hour).Format(time.RFC3339)},
		{Path: "/var/lib/mobius-harnesses/codex/0.12.0", Source: "@agentclientprotocol/codex-acp@0.12.0"},
	}
	if got := installs.Downloads(); !slices.Equal(got, want) {
		t.Fatalf("downloads = %+v, want %+v", got, want)
	}
}

func TestHarnessUpdateWithoutNewerVersionChangesNothing(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	_, _, authed := app.BootstrapAndLogin(t)
	installs := app.RunHarnessUpdates(t)
	checkedAt := app.Clock.Now()
	want := bundledClaude()
	want.CheckedAt = &checkedAt
	for _, latest := range []string{"1.0.0", "0.9.0"} {
		publishClaude(t, app, latest)
		updateHarness(t, app, authed, httpkit.Claude)
		want.Latest = &latest
		expectHarness(t, readHarness(t, authed, httpkit.Claude), want)
	}
	if downloads := installs.Downloads(); len(downloads) != 0 {
		t.Fatalf("downloads = %+v, want none", downloads)
	}
}

func TestHarnessFailedUpdatesKeepTheVersion(t *testing.T) {
	t.Parallel()

	for _, tc := range []struct {
		name    string
		breakIt func(t *testing.T, app *harness.App, installs *harness.HarnessInstalls)
		// problem is the error the status shows.
		problem string
		// unlisted is set when the failure came before the versions were known,
		// and rejected when the version itself is at fault.
		unlisted, rejected bool
	}{
		{
			name: "registry is unreachable",
			breakIt: func(_ *testing.T, app *harness.App, _ *harness.HarnessInstalls) {
				app.HarnessSource.SetError(errors.New("registry offline"))
			},
			problem: "List versions: registry offline", unlisted: true,
		},
		{
			name:    "nothing is published",
			breakIt: func(t *testing.T, app *harness.App, _ *harness.HarnessInstalls) { publishClaude(t, app) },
			problem: "List versions: no release for this server's architecture", unlisted: true,
		},
		{
			name: "container does not start",
			breakIt: func(_ *testing.T, _ *harness.App, installs *harness.HarnessInstalls) {
				installs.SetStartError(errors.New("docker is down"))
			},
			problem: "Version 1.1.0: docker is down",
		},
		{
			name: "download fails",
			breakIt: func(_ *testing.T, _ *harness.App, installs *harness.HarnessInstalls) {
				installs.SetDownload(func(context.Context, harness.HarnessDownload) error { return errors.New("could not resolve host\n") })
			},
			problem: "Version 1.1.0: the download failed: could not resolve host",
		},
		{
			name: "version does not work",
			breakIt: func(_ *testing.T, _ *harness.App, installs *harness.HarnessInstalls) {
				installs.SetCheck(func(_ context.Context, _ protocol.StartRequest, out *json.Encoder) (int, error) {
					return 1, out.Encode(protocol.Event{Type: protocol.EventError, Error: "unknown mode"})
				})
			},
			problem: "Version 1.1.0: the check failed: unknown mode", rejected: true,
		},
		{
			name: "check reports nothing",
			breakIt: func(_ *testing.T, _ *harness.App, installs *harness.HarnessInstalls) {
				installs.SetCheck(func(context.Context, protocol.StartRequest, *json.Encoder) (int, error) { return 137, nil })
			},
			problem: "Version 1.1.0: the check did not report a result",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			app := harness.New(t)
			_, _, authed := app.BootstrapAndLogin(t)
			installs := app.RunHarnessUpdates(t)
			publishClaude(t, app, "1.1.0")
			tc.breakIt(t, app, installs)
			finishHarnessUpdate(t, app, authed, startHarnessUpdate(t, app, authed, httpkit.Claude), "failed")

			checkedAt := app.Clock.Now()
			want := bundledClaude()
			want.Error, want.CheckedAt = &tc.problem, &checkedAt
			if !tc.unlisted {
				want.Latest, want.Newer = new("1.1.0"), true
			}
			rejected := map[string]string{}
			if tc.rejected {
				want.Rejected = &tc.problem
				rejected["1.1.0"] = tc.problem
			}
			expectHarness(t, readHarness(t, authed, httpkit.Claude), want)
			expectRejected(t, app, rejected)
			expectInstalled(t, app, protocol.HarnessClaude)
			expectInstalled(t, app, ".staging")

			// Trying again works once the cause is gone, even for a rejected version.
			app.HarnessSource.SetError(nil)
			publishClaude(t, app, "1.1.0")
			installs.SetStartError(nil)
			installs.SetDownload(nil)
			installs.SetCheck(nil)
			updateHarness(t, app, authed, httpkit.Claude)
			expectHarness(t, readHarness(t, authed, httpkit.Claude), harnesshttp.HarnessStatus{
				Id: httpkit.Claude, Name: "Claude Code", Version: "1.1.0", AutoUpdate: true, CanRevert: true,
				Previous: new("1.0.0"), Latest: new("1.1.0"), CheckedAt: &checkedAt,
			})
			expectRejected(t, app, map[string]string{})
			expectInstalled(t, app, protocol.HarnessClaude, "1.1.0")
		})
	}
}

// An image built before it recorded its harness versions cannot be updated.
func TestHarnessUpdateNeedsACurrentSandboxImage(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	_, _, authed := app.BootstrapAndLogin(t)
	app.HarnessSandbox.SetBundled(nil)
	installs := app.RunHarnessUpdates(t)
	publishClaude(t, app, "1.1.0")
	finishHarnessUpdate(t, app, authed, startHarnessUpdate(t, app, authed, httpkit.Claude), "failed")

	checkedAt := app.Clock.Now()
	want := bundledHarness(httpkit.Claude, "Claude Code", "")
	want.Error, want.CheckedAt = new("The sandbox image is too old to update harnesses. Rebuild or pull it"), &checkedAt
	expectHarness(t, readHarness(t, authed, httpkit.Claude), want)
	if downloads := installs.Downloads(); len(downloads) != 0 {
		t.Fatalf("downloads = %+v, want none", downloads)
	}
}

func TestHarnessRollbackReturnsToThePreviousVersion(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	_, _, authed := app.BootstrapAndLogin(t)
	installs := app.RunHarnessUpdates(t)
	authed.Post(t, claudePath+"/rollback", nil).ExpectProblem(t, http.StatusConflict, "harness_no_previous_version")

	for _, version := range []string{"1.1.0", "1.2.0", "1.3.0"} {
		publishClaude(t, app, version)
		updateHarness(t, app, authed, httpkit.Claude)
	}
	// Once the cleanup ran, it cannot remove a version the owner leaves below.
	waitInstalled(t, app, "1.2.0", "1.3.0")
	rollback := func() harnesshttp.HarnessStatus {
		t.Helper()
		return harness.Decode[harnesshttp.HarnessStatus](t, authed.Post(t, claudePath+"/rollback", nil), http.StatusOK)
	}

	// The version the owner left is rejected, and the bundled one is the last resort.
	checkedAt := app.Clock.Now()
	want := harnesshttp.HarnessStatus{
		Id: httpkit.Claude, Name: "Claude Code", Version: "1.2.0", AutoUpdate: true, CanRevert: true, Previous: new("1.0.0"),
		Latest: new("1.3.0"), Newer: true, Rejected: new(switchedBack), CheckedAt: &checkedAt,
	}
	expectHarness(t, rollback(), want)
	expectHarness(t, readHarness(t, authed, httpkit.Claude), want)
	stored := harnessRow{AutoUpdate: true, CurrentVersion: "1.2.0", LatestVersion: "1.3.0", CheckedAt: database.FormatTimestamp(checkedAt)}
	expectHarnessRow(t, app, protocol.HarnessClaude, stored)
	expectRejected(t, app, map[string]string{"1.3.0": switchedBack})

	want.Version, want.Bundled, want.CanRevert, want.Previous = "1.0.0", true, false, nil
	expectHarness(t, rollback(), want)
	stored.CurrentVersion = ""
	expectHarnessRow(t, app, protocol.HarnessClaude, stored)
	expectRejected(t, app, map[string]string{"1.2.0": switchedBack, "1.3.0": switchedBack})
	authed.Post(t, claudePath+"/rollback", nil).ExpectProblem(t, http.StatusConflict, "harness_no_previous_version")

	// A manual update takes the rejected version again. Its files are still
	// there, so it is only checked.
	updateHarness(t, app, authed, httpkit.Claude)
	expectHarness(t, readHarness(t, authed, httpkit.Claude), harnesshttp.HarnessStatus{
		Id: httpkit.Claude, Name: "Claude Code", Version: "1.3.0", AutoUpdate: true, CanRevert: true,
		Previous: new("1.0.0"), Latest: new("1.3.0"), CheckedAt: &checkedAt,
	})
	expectRejected(t, app, map[string]string{"1.2.0": switchedBack})
	if downloads, checks := installs.Downloads(), installs.Checks(); len(downloads) != 3 || len(checks) != 4 {
		t.Fatalf("%d downloads and %d checks, want 3 and 4", len(downloads), len(checks))
	}
}

func TestHarnessStorageFailuresChangeNothing(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	_, _, authed := app.BootstrapAndLogin(t)
	app.RunHarnessUpdates(t)
	publishClaude(t, app, "1.1.0")
	updateHarness(t, app, authed, httpkit.Claude)
	want := readHarness(t, authed, httpkit.Claude)
	stored := harnessRow{AutoUpdate: true, CurrentVersion: "1.1.0", LatestVersion: "1.1.0", CheckedAt: database.FormatTimestamp(app.Clock.Now())}

	// A rollback writes the version and its rejection together or not at all.
	app.FailInserts(t, "harness_rejected_versions")
	authed.Post(t, claudePath+"/rollback", nil).ExpectProblem(t, http.StatusInternalServerError, "internal_error")
	expectHarnessRow(t, app, protocol.HarnessClaude, stored)

	app.FailInserts(t, "harness_versions")
	authed.Patch(t, claudePath, harnesshttp.UpdateHarnessSettingsInput{AutoUpdate: false}).
		ExpectProblem(t, http.StatusInternalServerError, "internal_error")
	publishClaude(t, app, "1.2.0")
	finishHarnessUpdate(t, app, authed, startHarnessUpdate(t, app, authed, httpkit.Claude), "failed")
	expectHarness(t, readHarness(t, authed, httpkit.Claude), want)
	expectHarnessRow(t, app, protocol.HarnessClaude, stored)
	// The version that could not be recorded is removed again.
	waitInstalled(t, app, "1.1.0")
}

func TestHarnessConcurrentUpdateRequestsStartOne(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	_, _, authed := app.BootstrapAndLogin(t)
	// Without the worker, the accepted update stays queued.
	post := func() *harness.Response { return authed.Post(t, claudePath+"/updates", nil) }
	accepted := 0
	for _, resp := range harness.Concurrently(t, post, post, post, post, post) {
		if resp.StatusCode == http.StatusAccepted {
			accepted++
			continue
		}
		resp.ExpectProblem(t, http.StatusConflict, "harness_update_in_progress")
	}
	if accepted != 1 {
		t.Fatalf("%d requests started an update, want 1", accepted)
	}
}

func TestHarnessUpdatesOfDifferentHarnessesQueue(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	_, _, authed := app.BootstrapAndLogin(t)
	installs := app.RunHarnessUpdates(t)
	publishClaude(t, app, "1.1.0")
	app.HarnessSource.SetReleases(t, protocol.HarnessCodex,
		harnessmod.Release{Version: "0.12.0", Published: app.Clock.Now().Add(-48 * time.Hour)})

	downloading, proceed := holdDownloads(installs)
	claude := startHarnessUpdate(t, app, authed, httpkit.Claude)
	harness.Receive(t, "the first download", downloading)
	codex := startHarnessUpdate(t, app, authed, httpkit.Codex)
	if !readHarness(t, authed, httpkit.Codex).Updating || len(installs.Downloads()) != 1 {
		t.Fatal("the second update is not waiting for the first")
	}
	close(proceed)
	finishHarnessUpdate(t, app, authed, claude, "completed")
	finishHarnessUpdate(t, app, authed, codex, "completed")
	if got := readHarness(t, authed, httpkit.Codex); got.Version != "0.12.0" || got.Updating {
		t.Fatalf("codex = %+v, want 0.12.0", got)
	}
}

func TestHarnessUpdateHistoryKeepsTheLast32(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	_, _, authed := app.BootstrapAndLogin(t)
	app.RunHarnessUpdates(t)
	publishClaude(t, app, "1.0.0")
	// The write limit allows fewer requests than this needs, so the updates start
	// through the service.
	var ids []string
	for range 33 {
		info, err := app.Harnesses.StartUpdate(protocol.HarnessClaude)
		if err != nil {
			t.Fatalf("start update %d: %v", len(ids)+1, err)
		}
		ids = append(ids, info.ID)
		harness.Eventually(t, "the update to finish", func() bool {
			return !app.Harnesses.Statuses()[protocol.HarnessClaude].Updating
		})
	}
	authed.Get(t, claudePath+"/updates/"+ids[0]).ExpectProblem(t, http.StatusNotFound, "not_found")
	for _, id := range []string{ids[1], ids[32]} {
		got := harness.Decode[harnesshttp.HarnessUpdate](t, authed.Get(t, claudePath+"/updates/"+id), http.StatusOK)
		if got.ID != id || got.Status != "completed" {
			t.Fatalf("update = %+v, want %s completed", got, id)
		}
	}
}

// newClaudeSessions returns a function that creates Claude Code sessions.
func newClaudeSessions(t *testing.T, app *harness.App, owner identityhttp.Account, client *harness.Client) func() sessionhttp.Session {
	t.Helper()
	app.SeedLLMProfile(t, owner.Id)
	project := app.CreateProject(t, client, "harness")
	return func() sessionhttp.Session {
		t.Helper()
		return app.CreateSession(t, client, sessionhttp.CreateSessionInput{ProjectId: project.Id, Harness: new(httpkit.Claude)})
	}
}

// failVersions plays a session host that cannot start the given versions.
func failVersions(versions ...string) harness.RunnerScript {
	return func(ctx context.Context, req protocol.StartRequest, out *json.Encoder) (int, error) {
		if slices.Contains(versions, req.HarnessVersion) {
			return 1, out.Encode(protocol.Event{Type: protocol.EventError, Error: "unknown mode"})
		}
		if err := out.Encode(protocol.Event{Type: protocol.EventReady, Harness: "Claude Code"}); err != nil {
			return 1, err
		}
		<-ctx.Done()
		return 0, ctx.Err()
	}
}

// startedVersions returns the harness versions sessions tried to start, in order.
func startedVersions(app *harness.App) []string {
	var versions []string
	for _, req := range app.Runner.Requests() {
		versions = append(versions, req.HarnessVersion)
	}
	return versions
}

func TestHarnessFallsBackWhenAnUpdateCannotStartSessions(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	app.RunHarnessUpdates(t)
	createSession := newClaudeSessions(t, app, owner, authed)
	publishClaude(t, app, "1.1.0")
	updateHarness(t, app, authed, httpkit.Claude)

	// The session starts on the bundled version, which Mobius then keeps.
	app.Runner.SetScript(failVersions("1.1.0"))
	if s := createSession(); s.Lifecycle != sessionhttp.SessionLifecycleLive || s.LastError != "" {
		t.Fatalf("session = %+v, want it live", s)
	}
	if got := startedVersions(app); !slices.Equal(got, []string{"1.1.0", ""}) {
		t.Fatalf("started versions = %q, want 1.1.0 and then the bundled one", got)
	}
	reason := "Version 1.1.0 could not start a session, so Mobius switched back. The harness could not start: unknown mode"
	checkedAt := app.Clock.Now()
	want := bundledClaude()
	want.Latest, want.Newer, want.CheckedAt = new("1.1.0"), true, &checkedAt
	want.Error, want.Rejected = &reason, &reason
	expectHarness(t, readHarness(t, authed, httpkit.Claude), want)
	expectHarnessRow(t, app, protocol.HarnessClaude, harnessRow{
		AutoUpdate: true, LatestVersion: "1.1.0", LastError: reason, CheckedAt: database.FormatTimestamp(checkedAt),
	})
	expectRejected(t, app, map[string]string{"1.1.0": reason})
	authed.Post(t, claudePath+"/rollback", nil).ExpectProblem(t, http.StatusConflict, "harness_no_previous_version")

	// Later sessions do not try the failed version again.
	createSession()
	if got := startedVersions(app); !slices.Equal(got, []string{"1.1.0", "", ""}) {
		t.Fatalf("started versions = %q, want the bundled one last", got)
	}
}

// When the previous version fails too, the update is not what broke the session.
func TestHarnessKeepsAVersionWhenThePreviousOneFailsToo(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	app.RunHarnessUpdates(t)
	createSession := newClaudeSessions(t, app, owner, authed)
	publishClaude(t, app, "1.1.0")
	updateHarness(t, app, authed, httpkit.Claude)
	want := readHarness(t, authed, httpkit.Claude)

	app.Runner.SetScript(failVersions("1.1.0", ""))
	s := createSession()
	if s.Lifecycle != sessionhttp.SessionLifecycleFailed || s.LastError != "The harness could not start: unknown mode" {
		t.Fatalf("session = %+v, want a failed start", s)
	}
	if got := startedVersions(app); !slices.Equal(got, []string{"1.1.0", ""}) {
		t.Fatalf("started versions = %q, want both", got)
	}
	expectHarness(t, readHarness(t, authed, httpkit.Claude), want)
	expectRejected(t, app, map[string]string{})
}

func TestHarnessKeepsVersionsThatSessionsRun(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	app.RunHarnessUpdates(t)
	createSession := newClaudeSessions(t, app, owner, authed)
	update := func(version string) {
		t.Helper()
		publishClaude(t, app, version)
		updateHarness(t, app, authed, httpkit.Claude)
	}

	update("1.1.0")
	s := createSession()
	if got := app.Runner.WaitForRequest(t, s.Id); got.HarnessVersion != "1.1.0" || !got.KeepConversation {
		t.Fatalf("session started version %q, want 1.1.0 keeping its conversation", got.HarnessVersion)
	}
	for _, version := range []string{"1.2.0", "1.3.0", "1.4.0"} {
		update(version)
	}
	// 1.2.0 is gone, so the cleanup ran and spared the version in use.
	waitInstalled(t, app, "1.1.0", "1.3.0", "1.4.0")

	authed.Delete(t, "/api/v1/sessions/"+s.Id).ExpectStatus(t, http.StatusNoContent)
	update("1.5.0")
	waitInstalled(t, app, "1.4.0", "1.5.0")
}

// The directory of installed versions can be deleted. Sessions then run the
// version in the image.
func TestHarnessSessionsSurviveDeletedInstalls(t *testing.T) {
	t.Parallel()

	app := harness.New(t)
	owner, _, authed := app.BootstrapAndLogin(t)
	app.RunHarnessUpdates(t)
	createSession := newClaudeSessions(t, app, owner, authed)
	for _, version := range []string{"1.1.0", "1.2.0"} {
		publishClaude(t, app, version)
		updateHarness(t, app, authed, httpkit.Claude)
	}
	if err := os.RemoveAll(filepath.Join(app.DataDir.HarnessesPath(), protocol.HarnessClaude)); err != nil {
		t.Fatal(err)
	}
	if s := createSession(); s.Lifecycle != sessionhttp.SessionLifecycleLive {
		t.Fatalf("session = %+v, want it live", s)
	}
	if got := startedVersions(app); !slices.Equal(got, []string{""}) {
		t.Fatalf("started versions = %q, want only the bundled one", got)
	}
}
