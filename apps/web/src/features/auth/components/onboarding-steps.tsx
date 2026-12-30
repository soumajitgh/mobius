import { cn } from "@/lib/utils";

const STEPS = ["Account", "Git", "LLM"] as const;

interface OnboardingStepsProps {
  current: 1 | 2 | 3;
}

export function OnboardingSteps({ current }: OnboardingStepsProps) {
  return (
    <ol
      className="fixed inset-x-0 top-0 z-30 grid auto-cols-fr grid-flow-col bg-border"
      aria-label="Setup progress"
    >
      {STEPS.map((name, index) => {
        const stepNumber = index + 1;
        const done = stepNumber < current;
        const isCurrent = stepNumber === current;

        return (
          <li
            key={name}
            data-done={done ? "" : undefined}
            aria-current={isCurrent ? "step" : undefined}
            className={cn(
              "h-[3px] transition-colors",
              done || isCurrent ? "bg-foreground" : "bg-transparent",
            )}
          >
            <span className="sr-only">
              {name}
              {done ? " (completed)" : ""}
            </span>
          </li>
        );
      })}
    </ol>
  );
}
