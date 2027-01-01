import { useState } from "react";
import { zodResolver } from "@hookform/resolvers/zod";
import { Link, useNavigate } from "@tanstack/react-router";
import { useForm, useWatch } from "react-hook-form";
import { toast } from "sonner";
import { Button } from "@/components/ui/button";
import { Label } from "@/components/ui/label";
import { isApiError } from "@/lib/api-client";
import { useAuthStore } from "../auth-store";
import { IdentityLayout } from "../components/identity-layout";
import { PasswordField } from "../components/password-field";
import { PasswordStrength } from "../components/password-strength";
import {
  useResetRecoveryPasswordMutation,
  useVerifyRecoveryTokenMutation,
} from "../queries";
import {
  recoveryResetSchema,
  recoveryTokenSchema,
  type RecoveryResetFormValues,
  type RecoveryTokenFormValues,
} from "../schemas";

function isSecureOrLocalConnection(): boolean {
  if (typeof window === "undefined") return true;
  if (window.location.protocol === "https:") return true;
  const host = window.location.hostname;
  return host === "localhost" || host === "127.0.0.1" || host === "[::1]";
}

export function ForgotPasswordPage() {
  const navigate = useNavigate();
  const [secureAllowed, setSecureAllowed] = useState(isSecureOrLocalConnection);
  const [recoveryToken, setRecoveryToken] = useState<string | null>(null);
  const [formError, setFormError] = useState<string | null>(null);

  const verifyToken = useVerifyRecoveryTokenMutation();
  const resetPassword = useResetRecoveryPasswordMutation();

  const tokenForm = useForm<RecoveryTokenFormValues>({
    resolver: zodResolver(recoveryTokenSchema),
    defaultValues: { secret_token: "" },
  });

  const resetForm = useForm<RecoveryResetFormValues>({
    resolver: zodResolver(recoveryResetSchema),
    defaultValues: { password: "", password_confirmation: "" },
  });

  const newPasswordValue = useWatch({
    control: resetForm.control,
    name: "password",
  });

  const onVerifySubmit = tokenForm.handleSubmit(async (values) => {
    setFormError(null);
    try {
      const ticket = await verifyToken.mutateAsync(values.secret_token);
      tokenForm.reset();
      setRecoveryToken(ticket.recovery_token);
    } catch (error) {
      if (isApiError(error)) {
        if (error.status === 403 || error.code === "https_required") {
          setSecureAllowed(false);
          return;
        }
        if (error.status === 401 || error.code === "invalid_credentials") {
          setFormError("Token not accepted. Check the value on your server.");
          return;
        }
        if (error.isRateLimited) {
          setFormError(error.message);
          return;
        }
      }
      setFormError("Could not verify the server token. Try again.");
    }
  });

  const onResetSubmit = resetForm.handleSubmit(async (values) => {
    if (!recoveryToken) {
      setFormError("Verify your server token again to continue.");
      return;
    }
    setFormError(null);
    try {
      await resetPassword.mutateAsync({
        recovery_token: recoveryToken,
        password: values.password,
        password_confirmation: values.password_confirmation,
      });
      useAuthStore.getState().clearSession();
      toast.success("Password updated. Sign in with your new password.");
      await navigate({ to: "/signin", replace: true });
    } catch (error) {
      if (isApiError(error)) {
        if (error.status === 403 || error.code === "https_required") {
          setSecureAllowed(false);
          return;
        }
        if (error.status === 401 || error.code === "invalid_credentials") {
          setRecoveryToken(null);
          setFormError("Verify your server token again to continue.");
          return;
        }
        if (error.fields) {
          for (const [field, reason] of Object.entries(error.fields)) {
            if (field === "password" || field === "password_confirmation") {
              resetForm.setError(field, {
                message: `Invalid value (${reason})`,
              });
            }
          }
          setFormError(
            "Enter 8 to 128 characters and make sure both passwords match.",
          );
          return;
        }
        if (error.status === 400) {
          setFormError(
            "Enter 8 to 128 characters and make sure both passwords match.",
          );
          return;
        }
        if (error.isRateLimited) {
          setFormError(error.message);
          return;
        }
      }
      setFormError("Could not reset your password. Try again.");
    }
  });

  if (!secureAllowed) {
    return (
      <IdentityLayout>
        <div className="grid gap-5 text-center">
          <h1 className="text-2xl font-semibold tracking-tight">
            Use a secure connection
          </h1>
          <p className="text-sm text-muted-foreground">
            Open this page over HTTPS or on localhost to reset your password.
          </p>
          <Link
            to="/signin"
            className="text-center text-sm text-foreground hover:underline"
          >
            Back to sign in
          </Link>
        </div>
      </IdentityLayout>
    );
  }

  return (
    <IdentityLayout>
      {recoveryToken ? (
        <form
          className="grid gap-5"
          onSubmit={onResetSubmit}
          autoComplete="off"
          noValidate
        >
          <div className="grid gap-2 text-center">
            <h1 className="text-2xl font-semibold tracking-tight">
              Set a new password
            </h1>
            <p className="text-sm text-muted-foreground">
              Changing your password signs you out on all devices.
            </p>
          </div>

          {formError ? (
            <p role="alert" className="text-center text-sm text-destructive">
              {formError}
            </p>
          ) : null}

          <div className="grid gap-4">
            <div className="grid min-w-0 content-start gap-2 text-sm font-medium">
              <div className="flex items-center justify-between gap-2">
                <Label htmlFor="password">New password</Label>
                <PasswordStrength
                  password={newPasswordValue}
                  htmlFor="password"
                />
              </div>
              <PasswordField
                id="password"
                autoComplete="new-password"
                placeholder="8 to 128 characters"
                aria-invalid={Boolean(resetForm.formState.errors.password)}
                {...resetForm.register("password")}
              />
              {resetForm.formState.errors.password?.message ? (
                <span role="alert" className="text-xs text-destructive">
                  {resetForm.formState.errors.password.message}
                </span>
              ) : null}
            </div>

            <div className="grid min-w-0 content-start gap-2 text-sm font-medium">
              <Label htmlFor="password_confirmation">Confirm password</Label>
              <PasswordField
                id="password_confirmation"
                autoComplete="new-password"
                toggleLabel="Show password confirmation"
                aria-invalid={Boolean(
                  resetForm.formState.errors.password_confirmation,
                )}
                {...resetForm.register("password_confirmation")}
              />
              {resetForm.formState.errors.password_confirmation?.message ? (
                <span role="alert" className="text-xs text-destructive">
                  {resetForm.formState.errors.password_confirmation.message}
                </span>
              ) : null}
            </div>
          </div>

          <Button
            type="submit"
            disabled={resetPassword.isPending}
            className="h-11 w-full rounded-[0.65rem] bg-foreground text-base font-medium text-background hover:bg-[#dadade] focus-visible:border-foreground focus-visible:ring-foreground/40"
          >
            {resetPassword.isPending ? "Submitting…" : "Reset password"}
          </Button>

          <Link
            to="/signin"
            className="text-center text-sm text-foreground hover:underline"
          >
            Back to sign in
          </Link>
        </form>
      ) : (
        <form
          className="grid gap-5"
          onSubmit={onVerifySubmit}
          autoComplete="off"
          noValidate
        >
          <div className="grid gap-2 text-center">
            <h1 className="text-2xl font-semibold tracking-tight">
              Forgot password?
            </h1>
            <p className="text-sm text-muted-foreground">
              Check the server address before pasting the token from your Mobius
              server’s environment or .env file.
            </p>
          </div>

          {formError ? (
            <p role="alert" className="text-center text-sm text-destructive">
              {formError}
            </p>
          ) : null}

          <div className="grid min-w-0 content-start gap-2 text-sm font-medium">
            <Label htmlFor="secret_token">MOBIUS_SERVER_SECRET_TOKEN</Label>
            <PasswordField
              id="secret_token"
              showToggle={false}
              autoComplete="off"
              aria-invalid={Boolean(tokenForm.formState.errors.secret_token)}
              {...tokenForm.register("secret_token")}
            />
            {tokenForm.formState.errors.secret_token?.message ? (
              <span role="alert" className="text-xs text-destructive">
                {tokenForm.formState.errors.secret_token.message}
              </span>
            ) : null}
          </div>

          <Button
            type="submit"
            disabled={verifyToken.isPending}
            className="h-11 w-full rounded-[0.65rem] bg-foreground text-base font-medium text-background hover:bg-[#dadade] focus-visible:border-foreground focus-visible:ring-foreground/40"
          >
            {verifyToken.isPending ? "Submitting…" : "Verify token"}
          </Button>

          <Link
            to="/signin"
            className="text-center text-sm text-foreground hover:underline"
          >
            Back to sign in
          </Link>
        </form>
      )}
    </IdentityLayout>
  );
}
