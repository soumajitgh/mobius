---
title: Web design guide
description: Layout, interaction and accessibility patterns for the Mobius web dashboard.
---

# Web design guide

## Wordmark and colors

Use the lowercase `mobius` wordmark in the site header and dashboard sidebar. Render it as text in Geist ExtraBold with `-0.048em` letter spacing. Reserve the standalone **m** for the favicon.

Match the Mobius app icon in `apps/web/src/index.css`. Use charcoal (`#131318`) behind off-white text and coral (`#FF825F`) for primary actions and selected navigation. Use dark text on coral buttons and lime (`#D1F98D`) for focus rings and ready states. Keep status labels visible alongside their colors so readers can distinguish ready, building and queued sessions without relying on color.

## Page layout

Keep the sidebar at the left edge. Let the page header span the workspace, with the title at the leading edge and actions at the trailing edge. The page body fills the available width up to its limit, then shares extra space equally between the outer margins.

| Page | Maximum width |
| --- | --- |
| Dashboard and general pages | 80rem |
| Monitoring, projects, connections, diffs and terminals | 92rem |
| Settings, providers and session chat | 68rem |
| Sign-in, account setup and password recovery | 27rem |

Place the wordmark at the top left. Center the form directly on the full-page background without a card. Use a neutral background and an off-white submit button. Give each password field its own eye button to show or hide its value. For new passwords, display a three-segment meter with a Low, Medium or High label. The browser estimates strength locally without changing the password requirements.

During onboarding, show one continuous progress bar along the top edge of the page. Fill a third of it on each of the account, Git and LLM steps. Keep the step names available to screen readers without displaying them. On the Git and LLM steps, list each provider as a full-width button with its brand logo. Selecting one opens its token form in the same centered layout. Everywhere LLM providers or models are listed, keep **Subscriptions** and **API keys** in separate groups, and name each provider by its kind, such as **Claude subscription** and **Anthropic API**. Split a subscription sign-in into two steps: first only the button that opens the provider's page in a new tab, then the code field, or the waiting message when the provider gives no code. When the provider can redirect, close its tab to reveal Mobius again. Keep explanations out of the forms and link to the docs with **Read the docs**. Show the account and status on connected providers, and give unavailable ones a short reason, such as **Coming soon**.

Use 16 px of side padding, increasing to 24 px at the medium breakpoint and 32 px at the extra-large breakpoint. Size chart and device grids by the space available inside the page so they adapt when the sidebar collapses.

## Dashboard and connections

Use one dashboard layout from the first visit onward. Place the greeting and date above the session and project panels. Keep the pairing panel beside them on wide screens and below them on narrow screens. Give each empty panel an illustration, a label and one short hint. Hide session filters and links to empty lists until there is something to browse. Keep the server address and pairing code under **Connect manually**. Place the App Store and Google Play badges side by side below the manual pairing control. The dashboard refreshes expired codes without closing the manual instructions.

On **Connections**, use **Pair a device** in the page header to open the QR code dialog. Arrange devices in a responsive grid. Each card shows a device illustration, client type, name, last activity and, for the current browser, **This device**. Show the device model when the app reports it. A custom name takes precedence, and clearing it restores the model. Select a card to open its details in a dialog and keep the grid in place. From there, rename the device, unpair it or sign out of the current browser. Pause polling while a dialog is open.

## Sidebar

Show Dashboard, Monitoring and Connections first. Separate links by four pixels and keep the hover background subtler than the selected background. Give the five most recently active projects up to 40% of the space between the navigation links and footer. Keep a link to the full project list beside the heading. Pinned and recent sessions scroll independently of projects in the remaining space.

Show **No projects yet** and **No sessions yet** in matching dashed boxes when the corresponding lists are empty. Count pinned sessions when deciding whether to show the sessions box.

Keep **Settings** at the bottom. Collapse the sidebar to hide both lists. On narrow screens, keep Projects in the bottom bar so the project list remains accessible.

## Settings

On `/settings`, place a vertical navigation menu to the left of the settings groups. On narrow screens, place the links above the groups. Use coral for **Account**, lime for **Connections** and red for **Danger zone**. Mark the selected link with an inset bar and keep the labels visible. Each group is a bordered container with one setting per row: its name and description on the left, and its control, or a summary and a link to its page, on the right. The Account row shows the saved name and sign-in email. **Edit account** opens a dialog for the display name and Git author settings. Keep the email read-only and reopen the dialog on validation errors.

On the LLM configuration page, list harness versions under the default harness: the version in a badge, then one line of details. Put every action in the row's menu. While a harness updates, show an **Updating…** badge and hide its menu. Show why an update failed in the row, in the destructive color, and keep the version that runs visible beside it.

## Implementation and verification

The dashboard lives in `apps/web/` as a standalone React, Vite, TanStack Router, TanStack Query and shadcn/ui application that consumes `@mobius/api`. Routes under `apps/web/src/routes/` stay thin and delegate to feature modules under `apps/web/src/features/`.

Run `make build-web` (or `pnpm --filter @mobius/web... build`) and `pnpm --filter @mobius/web lint` after changing the web app. Check the sign-in form, the expanded and collapsed sidebar and navigation on a narrow screen.
