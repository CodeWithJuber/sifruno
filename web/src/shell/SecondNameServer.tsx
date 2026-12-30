import { StatusLight } from "@/components/ui/status-light";
import { panel } from "@/Dashboard";
import { useResource } from "@/lib/api";
import { secondWords, validSecondNameServer } from "@/lib/second-name-server";
import { useShell } from "@/shell/context";

// Server health: the second name server, where this server has one
// (install.sh --dns-second). Nothing is shown where it has none. The page
// reads it, so it is read once wherever the line sits.
export function useSecondNameServer() {
  const shell = useShell();
  return useResource("/api/v1/second-name-server", validSecondNameServer, shell.revision, 30000);
}

export function SecondNameServer({ reading }: { reading: ReturnType<typeof useSecondNameServer> }) {
  const status = reading.data?.status;
  if (!status) {
    return reading.error ? <section className={`${panel} p-4 text-sm`} aria-labelledby="second-name-server-heading">
      <h2 id="second-name-server-heading" className="text-base">Second name server</h2>
      <div className="mt-1 text-muted-foreground">The panel could not compare it just now: {reading.error}</div>
    </section> : null;
  }
  const words = secondWords(status);
  return <section className={`${panel} flex min-w-0 flex-col gap-1 p-4 md:px-6`} aria-labelledby="second-name-server-heading" data-testid="second-name-server" data-state={status.state}>
    <div className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
      <h2 id="second-name-server-heading" className="text-base">Second name server <span className="font-mono text-sm font-normal text-muted-foreground" translate="no" dir="ltr">{status.address}</span></h2>
      <StatusLight tone={words.tone} label={words.label} at={status.checked_at} className="font-medium" />
    </div>
    {status.behind.length > 0 && <p className="text-sm wrap-anywhere text-foreground" dir="auto">{status.behind.slice(0, 20).join(", ")}{status.behind.length > 20 ? ` and ${status.behind.length - 20} more` : ""}</p>}
    {words.next && <p className="text-sm text-muted-foreground">{words.next}</p>}
  </section>;
}
