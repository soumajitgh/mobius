import type { ReactNode } from "react";
import { Link } from "@tanstack/react-router";
import { OnboardingSteps } from "./onboarding-steps";

interface IdentityLayoutProps {
  children: ReactNode;
  onboardingStep?: 1 | 2 | 3;
}

export function IdentityLayout({
  children,
  onboardingStep,
}: IdentityLayoutProps) {
  return (
    <main className="relative grid min-h-dvh grid-rows-[minmax(5rem,1fr)_auto_minmax(5rem,1fr)] justify-items-center px-4 md:px-6 xl:px-8">
      {onboardingStep ? <OnboardingSteps current={onboardingStep} /> : null}
      <Link
        to="/"
        aria-label="Mobius dashboard"
        className="mt-6 inline-flex h-8 items-center place-self-start rounded-sm text-[1.75rem] leading-none font-extrabold tracking-[-0.048em] text-foreground focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-foreground"
      >
        mobius
      </Link>
      <div className="w-full max-w-[27rem]">{children}</div>
    </main>
  );
}
