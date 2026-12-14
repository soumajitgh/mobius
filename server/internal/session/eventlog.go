package session

import (
	"context"
	"encoding/json"
	"fmt"
	"sync"
	"time"
)

// recoverTurns ends turns a previous server process left running.
func (m *Manager) recoverTurns(ctx context.Context) error {
	rows, err := m.db.QueryContext(ctx, `SELECT session_id FROM session_events GROUP BY session_id
		HAVING MAX(CASE WHEN type=? THEN seq END) > COALESCE(MAX(CASE WHEN type=? THEN seq END), 0)`,
		EventTurnStarted, EventTurnEnded)
	if err != nil {
		return err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, id := range ids {
		if err := m.settleInterrupted(ctx, id); err != nil {
			return err
		}
		if _, err := m.record(ctx, id, Event{Type: EventError, Text: "The server stopped during this turn."}); err != nil {
			return err
		}
		if _, err := m.record(ctx, id, Event{Type: EventTurnEnded, StopReason: "error"}); err != nil {
			return err
		}
	}
	return nil
}

// settleInterrupted resolves the permission requests an interrupted turn
// left unanswered, so no client offers to answer them.
func (m *Manager) settleInterrupted(ctx context.Context, id string) error {
	events, err := loadEvents(ctx, m.db, id, 0)
	if err != nil {
		return err
	}
	open := map[string]Event{}
	var order []string
	for _, e := range events {
		switch e.Type {
		case EventPermissionRequested:
			open[e.ItemID] = e
			order = append(order, e.ItemID)
		case EventPermissionResolved:
			delete(open, e.ItemID)
		}
	}
	for _, item := range order {
		request, ok := open[item]
		if !ok {
			continue
		}
		permission := &Permission{Cancelled: true}
		if request.Permission != nil {
			permission.Options = request.Permission.Options
		}
		if _, err := m.record(ctx, id, Event{Type: EventPermissionResolved, ItemID: item, Tool: request.Tool, Permission: permission}); err != nil {
			return err
		}
	}
	return nil
}

// Subscribe sends the stored events after the given sequence number, then
// new events as they happen, including streaming deltas. The channel closes
// when ctx ends, or when the subscriber falls too far behind; it then
// subscribes again from the last sequence number it received.
func (m *Manager) Subscribe(ctx context.Context, id string, after int64) (<-chan Event, error) {
	if !validID(id) {
		return nil, ErrNotFound
	}
	// Subscribe before reading the log, so nothing falls between the two.
	sub := m.log.add(id)
	backlog, err := loadEvents(ctx, m.db, id, after)
	if err != nil {
		m.log.remove(id, sub)
		return nil, err
	}
	out := make(chan Event)
	go func() {
		defer close(out)
		defer m.log.remove(id, sub)
		last := after
		// Deltas for a message already stored would repeat its text, and a
		// transient state that arrives after an item's final one would undo it.
		stored, final := map[string]bool{}, map[string]bool{}
		send := func(e Event) bool {
			select {
			case out <- e:
			case <-ctx.Done():
				return false
			}
			if !e.Delta && !e.Transient {
				last = e.Seq
				if e.ItemID != "" {
					stored[e.ItemID] = true
					if e.Tool != nil && toolFinished(e.Tool.Status) {
						final[e.ItemID] = true
					}
				}
			}
			return true
		}
		for _, e := range backlog {
			if !send(e) {
				return
			}
		}
		for {
			select {
			case <-ctx.Done():
				return
			case e, open := <-sub.ch:
				if !open {
					return
				}
				switch {
				case e.Delta && stored[e.ItemID], e.Transient && final[e.ItemID]:
					continue
				case !e.Delta && !e.Transient && e.Seq <= last:
					continue
				}
				if !send(e) {
					return
				}
			}
		}
	}()
	return out, nil
}

// record stores an event with the session's next sequence number and
// publishes it.
func (m *Manager) record(ctx context.Context, id string, e Event) (Event, error) {
	data, err := json.Marshal(eventData{
		Text: e.Text, Tool: e.Tool, Plan: e.Plan,
		References: e.References, Images: e.Images,
		StopReason: e.StopReason, Profile: e.Profile, Permission: e.Permission,
	})
	if err != nil {
		return e, err
	}
	m.log.mu.Lock()
	defer m.log.mu.Unlock()
	e.Time = time.Now().UTC()
	err = m.db.QueryRowContext(ctx, `INSERT INTO session_events (session_id, seq, type, item_id, data, created_at)
		SELECT ?, COALESCE(MAX(seq), 0) + 1, ?, ?, ?, ? FROM session_events WHERE session_id=? RETURNING seq`,
		id, e.Type, e.ItemID, string(data), formatTime(e.Time), id).Scan(&e.Seq)
	if err != nil {
		return e, fmt.Errorf("record session event: %w", err)
	}
	m.log.publishLocked(id, e)
	return e, nil
}

func (m *Manager) recordOrLog(ctx context.Context, id string, e Event) {
	if _, err := m.record(ctx, id, e); err != nil {
		m.logger.Warnw("record session event", "session", id, "type", e.Type, "error", err)
	}
}

// publish sends an event that is not stored: a delta or a transient state.
func (m *Manager) publish(id string, e Event) {
	m.log.mu.Lock()
	defer m.log.mu.Unlock()
	m.log.publishLocked(id, e)
}

// eventData is the stored form of an event's content.
type eventData struct {
	Text       string            `json:"text,omitempty"`
	Tool       *ToolCall         `json:"tool,omitempty"`
	Plan       []PlanEntry       `json:"plan,omitempty"`
	References []FileReference   `json:"references,omitempty"`
	Images     []ImageAttachment `json:"images,omitempty"`
	StopReason string            `json:"stop_reason,omitempty"`
	Profile    *ProfileRef       `json:"profile,omitempty"`
	Permission *Permission       `json:"permission,omitempty"`
}

func loadEvents(ctx context.Context, q queryer, id string, after int64) ([]Event, error) {
	rows, err := q.QueryContext(ctx, "SELECT seq, type, item_id, data, created_at FROM session_events WHERE session_id=? AND seq>? ORDER BY seq", id, after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Event
	for rows.Next() {
		var e Event
		var data, created string
		if err := rows.Scan(&e.Seq, &e.Type, &e.ItemID, &data, &created); err != nil {
			return nil, err
		}
		var d eventData
		if err := json.Unmarshal([]byte(data), &d); err != nil {
			return nil, fmt.Errorf("session %s event %d: %w", id, e.Seq, err)
		}
		e.Text, e.Tool, e.Plan, e.References, e.Images, e.StopReason, e.Profile, e.Permission = d.Text, d.Tool, d.Plan, d.References, d.Images, d.StopReason, d.Profile, d.Permission
		if e.Time, err = time.Parse(time.RFC3339Nano, created); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// eventLog fans events out to a session's subscribers in the order they are
// recorded.
type eventLog struct {
	mu   sync.Mutex
	subs map[string]map[*subscriber]struct{}
}

type subscriber struct {
	ch     chan Event
	closed bool
}

func (l *eventLog) add(id string) *subscriber {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.subs == nil {
		l.subs = map[string]map[*subscriber]struct{}{}
	}
	if l.subs[id] == nil {
		l.subs[id] = map[*subscriber]struct{}{}
	}
	sub := &subscriber{ch: make(chan Event, subscriberBuffer)}
	l.subs[id][sub] = struct{}{}
	return sub
}

func (l *eventLog) remove(id string, sub *subscriber) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.dropLocked(id, sub)
}

func (l *eventLog) dropLocked(id string, sub *subscriber) {
	if !sub.closed {
		sub.closed = true
		close(sub.ch)
	}
	delete(l.subs[id], sub)
	if len(l.subs[id]) == 0 {
		delete(l.subs, id)
	}
}

func (l *eventLog) publishLocked(id string, e Event) {
	for sub := range l.subs[id] {
		select {
		case sub.ch <- e:
		default:
			// A subscriber this far behind catches up from the log instead.
			l.dropLocked(id, sub)
		}
	}
}
