package session

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/soumajitgh/mobius/apps/server/internal/modules/session/task"
	"github.com/soumajitgh/mobius/apps/server/internal/platform/nanoid"
	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
)

// A conversation follows the shape of an agent server such as OpenHands':
// the harness runs in the sandbox, kept open between turns by a session host,
// and the server keeps the authoritative, ordered event log. Clients replay
// that log and then follow live events, so the transcript never depends on
// the sandbox, and every client (the web dashboard now, the API later) sees
// the same events.
//
// The session's LLM profile is Mobius's, not the harness's: each turn builds
// the harness launch from the profile the session has now. A profile switch
// between turns changes the model in place when the harness allows it, and
// otherwise starts the harness again, which resumes the same conversation.

const (
	// turnTimeout bounds one turn, however many steps the agent takes.
	turnTimeout = time.Hour
	// cancelTimeout is how long a cancelled turn may take before the server
	// stops the harness.
	cancelTimeout = 30 * time.Second
	// maxEventLine bounds one line of runner output.
	maxEventLine = 8 << 20
	// maxStoredText bounds one stored message or thought.
	maxStoredText = 1 << 20
	// subscriberBuffer is how far a subscriber may fall behind before it is
	// dropped; it reconnects and catches up from the log.
	subscriberBuffer = 1024
)

// turn is a running turn of one session.
type turn struct {
	id     string
	taskID string
	kill   context.CancelFunc
	done   chan struct{}

	mu        sync.Mutex
	host      *host
	cancelled chan struct{}
	// pending holds the turn's unanswered permission requests by item ID.
	pending map[string]pendingRequest
}

// pendingRequest is a permission request waiting for an answer.
type pendingRequest struct {
	// runnerItem is the request's ID in the session host.
	runnerItem string
	options    []PermissionOption
}

// cancel asks the harness to stop the turn, and stops the harness if it has
// not after cancelTimeout.
func (t *turn) cancel() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.wasCancelled() {
		return
	}
	close(t.cancelled)
	time.AfterFunc(cancelTimeout, t.kill)
}

// attach records the host the turn runs on. It returns false when the turn
// was cancelled before it reached the harness.
func (t *turn) attach(h *host) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.host = h
	return !t.wasCancelled()
}

func (t *turn) wasCancelled() bool {
	select {
	case <-t.cancelled:
		return true
	default:
		return false
	}
}

// Transcript returns the session's stored events and whether a turn runs.
func (m *Manager) Transcript(ctx context.Context, id string) (Transcript, error) {
	if !validID(id) {
		return Transcript{}, ErrNotFound
	}
	events, err := loadEvents(ctx, m.db, id, 0)
	if err != nil {
		return Transcript{}, err
	}
	// A turn runs from its turn_started to its turn_ended, so the log itself
	// says whether one runs, consistently with the events returned.
	running := false
	for _, e := range events {
		switch e.Type {
		case EventTurnStarted:
			running = true
		case EventTurnEnded:
			running = false
		}
	}
	return Transcript{Events: events, Running: running}, nil
}

// busy reports whether the session is starting, running a turn or switching
// profiles. Callers hold m.mu.
func (m *Manager) busy(id string) bool {
	_, starting := m.starts[id]
	_, running := m.turns[id]
	return starting || running || m.switching[id]
}

// Send records the user's message and starts a turn with it. It returns
// ErrBusy while the session starts, runs a turn or switches profiles.
func (m *Manager) Send(ctx context.Context, id, text string) error {
	return m.SendMessage(ctx, id, MessageInput{Text: text})
}

// SendMessage records a user message with optional workspace file/directory
// references and uploaded image attachments, then starts a turn.
func (m *Manager) SendMessage(ctx context.Context, id string, input MessageInput) error {
	return m.sendMessage(ctx, id, input, nil)
}

func (m *Manager) sendMessage(ctx context.Context, id string, input MessageInput, task *task.Candidate) error {
	text := strings.TrimSpace(input.Text)
	refs, err := normalizeReferences(input.References)
	if err != nil {
		return err
	}
	s, err := m.Get(ctx, id)
	if err != nil {
		return err
	}
	if s.ProfileID == "" {
		return ErrProfileRequired
	}
	if s.Status != Ready {
		return ErrNotReady
	}
	images, err := m.resolveAttachments(ctx, id, input.AttachmentIDs)
	if err != nil {
		return err
	}
	if text == "" && len(refs) == 0 && len(images) == 0 {
		return fmt.Errorf("%w: the message is empty", ErrInvalid)
	}
	launch, ref, problem := m.harnessLaunch(ctx, *s)
	// Discovery can confirm a removal during this send. Reject before
	// recording the user message so the client can keep its draft.
	if ref == nil {
		return ErrProfileRequired
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.ctx.Err() != nil {
		return errors.New("sessions are shutting down")
	}
	if m.busy(id) {
		return ErrBusy
	}
	// Model discovery runs outside the lock. A concurrent PATCH can finish
	// during discovery, including a switch to stricter tool approvals.
	current, err := getSession(ctx, m.db, id)
	if err != nil {
		return err
	}
	if current.ProfileID == "" {
		return ErrProfileRequired
	}
	if current.Status != Ready {
		return ErrNotReady
	}
	if current.ProfileID != s.ProfileID || current.Approval != s.Approval {
		return ErrBusy
	}
	s = current
	if len(images) > 0 && m.liveHost(id) != nil && !s.PromptCapabilities.Image {
		return fmt.Errorf("%w: the active harness does not support image attachments", ErrUnsupportedCapability)
	}
	shouldName := false
	if m.namer != nil && s.Title == DefaultTitle {
		if hasMsgs, err := hasUserMessages(ctx, m.db, id); err == nil && !hasMsgs {
			shouldName = true
		}
	}
	if task != nil {
		if err := m.tasks.Claim(ctx, task); err != nil {
			return err
		}
	}
	turnID, _ := ctx.Value(turnKey{}).(string)
	if turnID == "" {
		turnID = nanoid.New()
	}
	if err := m.commitEvents(ctx, id, nil, &Event{Type: EventUserMessage, ItemID: "user-" + nanoid.New(), Text: text, References: refs, Images: images}, &Event{Type: EventTurnStarted, ItemID: turnID, Profile: ref}); err != nil {
		return err
	}
	if shouldName {
		nameSeed := text
		if nameSeed == "" && len(refs) > 0 {
			nameSeed = refs[0].Path
		} else if nameSeed == "" && len(images) > 0 {
			nameSeed = "Image attachment"
		}
		m.launchNaming(*s, nameSeed)
	}
	turnCtx, kill := context.WithTimeout(m.ctx, turnTimeout)
	t := &turn{id: turnID, kill: kill, done: make(chan struct{}), cancelled: make(chan struct{}), pending: map[string]pendingRequest{}}
	if task != nil {
		t.taskID = task.ID
	}
	m.turns[id] = t
	m.holdHost(m.hosts[id])
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer close(t.done)
		defer kill()
		state := &turnState{m: m, session: *s, turn: t, prefix: "t" + nanoid.New() + "-", tools: map[string]*toolState{}, requests: map[string]Event{}}
		defer m.finishTurn(id, state)
		if problem != "" {
			state.problem = problem
			return
		}
		m.runTurn(turnCtx, *s, t, state, launch, text, refs, images)
	}()
	return nil
}

// Commands returns the latest slash commands advertised by the session's harness.
func (m *Manager) Commands(ctx context.Context, id string) ([]AvailableCommand, error) {
	s, err := m.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if s.Commands == nil {
		return []AvailableCommand{}, nil
	}
	return s.Commands, nil
}

// Cancel stops the session's running turn, if there is one.
func (m *Manager) Cancel(_ context.Context, id string) error {
	m.mu.Lock()
	t := m.turns[id]
	m.mu.Unlock()
	if t != nil {
		t.cancel()
	}
	return nil
}

// ReplyPermission answers the running turn's permission request item with
// one of its options. It returns ErrInvalid when no such request waits or it
// does not offer the option.
func (m *Manager) ReplyPermission(_ context.Context, id, item, option string) error {
	m.mu.Lock()
	t := m.turns[id]
	m.mu.Unlock()
	if t == nil {
		return fmt.Errorf("%w: no permission request is waiting", ErrInvalid)
	}
	t.mu.Lock()
	req, ok := t.pending[item]
	h := t.host
	t.mu.Unlock()
	if !ok || h == nil {
		return fmt.Errorf("%w: no permission request is waiting", ErrInvalid)
	}
	offered := false
	for _, o := range req.options {
		offered = offered || o.ID == option
	}
	if !offered {
		return fmt.Errorf("%w: the request does not offer that answer", ErrInvalid)
	}
	// The answer reaches the log as permission_resolved from the harness.
	return h.send(protocol.Command{Type: protocol.CommandPermissionReply, Item: req.runnerItem, Option: option})
}
