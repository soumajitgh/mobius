---
title: Connect an LLM provider
description: Connect an API key or a ChatGPT account to a Mobius server so that sessions can use its models.
---

# Connect an LLM provider

Connect a provider so that you can choose its models in a session.

## Before you begin

- An account with the provider.
- Access to the dashboard of your Mobius server. During onboarding, the **Set up an LLM connection** step lists the providers.

## Get access from the provider

### ChatGPT

Sign in with your ChatGPT account instead of a key. This works only when the Mobius server runs natively on the computer whose browser you are using, and you open the dashboard at `localhost` or a loopback address. On any other server, connect an API key.

### OpenAI Platform {#openai}

[Create an API key](https://platform.openai.com/api-keys).

### Anthropic

[Create an API key](https://console.anthropic.com/settings/keys).

### Google Gemini {#gemini}

[Create an API key](https://aistudio.google.com/apikey).

### OpenRouter

[Create an API key](https://openrouter.ai/keys).

## Connect the provider

1. During onboarding, select the provider. Later, open **Settings**, then **LLM configuration**, and select **Connect provider**.
2. Paste the API key. For ChatGPT, select **Continue with ChatGPT**, finish in the new tab and return to Mobius.
3. Select **Verify and connect** during onboarding, or **Save connection** in Settings. Mobius checks the key with the provider and stores it encrypted.

## Check the result

The provider shows **Saved**, or **Connected** for ChatGPT.

## Troubleshooting

| Symptom | Cause | Fix |
| --- | --- | --- |
| The provider rejected the key. | The key was revoked or copied incompletely. | Create another key and paste it again. |
| The provider could not verify the key. | The server could not reach the provider. | Check the network access of the server, then try again. |
| ChatGPT shows **Local server only**. | The server does not run on this computer, or a proxy forwards the request. | Connect an API key instead. |
| The provider shows **Managed by environment**. | The server sets `OPENAI_API_KEY`, `ANTHROPIC_API_KEY`, `GEMINI_API_KEY` or `OPENROUTER_API_KEY`. | Change the variable and restart the server. |
