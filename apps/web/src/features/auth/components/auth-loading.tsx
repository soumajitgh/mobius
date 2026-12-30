import { Spinner } from "@/components/ui/spinner";

export function AuthLoading() {
  return (
    <main className="flex min-h-dvh flex-col items-center justify-center gap-4 p-6">
      <span className="text-2xl leading-none font-extrabold tracking-[-0.048em]">
        mobius
      </span>
      <Spinner className="size-5 text-muted-foreground" />
    </main>
  );
}
