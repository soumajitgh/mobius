package harness

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"slices"
	"sync"
	"testing"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
)

// RunnerScript replaces the session host: it handles the StartRequest, writes
// protocol.Event JSON lines to out, and ends the host when it returns. Use it for
// failed starts; SetTurn and SetReady cover hosts that keep running.
type RunnerScript func(ctx context.Context, req protocol.StartRequest, out *json.Encoder) (int, error)

// ExecCall records an ExecSession invocation on FakeRunner.
type ExecCall struct {
	ProjectID string
	SessionID string
	Argv      []string
}

// FakeRunner is a programmable in-process session.Runtime that speaks
// runtime/protocol JSON without Docker containers. By default each session gets a
// host that stays up and ends every turn at once.
type FakeRunner struct {
	mu              sync.Mutex
	script          RunnerScript
	turn            TurnFunc
	ready           func(req protocol.StartRequest, ready *protocol.Event)
	command         func(ctx context.Context, call ExecCall, stdin io.Reader, stdout, stderr io.Writer) (int, error)
	ensureErr       error
	hosts           map[string]*fakeHost
	commands        map[string][]protocol.Command
	startedSessions []string
	stoppedSessions []string
	removedSessions []string
	requests        []protocol.StartRequest
	execCalls       []ExecCall
}

var _ session.Runtime = (*FakeRunner)(nil)

// NewFakeRunner returns a FakeRunner that runs script, or a default host if nil.
func NewFakeRunner(script RunnerScript) *FakeRunner {
	return &FakeRunner{script: script, hosts: map[string]*fakeHost{}, commands: map[string][]protocol.Command{}}
}

// SetScript replaces the session host for later starts, or restores it if nil.
func (f *FakeRunner) SetScript(script RunnerScript) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.script = script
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
	call := ExecCall{ProjectID: projectID, SessionID: sessionID, Argv: slices.Clone(argv)}
	f.mu.Lock()
	f.execCalls = append(f.execCalls, call)
	script, command := f.script, f.command
	f.mu.Unlock()

	if !slices.Contains(argv, protocol.HostCommand) {
		if command != nil {
			return command(ctx, call, stdin, stdout, stderr)
		}
		return 0, nil
	}
	in := bufio.NewReader(stdin)
	line, err := in.ReadBytes('\n')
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
	if script != nil {
		return script(ctx, req, json.NewEncoder(stdout))
	}
	return f.serveHost(ctx, req, in, stdout)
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
	var found protocol.StartRequest
	Eventually(t, "a start request for session "+sessionID, func() bool {
		for _, req := range slices.Backward(f.Requests()) {
			if req.Session == sessionID {
				found = req
				return true
			}
		}
		return false
	})
	return found
}

// StoppedSessions returns a snapshot of session IDs passed to StopSession.
func (f *FakeRunner) StoppedSessions() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.stoppedSessions)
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
