package harness

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
)

// RunnerScript handles a protocol.StartRequest sent to FakeRunner.ExecSession
// and writes protocol.Event JSON lines to out.
type RunnerScript func(ctx context.Context, req protocol.StartRequest, out *json.Encoder) (int, error)

// ExecCall records an ExecSession invocation on FakeRunner.
type ExecCall struct {
	ProjectID string
	SessionID string
	Argv      []string
}

// FakeRunner is a programmable in-process session.Runtime that speaks
// runtime/protocol JSON without Docker containers.
type FakeRunner struct {
	mu              sync.Mutex
	script          RunnerScript
	execOverride    func(ctx context.Context, projectID, sessionID string, argv []string, stdin io.Reader, stdout, stderr io.Writer) (int, error)
	ensureErr       error
	startedSessions []string
	stoppedSessions []string
	removedSessions []string
	requests        []protocol.StartRequest
	execCalls       []ExecCall
}

var _ session.Runtime = (*FakeRunner)(nil)

// NewFakeRunner returns a FakeRunner using script (or DefaultReadyScript if nil).
func NewFakeRunner(script RunnerScript) *FakeRunner {
	if script == nil {
		script = DefaultReadyScript
	}
	return &FakeRunner{script: script}
}

// DefaultReadyScript emits an immediate EventReady matching req.
func DefaultReadyScript(_ context.Context, req protocol.StartRequest, out *json.Encoder) (int, error) {
	_ = out.Encode(protocol.Event{
		Type:           protocol.EventReady,
		Workspace:      protocol.WorkspaceRoot,
		Branch:         protocol.Branch(req.Session),
		Harness:        "OpenCode 2.4.5",
		HarnessSession: "ses_test_1",
	})
	return 0, nil
}

// SetScript replaces the StartRequest handler for subsequent ExecSession calls.
func (f *FakeRunner) SetScript(script RunnerScript) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if script == nil {
		script = DefaultReadyScript
	}
	f.script = script
}

// SetExecFunc replaces the low-level ExecSession implementation.
func (f *FakeRunner) SetExecFunc(fn func(ctx context.Context, projectID, sessionID string, argv []string, stdin io.Reader, stdout, stderr io.Writer) (int, error)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.execOverride = fn
}

// SetEnsureError makes EnsureSessionRunning return err.
func (f *FakeRunner) SetEnsureError(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.ensureErr = err
}

func (f *FakeRunner) EnsureSessionRunning(_ context.Context, _, sessionID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ensureErr != nil {
		return f.ensureErr
	}
	f.startedSessions = append(f.startedSessions, sessionID)
	return nil
}

func (f *FakeRunner) StopSession(_ context.Context, _, sessionID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stoppedSessions = append(f.stoppedSessions, sessionID)
	return nil
}

func (f *FakeRunner) RemoveSession(_ context.Context, _, sessionID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removedSessions = append(f.removedSessions, sessionID)
	return nil
}

func (f *FakeRunner) ExecSession(ctx context.Context, projectID, sessionID string, argv []string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	f.mu.Lock()
	f.execCalls = append(f.execCalls, ExecCall{
		ProjectID: projectID,
		SessionID: sessionID,
		Argv:      slices.Clone(argv),
	})
	override := f.execOverride
	script := f.script
	f.mu.Unlock()

	if override != nil {
		return override(ctx, projectID, sessionID, argv, stdin, stdout, stderr)
	}
	if stdin == nil {
		return 0, nil
	}
	line, err := bufio.NewReader(stdin).ReadBytes('\n')
	if err != nil {
		return 1, nil
	}
	var req protocol.StartRequest
	if err := json.Unmarshal(line, &req); err != nil {
		return 1, nil
	}
	f.mu.Lock()
	f.requests = append(f.requests, req)
	f.mu.Unlock()
	return script(ctx, req, json.NewEncoder(stdout))
}

// Requests returns a snapshot of decoded StartRequest payloads received so far.
func (f *FakeRunner) Requests() []protocol.StartRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.requests)
}

// WaitForRequest returns the latest StartRequest for sessionID, waiting for the
// session's background start to reach the runner.
func (f *FakeRunner) WaitForRequest(t *testing.T, sessionID string) protocol.StartRequest {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		for _, req := range slices.Backward(f.Requests()) {
			if req.Session == sessionID {
				return req
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("runner received no start request for session %s", sessionID)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// RemovedSessions returns a snapshot of session IDs passed to RemoveSession.
func (f *FakeRunner) RemovedSessions() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.removedSessions)
}

// ExecCalls returns a snapshot of all ExecSession calls.
func (f *FakeRunner) ExecCalls() []ExecCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.execCalls)
}
