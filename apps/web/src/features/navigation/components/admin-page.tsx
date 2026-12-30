import { useEffect, type ReactNode } from "react";
import { cn } from "cn";

export type AdminPageWidth = "default" | "wide" | "narrow" | "full";

interface AdminPageProps {
  title: string;
  /** Optional tabs or inline metadata placed beside the page title. */
  tabs?: ReactNode;
  /** Optional controls placed at the trailing edge of the page header. */
  actions?: ReactNode;
  /** Matches the design guide width tiers: default (80rem), wide (92rem), narrow (68rem). */
  width?: AdminPageWidth;
  /** Optional extra classes for the scrollable body container. */
  className?: string;
  /** Optional extra classes for the header row. */
  headerClassName?: string;
  children: ReactNode;
}

const WIDTH_CLASSES: Record<AdminPageWidth, string> = {
  default: "max-w-[80rem]",
  wide: "max-w-[92rem]",
  narrow: "max-w-[68rem]",
  full: "max-w-none",
};

export function AdminPage({
  title,
  tabs,
  actions,
  width = "default",
  className,
  headerClassName,
  children,
}: AdminPageProps) {
  useEffect(() => {
    document.title = `Mobius · ${title}`;
  }, [title]);

  return (
    <div className="flex min-h-dvh min-w-0 flex-col">
      <header
        className={cn(
          "flex min-h-12 shrink-0 flex-wrap items-center justify-between gap-x-4 gap-y-2 border-b border-border px-4 md:px-6 xl:px-8",
          headerClassName,
        )}
      >
        <div className="flex min-w-0 items-center gap-4">
          <h1 className="min-w-0 truncate text-base font-semibold tracking-tight">
            {title}
          </h1>
          {tabs ? (
            <div className="flex min-w-0 items-center gap-1">{tabs}</div>
          ) : null}
        </div>
        {actions ? (
          <div className="flex min-w-0 flex-wrap items-center gap-2">
            {actions}
          </div>
        ) : null}
      </header>

      <div
        className={cn(
          "mx-auto grid w-full min-w-0 flex-1 grid-cols-1 content-start gap-5 px-4 py-5 sm:gap-6 sm:py-6 md:px-6 xl:px-8",
          WIDTH_CLASSES[width],
          className,
        )}
      >
        {children}
      </div>
    </div>
  );
}
