package harness

import (
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/monitoring"
	"github.com/soumajitgh/mobius/apps/server/internal/modules/session"
)

// FakeTaskHost is the machine the task queue admits work on, so that admission
// does not depend on the cores and memory of the machine that runs the tests.
type FakeTaskHost struct {
	mu       sync.Mutex
	snapshot monitoring.Snapshot
	onRead   func()
}

// NewFakeTaskHost returns an idle machine with room for eight sandboxes, the
// most the queue ever uses. Without this host, the queue never starts a task,
// because nothing samples the real one.
func NewFakeTaskHost() *FakeTaskHost {
	return &FakeTaskHost{snapshot: monitoring.Snapshot{Host: &monitoring.Host{MemTotal: 64 << 30}}}
}

// WithTaskHost makes the task queue read its host metrics from h.
func WithTaskHost(h *FakeTaskHost) Option {
	return func(o *options) {
		o.taskHost = &session.TaskHost{Latest: h.latest, Cores: 32, SandboxCPUs: 2, SandboxBytes: 4 << 30}
	}
}

// SetSnapshot replaces the metrics. A snapshot without a time is always fresh.
func (h *FakeTaskHost) SetSnapshot(s monitoring.Snapshot) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.snapshot = s
}

// OnRead runs fn whenever the queue reads the metrics: once at the start of each
// dispatch, again when it claims a task, and for each GET of the queue. While a
// claim reads them, every other use of a session's state waits for fn.
func (h *FakeTaskHost) OnRead(fn func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.onRead = fn
}

func (h *FakeTaskHost) latest() monitoring.Snapshot {
	h.mu.Lock()
	s, onRead := h.snapshot, h.onRead
	h.mu.Unlock()
	if s.At.IsZero() {
		// The queue refuses samples taken after it looked at the clock.
		s.At = time.Now().Add(-time.Second)
	}
	if onRead != nil {
		onRead()
	}
	return s
}

// WaitDispatch waits until the queue has looked for work once from start to
// end. Do not read the queue through the API meanwhile. Check the result with
// Sessions.Running, which waits for a claim in progress.
func (h *FakeTaskHost) WaitDispatch(t *testing.T) {
	t.Helper()
	reads, done := make(chan struct{}), make(chan struct{})
	defer close(done)
	h.OnRead(func() {
		select {
		case reads <- struct{}{}:
		case <-done:
		}
	})
	defer h.OnRead(nil)
	// The second dispatch starts only after the first one ended.
	Receive(t, "a dispatch of the task queue", reads)
	Receive(t, "the next dispatch of the task queue", reads)
}

// WaitTask waits until a task reaches status and returns it.
func (a *App) WaitTask(t *testing.T, owner uuid.UUID, taskID, status string) session.Task {
	t.Helper()
	var task session.Task
	Eventually(t, "task "+taskID+" to be "+status, func() bool {
		var err error
		if task, err = a.Sessions.GetTask(t.Context(), owner, taskID); err != nil {
			t.Fatalf("read task %s: %v", taskID, err)
		}
		return task.Status == status
	})
	return task
}
