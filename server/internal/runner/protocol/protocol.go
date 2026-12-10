// Package protocol defines the messages the server and the sandbox runner
// exchange for a session. The server reaches the runner only through Docker
// exec: it writes JSON lines to the runner's stdin and reads JSON lines from
// its stdout.
//
// A session's harness runs in a session host: one long-lived runner process
// that speaks ACP to the harness. The host reads a StartRequest line, opens or
// resumes the harness session and reports ready. It then reads Command lines
// until stdin closes or a shutdown command arrives, and reports what the
// harness does as Event lines.
package protocol

import "encoding/json"

// Runner subcommands.
const (
	// HostCommand runs a session host.
	HostCommand = "session-host"
	// DeleteCommand removes a session's worktree and harness state.
	DeleteCommand = "session-delete"
)

// MaxRequestBytes bounds one line a runner reads.
const MaxRequestBytes = 1 << 20

// Paths inside the runtime container. The project workspace is mounted at
// /workspace; each session owns one worktree and one state directory.
const (
	WorkspaceRoot  = "/workspace"
	RepositoryPath = WorkspaceRoot + "/repository"
	WorktreesPath  = WorkspaceRoot + "/worktrees"
	SessionsPath   = WorkspaceRoot + "/sessions"
	BranchPrefix   = "mobius/session/"
)

// Harnesses the runner can start.
const (
	HarnessOpenCode = "opencode"
)

// StartRequest starts a session host.
type StartRequest struct {
	// Session is the Mobius session ID, a canonical UUID.
	Session string `json:"session"`
	// Harness selects the harness adapter, such as "opencode". Empty means
	// OpenCode.
	Harness string `json:"harness,omitempty"`
	// Model is the harness's model ID, such as "anthropic/claude-sonnet-5-5".
	Model string `json:"model"`
	// Agent selects the harness agent or mode, when the harness has them.
	Agent string `json:"agent,omitempty"`
	// Config is the harness configuration. It never contains the key.
	Config json.RawMessage `json:"config"`
	// Key is the model credential, passed only to the harness process.
	Key string `json:"key,omitempty"`
}

// CommandType names a command a session host reads.
type CommandType string

const (
	// CommandPrompt starts a turn with Text. The host runs one turn at a time.
	CommandPrompt CommandType = "prompt"
	// CommandCancel asks the harness to stop the running turn.
	CommandCancel CommandType = "cancel"
	// CommandSetModel switches the harness session to Model between turns.
	CommandSetModel CommandType = "set_model"
	// CommandShutdown stops the host, as closing stdin does.
	CommandShutdown CommandType = "shutdown"
)

// Command is one line of host input after the StartRequest.
type Command struct {
	Type  CommandType `json:"type"`
	Text  string      `json:"text,omitempty"`
	Model string      `json:"model,omitempty"`
}

// EventType names an event. New types may be added; readers skip types they
// do not know.
type EventType string

const (
	// EventReady reports an open harness session.
	EventReady EventType = "ready"
	// EventError reports a host that failed and is exiting.
	EventError EventType = "error"

	// Turn events. A prompt produces any number of chunks, tool calls and
	// plans, then exactly one turn_ended.

	// EventChunk extends the message or thought named by Item with Text.
	EventChunk EventType = "chunk"
	// EventToolCall reports a tool call's whole current state; later events
	// with the same Item replace it.
	EventToolCall EventType = "tool_call"
	// EventPlan reports the harness's whole current plan.
	EventPlan EventType = "plan"
	// EventTurnEnded ends a turn with the harness's stop reason, or with
	// Error when the turn failed.
	EventTurnEnded EventType = "turn_ended"

	// EventModelSet answers a set_model command: Model on success, Error
	// otherwise.
	EventModelSet EventType = "model_set"
)

// Chunk kinds.
const (
	ChunkMessage = "message"
	ChunkThought = "thought"
)

// ToolCall is a tool call's state. Kind and Status use ACP's values.
type ToolCall struct {
	Title     string        `json:"title,omitempty"`
	Kind      string        `json:"kind,omitempty"`
	Status    string        `json:"status,omitempty"`
	Locations []string      `json:"locations,omitempty"`
	Content   []ToolContent `json:"content,omitempty"`
}

// ToolContent is text, terminal output or a diff. A diff of a new file has
// no OldText.
type ToolContent struct {
	Type    string `json:"type"`
	Text    string `json:"text,omitempty"`
	Path    string `json:"path,omitempty"`
	OldText string `json:"old_text,omitempty"`
	NewText string `json:"new_text,omitempty"`
}

// PlanEntry is one step of a plan, with ACP's status and priority values.
type PlanEntry struct {
	Content  string `json:"content"`
	Status   string `json:"status,omitempty"`
	Priority string `json:"priority,omitempty"`
}

// Event is one line of runner output.
type Event struct {
	Type EventType `json:"type"`
	// Ready fields.
	Worktree       string `json:"worktree,omitempty"`
	Branch         string `json:"branch,omitempty"`
	Harness        string `json:"harness,omitempty"`
	HarnessSession string `json:"harness_session,omitempty"`
	Resumed        bool   `json:"resumed,omitempty"`
	// Error, failed turn and failed set_model fields.
	Error string `json:"error,omitempty"`
	// Turn fields. Item is unique within the turn.
	Item       string      `json:"item,omitempty"`
	Kind       string      `json:"kind,omitempty"`
	Text       string      `json:"text,omitempty"`
	Tool       *ToolCall   `json:"tool,omitempty"`
	Plan       []PlanEntry `json:"plan,omitempty"`
	StopReason string      `json:"stop_reason,omitempty"`
	// Model is the model a set_model command selected.
	Model string `json:"model,omitempty"`
}

// Branch returns the Git branch of a session's worktree.
func Branch(session string) string { return BranchPrefix + session }

// Worktree returns the container path of a session's worktree.
func Worktree(session string) string { return WorktreesPath + "/" + session }
