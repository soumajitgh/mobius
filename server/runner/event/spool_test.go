package event

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/soumajitgh/mobius/server/runner/protocol"
	"github.com/stretchr/testify/require"
)

func TestSpoolRecoveryAndAck(t *testing.T) {
	root := t.TempDir()
	s, err := Open(root, "sandbox", 1, DefaultSpoolBytes)
	require.NoError(t, err)
	_, err = Open(root, "sandbox", 1, DefaultSpoolBytes)
	require.ErrorIs(t, err, ErrUnavailable)
	epoch := s.Status().SourceEpoch
	digest := strings.Repeat("a", 64)
	require.NoError(t, s.Publish(EventTurn("session.ready", "", protocol.Session{NativeID: "native"})))
	turn, err := s.Accept("turn", digest)
	require.NoError(t, err)
	require.EqualValues(t, 2, turn.AcceptedSequence)
	require.NoError(t, s.Publish(EventTurn("turn.started", "turn", struct{}{})))
	require.NoError(t, s.Acknowledge(protocol.Cursor{Generation: 1, SourceEpoch: epoch, SourceSequence: 2}))
	require.NoError(t, s.Close())
	journal := filepath.Join(root, "sandbox", "1", "events.jsonl")
	f, err := os.OpenFile(journal, os.O_WRONLY|os.O_APPEND, 0)
	require.NoError(t, err)
	_, err = f.WriteString(`{"partially-written":`)
	require.NoError(t, err)
	require.NoError(t, f.Close())

	s, err = Open(root, "sandbox", 1, DefaultSpoolBytes)
	require.NoError(t, err)
	require.Equal(t, "native", s.Session())
	require.Equal(t, epoch, s.Status().SourceEpoch)
	duplicate, err := s.Accept("turn", digest)
	require.NoError(t, err)
	require.Equal(t, "unknown", duplicate.Status)
	_, err = s.Accept("turn", strings.Repeat("b", 64))
	require.ErrorIs(t, err, ErrConflict)
	_, _, err = s.Subscribe(&protocol.Cursor{Generation: 1, SourceEpoch: epoch, SourceSequence: 1})
	require.ErrorIs(t, err, ErrCursor)
	sub, _, err := s.Subscribe(nil)
	require.NoError(t, err)
	_, _, err = s.Subscribe(nil)
	require.ErrorIs(t, err, ErrSubscriber)
	page, err := sub.Next(t.Context())
	require.NoError(t, err)
	require.Len(t, page, 2)
	require.Equal(t, "turn.started", page[0].Type)
	require.Equal(t, "turn.unknown", page[1].Type)
	require.ErrorIs(t, s.Acknowledge(protocol.Cursor{Generation: 1, SourceEpoch: epoch, SourceSequence: 9}), ErrCursor)
	require.NoError(t, s.Acknowledge(protocol.Cursor{Generation: 1, SourceEpoch: epoch, SourceSequence: 4}))
	require.NoError(t, s.Acknowledge(protocol.Cursor{Generation: 1, SourceEpoch: epoch, SourceSequence: 3}))
	sub.Close()
	require.NoError(t, s.Close())

	s, err = Open(root, "sandbox", 1, DefaultSpoolBytes)
	require.NoError(t, err)
	defer s.Close()
	require.Zero(t, s.Status().Bytes)
	require.EqualValues(t, 4, s.Status().HighWater)
	require.EqualValues(t, 4, s.Status().Acknowledged)
	duplicate, err = s.Accept("turn", digest)
	require.NoError(t, err)
	require.Equal(t, "unknown", duplicate.Status)
}

func TestSpoolCapacityPreservesTerminalAndOldGeneration(t *testing.T) {
	root := t.TempDir()
	s, err := Open(root, "sandbox", 1, 128<<10)
	require.NoError(t, err)
	defer s.Close()
	_, err = s.Accept("turn", strings.Repeat("a", 64))
	require.NoError(t, err)
	delta := EventTurn("message.delta", "turn", map[string]string{"text": strings.Repeat("a", 55<<10)})
	require.NoError(t, s.Publish(delta))
	require.ErrorIs(t, s.Publish(delta), ErrFull)
	require.NoError(t, s.Publish(EventTurn("turn.failed", "turn", protocol.TurnOutcome{Failure: "event_backpressure"})))
	second, err := Open(root, "sandbox", 2, 128<<10)
	require.NoError(t, err)
	defer second.Close()
	require.True(t, second.Status().PriorRecovery)
	require.NotEqual(t, s.Status().SourceEpoch, second.Status().SourceEpoch)
	require.ErrorIs(t, second.Acknowledge(protocol.Cursor{Generation: 1, SourceEpoch: s.Status().SourceEpoch, SourceSequence: 1}), ErrCursor)
	sub, _, err := s.Subscribe(nil)
	require.NoError(t, err)
	defer sub.Close()
	page, err := sub.Next(t.Context())
	require.NoError(t, err)
	require.Len(t, page, 3)
	require.Equal(t, "turn.failed", page[2].Type)
}

func TestSpoolReplayWhilePublishing(t *testing.T) {
	s, err := Open(t.TempDir(), "sandbox", 1, DefaultSpoolBytes)
	require.NoError(t, err)
	defer s.Close()
	for range ReplayBatch {
		require.NoError(t, s.Publish(EventTurn("system.warning", "", struct{}{})))
	}
	sub, _, err := s.Subscribe(nil)
	require.NoError(t, err)
	defer sub.Close()
	published := make(chan error, 1)
	go func() {
		time.Sleep(time.Millisecond)
		published <- s.Publish(EventTurn("system.warning", "", struct{}{}))
	}()
	first, err := sub.Next(t.Context())
	require.NoError(t, err)
	require.Len(t, first, ReplayBatch)
	second, err := sub.Next(t.Context())
	require.NoError(t, err)
	require.NoError(t, <-published)
	require.Equal(t, first[len(first)-1].SourceSequence+1, second[0].SourceSequence)
}

func TestSpoolRejectsInteriorCorruption(t *testing.T) {
	root := t.TempDir()
	s, err := Open(root, "sandbox", 1, DefaultSpoolBytes)
	require.NoError(t, err)
	require.NoError(t, s.Publish(EventTurn("system.warning", "", struct{}{})))
	require.NoError(t, s.Close())
	f, err := os.OpenFile(filepath.Join(root, "sandbox", "1", "events.jsonl"), os.O_WRONLY, 0)
	require.NoError(t, err)
	_, err = f.WriteAt([]byte("!"), 0)
	require.NoError(t, err)
	require.NoError(t, f.Close())
	_, err = Open(root, "sandbox", 1, DefaultSpoolBytes)
	require.ErrorIs(t, err, ErrUnavailable)
}
