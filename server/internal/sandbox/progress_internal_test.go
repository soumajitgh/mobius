package sandbox

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/internal/project"
)

func progressLifecycle(t *testing.T) (*Lifecycle, string) {
	t.Helper()
	ws, err := project.NewWorkspace(filepath.Join(t.TempDir(), "projects"))
	if err != nil {
		t.Fatal(err)
	}
	id := uuid.NewString()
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
	p.start(StepPrepare, 0, "Preparing")
	p.redact("sk-secret-value", "")
	p.info("using key sk-secret-value")
	p.done("ready")
	p.start(StepAgent, 2, "repairing")
	p.check(result{Name: "go test ./...", Exit: 1, Output: strings.Repeat("x", maxCheckOutput) + "tail sk-secret-value"})
	p.emit(ProgressEvent{State: StateFailed, Message: "builder failed with sk-secret-value"})
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}

	events, err := m.Progress(id)
	if err != nil || len(events) != 6 {
		t.Fatalf("Progress = %d events, %v", len(events), err)
	}
	if events[1].Step != StepPrepare || events[1].Message != "using key [redacted]" {
		t.Fatalf("info event = %+v", events[1])
	}
	check := events[4]
	// The check belongs to the validation step of the current round.
	if check.Step != StepValidate || check.Check == nil || check.Check.Exit != 1 {
		t.Fatalf("check event = %+v", check)
	}
	if len(check.Check.Output) > maxCheckOutput+len("…") || !strings.HasSuffix(check.Check.Output, "tail [redacted]") {
		t.Fatalf("check output was not trimmed and redacted: %d bytes", len(check.Check.Output))
	}
	if failed := events[5]; failed.Step != StepAgent || failed.Attempt != 2 || failed.Message != "builder failed with [redacted]" {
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
	p.start(StepPrepare, 0, "again")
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
