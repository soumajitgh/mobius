package identity

import (
	"context"
	"sync"
	"time"

	"github.com/google/uuid"
)

const activityPersistInterval = time.Minute

type deviceActivity struct {
	lastSeen      time.Time
	lastPersisted time.Time
	lastIP        string
	lastAction    string
	requests      uint64
	activeStreams int
}

type activityTracker struct {
	mu       sync.RWMutex
	sessions map[uuid.UUID]*deviceActivity
}

func newActivityTracker() *activityTracker {
	return &activityTracker{
		sessions: make(map[uuid.UUID]*deviceActivity),
	}
}

func (t *activityTracker) record(session uuid.UUID, now time.Time, ip, action string) (shouldPersist bool) {
	t.mu.Lock()
	defer t.mu.Unlock()

	entry := t.sessions[session]
	if entry == nil {
		entry = &deviceActivity{}
		t.sessions[session] = entry
	}
	entry.lastSeen = now
	if ip != "" {
		entry.lastIP = ip
	}
	if action != "" {
		entry.lastAction = action
	}
	entry.requests++
	if entry.lastPersisted.IsZero() || now.Sub(entry.lastPersisted) >= activityPersistInterval {
		entry.lastPersisted = now
		shouldPersist = true
	}
	return shouldPersist
}

func (t *activityTracker) streamDelta(session uuid.UUID, delta int, now time.Time) {
	t.mu.Lock()
	defer t.mu.Unlock()

	entry := t.sessions[session]
	if entry == nil {
		if delta <= 0 {
			return
		}
		entry = &deviceActivity{}
		t.sessions[session] = entry
	}
	entry.lastSeen = now
	entry.activeStreams += delta
	if entry.activeStreams < 0 {
		entry.activeStreams = 0
	}
}

func (t *activityTracker) snapshot(session uuid.UUID) (deviceActivity, bool) {
	t.mu.RLock()
	defer t.mu.RUnlock()

	entry := t.sessions[session]
	if entry == nil {
		return deviceActivity{}, false
	}
	return *entry, true
}

func (t *activityTracker) forget(session uuid.UUID) {
	t.mu.Lock()
	defer t.mu.Unlock()
	delete(t.sessions, session)
}

func (t *activityTracker) clear() {
	t.mu.Lock()
	defer t.mu.Unlock()
	clear(t.sessions)
}

// RecordActivity notes an authenticated request for session in memory and
// persists last_used_at / ip_address to storage at most once per minute.
func (s *Service) RecordActivity(ctx context.Context, session uuid.UUID, ip, action string) {
	if s == nil || session == uuid.Nil {
		return
	}
	now := time.Now().UTC()
	if s.activity.record(session, now, ip, action) {
		_ = s.repo.TouchSession(ctx, session, now, ip)
	}
}

// TrackStream marks an open SSE or WebSocket stream for session and returns a
// cleanup function to call when the stream closes.
func (s *Service) TrackStream(session uuid.UUID) func() {
	if s == nil || session == uuid.Nil {
		return func() {}
	}
	s.activity.streamDelta(session, 1, time.Now().UTC())
	var once sync.Once
	return func() {
		once.Do(func() {
			s.activity.streamDelta(session, -1, time.Now().UTC())
		})
	}
}
