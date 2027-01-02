package harness

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/platform/database"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
	"github.com/soumajitgh/mobius/apps/server/migrations"
	"gorm.io/gorm"
)

const kind = protocol.HarnessCodex

// fakeSandbox bundles version 1.0.0 of every harness and installs others as
// empty directories.
type fakeSandbox struct {
	bundled  string
	broken   []string
	offline  bool
	scripts  [][]string
	requests []protocol.StartRequest
}

func (f *fakeSandbox) BaseHarnesses(context.Context) (string, map[string]string, error) {
	if f.bundled == "" {
		return "amd64", nil, nil
	}
	return "amd64", map[string]string{protocol.HarnessOpenCode: f.bundled, protocol.HarnessCodex: f.bundled, protocol.HarnessClaude: f.bundled, protocol.HarnessAntigravity: f.bundled}, nil
}

func (f *fakeSandbox) RunHarness(_ context.Context, dir string, use func(Exec, string) error) error {
	return use(func(_ context.Context, argv []string, stdin io.Reader, stdout io.Writer) (int, error) {
		if argv[0] == "sh" {
			f.scripts = append(f.scripts, argv[4:])
			if f.offline {
				_, _ = io.WriteString(stdout, "could not resolve host")
				return 6, nil
			}
			return 0, os.MkdirAll(filepath.Join(dir, "package", "bin"), 0o755)
		}
		var req protocol.StartRequest
		if err := json.NewDecoder(stdin).Decode(&req); err != nil {
			return 1, err
		}
		f.requests = append(f.requests, req)
		event := protocol.Event{Type: protocol.EventReady}
		if slices.Contains(f.broken, req.HarnessVersion) {
			event = protocol.Event{Type: protocol.EventError, Error: "unknown mode"}
		}
		return 0, json.NewEncoder(stdout).Encode(event)
	}, "/workspace")
}

type fakeSource []Release

func (f fakeSource) Releases(context.Context, Origin, string) ([]Release, error) {
	return slices.Clone(f), nil
}

var clock = time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

func release(version string, age time.Duration) Release {
	return Release{Version: version, Published: clock.Add(-age)}
}

func openDB(t *testing.T) *gorm.DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "db", "mobius.db")
	if err := database.PrepareSQLite(path); err != nil {
		t.Fatal(err)
	}
	db, err := database.OpenSQLite(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Pool.Close() })
	provider, err := migrations.Provider(db.Pool, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.Up(t.Context()); err != nil {
		t.Fatal(err)
	}
	return db.DB
}

func start(t *testing.T, db *gorm.DB, root string, sandbox Sandbox, source Source) *Service {
	t.Helper()
	s, err := New(t.Context(), Options{
		DB: db, Root: root, Sandbox: sandbox, Source: source, Now: func() time.Time { return clock },
		CheckRequest: func(kind string) (protocol.StartRequest, error) {
			return protocol.StartRequest{Harness: kind}, nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func current(s *Service) string {
	version, release := s.Acquire(kind)
	release()
	return version
}

func TestUpdateChoosesVersion(t *testing.T) {
	const day = 24 * time.Hour
	for _, tc := range []struct {
		name    string
		bundled string
		source  fakeSource
		broken  []string
		blocked []string
		manual  bool
		// want is the version sessions run, "" for the bundled one.
		want, latest, wantErr string
	}{
		{name: "newest after a day", source: fakeSource{release("2.0.0", 25*time.Hour), release("1.5.0", 9*day)}, want: "2.0.0", latest: "2.0.0"},
		{name: "waits a day", source: fakeSource{release("2.0.0", 23*time.Hour), release("1.5.0", 9*day)}, want: "1.5.0", latest: "2.0.0"},
		{name: "manual does not wait", source: fakeSource{release("2.0.0", time.Hour)}, manual: true, want: "2.0.0", latest: "2.0.0"},
		{name: "already newest", bundled: "2.0.0", source: fakeSource{release("2.0.0", 9*day)}, latest: "2.0.0"},
		{name: "never goes back", bundled: "3.0.0", source: fakeSource{release("2.0.0", 9*day)}, manual: true, latest: "2.0.0"},
		{name: "blocked everywhere", source: fakeSource{release("2.0.0", 9*day), release("1.5.0", 9*day)}, blocked: []string{"2.0.0"}, manual: true, want: "1.5.0", latest: "1.5.0"},
		{name: "failed check", source: fakeSource{release("2.0.0", 9*day)}, broken: []string{"2.0.0"}, latest: "2.0.0", wantErr: "Version 2.0.0: the check failed: unknown mode"},
		{name: "no release", source: fakeSource{}, wantErr: "List versions: no release for this server's architecture"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sandbox := &fakeSandbox{bundled: "1.0.0", broken: tc.broken}
			if tc.bundled != "" {
				sandbox.bundled = tc.bundled
			}
			root := filepath.Join(t.TempDir(), "harnesses")
			s := start(t, openDB(t), root, sandbox, tc.source)
			entry := s.catalog[kind]
			entry.Blocked = tc.blocked
			s.catalog[kind] = entry
			s.update(t.Context(), kind, tc.manual)
			s.prune()

			status := s.Statuses()[kind]
			if got := current(s); got != tc.want || status.Latest != tc.latest || status.Error != tc.wantErr || !status.CheckedAt.Equal(clock) {
				t.Errorf("runs %q with status %+v; want %q, latest %q, error %q", got, status, tc.want, tc.latest, tc.wantErr)
			}
			entries, _ := os.ReadDir(filepath.Join(root, kind))
			if installed := tc.want != ""; (len(entries) == 1) != installed {
				t.Errorf("installed directories = %v", entries)
			}
			if tc.want != "" && sandbox.requests[0].HarnessVersion != tc.want {
				t.Errorf("checked %q", sandbox.requests[0].HarnessVersion)
			}
		})
	}
}

func TestInstallArguments(t *testing.T) {
	sandbox := &fakeSandbox{bundled: "1.0.0"}
	source := fakeSource{{Version: "2.0.0", Published: clock.Add(-48 * time.Hour), URL: "https://example.com/tool.tar.gz", SHA256: "abc"}}
	s := start(t, openDB(t), t.TempDir(), sandbox, source)
	s.update(t.Context(), protocol.HarnessOpenCode, false)
	s.source = fakeSource{release("2.0.0", 48*time.Hour)}
	s.update(t.Context(), protocol.HarnessCodex, false)
	s.source = fakeSource{release("2.0.0", time.Hour)}
	s.update(t.Context(), protocol.HarnessClaude, true)
	want := [][]string{
		{"/workspace/package", "/var/lib/mobius-harnesses/opencode/2.0.0", "https://example.com/tool.tar.gz", "abc"},
		{"/workspace/package", "/var/lib/mobius-harnesses/codex/2.0.0", "@agentclientprotocol/codex-acp@2.0.0", "2026-12-28T12:00:00Z"},
		{"/workspace/package", "/var/lib/mobius-harnesses/claude/2.0.0", "@agentclientprotocol/claude-agent-acp@2.0.0", ""},
	}
	if !slices.EqualFunc(sandbox.scripts, want, slices.Equal) {
		t.Errorf("install arguments = %q; want %q", sandbox.scripts, want)
	}
}

func TestRejectedVersions(t *testing.T) {
	db, root := openDB(t), t.TempDir()
	sandbox := &fakeSandbox{bundled: "1.0.0"}
	s := start(t, db, root, sandbox, fakeSource{release("2.0.0", 48*time.Hour)})
	s.update(t.Context(), kind, false)
	if status := s.Statuses()[kind]; status.Version != "2.0.0" || status.Bundled || !status.CanRevert || status.Previous != "1.0.0" {
		t.Fatalf("status after the update = %+v", status)
	}

	// A session that fails on it, but not on the previous one, switches back.
	version, releaseFallback, ok := s.Fallback(kind, "2.0.0")
	if !ok || version != "" {
		t.Fatalf("fallback = %q, %v", version, ok)
	}
	releaseFallback()
	if err := s.Reject(t.Context(), kind, "2.0.0", "It crashed."); err != nil {
		t.Fatal(err)
	}
	// Sessions that failed at the same time fall back to what runs now, and
	// do not switch back twice.
	if version, _, ok := s.Fallback(kind, "2.0.0"); !ok || version != "" {
		t.Errorf("second fallback = %q, %v", version, ok)
	}
	if err := s.Reject(t.Context(), kind, "2.0.0", "It crashed."); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := s.Fallback(kind, ""); ok {
		t.Error("the bundled version has a fallback")
	}

	// The rejection survives a restart. Only a manual update tries it again.
	s = start(t, db, root, sandbox, s.source)
	if _, err := s.readBundled(t.Context()); err != nil {
		t.Fatal(err)
	}
	status := s.Statuses()[kind]
	if status.Version != "1.0.0" || status.CanRevert || !strings.Contains(status.Error, "It crashed.") || status.Rejected == "" || !status.Newer {
		t.Errorf("status after switching back = %+v", status)
	}
	s.update(t.Context(), kind, false)
	if got := current(s); got != "" {
		t.Errorf("an automatic update installed the rejected version %q", got)
	}
	s.update(t.Context(), kind, true)
	if status := s.Statuses()[kind]; status.Version != "2.0.0" || status.Rejected != "" || status.Error != "" {
		t.Errorf("status after a manual update = %+v", status)
	}

	// The owner can switch back too, and a newer version still installs.
	if err := s.UsePrevious(t.Context(), kind); err != nil {
		t.Fatal(err)
	}
	if err := s.UsePrevious(t.Context(), kind); !errors.Is(err, ErrNoPrevious) {
		t.Errorf("switched back twice: %v", err)
	}
	s.source = fakeSource{release("2.0.1", 48*time.Hour), release("2.0.0", 72*time.Hour)}
	s.update(t.Context(), kind, false)
	if got := current(s); got != "2.0.1" {
		t.Errorf("runs %q after a newer release", got)
	}
}

func TestOfflineInstallIsRetried(t *testing.T) {
	sandbox := &fakeSandbox{bundled: "1.0.0", offline: true}
	s := start(t, openDB(t), t.TempDir(), sandbox, fakeSource{release("2.0.0", 48*time.Hour)})
	s.update(t.Context(), kind, false)
	if status := s.Statuses()[kind]; status.Error != "Version 2.0.0: the download failed: could not resolve host" || status.Rejected != "" {
		t.Errorf("status = %+v", status)
	}
	sandbox.offline = false
	s.update(t.Context(), kind, false)
	if got := current(s); got != "2.0.0" {
		t.Errorf("runs %q once the network is back", got)
	}
}

func TestRunningVersionsAreKept(t *testing.T) {
	db, root := openDB(t), t.TempDir()
	sandbox := &fakeSandbox{bundled: "1.0.0"}
	s := start(t, db, root, sandbox, nil)
	installed := func() []string {
		entries, _ := os.ReadDir(filepath.Join(root, kind))
		var out []string
		for _, e := range entries {
			out = append(out, e.Name())
		}
		return out
	}
	var release1 func()
	for i, version := range []string{"2.0.0", "2.1.0", "2.2.0"} {
		s.source = fakeSource{release(version, 48*time.Hour)}
		s.update(t.Context(), kind, false)
		if i == 0 {
			_, release1 = s.Acquire(kind)
		}
		s.prune()
	}
	if got, want := installed(), []string{"2.0.0", "2.1.0", "2.2.0"}; !slices.Equal(got, want) {
		t.Errorf("installed %q while a session runs the first; want %q", got, want)
	}
	release1()
	release1() // Releasing twice does not end another session's use.
	s.prune()
	if got, want := installed(), []string{"2.1.0", "2.2.0"}; !slices.Equal(got, want) {
		t.Errorf("installed %q; want %q", got, want)
	}

	// A version still in use is checked again, not replaced.
	if err := s.UsePrevious(t.Context(), kind); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(root, kind, "2.2.0", "in-use")
	if err := os.WriteFile(marker, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	s.update(t.Context(), kind, true)
	if _, err := os.Stat(marker); err != nil || current(s) != "2.2.0" {
		t.Errorf("reinstalled %q: %v", current(s), err)
	}

	// A lost directory falls back at once, and for good after a restart.
	if err := os.RemoveAll(filepath.Join(root, kind, "2.2.0")); err != nil {
		t.Fatal(err)
	}
	if got := current(s); got != "2.1.0" {
		t.Errorf("runs %q without the current version", got)
	}
	s = start(t, db, root, sandbox, nil)
	if got := current(s); got != "2.1.0" {
		t.Errorf("runs %q after a restart", got)
	}
	if err := os.RemoveAll(filepath.Join(root, kind)); err != nil {
		t.Fatal(err)
	}
	if got := current(start(t, db, root, sandbox, nil)); got != "" {
		t.Errorf("runs %q without any installed version", got)
	}
}

func TestBlockedInstalledVersion(t *testing.T) {
	s := start(t, openDB(t), t.TempDir(), &fakeSandbox{bundled: "1.0.0"}, nil)
	for _, version := range []string{"2.0.0", "2.1.0"} {
		s.source = fakeSource{release(version, 48*time.Hour)}
		s.update(t.Context(), kind, false)
	}
	entry := s.catalog[kind]
	entry.Blocked = []string{"2.1.0"}
	s.catalog[kind] = entry
	st := s.repair(s.states[kind])
	if st.CurrentVersion != "2.0.0" || st.PreviousVersion != "" || st.CheckedAt != "" {
		t.Errorf("state = %+v", st)
	}
	entry.Blocked = []string{"2.0.0", "2.1.0"}
	s.catalog[kind] = entry
	if st := s.repair(s.states[kind]); st.CurrentVersion != "" {
		t.Errorf("state = %+v", st)
	}
}

func TestBundledVersionCatchesUp(t *testing.T) {
	sandbox := &fakeSandbox{bundled: "1.0.0"}
	s := start(t, openDB(t), t.TempDir(), sandbox, fakeSource{release("2.0.0", 48*time.Hour)})
	s.update(t.Context(), kind, false)
	sandbox.bundled, s.source = "2.1.0", fakeSource{release("2.1.0", 48*time.Hour)}
	installs := len(sandbox.scripts)
	s.update(t.Context(), kind, false)
	status := s.Statuses()[kind]
	if status.Version != "2.1.0" || !status.Bundled || status.Previous != "2.0.0" || !status.CanRevert || len(sandbox.scripts) != installs {
		t.Errorf("status = %+v after %d installs", status, len(sandbox.scripts))
	}
	// Going back from a bundled version works like any other.
	if err := s.Reject(t.Context(), kind, "", "It crashed."); err != nil {
		t.Fatal(err)
	}
	s.update(t.Context(), kind, false)
	if got := current(s); got != "2.0.0" {
		t.Errorf("runs %q after rejecting the bundled version", got)
	}
}

func TestOldImage(t *testing.T) {
	s := start(t, openDB(t), t.TempDir(), &fakeSandbox{}, fakeSource{release("2.0.0", 48*time.Hour)})
	s.update(t.Context(), kind, true)
	if status := s.Statuses()[kind]; !strings.Contains(status.Error, "too old") || status.Version != "" || current(s) != "" {
		t.Errorf("status = %+v", status)
	}
}

func TestSchedule(t *testing.T) {
	s := start(t, openDB(t), t.TempDir(), &fakeSandbox{bundled: "1.0.0"}, fakeSource{release("1.0.0", 48*time.Hour)})
	now := clock
	s.now = func() time.Time { return now }
	due := func(after time.Duration) bool {
		now = now.Add(after)
		claimed := s.claimDue(kind)
		s.mu.Lock()
		delete(s.busy, kind)
		s.mu.Unlock()
		return claimed
	}
	if !due(0) {
		t.Error("a harness that was never checked is not due")
	}
	s.update(t.Context(), kind, false)
	if due(23 * time.Hour) {
		t.Error("checked again within a day")
	}
	if !due(time.Hour) {
		t.Error("not checked after a day")
	}
	s.source = fakeSource{}
	s.update(t.Context(), kind, false)
	if due(5*time.Hour) || !due(time.Hour) {
		t.Error("a failed check is not retried after six hours")
	}
	if err := s.SetAutoUpdate(t.Context(), kind, false); err != nil {
		t.Fatal(err)
	}
	if due(48 * time.Hour) {
		t.Error("checked with automatic updates off")
	}
}

func TestRunUpdatesOnRequest(t *testing.T) {
	s := start(t, openDB(t), t.TempDir(), &fakeSandbox{bundled: "1.0.0"}, fakeSource{release("2.0.0", time.Hour)})
	if err := s.Update("unknown"); !errors.Is(err, ErrUnknown) {
		t.Errorf("updated an unknown harness: %v", err)
	}
	update, err := s.StartUpdate(kind)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Update(kind); !errors.Is(err, ErrBusy) {
		t.Errorf("updated twice at once: %v", err)
	}
	if err := s.UsePrevious(t.Context(), kind); !errors.Is(err, ErrBusy) {
		t.Errorf("switched back during an update: %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); s.Run(ctx) }()
	for deadline := time.Now().Add(5 * time.Second); s.Statuses()[kind].Updating && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}
	cancel()
	<-done
	if item, found := s.UpdateInfo(kind, update.ID); !found || item.Status != "completed" {
		t.Fatalf("manual update: %+v", item)
	}
	if status := s.Statuses()[kind]; status.Updating || status.Version != "2.0.0" {
		t.Errorf("status = %+v", status)
	}
}
