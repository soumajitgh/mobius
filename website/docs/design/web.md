---
title: Web design guide
description: Layout, interaction and accessibility patterns for the Mobius web dashboard.
---

# Web design guide

## Wordmark and colors

Use the lowercase `mobius` wordmark in the site header and dashboard sidebar. The shared `brandLink` template renders it as text in Geist ExtraBold with `-0.048em` letter spacing. Reserve the standalone **m** for the favicon.

Use the dark theme in `server/internal/transport/web/styles/input.css`. Pair warm white text with near-black surfaces tinted toward orange, and dark text with orange buttons. Use orange for the current destination and keyboard focus. Keep status labels visible alongside their colors so readers can distinguish ready, building and queued sessions without relying on color.

On the dashboard's pairing screen, use flat colors: the page background, orange for accents, and no gradients. The screen shows until the first session starts. It shows the QR code, three setup steps with the app store links, and app screenshots in phone frames on wide screens. Keep the server address and pairing code behind **Connect manually**, which reveals them for typing into the app. The panel swaps in a new code when the old one expires.

Keep the QR code and the pairing panel still. GSAP in `assets/js/dashboard.js` runs the entrance, the phones' slow float, the pointer tilt and the new-code reveal. Keep that motion around the code, not on it. Show a still frame when the user prefers reduced motion. To refresh the screenshots, capture the app's screens without the status bar and save them as WebP in `assets/images/`.

## Sidebar

The sidebar starts with the Dashboard, Monitoring and Devices links. Below them, two lists scroll: the five most recently active projects, with a link to the projects page, and the recent sessions, with pinned sessions above them. The app store links and **Settings** stay at the bottom. When the sidebar collapses to a rail, it hides the lists and shows a projects icon instead. On narrow screens, the links and **Settings** form a bar along the bottom.

**Settings** opens `/web/settings`, which lists every setting in titled groups. Each group is a `settings-list` container with one setting per row: its name and description on the left, and its control, or a summary and a link to its page, on the right. Add new settings to that page, not to the sidebar.

Run `make -C server web-build` after changing the stylesheet. Check the sign-in form, the expanded and collapsed sidebar and the navigation on a narrow screen.
