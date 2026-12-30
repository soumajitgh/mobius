import { useEffect, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { cn } from "cn";
import { Check, ChevronDown, Copy, RefreshCw } from "lucide-react";
import { QRCodeSVG } from "qrcode.react";
import {
  pairingCodeQueryOptions,
  useRotatePairingCodeMutation,
} from "../queries";

function CopyInlineButton({ value, label }: { value: string; label: string }) {
  const [copied, setCopied] = useState(false);

  useEffect(() => {
    if (!copied) return;
    const id = window.setTimeout(() => setCopied(false), 1800);
    return () => window.clearTimeout(id);
  }, [copied]);

  async function handleCopy() {
    try {
      await navigator.clipboard.writeText(value);
      setCopied(true);
    } catch {
      // Ignore clipboard failures on restricted contexts.
    }
  }

  return (
    <button
      type="button"
      onClick={() => void handleCopy()}
      aria-label={label}
      title={copied ? "Copied" : label}
      className="grid size-7 shrink-0 cursor-pointer place-items-center rounded-md text-muted-foreground transition-colors hover:bg-secondary hover:text-foreground focus-visible:outline-2 focus-visible:outline-ring"
    >
      {copied ? (
        <Check className="size-3.5 text-status-ready" aria-hidden="true" />
      ) : (
        <Copy className="size-3.5" aria-hidden="true" />
      )}
    </button>
  );
}

function StoreBadges() {
  return (
    <div
      className="grid w-full max-w-60 grid-cols-2 gap-2 pt-1"
      aria-label="Download mobile app"
    >
      <a
        href="#app-store"
        onClick={(event) => event.preventDefault()}
        aria-label="Download on the App Store"
        title="App Store (coming soon)"
        className="block w-full rounded-md transition-opacity hover:opacity-85 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
      >
        <svg
          viewBox="0 0 135 40"
          aria-hidden="true"
          className="block h-auto w-full"
        >
          <rect
            x="0.5"
            y="0.5"
            width="134"
            height="39"
            rx="5.5"
            fill="#000"
            stroke="#a6a6a6"
          />
          <path
            fill="#fff"
            d="M24.77 20.3a4.95 4.95 0 0 1 2.36-4.15 5.07 5.07 0 0 0-3.99-2.16c-1.68-.18-3.31 1.01-4.17 1.01-.87 0-2.19-.99-3.61-.96a5.32 5.32 0 0 0-4.47 2.73c-1.93 3.35-.49 8.27 1.36 10.97.93 1.33 2.01 2.81 3.43 2.76 1.38-.06 1.91-.88 3.58-.88 1.66 0 2.15.88 3.6.85 1.49-.02 2.43-1.33 3.32-2.67a10.96 10.96 0 0 0 1.52-3.09 4.78 4.78 0 0 1-2.93-4.41ZM22.04 12.21a4.87 4.87 0 0 0 1.12-3.49 4.96 4.96 0 0 0-3.21 1.66 4.64 4.64 0 0 0-1.14 3.36 4.1 4.1 0 0 0 3.23-1.53Z"
          />
          <text
            x="38"
            y="15.2"
            fill="#fff"
            fontFamily="Geist, -apple-system, BlinkMacSystemFont, sans-serif"
            fontSize="8.2"
            fontWeight="400"
            letterSpacing="0.01em"
          >
            Download on the
          </text>
          <text
            x="37.5"
            y="28.8"
            fill="#fff"
            fontFamily="Geist, -apple-system, BlinkMacSystemFont, sans-serif"
            fontSize="15.2"
            fontWeight="600"
            letterSpacing="-0.02em"
          >
            App Store
          </text>
        </svg>
      </a>
      <a
        href="#google-play"
        onClick={(event) => event.preventDefault()}
        aria-label="Get it on Google Play"
        title="Google Play (coming soon)"
        className="block w-full rounded-md transition-opacity hover:opacity-85 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
      >
        <svg
          viewBox="0 0 135 40"
          aria-hidden="true"
          className="block h-auto w-full"
        >
          <rect
            x="0.5"
            y="0.5"
            width="134"
            height="39"
            rx="5.5"
            fill="#000"
            stroke="#a6a6a6"
          />
          <g transform="translate(10 7.5)">
            <path
              fill="#4285F4"
              d="M1.1 1.25c-.3.32-.47.82-.47 1.47v19.56c0 .65.17 1.15.47 1.47l.08.07 10.95-10.95v-.26L1.18 1.18l-.08.07Z"
            />
            <path
              fill="#34A853"
              d="m15.79 16.53-3.66-3.66v-.26l3.66-3.66.08.05 4.33 2.46c1.24.7 1.24 1.85 0 2.55l-4.33 2.46-.08.06Z"
            />
            <path
              fill="#EA4335"
              d="M15.87 16.47 12.13 12.74 1.1 23.75c.41.43 1.08.48 1.84.05l12.93-7.33Z"
            />
            <path
              fill="#FBBC04"
              d="M15.87 9.01 2.94 1.68c-.76-.43-1.43-.38-1.84.05l11.03 11.01 3.74-3.73Z"
            />
          </g>
          <text
            x="38"
            y="14.6"
            fill="#fff"
            fontFamily="Geist, -apple-system, BlinkMacSystemFont, sans-serif"
            fontSize="7.6"
            fontWeight="500"
            letterSpacing="0.06em"
          >
            GET IT ON
          </text>
          <text
            x="37.5"
            y="28.8"
            fill="#fff"
            fontFamily="Geist, -apple-system, BlinkMacSystemFont, sans-serif"
            fontSize="14.5"
            fontWeight="600"
            letterSpacing="-0.02em"
          >
            Google Play
          </text>
        </svg>
      </a>
    </div>
  );
}

interface PairDevicePanelProps {
  variant: "dashboard" | "dialog";
  enabled?: boolean;
  className?: string;
}

export function PairDevicePanel({
  variant,
  enabled = true,
  className,
}: PairDevicePanelProps) {
  const [manualOpen, setManualOpen] = useState(false);
  const pairingQuery = useQuery(pairingCodeQueryOptions(enabled));
  const rotateMutation = useRotatePairingCodeMutation();

  const data = pairingQuery.data;
  const expiresAtMs = data?.expires_at ? Date.parse(data.expires_at) : null;

  // Automatically rotate the pairing code when it expires without closing
  // "Connect manually".
  useEffect(() => {
    if (!enabled || !expiresAtMs || !Number.isFinite(expiresAtMs)) return;

    const remainingMs = Math.max(1_000, expiresAtMs - Date.now() - 2_000);
    const timer = window.setTimeout(() => {
      if (document.visibilityState === "visible") {
        rotateMutation.mutate();
      } else {
        void pairingQuery.refetch();
      }
    }, remainingMs);

    return () => window.clearTimeout(timer);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [enabled, expiresAtMs]);

  const busy = pairingQuery.isFetching || rotateMutation.isPending;

  if (pairingQuery.isError && !data) {
    return (
      <section
        aria-label="Pair a device"
        className={cn(
          variant === "dashboard" &&
            "grid min-w-0 justify-items-center gap-3 rounded-2xl border border-border bg-card p-5 text-center lg:p-6",
          variant === "dialog" && "py-4 text-center",
          className,
        )}
      >
        <p className="text-sm text-muted-foreground">
          Pairing code unavailable.{" "}
          <button
            type="button"
            onClick={() => void pairingQuery.refetch()}
            className="cursor-pointer text-primary underline underline-offset-4"
          >
            Try again
          </button>
        </p>
      </section>
    );
  }

  if (variant === "dialog") {
    return (
      <section
        aria-label="Pair a device"
        className={cn(
          "flex min-w-0 flex-wrap items-center justify-center gap-x-6 gap-y-4 sm:justify-start",
          className,
        )}
      >
        <div className="grid size-36 shrink-0 place-items-center rounded-lg bg-white p-3 text-black">
          {data?.pair_uri ? (
            <QRCodeSVG
              value={data.pair_uri}
              size={120}
              level="M"
              bgColor="#ffffff"
              fgColor="#000000"
              className="block size-full"
            />
          ) : (
            <div className="size-full animate-pulse rounded bg-black/10" />
          )}
        </div>
        <div className="min-w-0 flex-1 basis-52">
          <p className="text-sm text-muted-foreground">
            Scan with the Mobius app or enter the code manually.
          </p>
          <div className="mt-3 flex items-center gap-1.5">
            <code className="min-w-0 flex-1 font-mono text-xs break-all text-muted-foreground select-all">
              {data?.server_url ?? "Loading…"}
            </code>
            {data?.server_url ? (
              <CopyInlineButton
                value={data.server_url}
                label="Copy server address"
              />
            ) : null}
          </div>
          <div className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1">
            <code
              className="font-mono text-base font-semibold tracking-widest text-foreground select-all"
              aria-live="polite"
            >
              {data?.code ?? "------"}
            </code>
            {data?.code ? (
              <CopyInlineButton value={data.code} label="Copy pairing code" />
            ) : null}
            <button
              type="button"
              disabled={busy}
              onClick={() => rotateMutation.mutate()}
              className="inline-flex cursor-pointer items-center gap-1.5 py-1.5 text-xs font-medium text-primary hover:underline focus-visible:outline-2 focus-visible:outline-ring disabled:opacity-60"
            >
              <RefreshCw
                className={cn("size-3.5", busy && "animate-spin")}
                aria-hidden="true"
              />
              Refresh code
            </button>
          </div>
        </div>
      </section>
    );
  }

  return (
    <section
      aria-labelledby="pair-device-title"
      className={cn(
        "grid min-w-0 justify-items-center gap-3.5 rounded-2xl border border-border bg-card p-5 text-center lg:gap-4 lg:p-6",
        className,
      )}
    >
      <div className="grid gap-1">
        <h3
          id="pair-device-title"
          className="text-base font-semibold tracking-tight"
        >
          Connect your phone
        </h3>
        <p className="text-sm text-muted-foreground">
          Scan this code with the Mobius app.
        </p>
      </div>

      <div className="grid aspect-square w-full max-w-48 place-items-center rounded-[0.9rem] bg-white p-3 text-black">
        {data?.pair_uri ? (
          <QRCodeSVG
            value={data.pair_uri}
            size={168}
            level="M"
            bgColor="#ffffff"
            fgColor="#000000"
            className="block size-full"
          />
        ) : (
          <div className="size-full animate-pulse rounded bg-black/10" />
        )}
      </div>

      <div className="grid w-full justify-items-center">
        <button
          type="button"
          aria-expanded={manualOpen}
          onClick={() => setManualOpen((open) => !open)}
          className="inline-flex cursor-pointer items-center gap-1.5 rounded-full border border-border px-3.5 py-1.5 text-[0.8125rem] font-medium text-foreground transition-colors hover:border-primary/50 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring"
        >
          Connect manually
          <ChevronDown
            className={cn(
              "size-3.5 transition-transform",
              manualOpen && "rotate-180",
            )}
            aria-hidden="true"
          />
        </button>

        {manualOpen ? (
          <div className="mt-3 grid w-full max-w-80 gap-3 rounded-xl border border-border bg-background p-4 text-left">
            <div className="grid min-w-0 gap-0.5">
              <span className="text-xs text-muted-foreground">Server</span>
              <div className="flex items-center gap-1.5">
                <code className="min-w-0 flex-1 font-mono text-[0.8125rem] break-all text-foreground select-all">
                  {data?.server_url ?? "Loading…"}
                </code>
                {data?.server_url ? (
                  <CopyInlineButton
                    value={data.server_url}
                    label="Copy server address"
                  />
                ) : null}
              </div>
            </div>

            <div className="grid min-w-0 gap-0.5">
              <span className="text-xs text-muted-foreground">Code</span>
              <div className="flex items-center gap-1.5">
                <code
                  className="min-w-0 flex-1 font-mono text-xl font-semibold tracking-[0.12em] whitespace-nowrap text-primary select-all"
                  aria-live="polite"
                >
                  {data?.code ?? "------"}
                </code>
                {data?.code ? (
                  <CopyInlineButton
                    value={data.code}
                    label="Copy pairing code"
                  />
                ) : null}
              </div>
            </div>

            <button
              type="button"
              disabled={busy}
              onClick={() => rotateMutation.mutate()}
              className="inline-flex w-fit cursor-pointer items-center gap-1.5 text-xs font-medium text-primary hover:underline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-ring disabled:opacity-60"
            >
              <RefreshCw
                className={cn("size-3.5", busy && "animate-spin")}
                aria-hidden="true"
              />
              New code
            </button>
          </div>
        ) : null}
      </div>

      <StoreBadges />
    </section>
  );
}
