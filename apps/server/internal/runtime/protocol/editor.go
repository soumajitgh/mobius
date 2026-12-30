package protocol

import "encoding/json"

// EditorCommand starts OpenVSCode Server inside the session container and
// tunnels HTTP and WebSocket connections to it over a yamux stream on stdin
// and stdout.
const EditorCommand = "editor"

// EditorBinary is the path to the pinned OpenVSCode Server launcher inside the
// Mobius base image.
const EditorBinary = "/opt/mobius/openvscode-server/bin/openvscode-server"

// EditorDataDir holds OpenVSCode Server user data and extensions on the
// container-local filesystem, keeping /workspace clean.
const EditorDataDir = "/tmp/mobius-editor"

// EditorRequest is the single JSON line the server writes to the editor
// runner's stdin before switching the pipe to yamux.
type EditorRequest struct {
	// BasePath is the URL path prefix under which Mobius proxies the editor
	// (for example, "/web/editor/<sessionID>").
	BasePath string `json:"base_path"`
	// Token is the per-launch connection token required by OpenVSCode Server.
	Token string `json:"token"`
	// Env carries optional pre-authenticated harness credentials, configs, and
	// Git identity/auth so OpenCode, Codex, Claude Code, Antigravity, and
	// Git work out of the box inside the web editor.
	Env *EditorHarnessEnv `json:"env,omitempty"`
}

// EditorHarnessEnv holds ephemeral harness and Git configuration injected into
// OpenVSCode Server's process environment (and therefore into all integrated
// terminals and extension hosts).
type EditorHarnessEnv struct {
	// Harness is the session's primary harness ("opencode", "codex", "claude",
	// "antigravity").
	Harness string `json:"harness,omitempty"`
	// Versions holds the version of each harness installed under HarnessRoot
	// that terminals run. The image's own copy runs for a harness without one.
	Versions map[string]string `json:"versions,omitempty"`
	// Provider is the session LLM profile's provider (for example, "openai",
	// "anthropic", "openrouter", "gemini", "openai-compatible", "ollama").
	Provider string `json:"provider,omitempty"`
	// Model is the model ID from the session's LLM profile.
	Model string `json:"model,omitempty"`
	// Key is the resolved API key for the session's LLM profile.
	Key string `json:"key,omitempty"`
	// Login identifies the CLI sign-in mounted at LoginPath, which LoginHarness
	// uses instead of Key.
	Login        string `json:"login,omitempty"`
	LoginHarness string `json:"login_harness,omitempty"`
	// OpenCodeConfig is the generated opencode.json payload when the profile
	// can run on OpenCode.
	OpenCodeConfig json.RawMessage `json:"opencode_config,omitempty"`
	// CodexConfig is the generated Codex JSON config when the profile can run
	// on Codex.
	CodexConfig json.RawMessage `json:"codex_config,omitempty"`
	// ClaudeConfig is the generated Claude Code config when the profile can
	// run on Claude Code.
	ClaudeConfig json.RawMessage `json:"claude_config,omitempty"`
	// Secrets holds resolved runtime secrets (such as GITHUB_TOKEN).
	Secrets map[string]string `json:"secrets,omitempty"`
	// GitUser sets Git author and committer identity inside the editor.
	GitUser *GitIdentity `json:"git_user,omitempty"`
	// GitAuth configures ephemeral GIT_ASKPASS inside the editor.
	GitAuth *GitAuth `json:"git_auth,omitempty"`
}

// EditorReady is the single JSON line the editor runner writes to stdout once
// OpenVSCode Server accepts local connections, before switching to yamux.
type EditorReady struct {
	Ready bool   `json:"ready,omitempty"`
	Error string `json:"error,omitempty"`
}
