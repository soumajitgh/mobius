import { z } from "zod";
import { isAxiosError } from "@/lib/api-client";
import type { ProblemDetails } from "./types";

function hasNoControlChars(value: string): boolean {
  for (let i = 0; i < value.length; i += 1) {
    const code = value.charCodeAt(i);
    if (code <= 0x1f || (code >= 0x7f && code <= 0x9f)) {
      return false;
    }
  }
  return true;
}

function runeLength(value: string): number {
  return Array.from(value).length;
}

const emailSchema = z
  .string()
  .trim()
  .min(1, "Email is required.")
  .max(254, "Email must be 254 characters or fewer.")
  .email("Enter a valid email address.");

const passwordSchema = z.string().refine(
  (value) => {
    const len = runeLength(value);
    return len >= 8 && len <= 128;
  },
  { message: "Enter 8 to 128 characters." },
);

export const signInSchema = z.object({
  email: emailSchema,
  password: passwordSchema,
});

export type SignInFormValues = z.infer<typeof signInSchema>;

export const onboardingSchema = z
  .object({
    name: z
      .string()
      .trim()
      .min(2, "Enter 2 to 100 characters.")
      .max(100, "Enter 2 to 100 characters.")
      .refine(hasNoControlChars, "Name cannot contain control characters."),
    email: emailSchema,
    password: passwordSchema,
    password_confirmation: z.string().min(1, "Confirm your password."),
  })
  .refine((data) => data.password === data.password_confirmation, {
    path: ["password_confirmation"],
    message: "Passwords must match.",
  });

export type OnboardingFormValues = z.infer<typeof onboardingSchema>;

export const recoveryTokenSchema = z.object({
  secret_token: z.string().trim().min(1, "Server token is required."),
});

export type RecoveryTokenFormValues = z.infer<typeof recoveryTokenSchema>;

export const recoveryResetSchema = z
  .object({
    password: passwordSchema,
    password_confirmation: z.string().min(1, "Confirm your password."),
  })
  .refine((data) => data.password === data.password_confirmation, {
    path: ["password_confirmation"],
    message: "Passwords must match.",
  });

export type RecoveryResetFormValues = z.infer<typeof recoveryResetSchema>;

export function extractProblem(error: unknown): ProblemDetails | null {
  if (!isAxiosError(error)) {
    return null;
  }
  const data = error.response?.data;
  if (!data || typeof data !== "object") {
    return null;
  }
  const record = data as Record<string, unknown>;
  if (typeof record.code !== "string" || typeof record.status !== "number") {
    return null;
  }
  return {
    type: typeof record.type === "string" ? record.type : "about:blank",
    title: typeof record.title === "string" ? record.title : "Error",
    status: record.status,
    code: record.code,
    fields:
      record.fields && typeof record.fields === "object"
        ? (record.fields as Record<string, string>)
        : undefined,
  };
}

export function isSafeRedirect(target: string | undefined): string {
  if (!target || !target.startsWith("/") || target.startsWith("//")) {
    return "/";
  }
  if (
    target === "/signin" ||
    target.startsWith("/signin?") ||
    target === "/onboarding" ||
    target.startsWith("/onboarding?") ||
    target === "/forgot-password" ||
    target.startsWith("/forgot-password?")
  ) {
    return "/";
  }
  return target;
}
