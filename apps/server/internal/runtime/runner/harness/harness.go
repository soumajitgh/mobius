// Package harness knows how to launch each ACP harness inside a sandbox
// container and isolate its credentials and secrets. Everything after the
// start is plain ACP and lives in package runner.
package harness

import (
	"fmt"

	"github.com/soumajitgh/mobius/apps/server/internal/runtime/protocol"
)

// defaultPath is the PATH a session's harness gets when the runner has none.
const defaultPath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

// Adapter knows how to start one ACP harness for a session: which program to
// run, and how to hand it the configuration and the credential. Everything
// after the start is plain ACP and the same for every harness.
//
// To add a harness, implement this, register it in
// adapters, install the program in the sandbox base image, and add the
// matching server-side adapter that builds its StartRequest.
type Adapter interface {
	// Launch writes what the harness reads into scratch, a private directory
	// removed when the host exits, and returns the ACP server's argv and
	// environment. home is the session's persistent home directory.
	Launch(req protocol.StartRequest, home, scratch string) (argv, env []string, err error)
	// Cleanup removes what the harness leaves in the session's persistent
	// home that must not outlive it. It runs before a launch and after the
	// harness exits.
	Cleanup(home string)
}

// Session is what a harness needs over ACP besides the common session start.
// The zero value adds nothing.
type Session struct {
	// AuthMethod is the ACP method to authenticate with before a session opens.
	AuthMethod string
	// AuthError replaces the harness's own reason when authentication fails.
	AuthError error
	// Meta is sent as _meta when a session is created or loaded.
	Meta map[string]any
	// Thinking selects a level of the session's thought_level option.
	Thinking string
}

// SessionFor returns what adapter needs over ACP to run req.
func SessionFor(adapter Adapter, req protocol.StartRequest) (Session, error) {
	if a, ok := adapter.(interface {
		Session(req protocol.StartRequest) (Session, error)
	}); ok {
		return a.Session(req)
	}
	return Session{}, nil
}

// BrowserServer is the MCP server that gives a harness the session's browser.
const BrowserServer = "browser"

var adapters = map[string]Adapter{
	protocol.HarnessOpenCode:    openCode{},
	protocol.HarnessCodex:       codex{},
	protocol.HarnessClaude:      claude{},
	protocol.HarnessAntigravity: antigravity{},
}

// For returns the adapter for a harness name, defaulting to OpenCode when empty.
func For(name string) (Adapter, error) {
	if name == "" {
		name = protocol.HarnessOpenCode
	}
	h, ok := adapters[name]
	if !ok {
		return nil, fmt.Errorf("this runner cannot start the %q harness", name)
	}
	return h, nil
}
