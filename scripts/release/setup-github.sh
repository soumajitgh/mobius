#!/usr/bin/env bash
# Create the GitHub settings the release workflows expect: the beta and production
# environments with you as required reviewer, their variables and secrets, and a
# ruleset for main. Safe to rerun: it never overwrites a variable or secret that
# exists, so placeholders stay until you replace them.
#
#   setup-github.sh             create everything; a new main ruleset starts disabled
#   setup-github.sh --enforce   also create or update the main ruleset and turn it on
set -euo pipefail

repo=$(gh repo view --json nameWithOwner --jq .nameWithOwner)
reviewer=$(gh api user --jq .id)
placeholder=REPLACE_ME

has() { # has KIND ENV NAME: whether a variable or secret exists
  gh "$1" list --repo "$repo" --env "$2" --json name --jq '.[].name' | grep -qx "$3"
}
var() { # var ENV NAME VALUE
  has variable "$1" "$2" || gh variable set "$2" --repo "$repo" --env "$1" --body "$3"
}
secret() { # secret ENV NAME VALUE
  has secret "$1" "$2" || gh secret set "$2" --repo "$repo" --env "$1" --body "$3"
}

for env in beta production; do
  gh api --method PUT "repos/$repo/environments/$env" --input - >/dev/null <<EOF
{
  "prevent_self_review": false,
  "reviewers": [{ "type": "User", "id": $reviewer }],
  "deployment_branch_policy": { "protected_branches": false, "custom_branch_policies": true }
}
EOF
  if ! gh api "repos/$repo/environments/$env/deployment-branch-policies" \
    --jq '.branch_policies[].name' | grep -qx main; then
    gh api --method POST "repos/$repo/environments/$env/deployment-branch-policies" \
      -f name=main -f type=branch >/dev/null
  fi

  secret "$env" PLAY_SERVICE_ACCOUNT_JSON \
    '{"client_email":"REPLACE_ME","private_key":"REPLACE_ME","token_uri":"https://oauth2.googleapis.com/token"}'
  var "$env" PLAY_RELEASE_STATUS draft
  var "$env" DEPLOY_ENABLED false
  var "$env" DEPLOY_SSH_HOST "$env.mobius.invalid"
  var "$env" DEPLOY_SSH_USER mobius
  var "$env" DEPLOY_COMMAND /opt/mobius/deploy
  secret "$env" DEPLOY_SSH_KEY "$placeholder"
  secret "$env" DEPLOY_SSH_KNOWN_HOSTS "$placeholder"
  echo "Environment $env: ready"
done

secret beta EXPO_TOKEN "$placeholder"
var beta EAS_PROJECT_ID 00000000-0000-0000-0000-000000000000
var beta PLAY_TRACK alpha

# Release Please opens pull requests with GITHUB_TOKEN until a GitHub App is configured.
gh api --method PUT "repos/$repo/actions/permissions/workflow" \
  -f default_workflow_permissions=read -F can_approve_pull_request_reviews=true

enforcement=disabled
[[ ${1-} == --enforce ]] && enforcement=active
ruleset=$(gh api "repos/$repo/rulesets" --jq '.[] | select(.name == "main") | .id')
if [[ -n "$ruleset" && $enforcement == disabled ]]; then
  echo "Ruleset main: exists, left unchanged"
  exit 0
fi
method=POST path="repos/$repo/rulesets"
[[ -n "$ruleset" ]] && method=PUT path="repos/$repo/rulesets/$ruleset"
gh api --method "$method" "$path" --input - >/dev/null <<EOF
{
  "name": "main",
  "target": "branch",
  "enforcement": "$enforcement",
  "conditions": { "ref_name": { "include": ["~DEFAULT_BRANCH"], "exclude": [] } },
  "bypass_actors": [{ "actor_id": 5, "actor_type": "RepositoryRole", "bypass_mode": "pull_request" }],
  "rules": [
    { "type": "deletion" },
    { "type": "non_fast_forward" },
    {
      "type": "pull_request",
      "parameters": {
        "required_approving_review_count": 0,
        "dismiss_stale_reviews_on_push": false,
        "require_code_owner_review": false,
        "require_last_push_approval": false,
        "required_review_thread_resolution": false,
        "allowed_merge_methods": ["merge", "rebase"]
      }
    },
    {
      "type": "required_status_checks",
      "parameters": {
        "strict_required_status_checks_policy": false,
        "do_not_enforce_on_create": false,
        "required_status_checks": [{ "context": "CI passed", "integration_id": 15368 }]
      }
    }
  ]
}
EOF
echo "Ruleset main: $enforcement"
