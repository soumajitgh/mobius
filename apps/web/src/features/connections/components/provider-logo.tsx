import { cn } from "cn";
import anthropicLogo from "@/assets/logos/anthropic.svg";
import antigravityLogo from "@/assets/logos/antigravity-color.svg";
import claudeLogo from "@/assets/logos/claude-color.svg";
import geminiLogo from "@/assets/logos/gemini-color.svg";
import openaiLogo from "@/assets/logos/openai.svg";
import openrouterLogo from "@/assets/logos/openrouter.svg";

const LLM_LOGOS: Record<string, { src: string; mono?: boolean }> = {
  chatgpt: { src: openaiLogo, mono: true },
  openai: { src: openaiLogo, mono: true },
  codex: { src: openaiLogo, mono: true },
  claude: { src: claudeLogo },
  "claude-subscription": { src: claudeLogo },
  claude_code: { src: claudeLogo },
  anthropic: { src: anthropicLogo, mono: true },
  antigravity: { src: antigravityLogo },
  "antigravity-subscription": { src: antigravityLogo },
  gemini: { src: geminiLogo },
  openrouter: { src: openrouterLogo, mono: true },
};

export function LLMProviderLogo({
  providerId,
  name,
  className,
}: {
  providerId: string;
  name: string;
  className?: string;
}) {
  const entry = LLM_LOGOS[providerId];
  if (!entry) {
    return (
      <span
        aria-hidden="true"
        className={cn(
          "grid size-5 shrink-0 place-items-center rounded bg-secondary text-[0.65rem] font-semibold uppercase text-foreground",
          className,
        )}
      >
        {(name || providerId).slice(0, 2)}
      </span>
    );
  }
  return (
    <img
      src={entry.src}
      alt=""
      aria-hidden="true"
      className={cn(
        "size-5 shrink-0 object-contain",
        entry.mono && "invert",
        className,
      )}
    />
  );
}

export function GitProviderLogo({
  providerId,
  className,
}: {
  providerId: string;
  className?: string;
}) {
  switch (providerId) {
    case "github":
      return (
        <svg
          viewBox="0 0 24 24"
          fill="currentColor"
          aria-hidden="true"
          className={cn("size-5 shrink-0 text-foreground", className)}
        >
          <path d="M12 2C6.48 2 2 6.59 2 12.25c0 4.53 2.87 8.37 6.84 9.73.5.09.68-.22.68-.49 0-.24-.01-.87-.01-1.71-2.78.62-3.37-1.37-3.37-1.37-.45-1.18-1.11-1.5-1.11-1.5-.91-.64.07-.63.07-.63 1 .07 1.53 1.06 1.53 1.06.89 1.57 2.34 1.12 2.91.85.09-.66.35-1.12.63-1.37-2.22-.26-4.55-1.14-4.55-5.08 0-1.12.39-2.04 1.03-2.76-.1-.26-.45-1.31.1-2.72 0 0 .84-.28 2.75 1.05A9.3 9.3 0 0 1 12 6.84c.85 0 1.71.12 2.51.35 1.91-1.33 2.75-1.05 2.75-1.05.55 1.41.2 2.46.1 2.72.64.72 1.03 1.64 1.03 2.76 0 3.95-2.34 4.82-4.57 5.07.36.32.68.94.68 1.9 0 1.37-.01 2.48-.01 2.82 0 .27.18.59.69.49A10.25 10.25 0 0 0 22 12.25C22 6.59 17.52 2 12 2Z" />
        </svg>
      );
    case "gitlab":
      return (
        <svg
          viewBox="0 0 24 24"
          fill="none"
          aria-hidden="true"
          className={cn("size-5 shrink-0", className)}
        >
          <path fill="#E24329" d="m12 21.4 3.68-11.34H8.32L12 21.4Z" />
          <path fill="#FC6D26" d="M12 21.4 8.32 10.06H3.16L12 21.4Z" />
          <path
            fill="#FCA326"
            d="M3.16 10.06 2.04 13.5a.76.76 0 0 0 .28.85L12 21.4 3.16 10.06Z"
          />
          <path
            fill="#E24329"
            d="M3.16 10.06h5.16L6.1 3.24a.38.38 0 0 0-.72 0l-2.22 6.82Z"
          />
          <path fill="#FC6D26" d="m12 21.4 3.68-11.34h5.16L12 21.4Z" />
          <path
            fill="#FCA326"
            d="m20.84 10.06 1.12 3.44a.76.76 0 0 1-.28.85L12 21.4l8.84-11.34Z"
          />
          <path
            fill="#E24329"
            d="M20.84 10.06h-5.16l2.22-6.82a.38.38 0 0 1 .72 0l2.22 6.82Z"
          />
        </svg>
      );
    case "gitea":
      return (
        <svg
          viewBox="0 0 24 24"
          fill="none"
          aria-hidden="true"
          className={cn("size-5 shrink-0", className)}
        >
          <path
            fill="#609926"
            d="M18.6 6.5H7.2a.7.7 0 0 0-.7.7v5.3c0 3.7 2.8 6.5 6.4 6.5 3.6 0 6.4-2.8 6.4-6.5V7.2a.7.7 0 0 0-.7-.7Z"
          />
          <path
            stroke="#609926"
            strokeWidth="2"
            strokeLinecap="round"
            d="M6.5 8.5H5a2.5 2.5 0 0 0 0 5h1.5"
          />
          <circle cx="13" cy="12" r="2.2" fill="#fff" />
        </svg>
      );
    default:
      return (
        <svg
          viewBox="0 0 24 24"
          fill="none"
          stroke="currentColor"
          strokeWidth="1.75"
          strokeLinecap="round"
          strokeLinejoin="round"
          aria-hidden="true"
          className={cn("size-5 shrink-0 text-muted-foreground", className)}
        >
          <circle cx="6" cy="6" r="3" />
          <circle cx="18" cy="18" r="3" />
          <circle cx="18" cy="6" r="3" />
          <path d="M6 9v6a3 3 0 0 0 3 3h6M18 9v6" />
        </svg>
      );
  }
}
