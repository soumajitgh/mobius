// Package protocol defines the messages the server and the sandbox runner
// exchange for a session. The server runs one runner command per operation
// through Docker exec. A command that needs input reads one request line from
// stdin, and every command reports through Event lines on stdout.
package protocol

import "encoding/json"

// Runner subcommands.
const (
	// StartCommand prepares a session: it creates the worktree, starts the
	// harness, and opens or resumes the harness session.
	StartCommand = "session-start"
	// DeleteCommand removes a session's worktree and harness state.
	DeleteCommand = "session-delete"
)

// MaxRequestBytes bounds the request line a command reads.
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

// StartRequest prepares a session's worktree and harness.
type StartRequest struct {
	// Session is the Mobius session ID, a canonical UUID.
	Session string `json:"session"`
	// Model selects the harness model, such as "anthropic/claude-sonnet-5-5".
	Model string `json:"model"`
	// Agent selects the harness agent defined in Config.
	Agent string `json:"agent,omitempty"`
	// Config is the harness configuration. It never contains the key.
	Config json.RawMessage `json:"config"`
	// Key is the model credential, passed only to the harness process.
	Key string `json:"key,omitempty"`
}

// EventType names an event. New types may be added; readers skip types they
// do not know.
type EventType string

const (
	// EventReady reports a prepared session.
	EventReady EventType = "ready"
	// EventError ends a command that failed.
	EventError EventType = "error"
)

// Event is one line of command output.
type Event struct {
	Type EventType `json:"type"`
	// Ready fields.
	Worktree       string `json:"worktree,omitempty"`
	Branch         string `json:"branch,omitempty"`
	Harness        string `json:"harness,omitempty"`
	HarnessSession string `json:"harness_session,omitempty"`
	Resumed        bool   `json:"resumed,omitempty"`
	// Error fields.
	Error string `json:"error,omitempty"`
}

// Branch returns the Git branch of a session's worktree.
func Branch(session string) string { return BranchPrefix + session }

// Worktree returns the container path of a session's worktree.
func Worktree(session string) string { return WorktreesPath + "/" + session }
