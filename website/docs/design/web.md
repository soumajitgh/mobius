---
title: Web design guide
description: Layout, interaction and accessibility patterns for the Mobius web dashboard.
---

# Web design guide

## Wordmark and colors

Use the lowercase `mobius` wordmark in the site header and dashboard sidebar. The shared `brandLink` template renders it as text in Geist ExtraBold with `-0.048em` letter spacing. Reserve the standalone **m** for the favicon.

Use the dark theme in `server/internal/transport/web/styles/input.css`. Pair cream text with graphite surfaces and dark text with coral buttons. Use coral for the current destination and keyboard focus. Keep status labels visible alongside their colors so readers can distinguish ready, building and queued sessions without relying on color.

On the dashboard, use the shared graphite, cream and coral colors for the pairing screen. Keep the QR code still. Animate the flames and embers once with GSAP when the welcome screen appears. Skip the animation when the user prefers reduced motion.

Run `make -C server web-build` after changing the stylesheet. Check the sign-in form, the expanded and collapsed sidebar and the navigation on a narrow screen.
