---
title: Web design guide
description: Layout, interaction and accessibility patterns for the Mobius web dashboard.
---

# Web design guide

## Wordmark and colors

Use the lowercase `mobius` wordmark in the site header and dashboard sidebar. The shared `brandLink` template renders it as text in Geist ExtraBold with `-0.048em` letter spacing. Reserve the standalone **m** for the favicon.

Use the dark theme in `server/internal/transport/web/styles/input.css`. Pair warm white text with near-black surfaces tinted toward orange, and dark text with orange buttons. Use orange for the current destination and keyboard focus. Keep status labels visible alongside their colors so readers can distinguish ready, building and queued sessions without relying on color.

On the dashboard, use shades of the shared orange for the pairing screen's gradients and accents. Keep the QR code still. Use soft gradients and brief hover effects around the code. Show a still frame when the user prefers reduced motion.

Run `make -C server web-build` after changing the stylesheet. Check the sign-in form, the expanded and collapsed sidebar and the navigation on a narrow screen.
