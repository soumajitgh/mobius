import { Link, type ErrorComponentProps } from "@tanstack/react-router";
import { Button } from "@/components/ui/button";

function ErrorShell({
  title,
  description,
  actions,
}: {
  title: string;
  description: string;
  actions: React.ReactNode;
}) {
  return (
    <main className="relative grid min-h-dvh place-items-center bg-background px-6 py-24 text-foreground">
      <Link
        to="/"
        aria-label="Mobius dashboard"
        className="fixed top-6 left-7 text-[1.45rem] leading-none font-extrabold tracking-[-0.048em] text-foreground hover:opacity-85"
      >
        mobius
      </Link>
      <div className="grid w-full max-w-sm gap-5 text-center">
        <div className="grid gap-2">
          <h1 className="text-2xl font-semibold tracking-tight">{title}</h1>
          <p className="text-sm text-muted-foreground">{description}</p>
        </div>
        <div className="flex items-center justify-center gap-2">{actions}</div>
      </div>
    </main>
  );
}

export function NotFoundPage() {
  return (
    <ErrorShell
      title="Page not found"
      description="The page you requested does not exist or may have moved."
      actions={
        <Button variant="outline" size="sm" asChild>
          <Link to="/">Dashboard</Link>
        </Button>
      }
    />
  );
}

export function RouteErrorPage({ error, reset }: ErrorComponentProps) {
  const detail =
    error instanceof Error && error.message
      ? error.message
      : "An unexpected error occurred while rendering this page.";

  return (
    <ErrorShell
      title="Something went wrong"
      description={detail}
      actions={
        <>
          <Button size="sm" onClick={() => reset()}>
            Try again
          </Button>
          <Button variant="outline" size="sm" asChild>
            <Link to="/">Dashboard</Link>
          </Button>
        </>
      }
    />
  );
}
