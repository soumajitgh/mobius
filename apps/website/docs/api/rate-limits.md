---
title: Rate limits
description: How the Mobius server limits request rates and how clients should back off.
---

# Rate limits

Mobius limits request rates to protect sign-in from guessing and to keep a small server responsive. When you exceed a limit the server answers `429 Too Many Requests` with the code `rate_limited`.

```json
{ "type": "about:blank", "title": "Too Many Requests", "status": 429, "code": "rate_limited" }
```

## Current limits

| Requests | Keyed by | Sustained rate | Burst |
| --- | --- | --- | --- |
| Unauthenticated auth `POST` operations: setup, sign-in, pairing code exchange and recovery | Client IP address | 1 request every 5 seconds | 10 |
| Token refresh (`POST /api/v1/auth/refresh`) | Client IP address | 1 request per second | 10 |
| Authenticated mutating operations (`POST`, `PUT`, `PATCH`, `DELETE`) | Account | 2 requests per second | 20 |
| Authenticated read operations (`GET`, including monitoring) | Account | 5 requests per second | 30 |

Each limit also has a server-wide cap. These values are server defaults, not part of the contract, and may change. Design clients to handle `429` from any operation.

IP-keyed limits use the direct peer address unless the peer is inside the server's configured trusted proxy CIDR (`MOBIUS_SERVER_TRUSTED_PROXY`), in which case the server reads the left-most client IP from `X-Forwarded-For`. Clients behind an untrusted proxy or the same NAT share one bucket.

## Handling `429`

1. Stop sending the request that was limited.
2. Wait for the number of seconds in `Retry-After` when the response has one, otherwise back off exponentially with jitter, starting at about one second.
3. Retry. Do not retry in a tight loop; every attempt counts against the limit.

Poll monitoring endpoints at the `poll_ms` interval the server returns rather than on a fixed fast timer. See [Monitoring](./monitoring.md).
