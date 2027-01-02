package session_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/runner/terminal"
)

// terminalRuntime runs terminals with the runner's own code, on the test
// machine's sh, and session hosts like fakeRuntime.
type terminalRuntime struct {
	*fakeRuntime
	dir     string
	mu      sync.Mutex
	running int
}

func (r *terminalRuntime) ExecSession(ctx context.Context, projectID, sessionID string, argv []string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	if len(argv) == 2 && argv[1] == protocol.TerminalCommand {
		r.mu.Lock()
		r.running++
		r.mu.Unlock()
		defer func() {
			r.mu.Lock()
			r.running--
			r.mu.Unlock()
		}()
		return terminal.Run(ctx, stdin, stdout, terminal.Options{Dir: r.dir, Shell: []string{"sh"}})
	}
	return r.fakeRuntime.ExecSession(ctx, projectID, sessionID, argv, stdin, stdout, stderr)
}

func (r *terminalRuntime) shells() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.running
}

func terminalSetup(t *testing.T, grace time.Duration) (*session.Manager, *terminalRuntime, string) {
	t.Helper()
	runtime := &terminalRuntime{fakeRuntime: &fakeRuntime{script: ready}, dir: t.TempDir()}
	m, _, projectID := setupWith(t, runtime, func(o *session.Options) { o.TerminalGrace = grace })
	t.Cleanup(m.Close)
	s := settled(t, m, create(t, m, projectID).ID)
	return m, runtime, s.ID
}

// readUntil collects a view's output until it shows want.
func readUntil(t *testing.T, v *session.TerminalView, want string) string {
	t.Helper()
	got := string(v.Replay)
	timeout := time.After(5 * time.Second)
	for !strings.Contains(got, want) {
		select {
		case e, open := <-v.Events:
			if !open {
				t.Fatalf("output ended before %q:\n%s", want, got)
			}
			got += string(e.Output)
		case <-timeout:
			t.Fatalf("output never showed %q:\n%s", want, got)
		}
	}
	return got
}

func waitClosed(t *testing.T, v *session.TerminalView) {
	t.Helper()
	timeout := time.After(5 * time.Second)
	for {
		select {
		case _, open := <-v.Events:
			if !open {
				return
			}
		case <-timeout:
			t.Fatal("the view never ended")
		}
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal(what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestTerminalKeepsRunningBetweenViews(t *testing.T) {
	m, runtime, id := terminalSetup(t, time.Hour)
	info, err := m.OpenTerminal(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if info.Name != "Shell 1" || !info.Running {
		t.Fatalf("terminal = %+v", info)
	}

	v, err := m.AttachTerminal(id, info.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := v.Resize(90, 30); err != nil {
		t.Fatal(err)
	}
	if err := v.Input([]byte("echo \"marker-$((40+2)) $(stty size)\"\n")); err != nil {
		t.Fatal(err)
	}
	readUntil(t, v, "marker-42 30 90")
	// The shell is named after the program in its foreground.
	eventually(t, "the shell was never named", func() bool {
		title := m.Terminals(id)[0].Title
		return title == "sh" || title == "bash"
	})
	v.Close()
	if reason, _ := v.Ended(); reason != "detached" {
		t.Fatalf("closed view ended %q", reason)
	}

	// Coming back replays what the shell printed, and the shell still runs.
	again, err := m.AttachTerminal(id, info.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(again.Replay), "marker-42") {
		t.Fatalf("replay = %q", again.Replay)
	}
	// A second view takes over from the first.
	third, err := m.AttachTerminal(id, info.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitClosed(t, again)
	if reason, _ := again.Ended(); reason != "replaced" {
		t.Fatalf("replaced view ended %q", reason)
	}

	if err := third.Input([]byte("exit 7\n")); err != nil {
		t.Fatal(err)
	}
	waitClosed(t, third)
	if reason, code := third.Ended(); reason != "exited" || code != 7 {
		t.Fatalf("view ended %q with %d", reason, code)
	}
	if got := m.Terminals(id); len(got) != 1 || got[0].Running || got[0].ExitCode != 7 {
		t.Fatalf("terminals = %+v", got)
	}
	if runtime.shells() != 0 {
		t.Fatal("the shell's exec still runs")
	}
	// Input to an ended shell fails instead of blocking.
	if err := third.Input([]byte("ls\n")); err == nil {
		t.Fatal("wrote to an ended shell")
	}

	if err := m.CloseTerminal(id, info.ID); err != nil {
		t.Fatal(err)
	}
	if len(m.Terminals(id)) != 0 {
		t.Fatal("a closed terminal is still listed")
	}
	if _, err := m.AttachTerminal(id, info.ID); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("attach to a closed terminal = %v", err)
	}
}

func TestTerminalLimitsAndCleanup(t *testing.T) {
	m, runtime, id := terminalSetup(t, time.Hour)
	var ids []string
	for i := range session.MaxTerminals {
		info, err := m.OpenTerminal(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		if want := "Shell " + string(rune('1'+i)); info.Name != want {
			t.Fatalf("name = %q, want %q", info.Name, want)
		}
		ids = append(ids, info.ID)
	}
	if _, err := m.OpenTerminal(t.Context(), id); !errors.Is(err, session.ErrTerminalLimit) {
		t.Fatalf("open past the limit = %v", err)
	}
	// Another session's shells are its own.
	if _, err := m.AttachTerminal("other000000", ids[0]); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("attach from another session = %v", err)
	}
	eventually(t, "the shells did not start", func() bool { return runtime.shells() == session.MaxTerminals })

	// Closing one frees a place; names keep counting.
	if err := m.CloseTerminal(id, ids[0]); err != nil {
		t.Fatal(err)
	}
	info, err := m.OpenTerminal(t.Context(), id)
	if err != nil || info.Name != "Shell 6" {
		t.Fatalf("reopened terminal = %+v, %v", info, err)
	}

	// Deleting the session ends every shell.
	if err := m.Delete(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	if len(m.Terminals(id)) != 0 {
		t.Fatal("a deleted session still lists terminals")
	}
	eventually(t, "the deleted session's shells still run", func() bool { return runtime.shells() == 0 })
}

func TestTerminalEndsWhenNobodyWatches(t *testing.T) {
	m, runtime, id := terminalSetup(t, 100*time.Millisecond)
	info, err := m.OpenTerminal(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	// A watched shell outlives the grace period.
	v, err := m.AttachTerminal(id, info.ID)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if len(m.Terminals(id)) != 1 {
		t.Fatal("a watched shell was closed")
	}
	v.Close()
	eventually(t, "an unwatched shell was kept", func() bool { return len(m.Terminals(id)) == 0 })
	eventually(t, "the unwatched shell still runs", func() bool { return runtime.shells() == 0 })
}

func TestTerminalNeedsAReadySession(t *testing.T) {
	fail := func(protocol.StartRequest, *json.Encoder) (int, error) { return 1, nil }
	runtime := &terminalRuntime{fakeRuntime: &fakeRuntime{script: fail}, dir: t.TempDir()}
	m, _, projectID := setupWith(t, runtime)
	s := settled(t, m, create(t, m, projectID).ID)
	if _, err := m.OpenTerminal(t.Context(), s.ID); !errors.Is(err, session.ErrNotReady) {
		t.Fatalf("terminal in a failed session = %v", err)
	}
}
