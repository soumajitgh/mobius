---
title: Monitoring
description: Read host, server and sandbox resource usage efficiently with conditional requests and incremental time series.
---

# Monitoring

The monitoring operations report how busy the Mobius host and its sandboxes are. They are designed for a phone polling over a mobile network: the summary supports conditional requests, and the series can be fetched incrementally and downsampled.

## Summary

[`GET /api/v1/monitoring/summary`](/docs/reference/get-monitoring-summary) returns the latest snapshot: server status, host CPU, memory, swap and disk, each sandbox's usage, and the time ranges the series supports.

- `available` is `false` when metrics collection is not configured on this server.
- `sampled` is `false`, and `host` is absent, until the first host sample is collected.
- `docker_error` is `true` when the server cannot read sandbox metrics from Docker.

### Conditional requests

The summary sends `Cache-Control: private, no-cache` and a weak `ETag` (`W/"..."`). Send it back in `If-None-Match`, and the server answers `304 Not Modified` with no body when nothing changed:

```bash
curl -i http://127.0.0.1:8080/api/v1/monitoring/summary \
  -H "Authorization: Bearer $ACCESS_TOKEN" \
  -H 'If-None-Match: W/"a1b2c3"'
```

Keep the last body with its ETag and reuse it on `304`.

## Time series

[`GET /api/v1/monitoring/series`](/docs/reference/get-monitoring-series) returns aligned columns: one `timestamps` array in Unix milliseconds, and value arrays of the same length for the host and for each sandbox. A `null` value is a gap with no sample.

| Parameter | Description |
| --- | --- |
| `range` | Window to read: `15m` (default), `1h`, `6h`, `24h` or `7d`. |
| `from` | Inclusive start time, e.g. `2027-01-01T10:00:00Z`. |
| `to` | Exclusive end time, e.g. `2027-01-01T10:05:00Z`. |
| `max_points` | 16 to 500. The server downsamples when the window has more points. |

```bash
curl "http://127.0.0.1:8080/api/v1/monitoring/series?range=1h&max_points=120" \
  -H "Authorization: Bearer $ACCESS_TOKEN"
```

The response says how to keep it fresh:

- `poll_ms` is how often new points arrive for this range. Poll no faster.
- `live` is `true` when the range holds raw samples rather than rolled-up buckets.
- `gap_ms` is the spacing beyond which two points should not be joined in a chart.
- `events` marks sandbox `started` and `stopped` moments to annotate the chart.

Both this endpoint and session metrics accept RFC 3339 bounds within retained data, at millisecond precision. Because `from` is inclusive, the first point of an incremental response can repeat your last one. Drop points whose timestamp you already hold.

Monitoring reads share the authenticated read [rate limit](./rate-limits.md). Stop polling when the screen is not visible.
