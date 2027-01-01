---
title: Update a harness
description: Install the newest version of OpenCode, Codex, Claude Code or Antigravity on the server, turn automatic updates off, or switch back to the version before.
---

# Update a harness

Mobius keeps the harnesses OpenCode, Codex, Claude Code and Antigravity current on its own. Follow these steps to install a version at once, to stop automatic updates or to switch back from a version that causes problems.

## Before you begin

- A signed-in browser on the [dashboard](./set-up-server.md).
- The sandbox image `mobius/base:v1` on the server's Docker host. Its harness versions are the ones sessions run until the server installs newer ones.
- Outgoing HTTPS from the server to `registry.npmjs.org` and `api.github.com`, and from its containers to `registry.npmjs.org` and `github.com`.
- About 250 to 450 MB of disk space for each installed version. The server keeps the current version, the one before it and any version a session still runs.

## Steps

1. In the dashboard, open **Settings**, then **LLM configuration**, and find **Harness versions**. Each row shows the version that sessions run and when the server last checked for another.

2. Open the menu of a harness and choose what to do:

   - **Update now**: installs the newest stable version. It does not wait for the version to be a day old, and it tries a version again that this server skips.
   - **Use previous version**: switches back to the version that ran before. Automatic updates skip the version you left, and install the next one after it. The menu shows this only when there is a version to switch back to.
   - **Turn off automatic updates** or **Turn on automatic updates**: applies to this harness only.

3. Send a message in a session. A session uses the chosen version the next time its harness starts. A harness that is already running keeps its version until it stops, which it does 15 minutes after its last turn.

## Check the result

The row shows the version, and the harness reports the same one. In a terminal in the session's editor, run the harness, for example:

```bash
opencode --version
```

```text
2.6.7
```

For Codex and Claude Code, the row shows the version of the ACP adapter, `@agentclientprotocol/codex-acp` or `@agentclientprotocol/claude-agent-acp`. `codex --version` and `claude --version` show the version of the CLI that the adapter installs, which has its own number.

## How automatic updates choose a version

The server checks each harness once a day, and six hours after a check that failed. It installs the newest version that meets every condition:

- The version is stable: not a prerelease, not deprecated on npm and not above the package's `latest` tag.
- It has been published for at least 24 hours, so that a bad release can be withdrawn first.
- It is newer than the version that sessions run.
- This release of Mobius does not block it, and this server has not rejected it.

The server downloads the version in a separate container that has no credentials and cannot change other versions. It then starts the harness and opens a session with the settings that Mobius uses, without sending a prompt. If that check fails, sessions keep their version and the server rejects the new one.

If an installed version later fails to start a session, Mobius starts the version before it. When that one works, every session switches back to it and the server rejects the version that failed. When both fail, the version is not the cause: nothing changes, and the session shows the error.

The check cannot find a problem that appears only when a model answers. Use **Use previous version** for those.

## Troubleshooting

| Symptom | Cause | Fix |
| --- | --- | --- |
| The row shows `The sandbox image is too old to update harnesses.` | `mobius/base:v1` predates harness updates. | Build it with `make sandbox-base` or pull it with `make sandbox-base-pull`, then choose **Update now**. |
| The row shows `the download failed`. | The container could not reach npm or GitHub, or the disk is full. | Fix the connection or free some space, then choose **Update now**. |
| The row shows `the check failed`. | The version does not start with the settings that Mobius uses. | Keep the version that sessions run. The server installs the next version when it is released. |
| Sessions in a project with its own sandbox image run an older version. | The project's image was built from an older `mobius/base:v1`, whose runner cannot use installed versions. | [Rebuild the image](./sandbox-image.md#update-the-image). |
