package sandbox

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/soumajitgh/mobius/server/internal/nanoid"
	"github.com/soumajitgh/mobius/server/internal/project"
)

func progressLifecycle(t *testing.T) (*Lifecycle, string) {
	t.Helper()
	ws, err := project.NewWorkspace(filepath.Join(t.TempDir(), "projects"))
	if err != nil {
		t.Fatal(err)
	}
	id := nanoid.New()
	if err := os.MkdirAll(ws.LogsPath(id), 0o700); err != nil {
		t.Fatal(err)
	}
	return &Lifecycle{workspace: ws}, id
}

func TestProgressLogRedactsAndRestarts(t *testing.T) {
	m, id := progressLifecycle(t)
	if events, err := m.Progress(id); err != nil || events != nil {
		t.Fatalf("Progress before any build = %v, %v", events, err)
	}
	p, err := m.startProgress(id)
	if err != nil {
		t.Fatal(err)
	}
	p.start(StepPrepare, "Preparing")
	p.redact("sk-secret-value", "")
	p.info("using key sk-secret-value")
	p.done("ready")
	p.start(StepBuild, "building")
	p.emit(ProgressEvent{State: StateFailed, Message: "build failed with sk-secret-value"})
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}

	events, err := m.Progress(id)
	if err != nil || len(events) != 5 {
		t.Fatalf("Progress = %d events, %v", len(events), err)
	}
	if events[1].Step != StepPrepare || events[1].Message != "using key [redacted]" {
		t.Fatalf("info event = %+v", events[1])
	}
	if failed := events[4]; failed.Step != StepBuild || failed.Message != "build failed with [redacted]" {
		t.Fatalf("failure event = %+v", failed)
	}
	for i := 1; i < len(events); i++ {
		if events[i].Offset <= events[i-1].Offset {
			t.Fatal("offsets do not increase")
		}
	}
	raw, _ := os.ReadFile(filepath.Join(m.workspace.LogsPath(id), progressFile))
	if strings.Contains(string(raw), "sk-secret-value") {
		t.Fatal("progress log contains a secret")
	}
	if events[len(events)-1].Offset != int64(len(raw)) {
		t.Fatal("last offset does not match the file size")
	}

	// A new build starts a new log.
	p, err = m.startProgress(id)
	if err != nil {
		t.Fatal(err)
	}
	p.start(StepPrepare, "again")
	// A partially written line is ignored until it is complete.
	_, _ = p.file.WriteString(`{"step":"clone"`)
	p.Close()
	if events, err := m.Progress(id); err != nil || len(events) != 1 || events[0].Message != "again" {
		t.Fatalf("Progress after restart = %+v, %v", events, err)
	}
}

func TestProgressLogStopsAtLimit(t *testing.T) {
	m, id := progressLifecycle(t)
	p, err := m.startProgress(id)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	big := strings.Repeat("y", 64<<10)
	for range (maxProgressBytes / len(big)) + 4 {
		p.info(big)
	}
	events, err := m.Progress(id)
	if err != nil {
		t.Fatal(err)
	}
	last := events[len(events)-1]
	if !strings.Contains(last.Message, "limit reached") {
		t.Fatalf("last event = %q", last.Message[:min(40, len(last.Message))])
	}
	if info, _ := os.Stat(filepath.Join(m.workspace.LogsPath(id), progressFile)); info.Size() > maxProgressBytes+1024 {
		t.Fatalf("progress log grew to %d bytes", info.Size())
	}
}
