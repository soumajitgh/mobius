package session

import (
	"strings"
	"time"
)

// EventType names a transcript event. New types may be added; readers skip
// types they do not know.
type EventType string

const (
	// EventUserMessage is a message the user sent to the harness.
	EventUserMessage EventType = "user_message"
	// EventAgentMessage is text the harness wrote to the user.
	EventAgentMessage EventType = "agent_message"
	// EventAgentThought is the harness's reasoning, when it reports any.
	EventAgentThought EventType = "agent_thought"
	// EventToolCall reports a tool call. Each change to the call repeats its
	// ItemID with the call's whole current state.
	EventToolCall EventType = "tool_call"
	// EventPlan reports the harness's current plan in full.
	EventPlan EventType = "plan"
	// EventTurnStarted and EventTurnEnded bracket one turn of the harness.
	EventTurnStarted EventType = "turn_started"
	EventTurnEnded   EventType = "turn_ended"
	// EventError reports a turn that failed.
	EventError EventType = "error"
	// EventProfileChanged reports the session switching to another LLM
	// profile; Profile names the new one. The next turn runs on it.
	EventProfileChanged EventType = "profile_changed"
	// EventApprovalChanged reports a new approval policy, in Text.
	EventApprovalChanged EventType = "approval_changed"
	// EventPermissionRequested reports the harness asking before it runs
	// Tool. The turn waits until EventPermissionResolved with the same
	// ItemID answers it.
	EventPermissionRequested EventType = "permission_requested"
	// EventPermissionResolved reports the answer to a permission request.
	EventPermissionResolved EventType = "permission_resolved"
	// EventTitleChanged reports that the session's title changed, in Text.
	EventTitleChanged EventType = "title_changed"
	// EventStatusChanged is a transient notification that the session's
	// lifecycle status changed (starting, ready, or failed), in Text.
	EventStatusChanged EventType = "status_changed"
	// EventCommandsUpdated is a transient notification carrying the harness's
	// current list of advertised ACP slash commands.
	EventCommandsUpdated EventType = "commands_updated"
	// EventBrowserChanged is a transient notification that the session's
	// browser started or stopped, in Browser.
	EventBrowserChanged EventType = "browser_changed"
)

// Event is one entry of a session's transcript: what the user sent and what
// the harness reported back.
//
// A stored event has a positive Seq, increasing within the session. Two kinds
// of event are never stored or replayed and have no Seq:
//
//   - A delta has Delta set. Its Text extends the message or thought named by
//     ItemID until a stored event with the same ItemID replaces it.
//   - A transient event has Transient set. It is an item's whole current
//     state, such as a tool call's progress, and is replaced by the next
//     event for that item.
type Event struct {
	Seq  int64
	Type EventType
	// ItemID names the message, thought, tool call or plan the event belongs
	// to. A later event with the same ItemID replaces the earlier one.
	ItemID string
	// Text is the message or thought text, or the increment of a delta.
	Text       string
	Delta      bool
	Transient  bool
	Tool       *ToolCall
	Plan       []PlanEntry
	References []FileReference
	Images     []ImageAttachment
	Commands   []AvailableCommand
	// Profile is the LLM profile a turn runs on, on turn_started, or the one
	// the session switched to, on profile_changed.
	Profile *ProfileRef
	// Permission is a permission request's options and, once resolved, its
	// answer.
	Permission *Permission
	// Browser is a browser_changed event's status.
	Browser *BrowserStatus
	// StopReason says why a turn ended, such as "end_turn" or "cancelled".
	StopReason string
	Time       time.Time
}

// Permission is what a permission request offers and how it was answered.
type Permission struct {
	Options []PermissionOption `json:"options"`
	// Selected is the chosen option's ID once the request is answered.
	Selected string `json:"selected,omitempty"`
	// Cancelled marks a request the turn ended before anyone answered.
	Cancelled bool `json:"cancelled,omitempty"`
}

// PermissionOption is an answer the harness offers. Kind is ACP's
// allow_once, allow_always, reject_once or reject_always.
type PermissionOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
}

// Allows reports whether the option lets the tool run.
func (o PermissionOption) Allows() bool { return strings.HasPrefix(o.Kind, "allow") }

// ProfileRef names an LLM profile as it was when an event was recorded.
type ProfileRef struct {
	ID    string `json:"id"`
	Name  string `json:"name,omitempty"`
	Model string `json:"model,omitempty"`
}

// Tool call kinds, matching ACP's ToolKind.
const (
	ToolRead    = "read"
	ToolEdit    = "edit"
	ToolDelete  = "delete"
	ToolMove    = "move"
	ToolSearch  = "search"
	ToolExecute = "execute"
	ToolThink   = "think"
	ToolFetch   = "fetch"
	ToolOther   = "other"
)

// Tool call states, matching ACP's ToolCallStatus.
const (
	ToolPending    = "pending"
	ToolInProgress = "in_progress"
	ToolCompleted  = "completed"
	ToolFailed     = "failed"
)

// toolFinished reports a tool call status that no later update changes.
func toolFinished(status string) bool { return status == ToolCompleted || status == ToolFailed }

type ToolCall struct {
	Title  string `json:"title,omitempty"`
	Kind   string `json:"kind,omitempty"`
	Status string `json:"status,omitempty"`
	// Locations lists the files the call touches.
	Locations []string      `json:"locations,omitempty"`
	Content   []ToolContent `json:"content,omitempty"`
}

// Tool content types.
const (
	ContentText     = "text"
	ContentDiff     = "diff"
	ContentTerminal = "terminal"
)

// ToolContent is part of a tool call's output. Text and terminal content use
// Text; a diff uses Path, OldText and NewText, with no OldText for a new file.
type ToolContent struct {
	Type    string `json:"type"`
	Text    string `json:"text,omitempty"`
	Path    string `json:"path,omitempty"`
	OldText string `json:"old_text,omitempty"`
	NewText string `json:"new_text,omitempty"`
}

// Plan entry states, matching ACP's PlanEntryStatus.
const (
	PlanPending    = "pending"
	PlanInProgress = "in_progress"
	PlanCompleted  = "completed"
)

type PlanEntry struct {
	Content  string `json:"content"`
	Status   string `json:"status,omitempty"`
	Priority string `json:"priority,omitempty"`
}

// Transcript is a session's stored events in order, and whether a turn is
// running now.
type Transcript struct {
	Events  []Event
	Running bool
}
