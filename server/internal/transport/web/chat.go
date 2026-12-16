package web

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/soumajitgh/mobius/server/internal/modules/session"
	sessionsview "github.com/soumajitgh/mobius/server/internal/transport/web/templates/sessions"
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
func (a projectAdmin) chatView(r *http.Request, s *session.Session) (sessionsview.ChatView, error) {
	view := sessionsview.ChatView{Enabled: a.Conversations != nil}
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
func chatItems(events []session.Event) []sessionsview.ChatItem {
	var items []sessionsview.ChatItem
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
func chatItem(e session.Event) (sessionsview.ChatItem, bool) {
	item := sessionsview.ChatItem{ID: chatItemID(e), Text: clipText(e.Text)}
	switch e.Type {
	case session.EventUserMessage:
		item.Kind = sessionsview.ChatUser
	case session.EventAgentMessage:
		item.Kind = sessionsview.ChatAgent
		item.HTML = renderMarkdown(item.Text)
	case session.EventAgentThought:
		item.Kind = sessionsview.ChatThought
		item.HTML = renderMarkdown(item.Text)
	case session.EventError:
		item.Kind = sessionsview.ChatError
		if item.Text == "" {
			item.Text = "The harness stopped without saying why."
		}
	case session.EventPlan:
		item.Kind = sessionsview.ChatPlan
		for _, entry := range e.Plan {
			item.Plan = append(item.Plan, sessionsview.PlanStep{Content: entry.Content, Status: entry.Status, StatusLabel: planStatusLabel(entry.Status)})
		}
	case session.EventToolCall:
		if e.Tool == nil {
			return item, false
		}
		item.Kind = sessionsview.ChatTool
		item.Tool = toolView(*e.Tool)
	case session.EventProfileChanged:
		item.Kind = sessionsview.ChatTurn
		item.Text = "Switched to another LLM profile. The next message runs on it."
		if p := e.Profile; p != nil && p.Name != "" {
			label := p.Name
			if p.Model != "" && p.Model != p.Name {
				label += " · " + p.Model
			}
			item.Text = "Switched to " + label + ". The next message runs on it."
		}
	case session.EventApprovalChanged:
		item.Kind = sessionsview.ChatTurn
		item.Text = approvalNote(session.Approval(e.Text))
	case session.EventPermissionRequested, session.EventPermissionResolved:
		if e.Permission == nil {
			return item, false
		}
		item.Kind = sessionsview.ChatPermission
		item.Text = "The agent asks before it continues"
		if e.Tool != nil {
			item.Tool = toolView(*e.Tool)
			if e.Tool.Title != "" {
				item.Text = "The agent asks to run " + e.Tool.Title
			}
		}
		item.Permission = permissionView(e)
	case session.EventTurnEnded:
		item.Kind = sessionsview.ChatTurn
		item.Text = turnNote(e.StopReason)
		if item.Text == "" {
			return item, false
		}
	default:
		return item, false
	}
	return item, true
}

func permissionView(e session.Event) sessionsview.PermissionView {
	p := e.Permission
	view := sessionsview.PermissionView{Item: e.ItemID, Pending: e.Type == session.EventPermissionRequested}
	for _, o := range p.Options {
		view.Options = append(view.Options, sessionsview.PermissionChoice{ID: o.ID, Name: o.Name, Allows: o.Allows()})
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

func toolView(t session.ToolCall) sessionsview.ToolView {
	view := sessionsview.ToolView{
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
				case sessionsview.DiffAdd:
					view.Added++
				case sessionsview.DiffRemove:
					view.Removed++
				}
			}
			view.Outputs = append(view.Outputs, sessionsview.ToolOutput{Type: sessionsview.OutputDiff, Path: c.Path, Lines: lines, Truncated: cut, NewFile: c.OldText == ""})
		case session.ContentText, session.ContentTerminal:
			if c.Text == "" {
				continue
			}
			view.Outputs = append(view.Outputs, sessionsview.ToolOutput{Type: sessionsview.OutputText, Text: clipText(c.Text), Terminal: c.Type == session.ContentTerminal})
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
func toolTitle(t session.ToolCall, view sessionsview.ToolView) string {
	title := strings.TrimSpace(t.Title)
	if title != "" && !strings.EqualFold(title, t.Kind) && !strings.EqualFold(title, view.KindLabel) {
		return title
	}
	for _, out := range view.Outputs {
		if out.Type == sessionsview.OutputDiff && out.Path != "" {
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
