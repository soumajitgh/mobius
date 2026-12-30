import type { AxiosInstance } from "axios";
import type {
  Account,
  InstanceStatus,
  LoginInput,
  PairInput,
  PairingCodeInput,
  PairingCodeResponse,
  RecoveryResetInput,
  RecoveryTicket,
  RecoveryVerifyInput,
  RequestOptions,
  SetupInput,
  TokenPair,
} from "../types.js";

export interface AuthEndpoints {
  onboardingStatus: (options?: RequestOptions) => Promise<InstanceStatus>;
  completeOnboarding: (input: SetupInput) => Promise<Account>;
  signIn: (input: LoginInput) => Promise<TokenPair>;
  pair: (input: PairInput) => Promise<TokenPair>;
  refresh: (refreshToken: string) => Promise<TokenPair>;
  logout: () => Promise<void>;
  verifyRecoveryToken: (input: RecoveryVerifyInput) => Promise<RecoveryTicket>;
  resetPassword: (input: RecoveryResetInput) => Promise<void>;
  issuePairingCode: (input?: PairingCodeInput) => Promise<PairingCodeResponse>;
}

export function createAuthEndpoints(http: AxiosInstance): AuthEndpoints {
  return {
    async onboardingStatus(options) {
      const { data } = await http.get<InstanceStatus>(
        "/api/v1/onboarding/status",
        { signal: options?.signal },
      );
      return data;
    },
    async completeOnboarding(input) {
      const { data } = await http.post<Account>("/api/v1/onboarding", input);
      return data;
    },
    async signIn(input) {
      const { data } = await http.post<TokenPair>("/api/v1/auth/signin", input);
      return data;
    },
    async pair(input) {
      const { data } = await http.post<TokenPair>("/api/v1/auth/pair", input);
      return data;
    },
    async refresh(refreshToken) {
      const { data } = await http.post<TokenPair>("/api/v1/auth/refresh", {
        refresh_token: refreshToken,
      });
      return data;
    },
    async logout() {
      await http.post("/api/v1/auth/logout");
    },
    async verifyRecoveryToken(input) {
      const { data } = await http.post<RecoveryTicket>(
        "/api/v1/auth/recovery/verify",
        input,
      );
      return data;
    },
    async resetPassword(input) {
      await http.post("/api/v1/auth/recovery/reset", input);
    },
    async issuePairingCode(input) {
      const { data } = await http.post<PairingCodeResponse>(
        "/api/v1/auth/pairing-code",
        input ?? {},
      );
      return data;
    },
  };
}
