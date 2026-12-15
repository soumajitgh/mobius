package protocol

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
}

// EditorReady is the single JSON line the editor runner writes to stdout once
// OpenVSCode Server accepts local connections, before switching to yamux.
type EditorReady struct {
	Ready bool   `json:"ready,omitempty"`
	Error string `json:"error,omitempty"`
}
