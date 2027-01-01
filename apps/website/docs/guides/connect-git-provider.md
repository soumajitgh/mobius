---
title: Connect a Git provider
description: Create an access token for GitHub, GitLab or Gitea and connect it to a Mobius server.
---

# Connect a Git provider

Connect a provider so that Mobius can clone private repositories, push branches and open pull requests or merge requests. Public repositories clone without a token.

## Before you begin

- An account with the provider that can access the repositories you want to use.
- Access to the dashboard of your Mobius server. During onboarding, the **Set up a Git connection** step lists the providers.

## Create a token

### GitHub

[Create a classic personal access token](https://github.com/settings/tokens/new?description=Mobius&scopes=repo) with the `repo` scope. Add the `workflow` scope only if agents edit GitHub Actions workflows. Mobius does not accept fine-grained or app tokens.

### GitLab

[Create a personal access token](https://gitlab.com/-/user_settings/personal_access_tokens?name=Mobius&scopes=api) with the `api` scope. On a self-hosted instance, create the token there.

### Gitea

[Create an access token](https://gitea.com/user/settings/applications) with read and write permission for repositories and read permission for the user. On a self-hosted Gitea or Forgejo instance, create the token there.

## Connect the token

1. During onboarding, select the provider. Later, open **Settings**, then **Git providers**, and select **Add provider**.
2. Paste the token.
3. For a self-hosted GitLab, Gitea or Forgejo instance, open **Advanced settings** and enter its hostname, such as `git.example.com`. The server must be reachable over HTTPS. Leave the field blank for `gitlab.com` or `gitea.com`.
4. Select **Verify and connect** during onboarding, or **Verify and save** in Settings. Mobius checks the token with the provider and stores it encrypted.

## Check the result

The provider shows **Connected** with your account name.

## Troubleshooting

| Symptom | Cause | Fix |
| --- | --- | --- |
| The provider rejected the token. | The token expired, was revoked or was copied incompletely. | Create another token and paste it again. |
| The token is missing a scope. | The token does not have the scope Mobius requires. | Edit the token on the provider, add the scope and save again. |
| The provider could not verify the token. | The server could not reach the provider. | Check the hostname and the network access of the server, then try again. |
| The provider is managed by an environment variable. | The server sets `MOBIUS_SERVER_GITHUB_TOKEN`, `MOBIUS_SERVER_GITLAB_TOKEN` or `MOBIUS_SERVER_GITEA_TOKEN`. | Change the variable and restart the server. |
