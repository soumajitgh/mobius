# Documentation style guide

This guide defines how to write pages for the Mobius documentation site in `apps/website/docs/`. It applies to people and to coding agents. The writer and the reviewer apply it.

The guide lives outside `apps/website/docs/` so that Docusaurus does not publish it. So do the page templates in [`apps/website/doc-templates/`](./doc-templates/).

## Audience

Readers are developers who build clients for a Mobius server or contribute to Mobius. They know HTTP, JSON, Git and their own platform. Do not explain general concepts such as bearer tokens or exponential backoff. Do explain everything specific to Mobius: its limits, defaults, ordering guarantees, error codes and failure modes.

## Document types

Identify the type before you write, and follow its template. Each type has a different depth. Short is not the goal; the reader's task is.

| Type | Purpose and depth | Template | Golden example |
| --- | --- | --- | --- |
| Introduction | What Mobius is and where to go next. A few paragraphs and links; no procedures. | None | [`index.md`](./docs/index.md) |
| API guide | How part of the API behaves as a whole: the model, the rules that the reference cannot express, a complete example, edge cases and errors. Thorough. | [`api-guide.md`](./doc-templates/api-guide.md) | [`api/authentication.md`](./docs/api/authentication.md), [`api/pagination.md`](./docs/api/pagination.md) |
| Reference table page | A closed set of values, such as error codes or limits, with the meaning of each and what a client should do. Exhaustive. | [`api-guide.md`](./doc-templates/api-guide.md) | [`api/errors.md`](./docs/api/errors.md), [`api/rate-limits.md`](./docs/api/rate-limits.md) |
| How-to guide | One task from start to verified result, for a reader who already knows the concepts. Prerequisites, numbered steps, a check that it worked. | [`how-to.md`](./doc-templates/how-to.md) | [`guides/toolchain.md`](./docs/guides/toolchain.md) |
| Contributor guide | Conventions for building part of Mobius, such as the mobile app. Rules with their reasons, and where the code lives. | None | [`design/mobile.md`](./docs/design/mobile.md) |
| API reference | Every operation and schema. **Generated** from [`packages/api/openapi.yaml`](../../packages/api/openapi.yaml) into `docs/reference/`; never edit it by hand. Improve it by improving the operations and `doc` tags in the feature API packages, such as `apps/server/internal/project/projectapi`. | None | Any page under `/docs/reference` |

Before you write a page, read its golden example. When a page would mix types, split it, or link to the page that covers the other part.

### What an API guide must cover

An API guide is incomplete until it answers each of these that applies:

- What the resource or mechanism is, in one or two sentences, and why it works the way it does.
- A runnable request and its real response.
- Defaults, limits and allowed ranges, with numbers: "`limit` is 1 to 256 and defaults to 100", not "`limit` is bounded".
- Ordering, pagination and consistency guarantees, and what is not guaranteed.
- The error codes a client should handle, and what to do for each.
- Retry, idempotency and concurrency behavior.
- What happens at the edges: empty results, a server restart, an expired token, a deleted resource.

Concise does not mean incomplete. Cut words, not facts.

## Voice and tone

- Address the reader as "you". Do not write "we", "our" or "let's".
- Write in the present tense: "the server answers `409`", not "the server will answer `409`".
- Use the active voice and say who acts: "the server revokes the session", not "the session is revoked".
- Give instructions in the imperative: "Send the access token in the `Authorization` header."
- Do not use contractions. Write "do not", "cannot" and "it is".
- Be neutral and exact. Do not use marketing words ("powerful", "seamless"), hedges ("basically", "simply", "easily") or politeness ("please", "feel free to").
- Explain why when a rule is not obvious. "Run at most one refresh per session at a time" is incomplete without "reusing an old refresh token revokes the whole session".
- State facts once. Link to the page that owns a topic instead of repeating it. For example, every guide links to [Errors](./docs/api/errors.md) instead of restating the problem format.
- Do not describe the future or the past of the product ("currently", "soon", "new"). Describe what is true now. If behavior may change, say so: "These values are server defaults, not part of the contract, and may change."

## Terminology

Use one term for one thing.

| Use | Not |
| --- | --- |
| sign in, sign out (verbs); sign-in (noun) | log in, login, log out, logout |
| WebSocket | Websocket, web socket |
| OpenAPI | Open API, OpenApi |
| GitHub, Git | Github, git (in prose) |
| repository | repo |
| default branch | master branch |
| email | e-mail |
| allowlist, denylist | whitelist, blacklist |

Mobius terms:

| Term | Meaning |
| --- | --- |
| installation | One Mobius server and its data. An installation has one account. |
| account | The single user of an installation. |
| project | A Git repository and the setup instructions its sessions follow. |
| session | A coding agent's work in a project, on its own branch, in its own sandbox. |
| harness | The coding agent program a session runs: OpenCode, Codex, Claude Code or Antigravity. |
| sandbox | The Docker container a session runs in. |
| sandbox image | The Docker image a sandbox starts from: the Mobius base image `mobius/base:v1`, or an image built from it that a project chooses. |
| toolchain | The language runtimes and tools a repository pins in a mise configuration file, which each session installs in its sandbox. |
| tool cache | The directory of a project that keeps its sessions' installed toolchains, mounted at `/var/lib/mobius-tools`. |
| dashboard | The React web application (`apps/web`) that connects to a Mobius API server. Lowercase. |
| mobile app | The Expo app. Write "Expo app" only where the framework matters. |
| access token, refresh token, token pair | The credentials described in [Authentication](./docs/api/authentication.md). |

When a page introduces a new Mobius term, define it on first use and add it to this table.

## Headings

- Use sentence case: "Get a token pair", not "Get A Token Pair". Proper nouns keep their capitals.
- Give each page one `#` heading, equal to its front matter `title`.
- Name task sections with an imperative verb ("Sign out", "Send the access token"). Name concept sections with a noun ("Refresh tokens", "Status codes").
- Do not end headings with punctuation. Code in headings is fine when it is the subject: "Handling `429`".

## Formatting

- **Front matter.** Every page except the introduction has `title` and `description`. The description is one sentence, ends with a period and says what the page lets the reader do. It appears in search results.
- **Code.** Put identifiers, field names, values, headers, paths, status codes and error codes in backticks.
- **Operations.** Write an operation as `METHOD /path` and link its first mention on a page to the generated reference: ``[`GET /api/v1/account`](/docs/reference/get-account)``.
- **Status codes.** Write a status and error code together: "answers `409 onboarding_required`". Use "answers" for the status and "returns" for the body.
- **Examples.** Use `http://127.0.0.1:8080` as the base URL, and `$ACCESS_TOKEN`, `$REFRESH_TOKEN` and `$PROJECT_ID` for values the reader supplies. Show the `curl` request first, then the JSON response. Keep URLs on one line so the command can be copied. Examples must run against a real server and return what the page shows.
- **Lists.** Do not use a serial comma: "readiness, version and uptime". A list that completes the sentence before it starts each item in lowercase. Use numbered lists only for steps that happen in order.
- **Lead-ins.** Introduce a list item with a bold or code term followed by a colon: "**Empty**: explain the first useful action." Do not use dashes for this.
- **Tables.** Use a table for a closed set of values with the same attributes, such as codes, limits or parameters. Put the identifier in the first column.
- **Emphasis.** Use bold only for the single fact a reader must not miss, such as the warning that reusing a refresh token revokes the session.
- **Links.** Link to other pages by relative path to the `.md` file (`./errors.md#retrying`) so Docusaurus checks them. Link to the generated reference by its absolute route (`/docs/reference/...`).
- **Sidebar.** Add every new page to `apps/website/sidebars.ts`.

## Accuracy

The source of truth is the code, not the existing documentation.

- Check every request, response, field, default, limit and error code against [`packages/api/openapi.yaml`](../../packages/api/openapi.yaml) and the server code under `apps/server/`.
- Do not invent behavior. If you cannot confirm something, leave it out and say so in the pull request.
- When a change to the API or server changes documented behavior, update the guide in the same pull request.

## Review checklist

Run `make docs-build`, then check the page against this list.

1. **Accuracy.** Every technical claim matches `packages/api/openapi.yaml` and the server code, and every example runs.
2. **Completeness.** The page covers everything its [document type](#document-types) requires, including limits, errors and edge cases.
3. **Depth.** The page explains why where a rule is not obvious, and does not explain what the audience already knows.
4. **Structure.** The page follows its template and matches its golden example.
5. **No repetition.** Facts owned by another page are linked, not restated.
6. **Terminology and tone.** Terms match [Terminology](#terminology), and the voice matches the rest of the site.
7. **Links.** Operations link to the reference, and `make docs-build` reports no broken links or anchors.
