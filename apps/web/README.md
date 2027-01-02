# Mobius Web Dashboard (`@mobius/web`)

React + TypeScript + Vite web application for administering a Mobius server, monitoring host and sandbox telemetry, pairing mobile devices, managing Git/LLM connections and harnesses, browsing projects and sessions, and viewing live session transcripts.

## Stack

- **Framework & routing**: React 19, Vite 8, TanStack Router (file-based routes under `src/routes/`)
- **Data & state**: `@mobius/api` (OpenAPI-typed Axios client + WebSocket streams), TanStack Query, Zustand (`src/stores/`)
- **UI**: Tailwind CSS v4, shadcn/ui + Radix UI primitives (`src/components/ui/`), Recharts, Shiki, `react-markdown`, `qrcode.react`

## Hosting

The app lives under `/web/` (`base` in `vite.config.ts`). Release builds of `apps/server` embed `dist/` and serve it there. In development, run `make dev` from the repository root to serve both the API and the Vite dashboard on `http://127.0.0.1:8080` (Go proxies `/web` to Vite), or run `make dev-web` to start Vite standalone on `http://localhost:5173/web/`. [Host it on another origin](../../docs/self-hosting.md#serve-over-https)

## Configuration

Set these in the `.env` in the repository root when pointing the dashboard at a non-default API server. Vite puts only `MOBIUS_WEB_*` variables in the browser bundle:

| Variable                      | Default                         | Purpose                                                                                                                                                                              |
| ----------------------------- | ------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `MOBIUS_WEB_API_BASE_URL`     | `""` (same origin / Vite proxy) | Full origin of the Go API server when hosted separately (for example `https://api.example.com`). Configure `MOBIUS_SERVER_CORS_ORIGINS` on `apps/server` to match this app's origin. |
| `MOBIUS_WEB_API_PROXY_TARGET` | `http://localhost:8080`         | Dev-only Vite proxy target for `/api` and `/editor` when `MOBIUS_WEB_API_BASE_URL` is empty.                                                                                         |

## Scripts

Run from the repository root with `pnpm --filter @mobius/web <script>` (or via Turborepo):

- `dev` — start the Vite dev server on `http://localhost:5173/web/`
- `build` — typecheck (`tsc -b`) and build static assets into `dist/`
- `preview` — preview the production build locally
- `typecheck` — run TypeScript project references check
- `lint` — run ESLint (`@mobius/eslint-config/react`)
- `fmt` / `fmt:check` — format or check formatting with Prettier (`@mobius/prettier-config`)

## Structure

- `src/routes/` — thin TanStack Router route modules (`_auth`, `_onboarding`, `_protected`)
- `src/features/` — feature modules (`auth`, `onboarding`, `navigation`, `dashboard`, `devices`, `monitoring`, `projects`, `sessions`, `connections`, `settings`), each exposing cross-feature imports via `index.ts`
- `src/components/` — shared shadcn/ui primitives and route error boundaries
- `src/lib/` — `@mobius/api` client wiring, TanStack Query client, formatting, Shiki highlighter, and env validation
- `src/hooks/` — shared React hooks (`useSystemStream`, `useMobile`)
- `src/stores/` — persisted client UI state (`useUIStore`)

Follow the [Web design guide](../website/docs/design/web.md) when adding or updating screens.
