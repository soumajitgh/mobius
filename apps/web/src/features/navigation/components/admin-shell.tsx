import { useCallback, useMemo, useState, type ReactNode } from "react";
import { Outlet } from "@tanstack/react-router";
import { cn } from "cn";
import { useSystemStream } from "@/hooks/use-system-stream";
import { useUIStore } from "@/stores/ui-store";
import { useRenameSessionMutation } from "../queries";
import { AdminSidebar } from "./admin-sidebar";
import { AdminShellContext } from "./admin-shell-context";
import { ConfirmDialog, type ConfirmDialogOptions } from "./confirm-dialog";
import {
  RenameSessionDialog,
  type RenameSessionTarget,
} from "./rename-session-dialog";

interface AdminShellProps {
  children?: ReactNode;
}

export function AdminShell({ children }: AdminShellProps) {
  const collapsed = useUIStore((state) => state.sidebarCollapsed);
  const renameMutation = useRenameSessionMutation();

  const [renameTarget, setRenameTarget] = useState<RenameSessionTarget | null>(
    null,
  );
  const [confirmOptions, setConfirmOptions] =
    useState<ConfirmDialogOptions | null>(null);
  const [confirmPending, setConfirmPending] = useState(false);

  // Keep caches aligned when the server restarts or emits system events.
  useSystemStream(true);

  const openRenameSession = useCallback((target: RenameSessionTarget) => {
    setRenameTarget(target);
  }, []);

  const openConfirm = useCallback((options: ConfirmDialogOptions) => {
    setConfirmOptions(options);
  }, []);

  const contextValue = useMemo(
    () => ({
      openRenameSession,
      openConfirm,
    }),
    [openRenameSession, openConfirm],
  );

  async function handleRenameSubmit(sessionId: string, title: string) {
    await renameMutation.mutateAsync({ sessionId, title });
  }

  const wrappedConfirm = useMemo<ConfirmDialogOptions | null>(() => {
    if (!confirmOptions) return null;
    return {
      ...confirmOptions,
      onConfirm: async () => {
        setConfirmPending(true);
        try {
          await confirmOptions.onConfirm();
        } finally {
          setConfirmPending(false);
        }
      },
    };
  }, [confirmOptions]);

  return (
    <AdminShellContext.Provider value={contextValue}>
      <a
        href="#main-content"
        className="sr-only focus:not-sr-only focus:fixed focus:top-2 focus:left-2 focus:z-50 focus:rounded-md focus:bg-background focus:px-3 focus:py-2 focus:text-sm focus:font-medium focus:text-foreground focus:ring-2 focus:ring-ring"
      >
        Skip to content
      </a>

      <div
        data-sidebar={collapsed ? "collapsed" : "expanded"}
        className={cn(
          "min-h-dvh pb-[calc(3.5rem+env(safe-area-inset-bottom))] md:grid md:pb-0 md:transition-[grid-template-columns] md:duration-150 md:ease-out motion-reduce:md:transition-none",
          collapsed
            ? "md:grid-cols-[3.25rem_minmax(0,1fr)]"
            : "md:grid-cols-[15.5rem_minmax(0,1fr)] lg:grid-cols-[17.5rem_minmax(0,1fr)]",
        )}
      >
        <AdminSidebar />
        <main id="main-content" tabIndex={-1} className="min-w-0 outline-none">
          {children ?? <Outlet />}
        </main>
      </div>

      <RenameSessionDialog
        target={renameTarget}
        pending={renameMutation.isPending}
        onOpenChange={(open) => {
          if (!open) setRenameTarget(null);
        }}
        onSubmit={handleRenameSubmit}
      />

      <ConfirmDialog
        options={wrappedConfirm}
        pending={confirmPending}
        onOpenChange={(open) => {
          if (!open && !confirmPending) setConfirmOptions(null);
        }}
      />
    </AdminShellContext.Provider>
  );
}
