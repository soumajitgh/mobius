import { useState } from "react";
import { zodResolver } from "@hookform/resolvers/zod";
import { Link, useNavigate } from "@tanstack/react-router";
import { ArrowRight } from "lucide-react";
import { useForm } from "react-hook-form";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { IdentityLayout } from "../components/identity-layout";
import { PasswordField } from "../components/password-field";
import { useSignInMutation } from "../queries";
import {
  extractProblem,
  isSafeRedirect,
  signInSchema,
  type SignInFormValues,
} from "../schemas";

interface SignInPageProps {
  redirectTo?: string;
}

export function SignInPage({ redirectTo }: SignInPageProps) {
  const navigate = useNavigate();
  const signIn = useSignInMutation();
  const [formError, setFormError] = useState<string | null>(null);

  const form = useForm<SignInFormValues>({
    resolver: zodResolver(signInSchema),
    defaultValues: {
      email: "",
      password: "",
    },
  });

  const onSubmit = form.handleSubmit(async (values) => {
    setFormError(null);
    try {
      await signIn.mutateAsync(values);
      await navigate({ to: isSafeRedirect(redirectTo), replace: true });
    } catch (error) {
      const problem = extractProblem(error);
      if (problem?.code === "onboarding_required") {
        await navigate({ to: "/onboarding", replace: true });
        return;
      }
      if (problem?.fields) {
        for (const [field, reason] of Object.entries(problem.fields)) {
          if (field === "email" || field === "password") {
            form.setError(field, { message: `Invalid value (${reason})` });
          }
        }
        setFormError("Check the highlighted fields.");
        return;
      }
      if (problem?.status === 401 || problem?.code === "invalid_credentials") {
        setFormError("Credentials were not accepted.");
        return;
      }
      setFormError("Could not sign in. Check that your server is reachable.");
    }
  });

  return (
    <IdentityLayout>
      <form className="grid gap-5" onSubmit={onSubmit} noValidate>
        <h1 className="text-center text-2xl font-semibold tracking-tight text-balance">
          Sign in
        </h1>

        {formError ? (
          <p role="alert" className="text-center text-sm text-destructive">
            {formError}
          </p>
        ) : null}

        <div className="grid gap-4">
          <div className="grid min-w-0 content-start gap-2 text-sm font-medium">
            <Label htmlFor="email">Email</Label>
            <Input
              id="email"
              type="email"
              autoComplete="username"
              placeholder="you@example.com"
              maxLength={254}
              aria-invalid={Boolean(form.formState.errors.email)}
              className="h-10 rounded-[0.65rem] border-border bg-card text-base focus-visible:border-foreground focus-visible:ring-foreground/30"
              {...form.register("email")}
            />
            {form.formState.errors.email?.message ? (
              <span role="alert" className="text-xs text-destructive">
                {form.formState.errors.email.message}
              </span>
            ) : null}
          </div>

          <div className="grid min-w-0 content-start gap-2 text-sm font-medium">
            <div className="flex items-center justify-between gap-2">
              <Label htmlFor="password">Password</Label>
              <Link
                to="/forgot-password"
                className="text-xs text-muted-foreground hover:text-foreground hover:underline"
              >
                Forgot password?
              </Link>
            </div>
            <PasswordField
              id="password"
              autoComplete="current-password"
              aria-invalid={Boolean(form.formState.errors.password)}
              {...form.register("password")}
            />
            {form.formState.errors.password?.message ? (
              <span role="alert" className="text-xs text-destructive">
                {form.formState.errors.password.message}
              </span>
            ) : null}
          </div>
        </div>

        <Button
          type="submit"
          disabled={signIn.isPending}
          className="h-11 w-full rounded-[0.65rem] bg-foreground text-base font-medium text-background hover:bg-[#dadade] focus-visible:border-foreground focus-visible:ring-foreground/40"
        >
          {signIn.isPending ? (
            "Submitting…"
          ) : (
            <>
              Sign in
              <ArrowRight className="size-[18px]" aria-hidden="true" />
            </>
          )}
        </Button>
      </form>
    </IdentityLayout>
  );
}
