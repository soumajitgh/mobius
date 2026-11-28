import { URL } from "react-native-url-polyfill";

type ApiConfig = { url: string } | { error: string };

export function readApiConfig(): ApiConfig {
  const value = process.env.EXPO_PUBLIC_API_URL?.trim();
  if (!value) {
    return {
      error: "Set EXPO_PUBLIC_API_URL in mobile/.env, then restart Expo.",
    };
  }

  try {
    // The API base is an origin. The endpoint paths come from the contract.
    if (!/^https?:\/\/[^/?#@\\\s]+\/?$/i.test(value)) {
      throw new Error("Invalid API origin");
    }
    return { url: new URL(value).origin };
  } catch {
    return {
      error:
        "Set EXPO_PUBLIC_API_URL in mobile/.env to an HTTP or HTTPS origin, then restart Expo.",
    };
  }
}
