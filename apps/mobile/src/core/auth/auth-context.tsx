import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from "react";

import {
  AuthRevokedError,
  devAutolink as devAutolinkRequest,
  isDevAutolinkEnabled,
  logoutSession,
  pairWithCode as pairWithCodeRequest,
  resolveDevAutolinkServerUrl,
  signInWithPassword as signInWithPasswordRequest,
  verifyOrRefreshSession,
  type Account,
} from "./pairing";
import {
  clearPairedSession,
  loadPairedSession,
  savePairedSession,
  type PairedSession,
} from "./storage";

export type AuthStatus = "loading" | "unpaired" | "paired";

type AuthContextValue = {
  status: AuthStatus;
  session: PairedSession | null;
  account: Account | null;
  devAutolinkEnabled: boolean;
  devAutolinkActive: boolean;
  devAutolinkServerUrl: string | null;
  pairWithCode: (serverUrl: string, code: string) => Promise<void>;
  signInWithPassword: (
    serverUrl: string,
    email: string,
    password: string,
  ) => Promise<void>;
  triggerDevAutolink: () => Promise<void>;
  updateSession: (next: PairedSession) => Promise<void>;
  handleSessionRevoked: () => Promise<void>;
  unpair: () => Promise<void>;
};

const AuthContext = createContext<AuthContextValue | null>(null);

const DEV_AUTOLINK_RETRY_MS = 3000;

export function AuthProvider({ children }: { children: ReactNode }) {
  const [status, setStatus] = useState<AuthStatus>("loading");
  const [session, setSession] = useState<PairedSession | null>(null);
  const [account, setAccount] = useState<Account | null>(null);
  const [devAutolinkPaused, setDevAutolinkPaused] = useState(false);

  const devAutolinkEnabled = isDevAutolinkEnabled();
  const devAutolinkServerUrl = devAutolinkEnabled
    ? resolveDevAutolinkServerUrl()
    : null;
  const devAutolinkActive =
    devAutolinkEnabled && status === "unpaired" && !devAutolinkPaused;

  useEffect(() => {
    const controller = new AbortController();

    async function hydrate() {
      const stored = await loadPairedSession();
      if (controller.signal.aborted) return;

      if (!stored) {
        setStatus("unpaired");
        return;
      }

      setSession(stored);
      setStatus("paired");

      // Revalidate & rotate tokens in the background; if the server explicitly
      // revokes the session, return to the setup screen.
      try {
        const verified = await verifyOrRefreshSession(
          stored,
          controller.signal,
        );
        if (controller.signal.aborted) return;
        setSession(verified.session);
        setAccount(verified.account);
        if (
          verified.session.accessToken !== stored.accessToken ||
          verified.session.refreshToken !== stored.refreshToken
        ) {
          await savePairedSession(verified.session);
        }
      } catch (error) {
        if (controller.signal.aborted) return;
        if (error instanceof AuthRevokedError) {
          await clearPairedSession();
          setSession(null);
          setAccount(null);
          setStatus("unpaired");
        }
      }
    }

    void hydrate();
    return () => controller.abort();
  }, []);

  // When MOBIUS_MOBILE_DEV_AUTOLINK is enabled in development, automatically pair as
  // soon as the local server is reachable (regardless of which started first).
  useEffect(() => {
    if (!devAutolinkActive || !devAutolinkServerUrl) return;

    const controller = new AbortController();
    let timer: ReturnType<typeof setTimeout> | undefined;

    async function attempt() {
      if (controller.signal.aborted || !devAutolinkServerUrl) return;
      try {
        const result = await devAutolinkRequest(
          devAutolinkServerUrl,
          controller.signal,
        );
        if (controller.signal.aborted) return;
        await savePairedSession(result.session);
        setSession(result.session);
        setAccount(result.account);
        setStatus("paired");
      } catch {
        if (controller.signal.aborted) return;
        timer = setTimeout(() => void attempt(), DEV_AUTOLINK_RETRY_MS);
      }
    }

    void attempt();

    return () => {
      controller.abort();
      if (timer) clearTimeout(timer);
    };
  }, [devAutolinkActive, devAutolinkServerUrl]);

  const pairWithCode = useCallback(async (serverUrl: string, code: string) => {
    const result = await pairWithCodeRequest(serverUrl, code);
    await savePairedSession(result.session);
    setSession(result.session);
    setAccount(result.account);
    setStatus("paired");
  }, []);

  const signInWithPassword = useCallback(
    async (serverUrl: string, email: string, password: string) => {
      const result = await signInWithPasswordRequest(
        serverUrl,
        email,
        password,
      );
      await savePairedSession(result.session);
      setSession(result.session);
      setAccount(result.account);
      setStatus("paired");
    },
    [],
  );

  const triggerDevAutolink = useCallback(async () => {
    if (!devAutolinkServerUrl) return;
    setDevAutolinkPaused(false);
    const result = await devAutolinkRequest(devAutolinkServerUrl);
    await savePairedSession(result.session);
    setSession(result.session);
    setAccount(result.account);
    setStatus("paired");
  }, [devAutolinkServerUrl]);

  const updateSession = useCallback(async (next: PairedSession) => {
    await savePairedSession(next);
    setSession(next);
  }, []);

  const handleSessionRevoked = useCallback(async () => {
    setDevAutolinkPaused(true);
    await clearPairedSession();
    setSession(null);
    setAccount(null);
    setStatus("unpaired");
  }, []);

  const unpair = useCallback(async () => {
    const current = session;
    setDevAutolinkPaused(true);
    await clearPairedSession();
    setSession(null);
    setAccount(null);
    setStatus("unpaired");
    if (current) {
      await logoutSession(current);
    }
  }, [session]);

  const value = useMemo<AuthContextValue>(
    () => ({
      status,
      session,
      account,
      devAutolinkEnabled,
      devAutolinkActive,
      devAutolinkServerUrl,
      pairWithCode,
      signInWithPassword,
      triggerDevAutolink,
      updateSession,
      handleSessionRevoked,
      unpair,
    }),
    [
      status,
      session,
      account,
      devAutolinkEnabled,
      devAutolinkActive,
      devAutolinkServerUrl,
      pairWithCode,
      signInWithPassword,
      triggerDevAutolink,
      updateSession,
      handleSessionRevoked,
      unpair,
    ],
  );

  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}

export function useAuth(): AuthContextValue {
  const ctx = useContext(AuthContext);
  if (!ctx) {
    throw new Error("useAuth must be used inside AuthProvider");
  }
  return ctx;
}
