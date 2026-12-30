import { create } from "zustand";
import { persist } from "zustand/middleware";
import type { Account, TokenPair } from "./types";

interface AuthState {
  accessToken: string | null;
  refreshToken: string | null;
  account: Account | null;
  setTokens: (pair: TokenPair) => void;
  setAccount: (account: Account | null) => void;
  setSession: (pair: TokenPair, account: Account) => void;
  clearSession: () => void;
}

export const useAuthStore = create<AuthState>()(
  persist(
    (set) => ({
      accessToken: null,
      refreshToken: null,
      account: null,
      setTokens: (pair) =>
        set({
          accessToken: pair.access_token,
          refreshToken: pair.refresh_token,
        }),
      setAccount: (account) => set({ account }),
      setSession: (pair, account) =>
        set({
          accessToken: pair.access_token,
          refreshToken: pair.refresh_token,
          account,
        }),
      clearSession: () =>
        set({
          accessToken: null,
          refreshToken: null,
          account: null,
        }),
    }),
    {
      name: "mobius-auth",
      partialize: (state) => ({
        accessToken: state.accessToken,
        refreshToken: state.refreshToken,
        account: state.account,
      }),
    },
  ),
);

// Follow sign-ins, sign-outs and token rotations made in other tabs, so that this
// tab never saves its older tokens over theirs.
window.addEventListener("storage", (event) => {
  if (event.key === useAuthStore.persist.getOptions().name) {
    void useAuthStore.persist.rehydrate();
  }
});
