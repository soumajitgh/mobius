package runner

import (
	"fmt"

	"github.com/soumajitgh/mobius/server/internal/runner/protocol"
)

// defaultPath is the PATH a session's harness gets when the runner has none.
const defaultPath = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"

// harnessAdapter knows how to start one ACP harness for a session: which
// program to run, and how to hand it the configuration and the credential.
// Everything after the start is plain ACP and the same for every harness.
//
// To add a harness such as Claude Code, implement this, register it in
// harnesses, install the program in the sandbox base image, and add the
// matching server-side adapter that builds its StartRequest.
type harnessAdapter interface {
	// launch writes what the harness reads into scratch, a private directory
	// removed when the host exits, and returns the ACP server's argv and
	// environment.
	launch(req protocol.StartRequest, paths sessionPaths, scratch string) (argv, env []string, err error)
	// cleanup removes what the harness leaves in the session's persistent
	// state that must not outlive it. It runs before a launch and after the
	// harness exits.
	cleanup(paths sessionPaths)
}

var harnesses = map[string]harnessAdapter{
	protocol.HarnessOpenCode: openCodeHarness{},
	protocol.HarnessCodex:    codexHarness{},
}

func harnessFor(name string) (harnessAdapter, error) {
	if name == "" {
		name = protocol.HarnessOpenCode
	}
	h, ok := harnesses[name]
	if !ok {
		return nil, fmt.Errorf("this runner cannot start the %q harness", name)
	}
	return h, nil
}
