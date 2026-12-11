---
title: Working with sessions
description: Start a coding session, send messages, answer permission requests and receive push notifications.
---

# Working with sessions

A session is a conversation with a coding agent harness in a project's sandbox. A client that shows sessions, such as the mobile app, combines the operations on this page. All of them need a [bearer token](./authentication.md), and a session is visible only to the account that created it.

## Before you start

A session runs on an LLM profile, which needs a provider credential. Save a provider API key with [`POST /api/v1/agent-credentials`](/docs/reference/save-agent-credential). The server validates the key with the provider before it saves it and never returns the key afterwards.

```bash
curl -X POST http://127.0.0.1:8080/api/v1/agent-credentials \
  -H "Authorization: Bearer $ACCESS_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"id": "anthropic-main", "provider": "anthropic", "api_key": "sk-ant-..."}'
```

## Lifecycle

```text
create ─▶ starting ─▶ ready ⇄ turn running
                │
                └──▶ failed ─▶ start (retry)
```

1. **Create** the session with [`POST .../sessions`](/docs/reference/create-session) and a `profile_id`. The server answers `202` with the session in `starting` status and starts the harness in the background.
2. **Follow** it: open the [session stream](./realtime.md#session-stream), or poll [`GET .../sessions/{sessionId}`](/docs/reference/get-session) until `status` is `ready` or `failed`. A failed session has a `last_error`; retry with [`POST .../start`](/docs/reference/start-session).
3. **Send a message** with [`POST .../messages`](/docs/reference/send-session-message). The server answers `202` and the turn runs. The user message, the agent's replies, tool calls and plans arrive as events, ending with `turn_ended`.
4. **Cancel** a running turn with [`POST .../cancel`](/docs/reference/cancel-session-turn) if needed. The turn ends with `stop_reason` `cancelled`.
5. **Delete** the session with [`DELETE .../sessions/{sessionId}`](/docs/reference/delete-session) when you are done. Its sandbox and conversation are removed; its Git branch stays in the project repository.

```bash
BASE=http://127.0.0.1:8080/api/v1/projects/$PROJECT/sessions
AUTH="Authorization: Bearer $ACCESS_TOKEN"

curl -X POST $BASE -H "$AUTH" -H 'Content-Type: application/json' -d '{"profile_id": "default"}'
curl -X POST $BASE/$SESSION/messages -H "$AUTH" -H 'Content-Type: application/json' \
  -d '{"text": "Make the failing test in server/internal/event pass."}'
```

Only one turn runs at a time. While `running` is `true`, sending a message, switching profile, changing approval or restarting answers `409 session_busy`. Before the session is `ready`, sending a message answers `409 session_not_ready`.

## Conversation events

Each [`SessionEvent`](/docs/reference/schemas/sessionevent) has a `type`:

| Type | Meaning |
| --- | --- |
| `user_message`, `agent_message`, `agent_thought` | Text from the user or the agent, in `text`. |
| `tool_call` | A tool the harness runs, in `tool`: its kind, status, file locations and output, including diffs. |
| `plan` | The agent's plan, in `plan`. |
| `turn_started`, `turn_ended` | Turn boundaries. `turn_ended` has a `stop_reason`, such as `end_turn`, `cancelled` or `error`. |
| `profile_changed`, `approval_changed` | Settings changed for the next turn. |
| `permission_requested`, `permission_resolved` | The harness asked before acting, and the answer. |
| `error` | Something went wrong, in `text`. |

Events that share an `item_id` describe one item; the latest one wins. For example, a `tool_call` moves from `pending` to `in_progress` to `completed` under one `item_id`.

## Approvals and permission requests

A session's `approval` policy decides when the harness asks first:

- `auto` runs the session's allowed tools without asking.
- `ask` asks before shell commands and edits.

Change it for the next turn with [`PUT .../approval`](/docs/reference/set-session-approval).

With `ask`, the harness pauses and emits `permission_requested`. Its `tool` says what it wants to run and `permission.options` lists the choices:

```json
{
  "seq": 57,
  "type": "permission_requested",
  "item_id": "perm_7",
  "time": "2026-12-11T09:02:10Z",
  "tool": { "kind": "execute", "status": "pending", "title": "go test ./..." },
  "permission": {
    "options": [
      { "id": "allow", "name": "Allow once", "kind": "allow_once" },
      { "id": "reject", "name": "Reject", "kind": "reject_once" }
    ]
  }
}
```

Answer with the `item_id` and one option's `id`:

```bash
curl -X POST $BASE/$SESSION/permissions/perm_7 -H "$AUTH" \
  -H 'Content-Type: application/json' -d '{"option_id": "allow"}'
```

The answer arrives as `permission_resolved` with the same `item_id` and `permission.selected`. If the turn ended first, `permission.cancelled` is `true`. Answering a request that is no longer pending answers `409 permission_not_pending`.

## Switch the LLM profile

[`PUT .../profile`](/docs/reference/set-session-profile) switches the profile the next turn runs on, and emits `profile_changed`. A profile the harness cannot run answers `422 invalid_profile`.

## Push notifications

Register a device's [Expo push token](https://docs.expo.dev/push-notifications/overview/) with [`PUT /api/v1/push-devices`](/docs/reference/register-push-device) to hear when a session waits for a permission answer or finishes a turn:

```bash
curl -X PUT http://127.0.0.1:8080/api/v1/push-devices -H "$AUTH" \
  -H 'Content-Type: application/json' \
  -d '{"token": "ExponentPushToken[xxxxxxxxxxxxxxxxxxxxxx]", "platform": "ios"}'
```

Notifications carry the project and session IDs, so the app can open the session, but no conversation content. Register again whenever the app starts to refresh the token, and unregister on sign-out with [`DELETE /api/v1/push-devices?token=...`](/docs/reference/unregister-push-device).
