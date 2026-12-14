// Package runner is the program that runs inside each sandbox container,
// as /mobius-runner. The server never talks to a harness directly: it starts
// the runner with Docker exec and exchanges JSON lines with it, as package
// protocol defines.
//
// The runner has three modes, one per subcommand:
//
//   - session-host (SessionHost) runs one session's harness, such as OpenCode
//     or Codex, and drives it over ACP: it opens or resumes the harness
//     session, runs turns, forwards permission requests and reports what the
//     harness does as events, with secrets masked.
//   - terminal (Terminal) runs an interactive shell on a pseudo-terminal for
//     the session's web terminal.
//   - with no subcommand (Run), it serves the health check that Compose uses
//     to confirm the sandbox image can start a harness.
//
// Files group the code by concern:
//
//   - host.go: the session host's command loop and turn lifecycle.
//   - session.go: opening or resuming the harness session, and the calls the
//     host makes on it: prompt, cancel and set the model.
//   - harness.go, harness_*.go: how to launch each harness. Everything
//     specific to one harness lives in its harness_*.go file.
//   - acp.go: starting an ACP server process and the ACP requests the
//     harness session is built on.
//   - translate.go, emitter.go: turning ACP updates into protocol events and
//     writing them with secrets masked.
//   - permission.go: forwarding the harness's permission requests.
//   - secrets.go: the secret environment a harness gets, and what to mask.
//   - state.go: the session's persistent files in the container.
//   - input.go: reading request and command lines.
//   - terminal.go, reap_*.go, procname_*.go: the terminal and process helpers.
//   - health.go, connectivity.go: the health endpoint and the Compose mode.
package runner
