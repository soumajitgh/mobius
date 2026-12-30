---
title: <Topic in sentence case>
description: <One sentence that says what the page lets the reader do, ending with a period.>
---

<!--
API guide template. See apps/marketing/STYLE_GUIDE.md#document-types.
Golden examples: apps/marketing/docs/api/authentication.md, apps/marketing/docs/api/pagination.md.
Copy this file to apps/marketing/docs/api/<topic>.md, add it to apps/marketing/sidebars.ts,
and delete every comment and placeholder. Drop sections that do not apply;
do not add filler to keep them.
-->

# <Topic in sentence case>

<!-- One or two sentences: what this part of the API is, and why it works the way it does. -->

<!-- Optional: a table of the operations or URLs this page covers, each linked to /docs/reference/<operation-id>. -->

## <Core task, as an imperative verb phrase>

<!--
The most common thing a client does, with a runnable request and the real response.
Use http://127.0.0.1:8080 and $ACCESS_TOKEN. Link the first mention of each
operation: [`GET /api/v1/...`](/docs/reference/<operation-id>).
-->

```bash
curl http://127.0.0.1:8080/api/v1/<path> \
  -H "Authorization: Bearer $ACCESS_TOKEN"
```

```json
{}
```

<!--
Then the rules the reference cannot express, as a list:
- defaults, limits and ranges, with numbers;
- ordering and consistency guarantees, and what is not guaranteed;
- what a client must send together, or must not send.
-->

## <Concept or second task>

<!-- Explain why when a rule is not obvious. Link to the page that owns a topic instead of repeating it. -->

## <Errors or edge cases>

<!--
The error codes a client should handle on this page, and what to do for each.
Link to Errors (../errors.md) for the problem format instead of restating it.
-->

| Code | Status | What to do |
| --- | --- | --- |
| `<code>` | <status> | <Action the client takes.> |
