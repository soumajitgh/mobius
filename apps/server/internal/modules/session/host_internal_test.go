package session

import (
	"context"
	"testing"

	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
)

func TestAwaitReadyPrefersReadyOverExit(t *testing.T) {
	done := make(chan struct{})
	close(done)
	// select picks at random between ready channels, so one attempt proves nothing.
	for range 100 {
		ready := make(chan protocol.Event, 1)
		ready <- protocol.Event{Type: protocol.EventReady}
		if e, ok := awaitReady(t.Context(), ready, done); !ok || e.Type != protocol.EventReady {
			t.Fatalf("awaitReady() = %+v, %t for a host that became ready and exited", e, ok)
		}
	}
}

func TestAwaitReadyReportsFailedStart(t *testing.T) {
	done := make(chan struct{})
	close(done)
	if _, ok := awaitReady(t.Context(), make(chan protocol.Event), done); ok {
		t.Fatal("awaitReady() reported an exited host as ready")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, ok := awaitReady(ctx, make(chan protocol.Event), make(chan struct{})); ok {
		t.Fatal("awaitReady() reported a host that ran out of time as ready")
	}
}
