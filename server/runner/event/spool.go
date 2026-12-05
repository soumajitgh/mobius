// Package event persists and serves Runner source events.
package event

import (
	"bufio"
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/soumajitgh/mobius/server/runner/protocol"
	"golang.org/x/sys/unix"
)

const (
	DefaultSpoolBytes = 32 << 20
	ReplayBatch       = 100
	maxTurns          = 4096
	terminalReserve   = 64 << 10
	maxRecordBytes    = protocol.MaxEventBytes + 256
	maxCheckpoint     = 2 << 20
)

var (
	ErrUnavailable = errors.New("event spool unavailable")
	ErrFull        = errors.New("event spool admission limit reached")
	ErrConflict    = errors.New("conflicting turn identity")
	ErrCursor      = errors.New("event cursor outside retained history")
	ErrSubscriber  = errors.New("event subscriber already connected")
)

type turnEntry struct {
	Turn   protocol.Turn `json:"turn"`
	Digest string        `json:"digest"`
}

type record struct {
	Event  protocol.Event `json:"event"`
	Digest string         `json:"digest,omitempty"`
}

type checkpoint struct {
	Epoch   string               `json:"epoch"`
	Ack     uint64               `json:"ack"`
	High    uint64               `json:"high"`
	Turns   map[string]turnEntry `json:"turns"`
	Session string               `json:"session,omitempty"`
}

type Service struct {
	mu                 sync.Mutex
	dir                string
	file, lock         *os.File
	id                 string
	generation         int64
	maxBytes, size     int64
	checkpoint         checkpoint
	high               uint64
	records            []record
	turns              map[string]turnEntry
	session            string
	prior, fault       bool
	closed, subscriber bool
	changed            chan struct{}
}

func Open(root, id string, generation int64, maxBytes int64) (*Service, error) {
	if !filepath.IsAbs(root) || !protocol.ValidID(id) || generation < 1 ||
		maxBytes < 2*terminalReserve || maxBytes > 256<<20 {
		return nil, fmt.Errorf("%w: invalid spool configuration", ErrUnavailable)
	}
	parent := filepath.Join(root, id)
	dir := filepath.Join(parent, strconv.FormatInt(generation, 10))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, ErrUnavailable
	}
	// Persist the newly created generation and its containing directories.
	for _, path := range []string{parent, root, filepath.Dir(root), filepath.Dir(filepath.Dir(root))} {
		if err := syncDirectory(path); err != nil {
			return nil, ErrUnavailable
		}
	}
	s := &Service{dir: dir, id: id, generation: generation, maxBytes: maxBytes, changed: make(chan struct{})}
	lock, err := os.OpenFile(filepath.Join(dir, "writer.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, ErrUnavailable
	}
	s.lock = lock
	if err := unix.Flock(int(lock.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = lock.Close()
		return nil, fmt.Errorf("%w: generation already has a writer", ErrUnavailable)
	}
	if err := s.clearInterruptedWrites(); err != nil {
		_ = s.Close()
		return nil, ErrUnavailable
	}
	if err := s.load(); err != nil {
		_ = s.Close()
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	entries, err := os.ReadDir(parent)
	if err != nil {
		_ = s.Close()
		return nil, ErrUnavailable
	}
	for _, entry := range entries {
		if entry.IsDir() && entry.Name() != filepath.Base(dir) {
			info, err := os.Stat(filepath.Join(parent, entry.Name(), "events.jsonl"))
			if err == nil && info.Size() > 0 {
				s.prior = true
				break
			}
		}
	}
	for id, entry := range s.turns {
		if entry.Turn.Status == "accepted" || entry.Turn.Status == "started" {
			if _, err := s.append(EventTurn("turn.unknown", id, protocol.TurnOutcome{Failure: "runner_restarted"}), "", true); err != nil {
				_ = s.Close()
				return nil, err
			}
		}
	}
	return s, nil
}

func (s *Service) clearInterruptedWrites() error {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".events.jsonl-") || strings.HasPrefix(entry.Name(), ".checkpoint.json-") {
			if err := os.Remove(filepath.Join(s.dir, entry.Name())); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Service) load() error {
	path := filepath.Join(s.dir, "checkpoint.json")
	var err error
	s.file, err = os.OpenFile(filepath.Join(s.dir, "events.jsonl"), os.O_RDWR|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return errors.New("open journal")
	}
	file, err := os.Open(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		info, statErr := s.file.Stat()
		if statErr != nil || info.Size() != 0 {
			return errors.New("checkpoint missing for a nonempty journal")
		}
		s.checkpoint = checkpoint{Epoch: uuid.NewString(), Turns: make(map[string]turnEntry)}
		if err := writeAtomic(s.dir, "checkpoint.json", func(w io.Writer) error {
			return json.NewEncoder(w).Encode(s.checkpoint)
		}); err != nil {
			return errors.New("initialize event checkpoint")
		}
	case err != nil:
		return errors.New("open event checkpoint")
	default:
		raw, readErr := io.ReadAll(io.LimitReader(file, maxCheckpoint+1))
		_ = file.Close()
		if readErr != nil || len(raw) > maxCheckpoint || json.Unmarshal(raw, &s.checkpoint) != nil {
			return errors.New("invalid event checkpoint")
		}
	}
	cp := s.checkpoint
	if _, err := uuid.Parse(cp.Epoch); err != nil || cp.Ack > cp.High || cp.Turns == nil || len(cp.Turns) > maxTurns ||
		(cp.Session != "" && !protocol.ValidID(cp.Session)) {
		return errors.New("invalid event checkpoint")
	}
	for id, entry := range cp.Turns {
		if !protocol.ValidID(id) || id != entry.Turn.TurnID || !validDigest(entry.Digest) ||
			entry.Turn.AcceptedSequence == 0 || entry.Turn.AcceptedSequence > cp.Ack || !validStatus(entry.Turn.Status) {
			return errors.New("invalid turn checkpoint")
		}
	}
	s.turns, s.session, s.high = maps.Clone(cp.Turns), cp.Session, cp.Ack
	reader := bufio.NewReaderSize(s.file, maxRecordBytes+1)
	var previous uint64
	for {
		line, err := reader.ReadSlice('\n')
		if errors.Is(err, io.EOF) {
			if len(line) > 0 {
				if s.high < cp.High || s.file.Truncate(s.size) != nil || s.file.Sync() != nil {
					return errors.New("cannot recover incomplete journal record")
				}
			}
			break
		}
		if err != nil || len(line) > maxRecordBytes {
			return errors.New("invalid journal frame")
		}
		s.size += int64(len(line))
		if s.size > 256<<20 {
			return errors.New("journal size exceeds recovery limit")
		}
		var item record
		if json.Unmarshal(line, &item) != nil || !s.validRecord(item) {
			return errors.New("invalid event journal record")
		}
		seq := item.Event.SourceSequence
		if previous != 0 && seq != previous+1 {
			return errors.New("noncontiguous event journal")
		}
		previous = seq
		s.records = append(s.records, item)
		if seq <= cp.Ack {
			continue
		}
		if seq != s.high+1 || apply(s.turns, &s.session, item) != nil {
			return errors.New("event journal state mismatch")
		}
		s.high = seq
	}
	if s.high < cp.High {
		return errors.New("event journal ends before checkpoint high-water mark")
	}
	if s.size > s.maxBytes-terminalReserve && cp.Ack > 0 {
		if err := s.compact(); err != nil {
			return err
		}
	}
	return nil
}

func EventTurn(kind, id string, payload any) protocol.Event {
	body, err := json.Marshal(payload)
	if err != nil {
		// Publish rejects the missing payload.
		body = nil
	}
	return protocol.Event{Type: kind, TurnID: id, Payload: body}
}

func relatedTurn(kind string) bool {
	switch kind {
	case "turn.accepted", "turn.started", "turn.completed", "turn.interrupted", "turn.failed", "turn.unknown":
		return true
	}
	return false
}

func (s *Service) validRecord(r record) bool {
	e := r.Event
	return e.SandboxID == s.id && e.Generation == s.generation && e.SourceEpoch == s.checkpoint.Epoch &&
		e.SchemaVersion == protocol.EventSchemaVersion && e.SourceSequence > 0 && !e.OccurredAt.IsZero() && validType(e.Type) &&
		len(e.Payload) > 0 && e.Payload[0] == '{' && len(e.Payload) <= protocol.MaxEventBytes &&
		(e.TurnID == "" || protocol.ValidID(e.TurnID)) && (!relatedTurn(e.Type) || e.TurnID != "") &&
		((e.Type == "turn.accepted" && validDigest(r.Digest)) || (e.Type != "turn.accepted" && r.Digest == ""))
}

func validType(kind string) bool {
	if relatedTurn(kind) {
		return true
	}
	switch kind {
	case "agent.initialized", "agent.failed", "agent.stopped", "session.ready", "session.resumed",
		"message.delta", "tool.started", "tool.updated", "tool.completed", "tool.failed",
		"approval.requested", "approval.resolved", "usage.updated", "system.warning", "system.error":
		return true
	}
	return false
}

func validDigest(value string) bool {
	if len(value) != 64 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func validStatus(status string) bool {
	return relatedTurn("turn." + status)
}

func apply(turns map[string]turnEntry, session *string, r record) error {
	e := r.Event
	entry, exists := turns[e.TurnID]
	switch {
	case e.Type == "turn.accepted":
		if exists || len(turns) >= maxTurns {
			return ErrConflict
		}
		turns[e.TurnID] = turnEntry{Digest: r.Digest, Turn: protocol.Turn{
			TurnID: e.TurnID, Status: "accepted", AcceptedSequence: e.SourceSequence,
		}}
	case relatedTurn(e.Type):
		if !exists || (entry.Turn.Status != "accepted" && entry.Turn.Status != "started") {
			return ErrConflict
		}
		status := e.Type[len("turn."):]
		if status == "started" && entry.Turn.Status != "accepted" {
			return ErrConflict
		}
		var result protocol.TurnOutcome
		if err := json.Unmarshal(e.Payload, &result); err != nil || len(result.StopReason) > 128 {
			return ErrConflict
		}
		entry.Turn.Status, entry.Turn.StopReason = status, result.StopReason
		turns[e.TurnID] = entry
	case e.Type == "session.ready" || e.Type == "session.resumed":
		var value protocol.Session
		if json.Unmarshal(e.Payload, &value) != nil || !protocol.ValidID(value.NativeID) ||
			(*session != "" && value.NativeID != *session) {
			return ErrConflict
		}
		*session = value.NativeID
	}
	return nil
}

func (s *Service) append(e protocol.Event, digest string, critical bool) (protocol.Event, error) {
	if s.closed || s.fault || s.high == ^uint64(0) {
		return protocol.Event{}, ErrUnavailable
	}
	e.SandboxID, e.Generation, e.SourceEpoch = s.id, s.generation, s.checkpoint.Epoch
	e.SourceSequence, e.SchemaVersion, e.OccurredAt = s.high+1, protocol.EventSchemaVersion, time.Now().UTC()
	item := record{Event: e, Digest: digest}
	raw, err := json.Marshal(e)
	if err != nil || len(raw) > protocol.MaxEventBytes || !s.validRecord(item) {
		return protocol.Event{}, ErrFull
	}
	line, err := json.Marshal(item)
	if err != nil {
		return protocol.Event{}, ErrUnavailable
	}
	line = append(line, '\n')
	limit := s.maxBytes - terminalReserve
	if critical {
		limit = s.maxBytes
	}
	if s.size+int64(len(line)) > limit && s.checkpoint.Ack > 0 {
		if err := s.compact(); err != nil {
			s.fail()
			return protocol.Event{}, ErrUnavailable
		}
	}
	if s.size+int64(len(line)) > limit {
		return protocol.Event{}, ErrFull
	}
	// These state changes are private until Sync succeeds. On an ambiguous
	// write the generation stops admitting work and reloads the journal on restart.
	prior := s.turns[e.TurnID]
	session := s.session
	if err := apply(s.turns, &s.session, item); err != nil {
		return protocol.Event{}, err
	}
	if n, err := s.file.Write(line); err != nil || n != len(line) || s.file.Sync() != nil {
		if prior.Digest != "" {
			s.turns[e.TurnID] = prior
		} else {
			delete(s.turns, e.TurnID)
		}
		s.session = session
		s.fail()
		return protocol.Event{}, ErrUnavailable
	}
	s.high, s.size = e.SourceSequence, s.size+int64(len(line))
	s.records = append(s.records, item)
	s.signal()
	return e, nil
}

func (s *Service) Publish(e protocol.Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	critical := relatedTurn(e.Type) && e.Type != "turn.accepted" && e.Type != "turn.started" ||
		e.Type == "agent.failed" || e.Type == "agent.stopped"
	_, err := s.append(e, "", critical)
	return err
}

func (s *Service) Lookup(id, digest string) (protocol.Turn, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.lookup(id, digest)
}

func (s *Service) lookup(id, digest string) (protocol.Turn, bool, error) {
	entry, exists := s.turns[id]
	if exists && digest != "" && entry.Digest != digest {
		return protocol.Turn{}, true, ErrConflict
	}
	return entry.Turn, exists, nil
}

func (s *Service) Accept(id, digest string) (protocol.Turn, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if old, ok, err := s.lookup(id, digest); ok {
		return old, err
	}
	if len(s.turns) >= maxTurns {
		return protocol.Turn{}, ErrFull
	}
	if _, err := s.append(EventTurn("turn.accepted", id, struct{}{}), digest, false); err != nil {
		return protocol.Turn{}, err
	}
	return s.turns[id].Turn, nil
}

func (s *Service) Session() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.session
}

func (s *Service) Status() protocol.Stream {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status()
}

func (s *Service) status() protocol.Stream {
	return protocol.Stream{SandboxID: s.id, Generation: s.generation, SourceEpoch: s.checkpoint.Epoch,
		Acknowledged: s.checkpoint.Ack, HighWater: s.high, Bytes: s.size, PriorRecovery: s.prior,
		Blocked: s.closed || s.fault || s.size >= s.maxBytes-terminalReserve || len(s.turns) >= maxTurns}
}

func (s *Service) Acknowledge(cursor protocol.Cursor) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed || s.fault {
		return ErrUnavailable
	}
	if cursor.Generation != s.generation || cursor.SourceEpoch != s.checkpoint.Epoch || cursor.SourceSequence > s.high {
		return ErrCursor
	}
	if cursor.SourceSequence <= s.checkpoint.Ack {
		return nil
	}
	next := s.checkpoint
	next.Turns = maps.Clone(next.Turns)
	next.High = s.high
	for _, r := range s.records {
		if seq := r.Event.SourceSequence; seq > next.Ack && seq <= cursor.SourceSequence {
			if apply(next.Turns, &next.Session, r) != nil {
				s.fail()
				return ErrUnavailable
			}
		}
	}
	next.Ack = cursor.SourceSequence
	if err := writeAtomic(s.dir, "checkpoint.json", func(w io.Writer) error {
		return json.NewEncoder(w).Encode(next)
	}); err != nil {
		s.fail()
		return ErrUnavailable
	}
	s.checkpoint = next
	if next.Ack == s.high || s.size >= s.maxBytes/2 {
		if err := s.compact(); err != nil {
			s.fail()
			return ErrUnavailable
		}
	}
	s.signal()
	return nil
}

func (s *Service) compact() error {
	first := 0
	for first < len(s.records) && s.records[first].Event.SourceSequence <= s.checkpoint.Ack {
		first++
	}
	if first == 0 {
		return nil
	}
	var size int64
	err := writeAtomic(s.dir, "events.jsonl", func(w io.Writer) error {
		for _, item := range s.records[first:] {
			raw, err := json.Marshal(item)
			if err != nil {
				return err
			}
			n, err := w.Write(append(raw, '\n'))
			if err != nil || n != len(raw)+1 {
				return errors.Join(err, io.ErrShortWrite)
			}
			size += int64(n)
		}
		return nil
	})
	if err != nil {
		return err
	}
	file, err := os.OpenFile(filepath.Join(s.dir, "events.jsonl"), os.O_RDWR|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	_ = s.file.Close()
	s.file, s.size = file, size
	clear(s.records[:first])
	s.records = s.records[first:]
	return nil
}

func (s *Service) Subscribe(c *protocol.Cursor) (*Subscription, protocol.Stream, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	info := s.status()
	if s.closed || s.fault {
		return nil, info, ErrUnavailable
	}
	after := s.checkpoint.Ack
	if c != nil {
		after = c.SourceSequence
		if c.Generation != s.generation || c.SourceEpoch != s.checkpoint.Epoch || after < s.checkpoint.Ack || after > s.high {
			return nil, info, ErrCursor
		}
	}
	if s.subscriber {
		return nil, info, ErrSubscriber
	}
	s.subscriber = true
	return &Subscription{s: s, after: after, done: make(chan struct{})}, info, nil
}

type Subscription struct {
	s     *Service
	mu    sync.Mutex
	after uint64
	once  sync.Once
	done  chan struct{}
}

func (sub *Subscription) Next(ctx context.Context) ([]protocol.Event, error) {
	sub.mu.Lock()
	defer sub.mu.Unlock()
	s := sub.s
	for {
		select {
		case <-sub.done:
			return nil, ErrUnavailable
		default:
		}
		s.mu.Lock()
		changed := s.changed
		if s.closed || s.fault {
			s.mu.Unlock()
			return nil, ErrUnavailable
		}
		if sub.after < s.checkpoint.Ack {
			s.mu.Unlock()
			return nil, ErrCursor
		}
		if sub.after < s.high {
			var result []protocol.Event
			var size int
			for _, r := range s.records {
				if r.Event.SourceSequence > sub.after {
					e := r.Event
					if size+len(e.Payload) > 1<<20 {
						break
					}
					size += len(e.Payload)
					e.Payload = bytes.Clone(e.Payload)
					result = append(result, e)
					if len(result) == ReplayBatch {
						break
					}
				}
			}
			s.mu.Unlock()
			if len(result) == 0 {
				return nil, ErrUnavailable
			}
			sub.after = result[len(result)-1].SourceSequence
			return result, nil
		}
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-sub.done:
			return nil, ErrUnavailable
		case <-changed:
		}
	}
}

func (sub *Subscription) Close() {
	sub.once.Do(func() {
		sub.s.mu.Lock()
		close(sub.done)
		sub.s.subscriber = false
		sub.s.mu.Unlock()
	})
}

func (s *Service) fail() { s.fault = true; s.signal() }

func (s *Service) signal() {
	close(s.changed)
	s.changed = make(chan struct{})
}

func (s *Service) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	s.signal()
	var err error
	if s.file != nil {
		err = s.file.Close()
	}
	return errors.Join(err, s.lock.Close())
}

func syncDirectory(dir string) error {
	file, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer file.Close()
	return file.Sync()
}

func writeAtomic(dir, name string, write func(io.Writer) error) error {
	file, err := os.CreateTemp(dir, "."+name+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	err = write(file)
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	if err := os.Rename(file.Name(), filepath.Join(dir, name)); err != nil {
		return err
	}
	return syncDirectory(dir)
}
