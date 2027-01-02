---
title: Providers
description: Discover Git and LLM providers, connect an account and manage credentials or subscription sign-in.
---

# Providers

A provider is an integration such as GitHub or OpenAI. A connection belongs to the signed-in Mobius account. Use the provider ID and connection ID together to address it.

## Discover providers

Call [`GET /api/v1/providers`](/docs/reference/list-providers) with an access token. Filter by `category=git` or `category=llm` and optionally `connected=true` or `connected=false`. Omit both filters for the full catalog.

```bash
curl 'http://127.0.0.1:8080/api/v1/providers?category=llm&connected=true' \
  -H "Authorization: Bearer $ACCESS_TOKEN"
```

An account with no saved LLM connections receives this response.

```json
{"data":{"items":[]}}
```

Use [`GET /api/v1/providers/{providerId}`](/docs/reference/get-provider) to read one entry. Check `available` and `auth_methods` before presenting a sign-in option. An environment-only provider can appear with an empty list of methods. A saved connection counts toward `connection_count` and sets `connected` even if its credentials have expired.

[`GET /api/v1/providers/connections`](/docs/reference/list-provider-connections) lists connections across providers. It accepts the same category filter. Results are sorted by provider ID, name and connection ID. Use `GET /api/v1/providers/{providerId}/connections` for one provider. Check each connection's `status`, `warning` and `managed` fields. The `git` or `llm` object holds details specific to the integration. The server never returns the full token or key.

## Connect with a token or key

Send the appropriate JSON body to [`POST /api/v1/providers/{providerId}/connections`](/docs/reference/create-provider-connection). A successful request returns `201 Created`. Save `data.id` for later requests.

| Method | Example body | Rules |
| --- | --- | --- |
| `token` | `{"token":"YOUR_ACCESS_TOKEN","name":"Work"}` | Use a separate connection for each Git account. The name is optional. Supply `host` only when `capabilities.custom_host` is true. |
| `api_key` | `{"api_key":"YOUR_API_KEY","name":"Work"}` | Each request creates a separate connection. The name is optional. |

After a timeout, list connections before retrying. Repeating a Git create for the same provider, host and upstream account returns `409 provider_connection_conflict`. Repeating an LLM create can save another key.

Use `GET`, `PATCH` or `DELETE` on `/api/v1/providers/{providerId}/connections/{connectionId}`. Use the opaque connection ID returned by the server.

- To rotate credentials, send the new token or key with `PATCH`. A Git token must belong to the same account on the same host. Use a new connection for another host or account.
- To rename a Git connection, send `{"name":"Personal"}`. To make it the default, send `{"is_default":true}` alone. You can also set `default_git_connection_id` in [account preferences](/docs/reference/update-account-preferences).
- To remove a connection, send `DELETE`. Success returns `204 No Content`. Environment-managed credentials must be changed on the server. An LLM profile, project or session that uses a connection prevents removal. Changing the project connection affects future sessions. Existing sessions keep their original connection. See [Provider errors](./errors.md#provider-connections).

## Connect a subscription

1. Send `{}` to [`POST /api/v1/providers/{providerId}/auth-sessions`](/docs/reference/start-provider-auth-session). To reconnect, include `connection_id`. ChatGPT requires a direct loopback request. Starting again during an active attempt in the same Mobius session for the same provider returns that attempt.
2. Poll `GET /api/v1/providers/{providerId}/auth-sessions/{sessionId}` using the returned `data.id` and the same Mobius session. Open `authorize_url` when available. When `wants_code` is true, send `{"code":"YOUR_CODE"}` to the session's `/code` endpoint with `POST`.
3. Stop polling on `succeeded`, `failed` or `cancelled`. Use `connection_id` on success. On failure, inspect `error_code` and `error_message`. Each attempt has a five-minute deadline. Send `DELETE` to the session URL to cancel it.

To sign out and retain the registration, send `POST` to `/api/v1/providers/{providerId}/connections/{connectionId}/signout`.

## Migrate existing clients

The former `/api/v1/connections/git`, `/api/v1/connections/llm` and `/api/v1/agent-credentials` routes have been removed. List existing connections to recover their IDs. Onboarding still reports progress and counts. Load its provider choices from the catalog. Replace `/api/v1/git/sources` with `GET /api/v1/providers/connections?category=git` and [browse repositories by connection](./projects.md). Replace `default_git_provider` with `default_git_connection_id`. Use `/api/v1/models` for model discovery and `/api/v1/profiles` for saved configurations.
