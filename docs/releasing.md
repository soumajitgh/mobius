# Releasing

Mobius releases the server and the mobile app separately, each through a beta and then a stable release. Merging to `main` publishes nothing. You start each beta and approve each publication; GitHub Actions does the rest. A stable release reuses the artifacts of its tested beta instead of rebuilding them.

| Component | Version tags | Beta channel | Stable channel |
| --- | --- | --- | --- |
| Server | `server-v0.1.0-beta.1`, `server-v0.1.0` | Image tags `0.1.0-beta.1` and `beta`, GitHub prerelease, beta host | Image tags `0.1.0`, `0.1` and `latest`, GitHub release, production host |
| Mobile | `mobile-v0.1.0-beta.1`, `mobile-v0.1.0` | Google Play testing track, GitHub prerelease | Google Play production track, GitHub release |

The server image is `ghcr.io/soumajitgh/mobius`. The image and binaries include the web dashboard, so web changes ship in server releases. Each server release also attaches static Linux binaries for amd64 and arm64, copied out of the image, with a `SHA256SUMS` file. Only Android is released for now. The mobile workflow builds per platform, so iOS can join as another job with TestFlight as its beta channel.

## How a release moves

1. Merge pull requests to `main`. Pull requests run slim checks in [`.github/workflows/pr.yml`](../.github/workflows/pr.yml), and full CI runs on each push to `main`. Release Please keeps one release pull request open per component, with the next version and changelog worked out from Conventional Commit subjects. The server component covers the whole repository except the `exclude-paths` in [`release-please-config.json`](../release-please-config.json), and the mobile component covers `apps/mobile/`. A mobile commit that also changes a file outside the excluded paths, such as `pnpm-lock.yaml`, appears in both changelogs. The first release of each is `0.1.0`.
2. Run **Release beta** from the Actions tab, or `gh workflow run release-beta.yml -f component=server`. It takes the version from that component's open release pull request, refuses a commit on which CI has not passed on `main`, and waits for approval on the `beta` environment.
3. Test the beta. To fix something, merge the fix and run **Release beta** again for `beta.2`.
4. Merge the release pull request. Release Please tags the release and creates the GitHub release. The promote job waits for approval on the `production` environment, then promotes the newest beta of that version.

Promotion stops if the component has no beta for the version, or if anything that goes into its build changed after that beta, apart from the changelog and the version fields that the release pull request rewrites. [`verify-promotion.sh`](../scripts/release/verify-promotion.sh) lists those inputs. In that case, run **Release beta** again from `main`, test it, and re-run the failed promote job.

## Versions inside artifacts

A beta is built as the version it will be released as, so promoting it does not change what it reports.

- **Server**: the image is stamped `0.1.0+beta.1`, which `GET /api/v1/system/status` reports. SemVer ignores the part after `+` when comparing versions, so the promoted image counts as `0.1.0`.
- **Android**: the version name is `0.1.0` and the version code is one more than the highest code uploaded to Google Play. Each beta gets a new code. Promotion moves that code to the production track.

The workflow stamps `apps/mobile/app.json` only in its own checkout. In the repository, `app.json` and `package.json` carry the last stable version, which the release pull request updates.

## GitHub settings

[`setup-github.sh`](../scripts/release/setup-github.sh) creates the settings below. It fills missing values with placeholders and never overwrites existing ones. Run it again with `--enforce` to turn on the `main` ruleset, which requires pull requests but no status checks.

| Environment | Variables | Secrets |
| --- | --- | --- |
| `beta` | `PLAY_TRACK` (default `alpha`, Play's first closed testing track), `PLAY_RELEASE_STATUS`, `DEPLOY_*` | `EXPO_TOKEN`, `PLAY_SERVICE_ACCOUNT_JSON`, `DEPLOY_SSH_KEY`, `DEPLOY_SSH_KNOWN_HOSTS` |
| `production` | `PLAY_RELEASE_STATUS`, `DEPLOY_*` | `PLAY_SERVICE_ACCOUNT_JSON`, `DEPLOY_SSH_KEY`, `DEPLOY_SSH_KNOWN_HOSTS` |
| Repository | `RELEASE_APP_CLIENT_ID`, `RUNNER_X64` | `RELEASE_APP_PRIVATE_KEY` |

Both environments require your approval and accept only `main`. Self-review is allowed, so you can approve your own releases. `PLAY_RELEASE_STATUS` is `draft` while the app is a draft in Play Console. Set it to `completed` once Play accepts releases.

`DEPLOY_ENABLED` is `false` until you have a host. When it is `true`, the server jobs connect over SSH as `DEPLOY_SSH_USER@DEPLOY_SSH_HOST`, check the host key against `DEPLOY_SSH_KNOWN_HOSTS`, and run `DEPLOY_COMMAND server TAG IMAGE`, where `IMAGE` is pinned by digest. The command lives on the host and decides how to run the release. Keep the beta and production hosts, and their `MOBIUS_SERVER_DATA_DIR` and `MOBIUS_SERVER_SECRET_TOKEN`, separate.

## One-time setup outside the repository

1. **Sengi**: install the Sengi GitHub App on this repository. Until then, set `RUNNER_X64` to `ubuntu-24.04`, or x64 jobs wait for a runner.
2. **GitHub App for Release Please** (optional): pull requests and tags made with `GITHUB_TOKEN` start no workflows, so Release Please PRs skip `pr.yml` until you configure an app. To act as an app, create one with read and write access to contents and pull requests, install it on this repository, and set `RELEASE_APP_CLIENT_ID` and `RELEASE_APP_PRIVATE_KEY`.
3. **Expo**: run `eas init` in `apps/mobile/` to create the EAS project, which records its owner and ID in `app.json`, and store an access token as `EXPO_TOKEN`. Run `eas credentials` once so EAS keeps the Android upload key; the build downloads it.
4. **Google Play**: create the app, turn on Play App Signing and upload the first app bundle by hand, because the Play API cannot create an app's first release. Create a service account, grant it release access to the app in Play Console, and store its JSON key as `PLAY_SERVICE_ACCOUNT_JSON`. Personal developer accounts created after November 2023 must run a closed test with at least 12 testers for 14 days before Play allows production releases.
5. **GitHub Container Registry**: after the first server beta, make the `mobius` package public and link it to this repository.

There is no rollback workflow yet. A stable release keeps its beta's image and binaries, so an earlier release stays available under its version tag.
