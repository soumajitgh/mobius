---
title: Mobile design guide
description: Layout, interaction and accessibility patterns for the Mobius Expo app.
---

# Mobile design guide

Design for someone checking a running session on a phone. They should be able to identify the project, understand what changed and reach the next action with one hand. Give the most space to the conversation, diff or measurement they came to see.

## Build the screen around the task

| Surface | First read | Interaction |
| --- | --- | --- |
| Tasks | Running tasks, queued follow-ups and recent history | Tap a count to filter, tap it again to show the board. Use the menu on each task for its full prompt and actions. |
| Sessions | Title, project, local time and any status requiring attention | Keep day groups and server order. Tap a row to resume. Use the folder button to browse Projects. Use vertical three dots for secondary actions. |
| Projects | Project name and recent activity | Reuse the Sessions list rhythm. Keep search, filtering and sorting in the header. |
| Monitoring | Metric, value, unit and time range | Keep units visible while scrubbing. Distinguish missing samples from zero. |
| Session | Session title, project and working state | Keep chat primary and the composer reachable above the keyboard. Open changes and review on demand. |
| Settings | Setting name, current value and effect | Group by purpose. Search across groups and let people act directly in results. |

Tasks is the first tab, followed by Sessions, Monitoring and Settings. Use **New task** to select an existing session, or **Queue a follow-up** in the session menu. Each task runs one prompt using the session’s workspace, model and approval settings. Open a running task to answer a permission request. History includes the latest 50 finished tasks. **Queue again** opens the instructions for review before submission.

The server stores the queue and continues after the phone disconnects. It starts the oldest eligible follow-up, one at a time in each session. Independent sessions can run in parallel. The queue menu sets an account limit of one, two or four concurrent tasks, restores **Auto**, or pauses new starts. Pausing leaves active turns running. Cancelling a running task does not undo changes.

Queued work survives server restarts. Interrupted work appears in history without automatic replay. Check the session before resubmitting. Deleting a session removes its tasks.

Use the four main tabs for switching destinations. On detail screens, preserve a clear route back to the previous list and its scroll position. Keep persistent controls clear of system insets.

## Visual language

Use `BrandLogo` on the pairing screen. It renders the lowercase `mobius` wordmark in Geist ExtraBold with the same spacing as the [dashboard wordmark](web.md#wordmark-and-colors). Reserve the standalone **m** for the app icon.

The pairing screen fits one screen without scrolling. Keep the camera square, with **Connect manually** directly below it. The finder dims the camera outside its frame and snaps its corners onto a code once it reads one. Below the camera, an edge-to-edge panel links to the [server setup guide](../guides/set-up-server.md). The code lives in `features/setup/`.

The app is dark-only, whatever the system appearance. Use the semantic colors and Geist families in `mobile/src/core/theme/tokens.ts`. Keep native props and `mobile/global.css` aligned. The measurements below use React Native layout units and allow text to scale.

| Element | Starting point |
| --- | --- |
| Canvas | Near-black background with one faint `PageGradient` behind the header. Reserve the raised card surface for inputs and sheets. |
| Header | 16 horizontal inset, 60 minimum height, 23 semibold `PageTitle`. Keep actions aligned to the trailing edge. |
| Section | 13 medium muted label, 20 space above, thin rule filling the remaining width. |
| Row | 64 minimum height for two lines. Use 15 medium for the title, 13 regular for supporting text and 20 line height. Align dividers with text. |
| Numbers and code | Geist Mono for paths, identifiers and values that benefit from aligned digits. Keep prose in Geist Sans. |
| Accent | Use the Midnight palette. Use cool white for primary actions and focus, with dark text on buttons. Use lighter blue-gray surfaces for selected rows and sheets. Reserve destructive red for a destructive action or error. Pair status colors with words. |

Prefer spacing and a single divider between neighbors. Repeated folder or chat glyphs add little when every row represents the same object. Use an icon when it distinguishes an action, a favorite or a change in state.

## Choose a control

| Intent | Pattern | Example |
| --- | --- | --- |
| Change a boolean immediately | One accessible switch. The row and switch share the same action and state. | Haptic feedback |
| Select one of several modes | Show the value and a chevron. Open a sheet with short descriptions and one checked option. Apply on selection. | Data saver |
| Inspect details | Show a compact summary. Make full values selectable in the detail view. | Server address |
| Edit a short value | Show the value in use. Open a sheet with labeled fields, say what a blank field falls back to and save with one primary button. Keep the sheet open and mark the field the server rejects. | Commit author |
| Manage from the web | List what is connected and its status. Link to the web dashboard page that adds, replaces or removes it. | Git providers |
| Disconnect or remove | Separate the action from routine controls. Explain the consequence and offer Cancel before committing. | Unpair device |

For example, **Auto** describes a saved preference. **Reduced refresh rate** describes its effect right now. Show both when the operating system can change the outcome. Keep the explanation of each mode in the sheet.

Use `shared/components/search-field.tsx` in place of the title while searching. Match familiar terms such as “vibration” as well as visible labels. Hide empty groups, offer a clear action for zero results and restore the full list on close. Preserve the query when a sheet closes.

## Handle changing data

- **Initial load**: reserve the content area and label what is loading. Wait for stored preferences before offering edits.
- **Refresh or offline**: retain useful cached rows. Mark stale or offline data and keep local controls available. Pairing alone does not establish server reachability.
- **Empty**: explain the first useful action. When filters hide existing data, offer to clear them.
- **Failure**: isolate the affected region. Offer retry for failed reads and explain when an edit may only last until restart.
- **Pending action**: prevent duplicate submissions, expose the busy state and restore the action if it fails.

## Compose a message

The composer spans the full width at the bottom of the session, on a raised card with rounded top corners. Leave 12 units between the message field and toolbar. The code lives in `features/sessions/composer/session-composer.tsx`.

- **Toolbar**: keep one add button, the model, the approval mode and send. Drop the provider prefix from the model name in the toolbar.
- **Model picker**: show full model IDs grouped by provider. Search by model, provider or connection name. Show only models the session harness can run. Show starred models first with their provider names. Mark the current choice with a check and label the account default separately. If the model disappears, prompt for another choice and keep the draft.
- **Commands**: when the draft is only `/` and a query, list matching commands between the chat and the field, ranked like the command sheet. Picking one fills `/name ` and keeps the keyboard open. Typing a space closes the list.
- **Add**: the add button opens one sheet with files, photos, camera and the full command list. Turn off the image choices when the harness does not accept images or the message already has 4, and say why under the choices.

## Show the agent's browser

While a session's browser runs, the chat shows a pop-up between the review link and the composer, or the permission card when one waits. It holds a live thumbnail on the left, a **Live** label with the page's host, and the agent's current browser action or the page title. The code lives in `features/sessions/browser/browser-dock.tsx`.

- **Placement**: keep the pop-up out of the way of typing. Hide it while the keyboard is open, while searching and outside the chat, so the composer keeps its place.
- **Live picture**: load each new picture on top of the previous one and swap only after it has drawn, so the thumbnail never flashes empty. Open the stream only while the pop-up or the full view is visible and the app is in the foreground.
- **Full view**: tapping the pop-up opens the browser at full size over the session. It follows the agent's active tab and is view-only, so say so instead of offering controls that do nothing.
- **Dismissal**: ✕ hides the pop-up until the browser stops and starts again. Keep a **Watch the agent's browser** menu item so the view stays reachable.

## Review on a phone

1. Check a narrow screen and enlarged text. Let rows grow, keep values readable and make truncated identifiers available in full.
2. Aim for touch targets of at least 44 points on iOS and 48 dp on Android. Check readable contrast, visible focus, control roles and announced checked states with VoiceOver or TalkBack.
3. Open the keyboard, search, change a setting and dismiss the sheet using Back or Close. Verify focus, scrolling and the saved value after a restart.
4. Try slow loading, an offline refresh and a failed action. Confirm that a retry cannot duplicate work.
5. Respect disabled haptics and reduced motion. Every action needs visible feedback even when vibration and animation are off.

Component paths above are relative to `mobile/src/`. Start with `shared/components/list-layout.tsx`, `shared/components/list-toolbar.tsx`, `shared/components/bottom-sheet.tsx` and `features/settings/settings-layout.tsx` when extending these patterns.
