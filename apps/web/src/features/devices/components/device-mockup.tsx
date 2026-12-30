import type { DeviceKind } from "@mobius/api";
import { cn } from "cn";

interface DeviceMockupProps {
  kind: DeviceKind;
  className?: string;
}

export function DeviceMockup({ kind, className }: DeviceMockupProps) {
  return (
    <svg
      data-kind={kind}
      viewBox="0 0 160 112"
      aria-hidden="true"
      fill="none"
      strokeLinejoin="round"
      strokeLinecap="round"
      className={cn(
        "mx-auto block h-28 w-full max-w-44 text-muted-foreground/80",
        className,
      )}
    >
      {kind === "mobile" ? (
        <>
          <rect
            x="55"
            y="6"
            width="50"
            height="100"
            rx="11"
            fill="var(--accent)"
            stroke="currentColor"
          />
          <rect
            x="58"
            y="9"
            width="44"
            height="94"
            rx="8"
            fill="var(--background)"
          />
          <path d="M74 14h12M74 99h12" stroke="currentColor" strokeWidth="2" />
          <path d="M65 26h16" stroke="var(--primary)" strokeWidth="3" />
          <path
            d="M65 37h30M65 51h30M65 65h30"
            stroke="var(--accent)"
            strokeWidth="8"
          />
          <path
            d="M67 37h13M67 51h21M67 65h17"
            stroke="currentColor"
            strokeWidth="2"
          />
          <circle cx="91" cy="88" r="6" fill="var(--primary)" />
          <path d="M89 88h4m-2-2v4" stroke="var(--background)" />
        </>
      ) : kind === "web" ? (
        <>
          <rect
            x="17"
            y="14"
            width="126"
            height="80"
            rx="6"
            fill="var(--background)"
            stroke="currentColor"
          />
          <rect
            x="22"
            y="19"
            width="116"
            height="70"
            rx="2"
            fill="var(--card)"
          />
          <path d="M22 29h116M52 29v60" stroke="var(--border)" />
          <path
            d="M28 24h.1m4 0h.1m4 0h.1"
            stroke="currentColor"
            strokeWidth="2.5"
          />
          <path
            d="M29 39h15M29 46h10M29 53h13"
            stroke="currentColor"
            strokeWidth="2"
          />
          <path d="M62 40h25" stroke="var(--foreground)" strokeWidth="3" />
          <path
            d="M62 55h65M62 67h65M62 79h65"
            stroke="var(--accent)"
            strokeWidth="7"
          />
          <path
            d="M64 55h35M64 67h22M64 79h31"
            stroke="currentColor"
            strokeWidth="2"
          />
          <path d="M6 94h148q-2 5-10 5H16q-8 0-10-5Z" fill="currentColor" />
          <path d="M69 95h22" stroke="var(--border)" strokeWidth="2" />
        </>
      ) : (
        <>
          <rect
            x="24"
            y="19"
            width="112"
            height="74"
            rx="7"
            fill="var(--background)"
            stroke="currentColor"
          />
          <path d="M24 33h112" stroke="var(--border)" />
          <path
            d="M32 26h.1m5 0h.1m5 0h.1"
            stroke="currentColor"
            strokeWidth="3"
          />
          <path
            d="m40 49 9 8-9 8m16 0h14"
            stroke="var(--primary)"
            strokeWidth="3"
          />
        </>
      )}
    </svg>
  );
}
