# Security Policy

## Supported Versions

Mobius is currently pre-1.0 (`0.x`). Security fixes are applied to the `main` branch and included in the next release of the affected component (`server` or `mobile`). Once `0.x` releases are published, only the latest release of each component receives security updates.

| Component / Version | Supported |
| --- | --- |
| `main` (development) | Yes |
| Latest `server-v*` / `mobile-v*` release | Yes |
| Older releases | No |

## Reporting a Vulnerability

Please **do not** report security vulnerabilities through public GitHub issues, pull requests, or discussions.

Report vulnerabilities privately using [GitHub Private Vulnerability Reporting](https://github.com/soumajitgh/mobius/security/advisories/new).

Include as much detail as possible to help reproduce and assess the issue:

- Affected component and path (for example `apps/server`, `apps/web`, `apps/mobile`, `infra/docker/server`, or `infra/docker/sandbox`).
- Commit SHA or release tag where the issue occurs.
- Clear reproduction steps or a minimal proof of concept.
- Potential impact (for example authentication bypass, sandbox escape, privilege escalation, or credential exposure).

## Disclosure Process

- We aim to acknowledge new reports within **3 business days** and provide an initial assessment within **7 business days**.
- Once confirmed, we will work on a fix privately, coordinate a disclosure timeline with the reporter, and publish a GitHub Security Advisory after a patched release is available.
- Please allow reasonable time to remediate the issue before public disclosure.
