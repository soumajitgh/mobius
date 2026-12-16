package event

import (
	"errors"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	MaxSequence    int64 = 9007199254740991
	MaxRetention         = 256
	MaxSubscribers       = 32
	queueSize            = 16
)

var (
	ErrCursor      = errors.New("invalid event cursor")
	ErrReset       = errors.New("event cursor requires resynchronization")
	ErrUnavailable = errors.New("event subscriptions unavailable")
)

type Started struct {
	Version string `json:"version"`
}

type Envelope struct {
	ID        string    `json:"id"`
	StreamID  string    `json:"stream_id"`
	Sequence  int64     `json:"sequence"`
	Type      string    `json:"type"`
	Version   int       `json:"version"`
	Timestamp time.Time `json:"timestamp"`
	Payload   Started   `json:"payload"`
}

type Page struct {
	StreamID       string
	OldestSequence int64
	LatestSequence int64
	Events         []Envelope
	HasMore        bool
}

type Subscription struct {
	Events <-chan Envelope
	Done   <-chan struct{}
	queue  chan Envelope
	done   chan struct{}
}

type Journal struct {
	mu     sync.Mutex
	id     string
	ring   []Envelope
	latest int64
	subs   map[*Subscription]struct{}
	closed bool
}

func New(retention int) *Journal {
	return &Journal{
		id:   uuid.New().String(),
		ring: make([]Envelope, retention),
		subs: make(map[*Subscription]struct{}),
	}
}

func (j *Journal) PublishStarted(timestamp time.Time, version string) error {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed || j.latest == MaxSequence {
		return ErrUnavailable
	}
	if version == "" || len(version) > 128 {
		return errors.New("invalid system version")
	}
	j.latest++
	e := Envelope{
		ID: uuid.New().String(), StreamID: j.id, Sequence: j.latest,
		Type: "system.started", Version: 1, Timestamp: timestamp.UTC(), Payload: Started{Version: version},
	}
	j.ring[(j.latest-1)%int64(len(j.ring))] = e
	for sub := range j.subs {
		select {
		case sub.queue <- e:
		default:
			j.remove(sub)
		}
	}
	return nil
}

func (j *Journal) Replay(streamID string, after *int64, limit int) (Page, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.replay(streamID, after, limit)
}

func (j *Journal) replay(streamID string, after *int64, limit int) (Page, error) {
	if limit < 1 || limit > MaxRetention || (after != nil && (*after < 0 || *after > MaxSequence)) {
		return Page{}, ErrCursor
	}
	oldest := max(1, j.latest-int64(len(j.ring))+1)
	cursor := oldest - 1
	if after != nil {
		cursor = *after
	}
	if (streamID != "" && streamID != j.id) || cursor < oldest-1 || cursor > j.latest {
		return Page{}, ErrReset
	}
	end := min(j.latest, cursor+int64(limit))
	page := Page{StreamID: j.id, OldestSequence: oldest, LatestSequence: j.latest,
		Events: make([]Envelope, 0, end-cursor), HasMore: end < j.latest}
	if j.latest == 0 {
		page.OldestSequence = 0
	}
	for seq := cursor + 1; seq <= end; seq++ {
		page.Events = append(page.Events, j.ring[(seq-1)%int64(len(j.ring))])
	}
	return page, nil
}

func (j *Journal) Subscribe(streamID string, after *int64) (Page, *Subscription, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.closed || len(j.subs) >= MaxSubscribers {
		return Page{}, nil, ErrUnavailable
	}
	page, err := j.replay(streamID, after, len(j.ring))
	if err != nil {
		return Page{}, nil, err
	}
	queue, done := make(chan Envelope, queueSize), make(chan struct{})
	sub := &Subscription{Events: queue, Done: done, queue: queue, done: done}
	j.subs[sub] = struct{}{}
	return page, sub, nil
}

func (j *Journal) Unsubscribe(sub *Subscription) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.remove(sub)
}

func (j *Journal) remove(sub *Subscription) {
	if _, ok := j.subs[sub]; ok {
		delete(j.subs, sub)
		close(sub.done)
	}
}

func (j *Journal) Close() {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.closed = true
	for sub := range j.subs {
		j.remove(sub)
	}
}
