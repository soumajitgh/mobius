package session

import "time"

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
)

// Event is one entry of a session's transcript: what the user sent and what
// the harness reported back.
//
// A stored event has a positive Seq, increasing within the session. A
// streaming increment has Delta set and no Seq: it is never stored or
// replayed. Its Text extends the message or thought named by ItemID until a
// stored event with the same ItemID replaces it.
type Event struct {
	Seq  int64
	Type EventType
	// ItemID names the message, thought, tool call or plan the event belongs
	// to. A later event with the same ItemID replaces the earlier one.
	ItemID string
	// Text is the message or thought text, or the increment of a delta.
	Text  string
	Delta bool
	Tool  *ToolCall
	Plan  []PlanEntry
	// StopReason says why a turn ended, such as "end_turn" or "cancelled".
	StopReason string
	Time       time.Time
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

type ToolCall struct {
	Title  string
	Kind   string
	Status string
	// Locations lists the files the call touches.
	Locations []string
	Content   []ToolContent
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
	Type    string
	Text    string
	Path    string
	OldText string
	NewText string
}

// Plan entry states, matching ACP's PlanEntryStatus.
const (
	PlanPending    = "pending"
	PlanInProgress = "in_progress"
	PlanCompleted  = "completed"
)

type PlanEntry struct {
	Content  string
	Status   string
	Priority string
}

// Transcript is a session's stored events in order, and whether a turn is
// running now.
type Transcript struct {
	Events  []Event
	Running bool
}
