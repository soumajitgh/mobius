import { forwardRef, useState, type ComponentProps } from "react";
import { Eye, EyeOff } from "lucide-react";
import { Input } from "@/components/ui/input";
import { cn } from "@/lib/utils";

interface PasswordFieldProps extends Omit<
  ComponentProps<typeof Input>,
  "type"
> {
  id: string;
  showToggle?: boolean;
  toggleLabel?: string;
}

export const PasswordField = forwardRef<HTMLInputElement, PasswordFieldProps>(
  function PasswordField(
    {
      id,
      className,
      showToggle = true,
      toggleLabel = "Show password",
      ...props
    },
    ref,
  ) {
    const [revealed, setRevealed] = useState(false);

    return (
      <div className="relative">
        <Input
          ref={ref}
          id={id}
          type={revealed ? "text" : "password"}
          className={cn(
            "h-10 rounded-[0.65rem] border-border bg-card text-base focus-visible:border-foreground focus-visible:ring-foreground/30",
            showToggle && "pr-11",
            className,
          )}
          {...props}
        />
        {showToggle ? (
          <button
            type="button"
            aria-controls={id}
            aria-pressed={revealed}
            aria-label={toggleLabel}
            onClick={() => setRevealed((prev) => !prev)}
            className="absolute inset-y-0 right-0 grid w-11 cursor-pointer place-items-center rounded-[0.5rem] text-muted-foreground transition-colors hover:text-foreground focus-visible:outline-2 focus-visible:outline-foreground aria-pressed:text-foreground"
          >
            {revealed ? (
              <EyeOff className="size-5" aria-hidden="true" />
            ) : (
              <Eye className="size-5" aria-hidden="true" />
            )}
          </button>
        ) : null}
      </div>
    );
  },
);
