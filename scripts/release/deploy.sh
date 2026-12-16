#!/usr/bin/env bash
# Run the deploy command of an environment's host over SSH. The host owns the
# command, so it decides how to run a release: pull the image, or install the
# native binary attached to the GitHub release.
#
# The host runs: DEPLOY_COMMAND server TAG IMAGE
# IMAGE is the image reference pinned by digest. Reads DEPLOY_SSH_HOST,
# DEPLOY_SSH_USER, DEPLOY_SSH_KEY, DEPLOY_SSH_KNOWN_HOSTS and DEPLOY_COMMAND.
set -euo pipefail

tag=${1:?usage: deploy.sh TAG IMAGE}
image=${2:?missing image}
for name in DEPLOY_SSH_HOST DEPLOY_SSH_USER DEPLOY_SSH_KEY DEPLOY_SSH_KNOWN_HOSTS DEPLOY_COMMAND; do
  if [[ -z "${!name:-}" ]]; then
    printf 'Set %s in the deployment environment.\n' "$name" >&2
    exit 1
  fi
done

dir=$(mktemp -d)
trap 'rm -rf -- "$dir"' EXIT
printf '%s\n' "$DEPLOY_SSH_KEY" >"$dir/key"
printf '%s\n' "$DEPLOY_SSH_KNOWN_HOSTS" >"$dir/known_hosts"
chmod 600 "$dir/key"

remote="$DEPLOY_COMMAND $(printf '%q ' server "$tag" "$image")"
ssh -i "$dir/key" -o IdentitiesOnly=yes -o StrictHostKeyChecking=yes \
  -o UserKnownHostsFile="$dir/known_hosts" "$DEPLOY_SSH_USER@$DEPLOY_SSH_HOST" "$remote"
