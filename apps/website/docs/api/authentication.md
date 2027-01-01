---
title: Authentication
description: Sign in or pair a device, send access tokens, and rotate refresh tokens safely.
---

# Authentication

Mobius uses short-lived bearer access tokens and rotating refresh tokens. A client gets its first token pair by signing in or by pairing, sends the access token on every request, and exchanges the refresh token for a new pair when the access token expires.

## The installation account

A Mobius installation has one account. Until it exists, [`GET /api/v1/auth/setup`](/docs/reference/get-setup-status) returns `{"data": {"initialized": false}}` and authenticated operations answer `409 onboarding_required`. Restrict network access until you create the account. Send `name`, `email`, `password` and `password_confirmation` to [`POST /api/v1/auth/setup`](/docs/reference/setup-account). It returns the account with `201 Created`. Repeating setup returns `409 already_initialized`.

Sign in separately. Read provider setup progress with [`GET /api/v1/account/onboarding`](/docs/reference/get-account-onboarding) and mark it complete with [`POST /api/v1/account/onboarding/complete`](/docs/reference/complete-account-onboarding). Your name and email serve as the default Git commit author identity. You can override them with [`PATCH /api/v1/account`](/docs/reference/update-account).

## Get a token pair

### Sign in with email and password

```bash
curl -X POST http://127.0.0.1:8080/api/v1/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"email": "you@example.com", "password": "correct horse battery staple"}'
```

```json
{
  "data": {
    "access_token": "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9...",
    "refresh_token": "3q2-7wE...",
    "expires_in": 900
  }
}
```

Wrong credentials answer `401 invalid_credentials`. Browser clients such as the web dashboard send `X-Client-Platform: web` so the server records the session as a web device in **Connections**. See [`POST /api/v1/auth/login`](/docs/reference/login).

### Pair a device

A signed-in client can request a pairing code with [`POST /api/v1/auth/pairing/code`](/docs/reference/issue-pairing-code). Send `{"rotate": true}` to replace the active code.

The mobile app pairs instead of asking for a password. Open **Dashboard** or select **Pair a device** on **Connections**. The QR code contains the pairing code and server URL. On the dashboard, select **Connect manually** to see both values.

```text
mobius://pair?url=http%3A%2F%2F192.168.1.10%3A8080&code=ABCD-EFGH
```

The app reads the `url`, then exchanges the `code` for a token pair:

```bash
curl -X POST http://192.168.1.10:8080/api/v1/auth/pairing/exchange \
  -H 'Content-Type: application/json' \
  -d '{"code": "ABCD-EFGH"}'
```

Pairing codes are single-use and expire after five minutes. Select **Refresh code** on either page to replace the current code. The response has the same shape as sign-in. See [`POST /api/v1/auth/pairing/exchange`](/docs/reference/exchange-pairing-code).

After either flow, call [`GET /api/v1/account`](/docs/reference/get-account) to confirm the tokens work and to read the account.

## Send the access token

Send the access token in the `Authorization` header:

```bash
curl http://127.0.0.1:8080/api/v1/account \
  -H "Authorization: Bearer $ACCESS_TOKEN"
```

Access tokens are JWTs that expire `expires_in` seconds (15 minutes) after they are issued. Treat them as opaque: do not parse them or depend on their claims. A missing, expired or revoked token answers `401 invalid_credentials` with a `WWW-Authenticate: Bearer realm="mobius"` header.

## Refresh tokens

When a request answers `401`, exchange the refresh token for a new pair and retry the request once:

```bash
curl -X POST http://127.0.0.1:8080/api/v1/auth/refresh \
  -H 'Content-Type: application/json' \
  -d "{\"refresh_token\": \"$REFRESH_TOKEN\"}"
```

Refresh tokens rotate. Each successful refresh returns a new refresh token and invalidates the one you sent. **Reusing an old refresh token revokes the whole session**, which signs the device out. To avoid that:

1. Run at most one refresh per session at a time. If several requests fail with `401` together, let one refresh and have the others wait for its result.
2. Store both new tokens before you send any other request.
3. If refresh answers `401`, the session is gone. Discard the tokens and sign in or pair again.

The mobile app follows this pattern: a single-flight refresh on `401`, then one retry of the original request.

```ts
let inflight: Promise<TokenPair | null> | null = null

function refreshOnce(refreshToken: string) {
  inflight ??= fetch(`${baseUrl}/api/v1/auth/refresh`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ refresh_token: refreshToken }),
  })
    .then(async (res) => (res.ok ? ((await res.json()).data as TokenPair) : null))
    .finally(() => {
      inflight = null
    })
  return inflight
}
```

## Store tokens securely

Keep both tokens in the platform's secure storage, such as the iOS Keychain or Android Keystore (the mobile app uses `expo-secure-store`). Never log them or put them in URLs.

## Sign out

[`POST /api/v1/auth/logout`](/docs/reference/logout) revokes the session of the access token, including its refresh token. Discard both tokens afterwards.

Send `{"password": "your new password"}` to [`PUT /api/v1/auth/password`](/docs/reference/change-password) to change the password. A successful change returns `204 No Content` and revokes every session. Sign in again.

## Manage authenticated sessions

[`GET /api/v1/auth/sessions`](/docs/reference/list-auth-sessions) lists signed-in clients in the `data.devices` array. Use the session UUID with `PATCH /api/v1/auth/sessions/{sessionId}` to change its label or `DELETE /api/v1/auth/sessions/{sessionId}` to revoke access.

To report a device model, send `{"model": "Pixel 9 Pro"}` to [`PATCH /api/v1/auth/sessions/current`](/docs/reference/update-current-auth-session). Use a nonblank string of up to 80 characters without control characters. The server accepts the label with `204 No Content` and saves it on a best-effort basis. Reading the account no longer updates the label.

## Recover a lost password

Over HTTPS (or localhost in development), you can reset the account password using the server's `MOBIUS_SERVER_SECRET_TOKEN`:

1. Send `{"secret_token": "<MOBIUS_SERVER_SECRET_TOKEN>"}` to [`POST /api/v1/auth/recovery/verify`](/docs/reference/verify-recovery-token). The server returns a single-use `recovery_token` valid for five minutes.
2. Send `recovery_token`, `password` and `password_confirmation` to [`POST /api/v1/auth/recovery/reset`](/docs/reference/reset-password). The server updates the password, revokes all active sessions and clears pending pairing codes.
