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
)

// MaxRequestBytes bounds one line a runner reads.
const MaxRequestBytes = 1 << 20

// Paths inside the session container. Each session gets its own container with
// its isolated repository clone mounted at /workspace and harness state
// mounted at /var/lib/mobius-session.
const (
	WorkspaceRoot    = "/workspace"
	SessionStatePath = "/var/lib/mobius-session"
	AttachmentDir    = "attachments"
	// LoginPath holds a provider CLI's own sign-in, for sessions that use one.
	LoginPath    = "/var/lib/mobius-login"
	BranchPrefix = "mobius/session/"
)

// Harnesses the runner can start.
const (
	HarnessOpenCode    = "opencode"
	HarnessCodex       = "codex"
	HarnessClaude      = "claude"
	HarnessAntigravity = "antigravity"
)

// GitIdentity configures the Git author and committer identity inside the
// session sandbox.
type GitIdentity struct {
	Name  string `json:"name,omitempty"`
	Email string `json:"email,omitempty"`
}

// GitAuth configures the ephemeral GIT_ASKPASS helper inside the session
// sandbox for a connected Git provider.
type GitAuth struct {
	// Username is returned when Git prompts for a username (for example,
	// "x-access-token" on GitHub or "oauth2" on GitLab).
	Username string `json:"username,omitempty"`
	// TokenEnv names the environment variable in Secrets that holds the token.
	TokenEnv string `json:"token_env,omitempty"`
}

// StartRequest starts a session host.
type StartRequest struct {
	// Session is the Mobius session ID, a canonical UUID.
	Session string `json:"session"`
	// Harness selects the harness adapter: "opencode", "codex", "claude" or
	// "antigravity". Empty means OpenCode.
	Harness string `json:"harness,omitempty"`
	// HarnessVersion is the version installed under HarnessRoot to start.
	// Empty means the one the image bundles.
	HarnessVersion string `json:"harness_version,omitempty"`
	// KeepConversation fails the start when the harness cannot load the
	// session's saved conversation, instead of starting an empty one.
	KeepConversation bool `json:"keep_conversation,omitempty"`
	// Model is the harness's model ID, such as "anthropic/claude-sonnet-5-5"
	// for OpenCode or "gpt-5.5" for Codex.
	Model string `json:"model"`
	// Agent selects the harness agent or mode, when the harness has them,
	// through the session's "mode" option.
	Agent string `json:"agent,omitempty"`
	// Config is the harness configuration. It never contains the key.
	Config json.RawMessage `json:"config"`
	// Key is the model credential, passed only to the harness process.
	Key string `json:"key,omitempty"`
	// Login identifies the CLI sign-in mounted at LoginPath, which the harness
	// uses instead of Key.
	Login string `json:"login,omitempty"`
	// Secrets holds resolved environment variables (such as GITHUB_TOKEN)
	// passed only to the harness process and masked from emitted events.
	Secrets map[string]string `json:"secrets,omitempty"`
	// Redact lists additional secret values to mask from emitted events.
	Redact []string `json:"redact,omitempty"`
	// GitUser sets the Git author and committer identity for sandbox commits.
	GitUser *GitIdentity `json:"git_user,omitempty"`
	// GitAuth configures GIT_ASKPASS for any connected Git provider.
	GitAuth *GitAuth `json:"git_auth,omitempty"`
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
	// CommandPermissionReply answers the permission request Item with the
	// harness's Option ID.
	CommandPermissionReply CommandType = "permission_reply"
)

// FileReference names a workspace file or directory attached to a prompt.
type FileReference struct {
	Path string `json:"path"`
	Kind string `json:"kind"`
}

// ImageAttachment describes an image stored in the session's attachments
// directory to attach to a prompt.
type ImageAttachment struct {
	ID       string `json:"id"`
	MimeType string `json:"mime_type"`
	Filename string `json:"filename"`
	Name     string `json:"name,omitempty"`
	Size     int64  `json:"size,omitempty"`
	Width    int    `json:"width,omitempty"`
	Height   int    `json:"height,omitempty"`
}

// PromptCapabilities reports the multimodal prompt capabilities an ACP harness
// advertises during initialize.
type PromptCapabilities struct {
	Image           bool `json:"image,omitempty"`
	Audio           bool `json:"audio,omitempty"`
	EmbeddedContext bool `json:"embedded_context,omitempty"`
}

// AvailableCommand is one slash command an ACP harness advertises.
type AvailableCommand struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	InputHint   string `json:"input_hint,omitempty"`
}

// Command is one line of host input after the StartRequest.
type Command struct {
	Type       CommandType       `json:"type"`
	Text       string            `json:"text,omitempty"`
	References []FileReference   `json:"references,omitempty"`
	Images     []ImageAttachment `json:"images,omitempty"`
	Model      string            `json:"model,omitempty"`
	Item       string            `json:"item,omitempty"`
	Option     string            `json:"option,omitempty"`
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

	// EventPermissionRequested reports the harness asking to run Tool. The
	// turn waits until a permission_reply for Item, or a cancel, answers it.
	EventPermissionRequested EventType = "permission_requested"
	// EventPermissionResolved reports how request Item was answered: Option
	// holds the chosen option, or Outcome is "cancelled".
	EventPermissionResolved EventType = "permission_resolved"

	// EventCommandsUpdated reports the harness's current list of advertised
	// ACP slash commands.
	EventCommandsUpdated EventType = "commands_updated"

	// EventBrowser reports that the session's browser started or stopped, in
	// Browser. It may arrive at any time after ready, inside a turn or not.
	EventBrowser EventType = "browser"
)

// PermissionOption is one answer the harness offers to a permission
// request. Kind is ACP's: allow_once, allow_always, reject_once or
// reject_always.
type PermissionOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
}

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
	Workspace          string              `json:"workspace,omitempty"`
	Branch             string              `json:"branch,omitempty"`
	Harness            string              `json:"harness,omitempty"`
	HarnessSession     string              `json:"harness_session,omitempty"`
	Resumed            bool                `json:"resumed,omitempty"`
	PromptCapabilities *PromptCapabilities `json:"prompt_capabilities,omitempty"`
	// Commands holds the slash commands the harness advertised on ready or on
	// an available_commands_update notification.
	Commands []AvailableCommand `json:"commands,omitempty"`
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
	// Permission fields.
	Options []PermissionOption `json:"options,omitempty"`
	Option  string             `json:"option,omitempty"`
	Outcome string             `json:"outcome,omitempty"`
	// Browser is an EventBrowser's status.
	Browser *BrowserStatus `json:"browser,omitempty"`
}

// Branch returns the Git branch of a session's isolated repository clone.
func Branch(session string) string { return BranchPrefix + session }
