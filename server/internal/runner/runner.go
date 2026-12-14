// Package runner is the program that runs inside each sandbox container,
// as /mobius-runner. The server never talks to a harness directly: it starts
// the runner with Docker exec and exchanges JSON lines with it, as package
// protocol defines.
//
// The runner has three modes, one per subcommand:
//
//   - session-host (SessionHost) runs one session's harness, such as OpenCode,
//     Codex or Claude Code, and drives it over ACP: it opens or resumes the
//     harness session, runs turns, forwards permission requests and reports
//     what the harness does as events, with secrets masked.
//   - terminal (package terminal) runs an interactive shell on a
//     pseudo-terminal for the session's web terminal.
//   - with no subcommand (Run), it serves the health check that Compose uses
//     to confirm the sandbox image can start a harness.
//
// Files and subpackages group the code by concern:
//
//   - host.go: the session host's command loop, stdin reader and turn lifecycle.
//   - session.go: session state paths/locking, opening or resuming the harness
//     session, and the calls the host makes on it: prompt, cancel and set model.
//   - acp.go: starting an ACP server process and the ACP requests the
//     harness session is built on.
//   - translate.go: turning ACP updates into protocol events and writing them
//     with secrets masked.
//   - permission.go: forwarding the harness's permission requests.
//   - health.go: the health endpoint, health check client and Compose mode.
//   - harness/: how to launch each harness and isolate its credentials/secrets.
//   - terminal/: the interactive PTY shell and foreground process helpers.
//   - proc/: Linux child-subreaper helpers shared by session-host and terminal.
//   - protocol/: wire protocol types shared with the Mobius server.
package runner
