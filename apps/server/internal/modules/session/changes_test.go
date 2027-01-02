package session_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/gitdiff"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
)

// changesRuntime answers the changes script with out and runs session hosts
// like fakeRuntime.
type changesRuntime struct {
	*fakeRuntime
	out  string
	code int
	runs int
}

func (r *changesRuntime) ExecSession(ctx context.Context, projectID, sessionID string, argv []string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	if len(argv) == 3 && argv[0] == "bash" && strings.Contains(argv[2], "git diff --cached") {
		r.mu.Lock()
		r.runs++
		r.mu.Unlock()
		_, _ = io.WriteString(stdout, r.out)
		if r.code != 0 {
			_, _ = io.WriteString(stderr, "fatal: broken\n")
		}
		return r.code, nil
	}
	return r.fakeRuntime.ExecSession(ctx, projectID, sessionID, argv, stdin, stdout, stderr)
}

func TestChanges(t *testing.T) {
	runtime := &changesRuntime{fakeRuntime: &fakeRuntime{script: ready}, out: "main\n" +
		"diff --git a/a.go b/a.go\n--- a/a.go\n+++ b/a.go\n@@ -1 +1 @@\n-x\n+y\n"}
	m, _, projectID := setupWith(t, runtime)
	s := settled(t, m, create(t, m, projectID).ID)

	got, err := m.Changes(t.Context(), s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Base != "main" || got.Truncated || len(got.Files) != 1 {
		t.Fatalf("changes = %+v", got)
	}
	if f := got.Files[0]; f.Path() != "a.go" || f.Status != gitdiff.Modified || f.Additions != 1 || f.Deletions != 1 {
		t.Fatalf("file = %+v", f)
	}

	// A repository without an upstream has no base, and no change is none.
	runtime.out = "\n"
	if got, err = m.Changes(t.Context(), s.ID); err != nil || got.Base != "" || len(got.Files) != 0 {
		t.Fatalf("empty changes = %+v, %v", got, err)
	}

	runtime.code = 128
	if _, err = m.Changes(t.Context(), s.ID); err == nil || !strings.Contains(err.Error(), "fatal: broken") {
		t.Fatalf("failed diff error = %v", err)
	}

	if _, err = m.Changes(t.Context(), "missing0000"); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("missing session error = %v", err)
	}
}

func TestChangesDropsTheFileCutShort(t *testing.T) {
	var b strings.Builder
	b.WriteString("main\n")
	for i := 0; b.Len() < 5<<20; i++ {
		fmt.Fprintf(&b, "diff --git a/f%d b/f%d\n--- a/f%d\n+++ b/f%d\n@@ -0,0 +1,1000 @@\n", i, i, i, i)
		for range 1000 {
			b.WriteString("+some generated line of text\n")
		}
	}
	runtime := &changesRuntime{fakeRuntime: &fakeRuntime{script: ready}, out: b.String()}
	m, _, projectID := setupWith(t, runtime)
	s := settled(t, m, create(t, m, projectID).ID)

	got, err := m.Changes(t.Context(), s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Truncated || len(got.Files) == 0 {
		t.Fatalf("changes truncated %v with %d files", got.Truncated, len(got.Files))
	}
	for _, f := range got.Files {
		if f.Additions != 1000 {
			t.Fatalf("%s kept %d of its 1000 lines", f.Path(), f.Additions)
		}
	}
}

func TestChangesWaitForTheSession(t *testing.T) {
	fail := func(protocol.StartRequest, *json.Encoder) (int, error) { return 1, nil }
	runtime := &changesRuntime{fakeRuntime: &fakeRuntime{script: fail}}
	m, _, projectID := setupWith(t, runtime)
	s := settled(t, m, create(t, m, projectID).ID)
	if s.Status != session.Failed {
		t.Fatalf("session = %q", s.Status)
	}
	if _, err := m.Changes(t.Context(), s.ID); !errors.Is(err, session.ErrNotReady) {
		t.Fatalf("changes of a failed session = %v", err)
	}
	if runtime.runs != 0 {
		t.Fatal("read the changes of a session that never started")
	}
}
