import { useEffect, useState } from "react";
import { cn } from "@/lib/utils";

type StrengthLevel = "" | "Low" | "Medium" | "High";

interface PasswordStrengthProps {
  password: string;
  htmlFor: string;
}

const LEVEL_STYLES: Record<Exclude<StrengthLevel, "">, string> = {
  Low: "text-destructive",
  Medium: "text-[#ffcf67]",
  High: "text-[#d1f98d]",
};

function filledCount(level: StrengthLevel): number {
  if (level === "Low") return 1;
  if (level === "Medium") return 2;
  if (level === "High") return 3;
  return 0;
}

export function PasswordStrength({ password, htmlFor }: PasswordStrengthProps) {
  const [level, setLevel] = useState<StrengthLevel>("");

  useEffect(() => {
    const trimmed = password.slice(0, 100);
    if (!trimmed) {
      const id = window.setTimeout(() => setLevel(""), 0);
      return () => window.clearTimeout(id);
    }

    let cancelled = false;
    const timer = window.setTimeout(async () => {
      const { default: zxcvbn } = await import("zxcvbn");
      if (cancelled) return;
      const score = zxcvbn(trimmed).score;
      const next: StrengthLevel =
        Array.from(trimmed).length < 8 || score < 2
          ? "Low"
          : score < 4
            ? "Medium"
            : "High";
      setLevel(next);
    }, 150);

    return () => {
      cancelled = true;
      window.clearTimeout(timer);
    };
  }, [password]);

  const filled = filledCount(level);

  return (
    <output
      htmlFor={htmlFor}
      aria-live="polite"
      aria-atomic="true"
      data-level={level || undefined}
      className={cn(
        "flex items-center gap-2 text-xs text-muted-foreground",
        level && LEVEL_STYLES[level],
      )}
    >
      <span className="sr-only">Password strength</span>
      <span>{level}</span>
      <span className="flex items-center gap-[3px]" aria-hidden="true">
        {[0, 1, 2].map((index) => (
          <i
            key={index}
            className={cn(
              "h-1 w-4 rounded-[2px]",
              index < filled ? "bg-current" : "bg-border",
            )}
          />
        ))}
      </span>
    </output>
  );
}
