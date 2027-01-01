---
title: Connect an LLM provider
description: Connect an API key, a Claude or Antigravity subscription, or a ChatGPT account to a Mobius server so that sessions can use its models.
---

# Connect an LLM provider

Connect a provider so that you can choose its models in a session.

## Before you begin

- An account with the provider.
- Access to the dashboard of your Mobius server. During onboarding, the **Set up an LLM connection** step lists the providers.

## Get access from the provider

Mobius lists subscriptions and API keys separately. A subscription uses a plan you already pay for. An API key bills the usage to your account with the provider.

### ChatGPT subscription {#chatgpt}

Sign in with your ChatGPT account instead of a key. This works only when the Mobius server runs natively on the computer whose browser you are using, and you open the dashboard at `localhost` or a loopback address. On any other server, connect an API key.

### Claude subscription {#claude-subscription}

Sign in with a Claude plan instead of a key. Mobius runs the sign-in of the Claude Code CLI in a temporary container on the server, so it works from any browser that reaches the dashboard. The server needs Docker and the sandbox base image.

Only Claude Code sessions can use the subscription. Session titles and pull request drafts need another connection, such as an API key.

The CLI keeps the credentials in `credentials/claude` under the data directory of the server. Mobius does not read them. They are not encrypted, and the sessions that use the connection can read them, so connect a subscription only on a server you control and run only repositories you trust with it.

### Antigravity subscription {#antigravity-subscription}

Sign in with a Google account that can use Google Antigravity instead of a key. Mobius runs the sign-in of the Antigravity CLI in a temporary container on the server, so it works from any browser that reaches the dashboard. The server needs Docker and the sandbox base image.

Only Antigravity sessions can use the subscription. Session titles and pull request drafts need another connection, such as an API key.

The server keeps the credentials that the CLI writes in `credentials/antigravity` under its data directory. Mobius does not read them. They are not encrypted, and the sessions that use the connection can read them, so connect a subscription only on a server you control and run only repositories you trust with it.

### OpenAI API {#openai}

[Create an API key](https://platform.openai.com/api-keys).

### Anthropic API {#anthropic}

[Create an API key](https://console.anthropic.com/settings/keys).

### Google Gemini API {#gemini}

[Create an API key](https://aistudio.google.com/apikey). OpenCode runs every model of the key. Antigravity runs the ones its CLI offers.

### OpenRouter API {#openrouter}

[Create an API key](https://openrouter.ai/keys).

## Connect the provider

1. During onboarding, select the provider. Later, open **Settings**, then **LLM configuration**, and select **Connect provider**.
2. Paste the API key. For ChatGPT, select **Continue with ChatGPT** and sign in on the new tab, which then returns to Mobius. For a Claude subscription, select **Continue with Claude**, sign in on the new tab, then go back to Mobius and paste the code the tab shows into **Sign-in code**. For an Antigravity subscription, do the same with **Continue with Google**. If your browser blocks the new tab, select the button again on the next page. If you closed the tab, select **Open it again**.
3. Select **Verify and connect** during onboarding, or **Save connection** in Settings. Mobius checks the key with the provider and stores it encrypted. A sign-in expires after five minutes.

## Check the result

The provider shows **Saved**, or **Connected** for subscriptions.

## Troubleshooting

| Symptom | Cause | Fix |
| --- | --- | --- |
| The provider rejected the key. | The key was revoked or copied incompletely. | Create another key and paste it again. |
| The provider could not verify the key. | The server could not reach the provider. | Check the network access of the server, then try again. |
| Claude or Google did not accept the sign-in. | The code was copied incompletely, or it belongs to an earlier sign-in. | Start the sign-in again and paste the code it shows. |
| A session reports that Claude or Antigravity is signed out. | You signed out of the connection. | Open the actions of the connection in **LLM configuration** and select **Reconnect**. |
| A session reports that Antigravity could not use its Google sign-in. | Google ended the sign-in, for example because you removed the access of Antigravity from your account. | Open the actions of the connection in **LLM configuration**, select **Sign out of Google**, then **Reconnect**. |
| ChatGPT shows **Local server only**. | The server does not run on this computer, or a proxy forwards the request. | Connect an API key instead. |
| The provider shows **Managed by environment**. | The server sets `MOBIUS_SERVER_OPENAI_API_KEY`, `MOBIUS_SERVER_ANTHROPIC_API_KEY`, `MOBIUS_SERVER_GEMINI_API_KEY` or `MOBIUS_SERVER_OPENROUTER_API_KEY`. | Change the variable and restart the server. |
