import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Link, useNavigate } from "@tanstack/react-router";
import { cn } from "cn";
import { AlertTriangle, ChevronRight, Link2, User } from "lucide-react";
import { Button } from "@/components/ui/button";
import { useAuthStore, useLogoutMutation } from "@/features/auth";
import {
  gitConnectionsQueryOptions,
  llmConnectionsQueryOptions,
} from "@/features/connections";
import { AdminPage } from "@/features/navigation";
import { EditAccountDialog } from "../components/edit-account-dialog";

type SectionId = "account" | "connections" | "danger-zone";

function connectedSummary(
  count: number | undefined,
  isError: boolean,
  isPending: boolean,
): string {
  if (isPending) return "…";
  if (isError || count === undefined) return "Unavailable";
  if (count === 0) return "Not connected";
  return `${count} connected`;
}

export function SettingsPage() {
  const navigate = useNavigate();
  const account = useAuthStore((state) => state.account);
  const logout = useLogoutMutation();

  const [activeSection, setActiveSection] = useState<SectionId>("account");
  const [editAccountOpen, setEditAccountOpen] = useState(false);

  const gitQuery = useQuery(gitConnectionsQueryOptions());
  const llmQuery = useQuery(llmConnectionsQueryOptions());

  const gitSummary = connectedSummary(
    gitQuery.data?.connections.length,
    gitQuery.isError,
    gitQuery.isPending,
  );
  const llmSummary = connectedSummary(
    llmQuery.data?.connections.length,
    llmQuery.isError,
    llmQuery.isPending,
  );

  async function handleSignOut() {
    await logout.mutateAsync();
    await navigate({ to: "/signin", replace: true });
  }

  function jumpTo(section: SectionId) {
    setActiveSection(section);
    document.getElementById(section)?.scrollIntoView({ behavior: "smooth" });
  }

  return (
    <AdminPage title="Settings" width="narrow">
      <div className="@container min-w-0">
        <div className="grid min-w-0 grid-cols-1 items-start gap-6 @[48rem]:grid-cols-[13rem_minmax(0,1fr)] @[48rem]:gap-x-8">
          <nav
            aria-label="Settings sections"
            className="flex min-w-0 gap-1 overflow-x-auto border-b border-border pb-3 @[48rem]:sticky @[48rem]:top-6 @[48rem]:flex-col @[48rem]:border-r @[48rem]:border-b-0 @[48rem]:pr-5 @[48rem]:pb-0"
          >
            <button
              type="button"
              onClick={() => jumpTo("account")}
              className={cn(
                "flex shrink-0 cursor-pointer items-center gap-2 rounded-lg px-3 py-2 text-sm font-medium whitespace-nowrap text-muted-foreground transition-colors hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring",
                activeSection === "account" &&
                  "bg-primary/10 text-primary shadow-[inset_3px_0_var(--primary)] hover:bg-primary/10 hover:text-primary",
              )}
            >
              <User
                className="size-4 shrink-0 text-primary"
                aria-hidden="true"
              />
              Account
            </button>

            <button
              type="button"
              onClick={() => jumpTo("connections")}
              className={cn(
                "flex shrink-0 cursor-pointer items-center gap-2 rounded-lg px-3 py-2 text-sm font-medium whitespace-nowrap text-muted-foreground transition-colors hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring",
                activeSection === "connections" &&
                  "bg-status-ready/10 text-status-ready shadow-[inset_3px_0_var(--status-ready)] hover:bg-status-ready/10 hover:text-status-ready",
              )}
            >
              <Link2
                className="size-4 shrink-0 text-status-ready"
                aria-hidden="true"
              />
              Connections
            </button>

            <button
              type="button"
              onClick={() => jumpTo("danger-zone")}
              className={cn(
                "flex shrink-0 cursor-pointer items-center gap-2 rounded-lg px-3 py-2 text-sm font-medium whitespace-nowrap text-muted-foreground transition-colors hover:bg-muted hover:text-foreground focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring",
                activeSection === "danger-zone" &&
                  "bg-destructive/10 text-destructive shadow-[inset_3px_0_var(--destructive)] hover:bg-destructive/10 hover:text-destructive",
              )}
            >
              <AlertTriangle
                className="size-4 shrink-0 text-destructive"
                aria-hidden="true"
              />
              Danger zone
            </button>
          </nav>

          <div className="grid min-w-0 content-start gap-6 @[48rem]:gap-8">
            <section
              id="account"
              aria-labelledby="account-title"
              tabIndex={-1}
              className="grid min-w-0 scroll-mt-4 gap-3 outline-none"
            >
              <h2
                id="account-title"
                className="text-base font-semibold tracking-tight"
              >
                Account
              </h2>
              <div className="overflow-hidden rounded-xl border border-border bg-card">
                <div className="flex flex-wrap items-center justify-between gap-4 px-4 py-3.5">
                  <div className="grid min-w-0 gap-0.5 break-words">
                    <span className="text-sm font-medium text-foreground">
                      {account?.name ?? "Administrator"}
                    </span>
                    <span className="text-sm text-muted-foreground">
                      {account?.email}
                    </span>
                  </div>
                  <Button
                    type="button"
                    variant="outline"
                    size="sm"
                    onClick={() => setEditAccountOpen(true)}
                  >
                    Edit account
                  </Button>
                </div>
              </div>
            </section>

            <section
              id="connections"
              aria-labelledby="connections-title"
              tabIndex={-1}
              className="grid min-w-0 scroll-mt-4 gap-3 outline-none"
            >
              <h2
                id="connections-title"
                className="text-base font-semibold tracking-tight"
              >
                Connections
              </h2>
              <ul className="divide-y divide-border overflow-hidden rounded-xl border border-border bg-card">
                <li>
                  <Link
                    to="/settings/git"
                    className="flex items-center justify-between gap-4 px-4 py-3.5 transition-colors hover:bg-muted focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-primary"
                  >
                    <span className="grid min-w-0 gap-0.5">
                      <span className="text-sm font-medium text-foreground">
                        Git providers
                      </span>
                      <span className="text-sm text-muted-foreground">
                        Connect Git hosts to clone private repositories and open
                        pull requests.
                      </span>
                    </span>
                    <span className="flex shrink-0 items-center gap-1 text-sm text-muted-foreground">
                      {gitSummary}
                      <ChevronRight className="size-4" aria-hidden="true" />
                    </span>
                  </Link>
                </li>

                <li>
                  <Link
                    to="/settings/llm"
                    className="flex items-center justify-between gap-4 px-4 py-3.5 transition-colors hover:bg-muted focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-primary"
                  >
                    <span className="grid min-w-0 gap-0.5">
                      <span className="text-sm font-medium text-foreground">
                        LLM configuration
                      </span>
                      <span className="text-sm text-muted-foreground">
                        Connect model providers and choose the default harness.
                      </span>
                    </span>
                    <span className="flex shrink-0 items-center gap-1 text-sm text-muted-foreground">
                      {llmSummary}
                      <ChevronRight className="size-4" aria-hidden="true" />
                    </span>
                  </Link>
                </li>

                <li>
                  <Link
                    to="/devices"
                    className="flex items-center justify-between gap-4 px-4 py-3.5 transition-colors hover:bg-muted focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-primary"
                  >
                    <span className="grid min-w-0 gap-0.5">
                      <span className="text-sm font-medium text-foreground">
                        Devices and browsers
                      </span>
                      <span className="text-sm text-muted-foreground">
                        Pair a phone and manage the devices signed in to your
                        account.
                      </span>
                    </span>
                    <span className="flex shrink-0 items-center gap-1 text-sm text-muted-foreground">
                      Manage
                      <ChevronRight className="size-4" aria-hidden="true" />
                    </span>
                  </Link>
                </li>
              </ul>
            </section>

            <section
              id="danger-zone"
              aria-labelledby="danger-zone-title"
              tabIndex={-1}
              className="grid min-w-0 scroll-mt-4 gap-3 outline-none"
            >
              <h2
                id="danger-zone-title"
                className="text-base font-semibold tracking-tight"
              >
                Danger zone
              </h2>
              <div className="overflow-hidden rounded-xl border border-destructive/40 bg-card">
                <div className="flex flex-wrap items-center justify-between gap-4 px-4 py-3.5">
                  <div className="min-w-0">
                    <h3 className="text-sm font-medium text-foreground">
                      Sign out
                    </h3>
                    <p className="mt-0.5 text-sm text-muted-foreground">
                      {account?.email ? (
                        <>
                          Signed in as{" "}
                          <span className="break-words text-foreground">
                            {account.email}
                          </span>
                          .{" "}
                        </>
                      ) : null}
                      Signing out ends this browser session.
                    </p>
                  </div>
                  <Button
                    type="button"
                    variant="destructive"
                    size="sm"
                    disabled={logout.isPending}
                    onClick={() => void handleSignOut()}
                  >
                    {logout.isPending ? "Signing out…" : "Sign out"}
                  </Button>
                </div>
              </div>
            </section>
          </div>
        </div>
      </div>

      <EditAccountDialog
        open={editAccountOpen}
        account={account}
        onOpenChange={setEditAccountOpen}
      />
    </AdminPage>
  );
}
