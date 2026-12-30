import { useEffect } from "react";
import { Link } from "@tanstack/react-router";
import { Button } from "@/components/ui/button";
import { IdentityLayout } from "@/features/auth";

/** Ends a provider's sign-in tab, revealing the tab that started the sign-in. */
export function SignInReturnPage() {
  useEffect(() => {
    window.close();
  }, []);

  return (
    <IdentityLayout>
      <div className="grid gap-5 text-center">
        <p className="text-sm text-muted-foreground">
          Close this tab and return to Mobius to see the result.
        </p>
        <Button asChild>
          <Link to="/">Open Mobius</Link>
        </Button>
      </div>
    </IdentityLayout>
  );
}
