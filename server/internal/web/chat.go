package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/soumajitgh/mobius/server/internal/session"
	"github.com/soumajitgh/mobius/server/internal/web/templates/pages"
)

const (
	// maxShownText bounds one message or tool output on the page.
	maxShownText = 64 << 10
	// maxMessage bounds a message the user sends, in bytes.
	maxMessage = 16 << 10
	// chatHeader marks the chat script's requests, which want a status code
	// instead of a redirect.
	chatHeader = "Mobius-Chat"

	streamHeartbeat    = 20 * time.Second
	streamWriteTimeout = 10 * time.Second
)

// chatView loads a ready session's transcript for its page.
func (a projectAdmin) chatView(r *http.Request, s *session.Session) (pages.ChatView, error) {
	view := pages.ChatView{Enabled: a.Conversations != nil}
	if !view.Enabled {
		return view, nil
	}
	transcript, err := a.Conversations.Transcript(r.Context(), s.ID)
	if err != nil {
		return view, err
	}
	view.Running = transcript.Running
	view.Items = chatItems(transcript.Events)
	for _, e := range transcript.Events {
		view.After = max(view.After, e.Seq)
	}
	return view, nil
}

// chatItems folds events into what the page shows: a later event for an item
// replaces the earlier one where the earlier one was.
func chatItems(events []session.Event) []pages.ChatItem {
	var items []pages.ChatItem
	at := map[string]int{}
	for _, e := range events {
		item, ok := chatItem(e)
		if !ok {
			continue
		}
		if i, seen := at[item.ID]; seen {
			items[i] = item
			continue
		}
		at[item.ID] = len(items)
		items = append(items, item)
	}
	return items
}

var unsafeID = regexp.MustCompile(`[^A-Za-z0-9_-]`)

// chatItemID is the page element ID of an event's item.
func chatItemID(e session.Event) string {
	if e.ItemID == "" {
		return fmt.Sprintf("chat-seq-%d", e.Seq)
	}
	return "chat-" + unsafeID.ReplaceAllString(e.ItemID, "_")
}

// chatItem returns how the page shows an event, or false when it shows
// nothing for it.
func chatItem(e session.Event) (pages.ChatItem, bool) {
	item := pages.ChatItem{ID: chatItemID(e), Text: clipText(e.Text)}
	switch e.Type {
	case session.EventUserMessage:
		item.Kind = pages.ChatUser
	case session.EventAgentMessage:
		item.Kind = pages.ChatAgent
		item.HTML = renderMarkdown(item.Text)
	case session.EventAgentThought:
		item.Kind = pages.ChatThought
		item.HTML = renderMarkdown(item.Text)
	case session.EventError:
		item.Kind = pages.ChatError
		if item.Text == "" {
			item.Text = "The harness stopped without saying why."
		}
	case session.EventPlan:
		item.Kind = pages.ChatPlan
		for _, entry := range e.Plan {
			item.Plan = append(item.Plan, pages.PlanStep{Content: entry.Content, Status: entry.Status, StatusLabel: planStatusLabel(entry.Status)})
		}
	case session.EventToolCall:
		if e.Tool == nil {
			return item, false
		}
		item.Kind = pages.ChatTool
		item.Tool = toolView(*e.Tool)
	case session.EventProfileChanged:
		item.Kind = pages.ChatTurn
		item.Text = "Switched to another LLM profile. The next message runs on it."
		if p := e.Profile; p != nil && p.Name != "" {
			label := p.Name
			if p.Model != "" && p.Model != p.Name {
				label += " · " + p.Model
			}
			item.Text = "Switched to " + label + ". The next message runs on it."
		}
	case session.EventApprovalChanged:
		item.Kind = pages.ChatTurn
		item.Text = approvalNote(session.Approval(e.Text))
	case session.EventPermissionRequested, session.EventPermissionResolved:
		if e.Permission == nil {
			return item, false
		}
		item.Kind = pages.ChatPermission
		item.Text = "The agent asks before it continues"
		if e.Tool != nil {
			item.Tool = toolView(*e.Tool)
			if e.Tool.Title != "" {
				item.Text = "The agent asks to run " + e.Tool.Title
			}
		}
		item.Permission = permissionView(e)
	case session.EventTurnEnded:
		item.Kind = pages.ChatTurn
		item.Text = turnNote(e.StopReason)
		if item.Text == "" {
			return item, false
		}
	default:
		return item, false
	}
	return item, true
}

func permissionView(e session.Event) pages.PermissionView {
	p := e.Permission
	view := pages.PermissionView{Item: e.ItemID, Pending: e.Type == session.EventPermissionRequested}
	for _, o := range p.Options {
		view.Options = append(view.Options, pages.PermissionChoice{ID: o.ID, Name: o.Name, Allows: o.Allows()})
		if o.ID == p.Selected {
			view.Allowed = o.Allows()
			view.Answer = "You answered: " + o.Name
		}
	}
	if !view.Pending && view.Answer == "" {
		view.Answer = "Not answered. The turn ended first."
	}
	return view
}

// approvalNote describes an approval policy in the transcript.
func approvalNote(a session.Approval) string {
	if a == session.ApprovalAsk {
		return "The agent now asks before running commands or editing files."
	}
	return "The agent now runs commands and edits files without asking."
}

func toolView(t session.ToolCall) pages.ToolView {
	view := pages.ToolView{
		Kind: t.Kind, KindLabel: toolKindLabel(t.Kind), Title: t.Title,
		Status: t.Status, StatusLabel: toolStatusLabel(t.Status),
	}
	// A diff names its own file.
	diffed := map[string]bool{}
	for _, c := range t.Content {
		if c.Type == session.ContentDiff {
			diffed[c.Path] = true
		}
	}
	for _, path := range t.Locations {
		if !diffed[path] {
			view.Locations = append(view.Locations, path)
		}
	}
	for _, c := range t.Content {
		switch c.Type {
		case session.ContentDiff:
			lines, cut := diffLines(c.OldText, c.NewText)
			for _, l := range lines {
				switch l.Op {
				case pages.DiffAdd:
					view.Added++
				case pages.DiffRemove:
					view.Removed++
				}
			}
			view.Outputs = append(view.Outputs, pages.ToolOutput{Type: pages.OutputDiff, Path: c.Path, Lines: lines, Truncated: cut, NewFile: c.OldText == ""})
		case session.ContentText, session.ContentTerminal:
			if c.Text == "" {
				continue
			}
			view.Outputs = append(view.Outputs, pages.ToolOutput{Type: pages.OutputText, Text: clipText(c.Text), Terminal: c.Type == session.ContentTerminal})
		}
	}
	view.Title = toolTitle(t, view)
	// The line already names the file it shows.
	kept := view.Locations[:0]
	for _, path := range view.Locations {
		if path != view.Title {
			kept = append(kept, path)
		}
	}
	view.Locations = kept
	return view
}

// toolTitle is what a tool call's line shows beside its kind. Harnesses often
// title a read or an edit with only the tool's name; the file it touches says
// more, and a command shows itself.
func toolTitle(t session.ToolCall, view pages.ToolView) string {
	title := strings.TrimSpace(t.Title)
	if title != "" && !strings.EqualFold(title, t.Kind) && !strings.EqualFold(title, view.KindLabel) {
		return title
	}
	for _, out := range view.Outputs {
		if out.Type == pages.OutputDiff && out.Path != "" {
			return out.Path
		}
	}
	if len(t.Locations) > 0 {
		return t.Locations[0]
	}
	if title != "" {
		return title
	}
	return view.KindLabel
}

func toolKindLabel(kind string) string {
	switch kind {
	case session.ToolRead:
		return "Read"
	case session.ToolEdit:
		return "Edit"
	case session.ToolDelete:
		return "Delete"
	case session.ToolMove:
		return "Move"
	case session.ToolSearch:
		return "Search"
	case session.ToolExecute:
		return "Run"
	case session.ToolThink:
		return "Think"
	case session.ToolFetch:
		return "Fetch"
	}
	return "Tool"
}

func toolStatusLabel(status string) string {
	switch status {
	case session.ToolPending:
		return "Waiting"
	case session.ToolInProgress:
		return "Running"
	case session.ToolCompleted:
		return "Done"
	case session.ToolFailed:
		return "Failed"
	}
	return "Unknown"
}

func planStatusLabel(status string) string {
	switch status {
	case session.PlanInProgress:
		return "In progress"
	case session.PlanCompleted:
		return "Done"
	}
	return "To do"
}

// turnNote explains a turn that ended for a reason other than finishing.
func turnNote(reason string) string {
	switch reason {
	case "", "end_turn", "error":
		// An error entry already explains a failed turn.
		return ""
	case "cancelled":
		return "Stopped."
	case "max_tokens":
		return "The harness reached the model's output limit."
	case "max_turn_requests":
		return "The harness reached its step limit for one message."
	case "refusal":
		return "The model refused to continue."
	}
	return "The turn ended: " + reason + "."
}

// clipText keeps a page fast when a harness reports a lot of output.
func clipText(s string) string {
	s = strings.ToValidUTF8(s, "�")
	if len(s) <= maxShownText {
		return s
	}
	cut := maxShownText
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "\n… (output shortened)"
}

// chatNotice explains why a message from a form without the chat script
// was refused.
func chatNotice(code string) string {
	switch code {
	case "empty":
		return "Write a message first."
	case "long":
		return fmt.Sprintf("Messages can be at most %d KiB.", maxMessage>>10)
	case "busy":
		return "The agent is still working. Stop it or wait for it to finish."
	case "unavailable":
		return "This session can't take messages right now."
	case "failed":
		return "The message could not be sent. Try again."
	case "profile":
		return "That LLM profile can't run this session. Choose another one."
	case "profile-busy":
		return "Wait for the agent to finish, or stop it, before switching profiles."
	case "approval-busy":
		return "Wait for the agent to finish, or stop it, before changing when it asks."
	case "answered":
		return "That request was already answered."
	}
	return ""
}

// chatReply answers the chat script with a status code, and a plain form
// with a redirect to the session page.
func chatReply(w http.ResponseWriter, r *http.Request, s *session.Session, status int, notice string) {
	if r.Header.Get(chatHeader) == "1" {
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(status)
		return
	}
	location := sessionURL(s.ProjectID, s.ID)
	if notice != "" {
		location += "?notice=" + notice
	}
	redirectAdmin(w, r, location)
}

func (a projectAdmin) sendMessage(w http.ResponseWriter, r *http.Request) {
	s, ok := a.loadSession(w, r)
	if !ok || !parseForm(w, r) {
		return
	}
	text := strings.TrimSpace(r.PostForm.Get("text"))
	switch {
	case a.Conversations == nil || s.Status != session.Ready:
		chatReply(w, r, s, http.StatusServiceUnavailable, "unavailable")
		return
	case text == "":
		chatReply(w, r, s, http.StatusBadRequest, "empty")
		return
	case len(text) > maxMessage:
		chatReply(w, r, s, http.StatusRequestEntityTooLarge, "long")
		return
	}
	err := a.Conversations.Send(r.Context(), s.ID, text)
	switch {
	case errors.Is(err, session.ErrBusy):
		chatReply(w, r, s, http.StatusConflict, "busy")
	case errors.Is(err, session.ErrInvalid):
		chatReply(w, r, s, http.StatusBadRequest, "empty")
	case errors.Is(err, session.ErrNotReady):
		chatReply(w, r, s, http.StatusServiceUnavailable, "unavailable")
	case err != nil:
		a.logger.Errorw("send session message", "session", s.ID, "error", err)
		chatReply(w, r, s, http.StatusServiceUnavailable, "failed")
	default:
		chatReply(w, r, s, http.StatusAccepted, "")
	}
}

func (a projectAdmin) cancelTurn(w http.ResponseWriter, r *http.Request) {
	s, ok := a.loadSession(w, r)
	if !ok {
		return
	}
	if a.Conversations == nil {
		chatReply(w, r, s, http.StatusServiceUnavailable, "unavailable")
		return
	}
	if err := a.Conversations.Cancel(r.Context(), s.ID); err != nil {
		a.logger.Errorw("cancel session turn", "session", s.ID, "error", err)
		chatReply(w, r, s, http.StatusServiceUnavailable, "failed")
		return
	}
	chatReply(w, r, s, http.StatusNoContent, "")
}

func (a projectAdmin) setProfile(w http.ResponseWriter, r *http.Request) {
	s, ok := a.loadSession(w, r)
	if !ok || !parseForm(w, r) {
		return
	}
	if a.Conversations == nil {
		chatReply(w, r, s, http.StatusServiceUnavailable, "unavailable")
		return
	}
	// Only the owner's own profiles that can run in a sandbox are offered.
	id := r.PostForm.Get("profile")
	profiles, err := a.profiles(r.Context(), s.OwnerID, sessionHarness(*s))
	if err != nil {
		a.logger.Errorw("list profiles", "session", s.ID, "error", err)
		chatReply(w, r, s, http.StatusServiceUnavailable, "failed")
		return
	}
	if !slices.ContainsFunc(profiles, func(o pages.ProfileOption) bool { return o.ID == id }) {
		chatReply(w, r, s, http.StatusBadRequest, "profile")
		return
	}
	err = a.Conversations.SetProfile(r.Context(), s.ID, id)
	switch {
	case errors.Is(err, session.ErrBusy):
		chatReply(w, r, s, http.StatusConflict, "profile-busy")
	case errors.Is(err, session.ErrInvalid):
		chatReply(w, r, s, http.StatusBadRequest, "profile")
	case err != nil:
		a.logger.Errorw("switch session profile", "session", s.ID, "error", err)
		chatReply(w, r, s, http.StatusServiceUnavailable, "failed")
	default:
		chatReply(w, r, s, http.StatusNoContent, "")
	}
}

func (a projectAdmin) setApproval(w http.ResponseWriter, r *http.Request) {
	s, ok := a.loadSession(w, r)
	if !ok || !parseForm(w, r) {
		return
	}
	if a.Conversations == nil {
		chatReply(w, r, s, http.StatusServiceUnavailable, "unavailable")
		return
	}
	err := a.Conversations.SetApproval(r.Context(), s.ID, session.Approval(r.PostForm.Get("approval")))
	switch {
	case errors.Is(err, session.ErrBusy):
		chatReply(w, r, s, http.StatusConflict, "approval-busy")
	case errors.Is(err, session.ErrInvalid):
		chatReply(w, r, s, http.StatusBadRequest, "failed")
	case err != nil:
		a.logger.Errorw("set session approval", "session", s.ID, "error", err)
		chatReply(w, r, s, http.StatusServiceUnavailable, "failed")
	default:
		chatReply(w, r, s, http.StatusNoContent, "")
	}
}

// answerPermission answers a permission request. The answer field holds the
// request's item ID and the chosen option ID, separated by a space.
func (a projectAdmin) answerPermission(w http.ResponseWriter, r *http.Request) {
	s, ok := a.loadSession(w, r)
	if !ok || !parseForm(w, r) {
		return
	}
	if a.Conversations == nil {
		chatReply(w, r, s, http.StatusServiceUnavailable, "unavailable")
		return
	}
	item, option, found := strings.Cut(r.PostForm.Get("answer"), " ")
	if !found {
		chatReply(w, r, s, http.StatusBadRequest, "answered")
		return
	}
	err := a.Conversations.ReplyPermission(r.Context(), s.ID, item, option)
	switch {
	case errors.Is(err, session.ErrInvalid):
		chatReply(w, r, s, http.StatusConflict, "answered")
	case err != nil:
		a.logger.Errorw("answer permission request", "session", s.ID, "error", err)
		chatReply(w, r, s, http.StatusServiceUnavailable, "failed")
	default:
		chatReply(w, r, s, http.StatusAccepted, "")
	}
}

// streamCursor is the last stored event the browser has: the EventSource's
// Last-Event-ID after a reconnect, else the page's ?after.
func streamCursor(r *http.Request) int64 {
	value := r.Header.Get("Last-Event-ID")
	if value == "" {
		value = r.URL.Query().Get("after")
	}
	after, err := strconv.ParseInt(value, 10, 64)
	if err != nil || after < 0 {
		return 0
	}
	return after
}

// sessionStream sends a session's events as server-sent events:
//
//   - item: a stored event, with its sequence number as the event ID and the
//     item's HTML as data. An element with the same ID replaces the old one.
//   - item without an ID: a transient state, such as a tool call's progress,
//     which the next entry with its ID replaces. It does not move the cursor.
//   - delta: JSON {"item", "kind", "text"} extending a streaming message.
//   - state: "running" or "idle" as turns start and end.
//
// A 204 tells the browser not to reconnect.
func (a projectAdmin) sessionStream(w http.ResponseWriter, r *http.Request) {
	s, ok := a.loadSession(w, r)
	if !ok {
		return
	}
	if a.Conversations == nil || s.Status != session.Ready {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	// Shutdown waits for open requests; the browser reconnects afterwards.
	if a.stopping != nil {
		defer context.AfterFunc(a.stopping, cancel)()
	}
	events, err := a.Conversations.Subscribe(ctx, s.ID, streamCursor(r))
	if err != nil {
		a.logger.Warnw("subscribe to session", "session", s.ID, "error", err)
		Error(w, r, http.StatusServiceUnavailable)
		return
	}

	// The stream outlives the server's read and write timeouts; each write
	// sets its own deadline instead.
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(time.Time{})
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	send := func(frame []byte) bool {
		_ = rc.SetWriteDeadline(time.Now().Add(streamWriteTimeout))
		if _, err := w.Write(frame); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	if !send([]byte("retry: 3000\n\n")) {
		return
	}
	heartbeat := time.NewTicker(streamHeartbeat)
	defer heartbeat.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-heartbeat.C:
			if !send([]byte(": keepalive\n\n")) {
				return
			}
		case e, open := <-events:
			if !open {
				return
			}
			frame, err := streamFrame(ctx, e)
			if err != nil {
				a.logger.Warnw("render session event", "session", s.ID, "seq", e.Seq, "error", err)
				continue
			}
			if len(frame) > 0 && !send(frame) {
				return
			}
		}
	}
}

// streamFrame encodes one event for sessionStream; it may be empty.
func streamFrame(ctx context.Context, e session.Event) ([]byte, error) {
	var out bytes.Buffer
	if e.Type == session.EventTitleChanged {
		if e.Text != "" {
			writeSSE(&out, "title", "", e.Text)
		}
		return out.Bytes(), nil
	}
	if e.Delta {
		kind := pages.ChatAgent
		if e.Type == session.EventAgentThought {
			kind = pages.ChatThought
		} else if e.Type != session.EventAgentMessage {
			return nil, nil
		}
		data, err := json.Marshal(map[string]string{"item": chatItemID(e), "kind": kind, "text": e.Text})
		if err != nil {
			return nil, err
		}
		writeSSE(&out, "delta", "", string(data))
		return out.Bytes(), nil
	}
	switch e.Type {
	case session.EventTurnStarted:
		writeSSE(&out, "state", "", "running")
	case session.EventTurnEnded, session.EventError:
		writeSSE(&out, "state", "", "idle")
	}
	var html bytes.Buffer
	if item, ok := chatItem(e); ok {
		if err := pages.ChatEntry(item).Render(ctx, &html); err != nil {
			return nil, err
		}
	}
	switch {
	case e.Seq > 0:
		// Every stored event moves the cursor, even one the page doesn't show.
		writeSSE(&out, "item", strconv.FormatInt(e.Seq, 10), html.String())
	case e.Transient && html.Len() > 0:
		writeSSE(&out, "item", "", html.String())
	}
	return out.Bytes(), nil
}

// writeSSE writes one server-sent event; each data line gets its own field.
func writeSSE(out *bytes.Buffer, name, id, data string) {
	if id != "" {
		out.WriteString("id: " + id + "\n")
	}
	out.WriteString("event: " + name + "\n")
	for _, line := range strings.Split(strings.ReplaceAll(data, "\r", ""), "\n") {
		out.WriteString("data: " + line + "\n")
	}
	out.WriteString("\n")
}
