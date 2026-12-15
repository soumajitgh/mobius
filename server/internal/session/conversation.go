package session

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/soumajitgh/mobius/server/internal/llm"
	"github.com/soumajitgh/mobius/server/internal/nanoid"
	"github.com/soumajitgh/mobius/server/internal/runner/protocol"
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
	taskID string
	kill   context.CancelFunc
	done   chan struct{}

	mu        sync.Mutex
	host      *host
	cancelled bool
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
	if t.cancelled {
		t.mu.Unlock()
		return
	}
	t.cancelled = true
	h := t.host
	t.mu.Unlock()
	if h != nil {
		go func() { _ = h.send(protocol.Command{Type: protocol.CommandCancel}) }()
	}
	time.AfterFunc(cancelTimeout, t.kill)
}

// attach records the host the turn runs on. It returns false when the turn
// was cancelled before it reached the harness.
func (t *turn) attach(h *host) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.host = h
	return !t.cancelled
}

func (t *turn) wasCancelled() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.cancelled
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

func (m *Manager) sendMessage(ctx context.Context, id string, input MessageInput, task *queuedTask) error {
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
		if err := m.claimTask(ctx, task); err != nil {
			return err
		}
	}
	if _, err := m.record(ctx, id, Event{
		Type: EventUserMessage, ItemID: "user-" + nanoid.New(),
		Text: text, References: refs, Images: images,
	}); err != nil {
		return err
	}
	if _, err := m.record(ctx, id, Event{Type: EventTurnStarted, Profile: ref}); err != nil {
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
	t := &turn{kill: kill, done: make(chan struct{}), pending: map[string]pendingRequest{}}
	if task != nil {
		t.taskID = task.id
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

// SetProfile switches the session to another LLM profile of its owner. The
// next turn runs on it. It returns ErrBusy while the session starts, runs a
// turn or switches, and ErrInvalid for a profile the harness cannot run.
func (m *Manager) SetProfile(ctx context.Context, id, profileID string) error {
	if !llm.ValidID(profileID) {
		return fmt.Errorf("%w: choose an LLM profile", ErrInvalid)
	}
	s, err := m.Get(ctx, id)
	if err != nil {
		return err
	}
	if s.ProfileID == profileID {
		return nil
	}
	resolved, err := m.profiles.ResolveProfile(ctx, s.OwnerID, profileID)
	if err != nil {
		return fmt.Errorf("%w: the LLM profile is unavailable", ErrInvalid)
	}
	h, err := m.harnessFor(*s)
	if err != nil {
		return err
	}
	if err := h.Supports(resolved.Connection.Metadata, resolved.Profile); err != nil {
		return fmt.Errorf("%w: %s", ErrInvalid, err.Error())
	}
	launch, err := h.Launch(resolved, LaunchOptions{Approval: s.Approval})
	if err != nil {
		return fmt.Errorf("%w: the LLM profile cannot run in a sandbox: %s", ErrInvalid, err.Error())
	}
	return m.reconfigure(ctx, id, launch, "profile_id", profileID, Event{Type: EventProfileChanged, Profile: profileRef(resolved)})
}

// SetApproval changes when the session's harness asks before acting. The
// next turn runs with it. It returns ErrBusy as SetProfile does.
func (m *Manager) SetApproval(ctx context.Context, id string, approval Approval) error {
	if !approval.valid() {
		return fmt.Errorf("%w: unknown approval policy", ErrInvalid)
	}
	s, err := m.Get(ctx, id)
	if err != nil {
		return err
	}
	if s.Approval == approval {
		return nil
	}
	h, err := m.harnessFor(*s)
	if err != nil {
		return err
	}
	if err := h.Approves(approval); err != nil {
		return fmt.Errorf("%w: %s", ErrInvalid, err.Error())
	}
	s.Approval = approval
	launch, _, problem := m.harnessLaunch(ctx, *s)
	if problem != "" {
		// The profile cannot run now; the policy still applies once it can.
		launch = protocol.StartRequest{}
	}
	return m.reconfigure(ctx, id, launch, "approval", string(approval), Event{Type: EventApprovalChanged, Text: string(approval)})
}

// reconfigure changes one session setting between turns: it stores column
// = value, records e, and moves a running harness to launch, in place when
// only the model changes and by starting it again otherwise. An empty
// launch stops a running harness.
func (m *Manager) reconfigure(ctx context.Context, id string, launch protocol.StartRequest, column, value string, e Event) error {
	launch.Session = id
	m.mu.Lock()
	if m.ctx.Err() != nil {
		m.mu.Unlock()
		return errors.New("sessions are shutting down")
	}
	if m.busy(id) {
		m.mu.Unlock()
		return ErrBusy
	}
	m.switching[id] = true
	h := m.liveHost(id)
	m.holdHost(h)
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.switching, id)
		if current := m.liveHost(id); current != nil {
			m.armIdle(id, current)
		}
		m.mu.Unlock()
	}()

	// column is one of this package's constant names, never input.
	_, err := m.db.ExecContext(ctx, "UPDATE project_sessions SET "+column+"=?, updated_at=? WHERE id=?",
		value, formatTime(time.Now()), id)
	if err != nil {
		return err
	}
	if _, err := m.record(ctx, id, e); err != nil {
		return err
	}
	// Refresh any running web editor so it picks up the updated profile/model.
	m.closeEditor(id)
	if h == nil {
		return nil
	}
	m.mu.Lock()
	from := h.launch
	m.mu.Unlock()
	switch {
	case launch.Model != "" && liveSwitch(from, launch) && from.Model == launch.Model:
	case launch.Model != "" && liveSwitch(from, launch):
		m.setModel(id, h, launch)
	default:
		// The harness reads its configuration and key when it starts; the
		// next turn starts it again with the new launch.
		if m.dropHostIf(id, h) {
			m.wg.Add(1)
			go func() {
				defer m.wg.Done()
				h.stop()
			}()
		}
	}
	return nil
}

// harnessLaunch resolves the session's LLM profile into the harness launch, or
// returns the problem to show.
func (m *Manager) harnessLaunch(ctx context.Context, s Session) (protocol.StartRequest, *ProfileRef, string) {
	profile, err := m.profiles.ResolveProfile(ctx, s.OwnerID, s.ProfileID)
	if err != nil {
		if errors.Is(err, llm.ErrNotFound) {
			return protocol.StartRequest{}, nil, "This model is unavailable. Choose another model."
		}
		m.logger.Warnw("resolve session profile", "session", s.ID, "error", err)
		return protocol.StartRequest{}, &ProfileRef{ID: s.ProfileID}, "This model is unavailable. Choose another model."
	}
	h, err := m.harnessFor(s)
	if err != nil {
		return protocol.StartRequest{}, profileRef(profile), "The session's harness is unavailable on this server."
	}
	launch, err := h.Launch(profile, LaunchOptions{Approval: s.Approval})
	if err != nil {
		return protocol.StartRequest{}, profileRef(profile), "The session's LLM profile cannot run in a sandbox: " + err.Error() + "."
	}
	launch.Session = s.ID
	return launch, profileRef(profile), ""
}

func profileRef(p llm.ResolvedProfile) *ProfileRef {
	return &ProfileRef{ID: p.Profile.ID, Name: p.Profile.Name, Model: p.Profile.Model}
}

// turnHost returns a host running launch for the session, starting one when
// there is none or the profile changed since it started.
func (m *Manager) turnHost(ctx context.Context, s Session, launch protocol.StartRequest) (*host, string) {
	m.mu.Lock()
	h := m.liveHost(s.ID)
	var from protocol.StartRequest
	if h != nil {
		from = h.launch
	}
	m.mu.Unlock()
	if h != nil {
		switch {
		case liveSwitch(from, launch) && from.Model == launch.Model:
			return h, ""
		case liveSwitch(from, launch):
			m.setModel(s.ID, h, launch)
			m.mu.Lock()
			current := m.liveHost(s.ID)
			m.mu.Unlock()
			if current == h {
				return h, ""
			}
		default:
			// The profile was edited since the harness started.
			if m.dropHostIf(s.ID, h) {
				h.stop()
			}
		}
	}
	start, cancel := context.WithTimeout(ctx, startTimeout)
	defer cancel()
	h, ready, problem := m.startHost(start, s, launch)
	if problem != "" {
		return nil, problem
	}
	if ready.Harness != s.Harness || ready.HarnessSession != s.HarnessSessionID || ready.Commands != nil || ready.PromptCapabilities != nil {
		m.noteHarnessReady(context.WithoutCancel(ctx), s.ID, ready)
	}
	m.mu.Lock()
	m.adoptHost(s.ID, s.ProjectID, h)
	m.holdHost(h)
	m.mu.Unlock()
	return h, ""
}

// runTurn sends the message to the session's harness and records what it
// reports until the turn ends.
func (m *Manager) runTurn(ctx context.Context, s Session, t *turn, state *turnState, launch protocol.StartRequest, text string, refs []FileReference, images []ImageAttachment) {
	h, problem := m.turnHost(ctx, s, launch)
	if problem != "" {
		if t.wasCancelled() {
			state.ended, state.stopReason = true, "cancelled"
			return
		}
		state.problem = problem
		return
	}
	if !t.attach(h) {
		state.ended, state.stopReason = true, "cancelled"
		return
	}
	ended := make(chan struct{})
	h.setSink(func(e protocol.Event) {
		if state.ended {
			return
		}
		state.handle(e)
		if state.ended {
			close(ended)
		}
	})
	// Clearing the sink waits for an event being handled, so the turn's
	// state is settled before it is recorded.
	defer h.setSink(nil)
	cmd := protocol.Command{
		Type:       protocol.CommandPrompt,
		Text:       text,
		References: referencesToProtocol(refs),
		Images:     imagesToProtocol(images),
	}
	if err := h.send(cmd); err != nil {
		h.setSink(nil)
		<-h.done
		state.problem = m.hostProblem(ctx, s, h.exit, "turn")
		return
	}
	select {
	case <-ended:
	case <-h.done:
		h.setSink(nil)
		if !state.ended {
			state.problem = m.hostProblem(ctx, s, h.exit, "turn")
		}
	case <-ctx.Done():
		h.setSink(nil)
		// The harness did not end the turn in time; start it afresh next time.
		if m.dropHostIf(s.ID, h) {
			h.kill()
		}
		switch {
		case state.ended:
		case t.wasCancelled():
			state.ended, state.stopReason = true, "cancelled"
		case m.ctx.Err() != nil:
			state.problem = "The server stopped during this turn."
		default:
			state.problem = fmt.Sprintf("The turn did not finish within %s.", turnTimeout)
		}
	}
}

// finishTurn records how the turn ended and frees the session for the next
// one. It holds m.mu while it records, so a new turn's events never come
// before this one's end.
func (m *Manager) finishTurn(id string, state *turnState) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(m.ctx), 10*time.Second)
	defer cancel()
	state.flush()
	state.settleTools()
	state.settleRequests()
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.turns, id)
	if h := m.liveHost(id); h != nil {
		m.armIdle(id, h)
	}
	if state.problem != "" {
		m.recordOrLog(ctx, id, Event{Type: EventError, Text: state.problem})
		state.stopReason = "error"
	}
	m.recordOrLog(ctx, id, Event{Type: EventTurnEnded, StopReason: state.stopReason})
	switch state.stopReason {
	case "cancelled":
		// The user stopped it; there is nothing to tell them.
	case "error":
		m.notify(state.session, NotifyTurnFailed, "The turn failed.")
	default:
		m.notify(state.session, NotifyTurnEnded, "The agent finished.")
		m.launchPRSync(state.session)
	}
}

// turnState folds a turn's runner events into transcript events.
type turnState struct {
	m       *Manager
	session Session
	// prefix keeps the turn's item IDs apart from other turns'.
	prefix string

	// The message or thought that chunks currently extend.
	item     string
	itemType EventType
	text     strings.Builder

	tools map[string]*toolState
	// requests holds unanswered permission requests by item ID.
	requests map[string]Event
	turn     *turn

	ended      bool
	stopReason string
	problem    string
}

// toolState is what the log holds of one tool call. Like OpenHands, the log
// keeps a call's first state and its final one; the progress between them
// reaches clients as transient events only, since each repeats the whole
// output so far.
type toolState struct {
	last   ToolCall
	stored bool
	final  bool
	// dirty marks progress the log does not hold.
	dirty bool
}

func (st *turnState) handle(e protocol.Event) {
	ctx := context.WithoutCancel(st.m.ctx)
	id := st.session.ID
	switch e.Type {
	case protocol.EventChunk:
		typ := EventAgentMessage
		if e.Kind == protocol.ChunkThought {
			typ = EventAgentThought
		}
		item := st.prefix + e.Item
		if item != st.item || typ != st.itemType {
			st.flush()
			st.item, st.itemType = item, typ
		}
		if st.text.Len() < maxStoredText {
			st.text.WriteString(e.Text)
		}
		st.m.publish(id, Event{Type: typ, ItemID: item, Text: e.Text, Delta: true, Time: time.Now().UTC()})
	case protocol.EventToolCall:
		st.flush()
		if e.Tool == nil {
			return
		}
		item, call := st.prefix+e.Item, toolCall(*e.Tool)
		ts := st.tools[item]
		if ts == nil {
			ts = &toolState{}
			st.tools[item] = ts
		}
		if ts.final {
			return
		}
		ts.last = *call
		if !ts.stored || toolFinished(call.Status) {
			ts.stored, ts.final, ts.dirty = true, toolFinished(call.Status), false
			st.m.recordOrLog(ctx, id, Event{Type: EventToolCall, ItemID: item, Tool: call})
			return
		}
		ts.dirty = true
		st.m.publish(id, Event{Type: EventToolCall, ItemID: item, Tool: call, Transient: true, Time: time.Now().UTC()})
	case protocol.EventPlan:
		st.flush()
		plan := make([]PlanEntry, 0, len(e.Plan))
		for _, p := range e.Plan {
			plan = append(plan, PlanEntry{Content: p.Content, Status: p.Status, Priority: p.Priority})
		}
		st.m.recordOrLog(ctx, id, Event{Type: EventPlan, ItemID: st.prefix + e.Item, Plan: plan})
	case protocol.EventPermissionRequested:
		st.flush()
		item := st.prefix + e.Item
		request := Event{Type: EventPermissionRequested, ItemID: item, Permission: &Permission{}}
		if e.Tool != nil {
			request.Tool = toolCall(*e.Tool)
		}
		for _, o := range e.Options {
			request.Permission.Options = append(request.Permission.Options, PermissionOption{ID: o.ID, Name: o.Name, Kind: o.Kind})
		}
		st.requests[item] = request
		st.turn.mu.Lock()
		st.turn.pending[item] = pendingRequest{runnerItem: e.Item, options: request.Permission.Options}
		st.turn.mu.Unlock()
		st.m.recordOrLog(ctx, id, request)
		st.m.notify(st.session, NotifyApproval, "The agent is waiting for your approval.")
	case protocol.EventPermissionResolved:
		st.resolve(st.prefix+e.Item, e.Option, e.Outcome == "cancelled")
	case protocol.EventTurnEnded:
		st.flush()
		st.ended = true
		if e.Error != "" {
			st.problem = "The turn failed: " + e.Error
		} else {
			st.stopReason = e.StopReason
		}
	}
}

// flush stores the message or thought the chunks built, which replaces its
// streamed copy on every page.
func (st *turnState) flush() {
	if st.item == "" {
		return
	}
	text := strings.ToValidUTF8(st.text.String(), "�")
	if len(text) > maxStoredText {
		cut := maxStoredText
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		text = text[:cut]
	}
	st.m.recordOrLog(context.WithoutCancel(st.m.ctx), st.session.ID, Event{Type: st.itemType, ItemID: st.item, Text: text})
	st.item, st.itemType = "", ""
	st.text.Reset()
}

// settleTools stores the last state of tool calls that never finished. A turn
// that did not end normally leaves them failed.
func (st *turnState) settleTools() {
	normal := st.ended && st.problem == "" && st.stopReason != "cancelled"
	for item, ts := range st.tools {
		if ts.final {
			continue
		}
		call := ts.last
		if !normal {
			call.Status = ToolFailed
		} else if !ts.dirty {
			continue
		}
		st.m.recordOrLog(context.WithoutCancel(st.m.ctx), st.session.ID, Event{Type: EventToolCall, ItemID: item, Tool: &call})
	}
}

// resolve records the answer to a permission request. The resolved event
// keeps the request's tool and options, so it replaces the request whole.
func (st *turnState) resolve(item, selected string, cancelled bool) {
	request, ok := st.requests[item]
	if !ok {
		return
	}
	delete(st.requests, item)
	st.turn.mu.Lock()
	delete(st.turn.pending, item)
	st.turn.mu.Unlock()
	permission := &Permission{Options: request.Permission.Options, Selected: selected, Cancelled: cancelled || selected == ""}
	st.m.recordOrLog(context.WithoutCancel(st.m.ctx), st.session.ID, Event{
		Type: EventPermissionResolved, ItemID: item, Tool: request.Tool, Permission: permission,
	})
}

// settleRequests resolves the requests the turn ended without answering.
func (st *turnState) settleRequests() {
	for item := range st.requests {
		st.resolve(item, "", true)
	}
}

func toolCall(t protocol.ToolCall) *ToolCall {
	out := &ToolCall{Title: t.Title, Kind: t.Kind, Status: t.Status, Locations: t.Locations}
	for _, c := range t.Content {
		out.Content = append(out.Content, ToolContent{Type: c.Type, Text: c.Text, Path: c.Path, OldText: c.OldText, NewText: c.NewText})
	}
	return out
}

func (m *Manager) noteHarnessReady(ctx context.Context, id string, ready protocol.Event) {
	now := time.Now().UTC()
	var cmds []AvailableCommand
	if ready.Commands != nil {
		cmds = commandsFromProtocol(ready.Commands)
	}
	if ready.PromptCapabilities != nil && ready.Commands != nil {
		caps := capabilitiesFromProtocol(*ready.PromptCapabilities)
		_, err := m.db.ExecContext(ctx,
			"UPDATE project_sessions SET harness=?, harness_session_id=?, commands_json=?, prompt_capabilities_json=?, updated_at=? WHERE id=?",
			ready.Harness, ready.HarnessSession, marshalJSONOr(cmds, "[]"), marshalJSONOr(caps, "{}"), formatTime(now), id)
		if err != nil {
			m.logger.Warnw("record session harness ready", "session", id, "error", err)
		}
		m.publish(id, Event{Type: EventCommandsUpdated, Transient: true, Commands: cmds, Time: now})
		m.publish(id, Event{Type: EventStatusChanged, Transient: true, Text: string(Ready), Time: now})
		return
	}
	if ready.PromptCapabilities != nil {
		caps := capabilitiesFromProtocol(*ready.PromptCapabilities)
		_, err := m.db.ExecContext(ctx,
			"UPDATE project_sessions SET harness=?, harness_session_id=?, prompt_capabilities_json=?, updated_at=? WHERE id=?",
			ready.Harness, ready.HarnessSession, marshalJSONOr(caps, "{}"), formatTime(now), id)
		if err != nil {
			m.logger.Warnw("record session harness capabilities", "session", id, "error", err)
		}
		m.publish(id, Event{Type: EventStatusChanged, Transient: true, Text: string(Ready), Time: now})
		return
	}
	_, err := m.db.ExecContext(ctx, "UPDATE project_sessions SET harness=?, harness_session_id=?, updated_at=? WHERE id=?",
		ready.Harness, ready.HarnessSession, formatTime(now), id)
	if err != nil {
		m.logger.Warnw("record session harness", "session", id, "error", err)
	}
}

func (m *Manager) noteCommands(id string, protoCmds []protocol.AvailableCommand) {
	cmds := commandsFromProtocol(protoCmds)
	now := time.Now().UTC()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(m.ctx), 5*time.Second)
	defer cancel()
	if err := updateSessionCommands(ctx, m.db, id, cmds, now); err != nil {
		m.logger.Warnw("record session commands", "session", id, "error", err)
	}
	m.publish(id, Event{Type: EventCommandsUpdated, Transient: true, Commands: cmds, Time: now})
}

func commandsFromProtocol(in []protocol.AvailableCommand) []AvailableCommand {
	out := make([]AvailableCommand, 0, len(in))
	for _, c := range in {
		out = append(out, AvailableCommand{
			Name:        c.Name,
			Description: c.Description,
			InputHint:   c.InputHint,
		})
	}
	return out
}

func capabilitiesFromProtocol(in protocol.PromptCapabilities) PromptCapabilities {
	return PromptCapabilities{
		Image:           in.Image,
		Audio:           in.Audio,
		EmbeddedContext: in.EmbeddedContext,
	}
}

func referencesToProtocol(in []FileReference) []protocol.FileReference {
	if len(in) == 0 {
		return nil
	}
	out := make([]protocol.FileReference, len(in))
	for i, r := range in {
		out[i] = protocol.FileReference{Path: r.Path, Kind: r.Kind}
	}
	return out
}

func imagesToProtocol(in []ImageAttachment) []protocol.ImageAttachment {
	if len(in) == 0 {
		return nil
	}
	out := make([]protocol.ImageAttachment, len(in))
	for i, img := range in {
		out[i] = protocol.ImageAttachment{
			ID:       img.ID,
			MimeType: img.MimeType,
			Filename: img.Filename,
			Name:     img.Name,
			Size:     img.Size,
			Width:    img.Width,
			Height:   img.Height,
		}
	}
	return out
}

// Running reports whether a turn runs in the session now.
func (m *Manager) Running(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, running := m.turns[id]
	return running
}
