# Sessions

A session is a place for a coding agent to work inside a project's sandbox. Each session has its own Git worktree on its own branch, so sessions in the same project don't edit each other's files, and its own harness conversation, which runs in that worktree.

Sessions currently prepare the worktree and start the harness. A session's page already has its conversation view, but the server can't run conversations yet, so the message box stays disabled.

## Start a session

Build the project's sandbox first. Sessions start from its validated image.

- In the sidebar, hover over a project and select **+** (**New session**). The session uses the LLM profile that built the sandbox, or your first profile that uses an API key when that one is gone.
- On the project page, choose an LLM profile under **Sessions** and select **New session**.

Mobius opens the session's page at `/web/projects/<project-id>/sessions/<session-id>` and starts the session. While it starts, the page shows its progress. If the start fails, the page explains why and offers **Start again**.

Once the session is ready, the page shows its conversation. The branch, the worktree path, the harness and its session ID, the LLM profile and the **Restart harness** and **Delete session** buttons sit in the right-hand rail on wide screens and under **Details** otherwise. **Restart harness** starts the harness again, which resumes the same harness conversation.

## The conversation view

The conversation lists what you sent and what the harness reported, in order:

- your messages and the agent's replies, which appear as the agent writes them
- the agent's reasoning, under a collapsed **Thinking**
- each tool call as one row with its kind (**Read**, **Edit**, **Run**, **Search** and so on), its target and its state; open the row to see the files it touched, its output, and for edits a diff of the changed lines
- the agent's plan, with finished steps struck through
- a note when a turn ends early, such as **Stopped.**

Press Enter to send a message and Shift+Enter for a new line. While the agent works, **Stop** replaces **Send**. The page follows new output while you're at the bottom; scroll up to read and **Jump to latest** brings you back. If the connection drops, the page reconnects and catches up without repeating entries.

The sidebar lists each project's sessions under it, named **Session 1**, **Session 2** and so on. **Delete session** removes the session's worktree and harness state. Its branch stays in the project repository, so committed work is kept.

## How a session starts

1. The server records the session and starts the project's runtime container if it is stopped.
2. It runs `/mobius-runner session-start` in the container through Docker exec. It sends one JSON request on stdin with the model, the OpenCode configuration and the profile's key.
3. The runner creates the worktree `/workspace/worktrees/<session-id>` on branch `mobius/session/<session-id>` from the repository's current `HEAD`. An empty repository gets an orphan branch. A later start reuses the worktree.
4. The runner starts `opencode acp` in the worktree, with OpenCode's state in `/workspace/sessions/<session-id>/home`. It resumes the session's harness conversation with ACP `session/load`, or creates one with `session/new`, then selects the profile's model and the `mobius` agent.
5. The runner reports the result as one JSON line on stdout, stops the harness, and reaps any processes the harness left behind.

The configuration file and the key are written only to container-local temporary storage, never to the workspace. The `mobius` agent may run shell commands and read, search and edit files in its worktree, and other tools are denied.

## Limits and recovery

- A start may take up to three minutes.
- If the server stops while a session starts, the session shows that the start failed. **Start again** continues from the existing worktree.
- Sandbox images built before sessions existed lack the session runner. Pull the current base image and rebuild the sandbox to use sessions in those projects.
- All sessions of a project run as the same user in one container. The worktree boundary keeps sessions apart but does not isolate them from each other.

`server/internal/session` keeps session records in SQLite. `server/internal/runner` prepares sessions in the sandbox, and `server/internal/runner/protocol` defines the messages the server and the runner exchange.
