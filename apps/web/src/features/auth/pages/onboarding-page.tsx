import { useState } from "react";
import { zodResolver } from "@hookform/resolvers/zod";
import { useNavigate } from "@tanstack/react-router";
import { ArrowRight } from "lucide-react";
import { useForm, useWatch } from "react-hook-form";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { IdentityLayout } from "../components/identity-layout";
import { PasswordField } from "../components/password-field";
import { PasswordStrength } from "../components/password-strength";
import { useOnboardingMutation } from "../queries";
import {
  extractProblem,
  onboardingSchema,
  type OnboardingFormValues,
} from "../schemas";

const SETUP_DOCS_URL =
  "https://github.com/soumajitgh/mobius/blob/main/docs/self-hosting.md#create-the-administrator";

export function OnboardingPage() {
  const navigate = useNavigate();
  const onboarding = useOnboardingMutation();
  const [formError, setFormError] = useState<string | null>(null);

  const form = useForm<OnboardingFormValues>({
    resolver: zodResolver(onboardingSchema),
    defaultValues: {
      name: "",
      email: "",
      password: "",
      password_confirmation: "",
    },
  });

  const passwordValue = useWatch({
    control: form.control,
    name: "password",
  });

  const onSubmit = form.handleSubmit(async (values) => {
    setFormError(null);
    try {
      await onboarding.mutateAsync(values);
      await navigate({ to: "/onboarding/git", replace: true });
    } catch (error) {
      const problem = extractProblem(error);
      if (problem?.status === 409 || problem?.code === "already_initialized") {
        setFormError("Setup has already completed.");
        return;
      }
      if (problem?.fields) {
        for (const [field, reason] of Object.entries(problem.fields)) {
          if (
            field === "name" ||
            field === "email" ||
            field === "password" ||
            field === "password_confirmation"
          ) {
            form.setError(field, { message: `Invalid value (${reason})` });
          }
        }
        setFormError("Check the highlighted fields.");
        return;
      }
      setFormError(
        "Could not create your account. Check that your server is reachable.",
      );
    }
  });

  return (
    <IdentityLayout onboardingStep={1}>
      <form className="grid gap-5" onSubmit={onSubmit} noValidate>
        <h1 className="text-center text-2xl font-semibold tracking-tight text-balance">
          Create your admin account
        </h1>

        {formError ? (
          <p role="alert" className="text-center text-sm text-destructive">
            {formError}
          </p>
        ) : null}

        <div className="grid gap-4">
          <div className="grid min-w-0 content-start gap-2 text-sm font-medium">
            <Label htmlFor="name">Name</Label>
            <Input
              id="name"
              type="text"
              autoComplete="name"
              placeholder="Full name"
              maxLength={100}
              aria-invalid={Boolean(form.formState.errors.name)}
              className="h-10 rounded-[0.65rem] border-border bg-card text-base focus-visible:border-foreground focus-visible:ring-foreground/30"
              {...form.register("name")}
            />
            {form.formState.errors.name?.message ? (
              <span role="alert" className="text-xs text-destructive">
                {form.formState.errors.name.message}
              </span>
            ) : null}
          </div>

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
              <PasswordStrength password={passwordValue} htmlFor="password" />
            </div>
            <PasswordField
              id="password"
              autoComplete="new-password"
              placeholder="8 to 128 characters"
              aria-invalid={Boolean(form.formState.errors.password)}
              {...form.register("password")}
            />
            {form.formState.errors.password?.message ? (
              <span role="alert" className="text-xs text-destructive">
                {form.formState.errors.password.message}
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
                form.formState.errors.password_confirmation,
              )}
              {...form.register("password_confirmation")}
            />
            {form.formState.errors.password_confirmation?.message ? (
              <span role="alert" className="text-xs text-destructive">
                {form.formState.errors.password_confirmation.message}
              </span>
            ) : null}
          </div>
        </div>

        <Button
          type="submit"
          disabled={onboarding.isPending}
          className="h-11 w-full rounded-[0.65rem] bg-foreground text-base font-medium text-background hover:bg-[#dadade] focus-visible:border-foreground focus-visible:ring-foreground/40"
        >
          {onboarding.isPending ? (
            "Submitting…"
          ) : (
            <>
              Create account and continue
              <ArrowRight className="size-[18px]" aria-hidden="true" />
            </>
          )}
        </Button>

        <a
          className="justify-self-center text-sm text-foreground underline underline-offset-4 hover:opacity-85"
          href={SETUP_DOCS_URL}
          target="_blank"
          rel="noopener noreferrer"
        >
          Read the docs
        </a>
      </form>
    </IdentityLayout>
  );
}
