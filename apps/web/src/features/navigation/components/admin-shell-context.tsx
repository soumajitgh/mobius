import { createContext, useContext } from "react";
import type { ConfirmDialogOptions } from "./confirm-dialog";
import type { RenameSessionTarget } from "./rename-session-dialog";

export interface AdminShellActions {
  openRenameSession: (target: RenameSessionTarget) => void;
  openConfirm: (options: ConfirmDialogOptions) => void;
}

export const AdminShellContext = createContext<AdminShellActions | null>(null);

export function useAdminShell(): AdminShellActions {
  const ctx = useContext(AdminShellContext);
  if (!ctx) {
    throw new Error("useAdminShell must be used inside AdminShell.");
  }
  return ctx;
}
