---
title: Terms of service
description: The terms for using the Mobius mobile app, the Mobius server software and this website.
---

# Terms of service

Effective date: 16 December 2026

These terms cover the Mobius mobile app (package `dev.soumajit.mobius`), the Mobius server software and this website, `mobius.soumajit.dev`. By using any of them, you agree to these terms. If you do not agree, do not use them.

## The software license

The Mobius source code is licensed under the [Apache License 2.0](https://github.com/soumajitgh/mobius/blob/main/LICENSE). These terms do not limit the rights that license gives you. Where these terms and the license conflict for the source code, the license applies.

The license does not grant permission to use the Mobius name or logo, except to describe where the software came from.

## Self-hosted software

Mobius is self-hosted. You run your own Mobius server, and the mobile app connects only to the server you pair it with. The Mobius developers do not operate a Mobius service, do not hold an account for you and cannot access your server or its data. How the app, the server and this website handle data is described in the [privacy policy](./privacy.md).

## Your responsibilities

When you run a Mobius server or use the app, you are responsible for:

- **Your server**: securing the machine, the network and the data it stores. Production servers require HTTPS; see the [README](https://github.com/soumajitgh/mobius#readme).
- **Agent actions**: coding agents in a session run commands in a sandbox and can commit and push changes with the credentials you add. Review their work before you merge or deploy it.
- **Credentials**: the Git provider tokens and model provider keys you add, and the cost of the requests the server makes with them.
- **Lawful use**: using Mobius only on repositories, systems and data you are allowed to use, and in line with the laws that apply to you.

## Third-party services

Mobius works with services the Mobius developers do not control, such as Git providers (GitHub, GitLab and Gitea), model providers (such as Anthropic, OpenAI, Google Gemini and OpenRouter), the Apple App Store, Google Play and GitHub Pages, which hosts this website. Their own terms and privacy policies apply when you use them through Mobius.

## No warranty

The app, the server software and this website are provided "as is", without warranties or conditions of any kind, express or implied, including fitness for a particular purpose, availability and freedom from errors. You use them at your own risk. For the source code, the warranty disclaimer in section 7 of the Apache License 2.0 applies.

## Limitation of liability

To the extent the law allows, the Mobius developers and contributors are not liable for any direct, indirect, incidental, special or consequential damages that arise from using or being unable to use the app, the server software or this website. This includes lost data, lost code, lost profits, charges from third-party services and damage caused by actions a coding agent takes. For the source code, section 8 of the Apache License 2.0 applies.

## Changes and availability

The app, the server software and this website may change, or stop being available, at any time and without notice. You can stop using Mobius at any time by uninstalling the app and shutting down your server.

Changes to these terms appear on this page with a new effective date. The history of this page is public in the [Mobius repository](https://github.com/soumajitgh/mobius/commits/main/apps/marketing/src/pages/legal/terms.md). If you keep using Mobius after a change, you accept the new terms.

## Contact

Ask questions about these terms by opening an issue in the [Mobius repository](https://github.com/soumajitgh/mobius/issues).
