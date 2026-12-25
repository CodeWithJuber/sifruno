import { useEffect, useState } from "react";
import { LoaderCircle, Save } from "lucide-react";
import { Button } from "@/components/ui/button";
import { ProblemAlert } from "@/components/problem-alert";
import { StatusLight } from "@/components/ui/status-light";
import { getBackupStorage, pollIntervalMs, serverCopyWords, startServerCopy } from "@/lib/site-backups-api";
import type { BackupStorage } from "@/lib/site-backups-api";
import { panel, problemFrom, TechnicalDetails } from "@/BackupParts";
import type { Problem } from "@/BackupParts";

// The server's own settings in the backup storage: the last copy, when, how
// big and what failed, a copy now, and what a person must keep elsewhere
// for the copy to be of any use: the backup password. Each night's backup
// begins with one. Absent for a server that makes none.
export function ServerCopy({ storage, onStorage }: { storage: BackupStorage; onStorage: (storage: BackupStorage) => void }) {
  const copies = storage.server_copies;
  const running = Boolean(copies?.running_since);
  const [starting, setStarting] = useState(false);
  const [problem, setProblem] = useState<Problem>();
  const [spoken, setSpoken] = useState("");
  // While a copy runs, ask every few seconds whether it has ended.
  useEffect(() => {
    if (!running) return;
    let live = true;
    const timer = window.setInterval(() => {
      getBackupStorage().then((next) => {
        if (!live) return;
        if (!next.server_copies?.running_since) setSpoken("The copy of the server's settings has ended.");
        onStorage(next);
      }, () => { /* A missed reading is asked again on the next tick. */ });
    }, pollIntervalMs);
    return () => { live = false; window.clearInterval(timer); };
  }, [running, onStorage]);
  if (!copies) return null;

  const start = async () => {
    if (starting || running) return;
    setStarting(true); setProblem(undefined); setSpoken("");
    try { onStorage(await startServerCopy()); setSpoken("The copy of the server's settings has started."); }
    catch (error) { setProblem(problemFrom(error, "The copy of the server's settings did not start.")); }
    finally { setStarting(false); }
  };
  const words = serverCopyWords(copies, storage.configured, storage.timezone);
  const busy = starting || running;
  return <section className={`${panel} flex flex-col gap-4 p-4 md:p-6`} aria-labelledby="server-copy-heading" data-testid="server-copy" data-status={running ? "running" : copies.last?.status ?? "never"}>
    <div className="flex flex-wrap items-start gap-x-4 gap-y-3">
      <div className="min-w-0 flex-1 basis-64">
        <h2 id="server-copy-heading">This server's own settings</h2>
        <div className="mt-1 text-sm text-muted-foreground">Customers, sign-ins, settings and account records, copied to the same storage each night before the websites. A new server can be set up from the copy.</div>
      </div>
      {storage.configured && <Button type="button" variant="outline" disabled={busy || !storage.ready} focusableWhenDisabled onClick={() => void start()} data-testid="server-copy-now">
        {busy ? <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" /> : <Save aria-hidden="true" data-icon="inline-start" />}{busy ? "Copying…" : "Copy now"}
      </Button>}
    </div>
    <div className="flex min-w-0 flex-col gap-1">
      <StatusLight tone={words.tone} label={words.label} at={words.at} lead={words.tone === "danger" ? "last try" : "last copy"} className="font-medium" />
      <div className={`text-sm wrap-anywhere ${words.tone === "danger" ? "text-foreground" : "text-muted-foreground"}`} data-testid="server-copy-detail">{words.detail}</div>
      {words.next && <div className="text-sm text-foreground"><span className="font-medium">Next step:</span> {words.next}</div>}
      {words.technical && <div className="pt-1"><TechnicalDetails>{words.technical}</TechnicalDetails></div>}
    </div>
    <div className="border-t border-border pt-4 text-sm text-foreground" data-testid="server-copy-password">
      <span className="font-medium">Keep the backup password somewhere else.</span> It opens this copy and every website's backups, and it is not in the copy. If this server is lost and the password with it, nothing here can be restored.
    </div>
    <span role="status" className="sr-only">{spoken}</span>
    {problem && <ProblemAlert problem={problem} testId="server-copy-problem" />}
  </section>;
}
