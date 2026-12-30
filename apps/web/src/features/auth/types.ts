export type AccountRole = "admin" | "user";

export interface Account {
  id: string;
  name: string;
  email: string;
  role: AccountRole;
  is_active: boolean;
  git_author_name?: string;
  git_author_email?: string;
}

export interface TokenPair {
  access_token: string;
  refresh_token: string;
  expires_in: number;
}

export interface InstanceStatus {
  initialized: boolean;
}

export interface ProblemDetails {
  type: string;
  title: string;
  status: number;
  code: string;
  fields?: Record<string, string>;
}

export interface SetupInput {
  name: string;
  email: string;
  password: string;
  password_confirmation: string;
}

export interface LoginInput {
  email: string;
  password: string;
}
