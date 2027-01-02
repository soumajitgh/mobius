package harness

import (
	"context"
	"testing"
)

// StartMonitor runs the metrics collector as the server does and returns after
// its first sample. The returned function stops the collector, which saves the
// open minute of history. The collector's timer follows real time, but samples
// carry the time of app.Clock.
func (a *App) StartMonitor(t *testing.T) (stop func()) {
	t.Helper()
	now := a.Clock.Now()
	if a.Monitor.Latest().At.Equal(now) {
		t.Fatal("advance app.Clock before sampling again")
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		a.Monitor.Run(ctx)
	}()
	stop = func() {
		cancel()
		<-done
	}
	t.Cleanup(stop)
	Eventually(t, "a metrics sample", func() bool { return a.Monitor.Latest().At.Equal(now) })
	return stop
}

// CollectMetrics takes one metrics sample at the current time of app.Clock.
// Every sample needs a later time than the one before.
func (a *App) CollectMetrics(t *testing.T) {
	t.Helper()
	a.StartMonitor(t)()
}

// FailRunning makes listing containers fail, as when Docker is down. A nil
// error repairs it.
func (c *FakeContainers) FailRunning(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.runningErr = err
}

// FailStats makes reading one container's counters fail, as when it stopped
// just after it was listed.
func (c *FakeContainers) FailStats(containerID string, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.statsErrs == nil {
		c.statsErrs = map[string]error{}
	}
	c.statsErrs[containerID] = err
}
