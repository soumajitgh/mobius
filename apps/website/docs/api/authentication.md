---
title: Authentication
description: Sign in or pair a device, send access tokens, and rotate refresh tokens safely.
---

# Authentication

Mobius uses short-lived bearer access tokens and rotating refresh tokens. A client gets its first token pair by signing in or by pairing, sends the access token on every request, and exchanges the refresh token for a new pair when the access token expires.

## The installation account

A Mobius installation has one account. Until it exists, [`GET /api/v1/onboarding/status`](/docs/reference/onboarding-status) returns `{"initialized": false}` and authenticated operations answer `409 onboarding_required`. Create the account once with [`POST /api/v1/onboarding`](/docs/reference/complete-onboarding) (supplying your name, email and password; answers `201 Created` with the account, or `409 already_initialized` if the account already exists), or in the dashboard at `/onboarding`. Restrict network access to the server until you do. Your account name and email also serve as the default Git commit author identity for session sandboxes, and you can override them with [`PATCH /api/v1/account`](/docs/reference/update-account), which returns the updated account.

## Get a token pair

### Sign in with email and password

```bash
curl -X POST http://127.0.0.1:8080/api/v1/auth/signin \
  -H 'Content-Type: application/json' \
  -d '{"email": "you@example.com", "password": "correct horse battery staple"}'
```

```json
{
  "access_token": "eyJhbGciOiJIUzI1NiIsInR5cCI6IkpXVCJ9...",
  "refresh_token": "3q2-7wE...",
  "expires_in": 900
}
```

Wrong credentials answer `401 invalid_credentials`. Browser clients such as the web dashboard send `X-Client-Platform: web` so the server records the session as a web device in **Connections**. See [`POST /api/v1/auth/signin`](/docs/reference/sign-in).

### Pair a device

When verifying a session with [Get account](/docs/reference/get-account), the mobile app sends its hardware model in the optional `X-Mobius-Device-Model` header. The value is percent-encoded. The server stores it with the session for display in **Connections**. It is a client-reported label and does not prove device identity.

The mobile app pairs instead of asking for a password. Open **Dashboard** or select **Pair a device** on **Connections**. The QR code contains the pairing code and server URL. On the dashboard, select **Connect manually** to see both values.

```text
mobius://pair?url=http%3A%2F%2F192.168.1.10%3A8080&code=ABCD-EFGH
```

The app reads the `url`, then exchanges the `code` for a token pair:

```bash
curl -X POST http://192.168.1.10:8080/api/v1/auth/pair \
  -H 'Content-Type: application/json' \
  -d '{"code": "ABCD-EFGH"}'
```

Pairing codes are single-use and expire after five minutes. Select **Refresh code** on either page to replace the current code. The response has the same shape as sign-in. See [`POST /api/v1/auth/pair`](/docs/reference/pair-device).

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
    .then(async (res) => (res.ok ? ((await res.json()) as TokenPair) : null))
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

Changing the account's password with [`PATCH /api/v1/account`](/docs/reference/update-account) revokes every existing session.

## Recover a lost password

Over HTTPS (or localhost in development), you can reset the account password using the server's `MOBIUS_SERVER_SECRET_TOKEN`:

1. Send `{"secret_token": "<MOBIUS_SERVER_SECRET_TOKEN>"}` to [`POST /api/v1/auth/recovery/verify`](/docs/reference/verify-recovery-token). The server returns a single-use `recovery_token` valid for five minutes.
2. Send `recovery_token`, `password` and `password_confirmation` to [`POST /api/v1/auth/recovery/reset`](/docs/reference/reset-password). The server updates the password, revokes all active sessions and clears pending pairing codes.
