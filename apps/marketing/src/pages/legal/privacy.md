---
title: Privacy policy
description: What data the Mobius mobile app, a Mobius server and this website collect, where it goes and how to delete it.
---

# Privacy policy

Effective date: 16 December 2026

This policy covers the Mobius mobile app (package `dev.soumajit.mobius`), the Mobius server software and this website, `mobius.soumajit.dev`.

## Summary

Mobius is self-hosted. You run your own Mobius server, and the mobile app talks only to the server you pair it with. The Mobius developers do not run a server for you, do not receive your data and do not collect analytics, crash reports or advertising identifiers.

## The mobile app

The app sends requests only to the server address you enter or scan during pairing. It does not contain analytics, advertising or crash-reporting software.

### Data stored on your device

| Data | Where | Purpose |
| --- | --- | --- |
| Server address, access token and refresh token | The operating system's secure storage (Keychain on iOS, Keystore-backed storage on Android) | Keep you signed in to your server |
| App settings | A local database on the device | Remember your preferences |
| Command usage counts | A local database on the device | Suggest the commands you use most in each project |

This data does not leave your device, except that the app sends its tokens to your own server to authenticate.

### Permissions

| Permission | When the app asks | What happens to the data |
| --- | --- | --- |
| Camera | When you scan a pairing QR code or take a photo to attach to a session | The app reads the QR code on the device. A photo you take is sent only to your server, as an attachment to the session you chose. |
| Photos | When you pick images to attach to a session | The app resizes large images, then sends only the images you selected to your server. |

The app also reads, on the device only, whether the network is connected and whether Low Power Mode or Battery Saver is on. It uses them to pause requests while offline and to refresh less often in data saver mode. It does not send this information anywhere.

## Your Mobius server

The server stores your account, projects, sessions, conversation history, attachments, connected Git provider credentials and model provider keys on the machine where you run it. You, as the operator, control that data and are responsible for it.

The server contacts third-party services only when you configure them:

- **Git providers** (GitHub, GitLab or Gitea): to clone repositories and open pull requests with the credentials you add.
- **Model providers** (such as Anthropic, OpenAI, Google Gemini or OpenRouter): to run coding sessions and generate titles. Prompts, code and attachments from a session go to the provider you choose, under that provider's privacy policy.

## This website

This website is a static documentation site hosted on GitHub Pages. It sets no cookies and runs no analytics. Your browser stores your light or dark theme choice locally. GitHub, as the host, may log visitor IP addresses for security; see the [GitHub Privacy Statement](https://docs.github.com/en/site-policy/privacy-policies/github-general-privacy-statement).

## Delete your data

- **Unpair** the device in the app's settings to remove the server address and tokens from the device and sign out of your server.
- **Uninstall** the app to remove all data it stored on the device.
- **Server data** stays on your server. Delete it there; the Mobius developers hold no copy.

## Children

Mobius is a developer tool and is not directed at children under 13.

## Changes

Changes to this policy appear on this page with a new effective date. The history of this page is public in the [Mobius repository](https://github.com/soumajitgh/mobius/commits/main/apps/marketing/src/pages/legal/privacy.md).

## Contact

Ask questions about this policy by opening an issue in the [Mobius repository](https://github.com/soumajitgh/mobius/issues).
