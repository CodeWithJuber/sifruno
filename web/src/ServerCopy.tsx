import { useEffect, useState } from "react";
import { LoaderCircle, Save } from "lucide-react";
import { Button } from "@/components/ui/button";
import { ProblemAlert } from "@/components/problem-alert";
import { SettingRow } from "@/components/setting-row";
import { StatusLight } from "@/components/ui/status-light";
import { getBackupStorage, pollIntervalMs, serverCopyWords, startServerCopy } from "@/lib/site-backups-api";
import type { BackupStorage } from "@/lib/site-backups-api";
import { problemFrom, TechnicalDetails } from "@/BackupParts";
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
  return <SettingRow level={2} title="The server's own settings" testId="server-copy" data-status={running ? "running" : copies.last?.status ?? "never"}
    state={<div className="flex min-w-0 flex-col gap-1">
      <div>Customers, sign-ins and settings.</div>
      <StatusLight tone={words.tone} label={words.label} at={words.at} lead={words.tone === "danger" ? "last try" : "last copy"} />
      <div className={words.tone === "danger" ? "text-foreground" : undefined} data-testid="server-copy-detail">{words.detail}</div>
    </div>}
    below={<div className="flex min-w-0 flex-col gap-2 text-sm">
      {words.next && <div className="text-foreground"><span className="font-medium">Next step:</span> {words.next}</div>}
      <div className="max-w-prose text-foreground" data-testid="server-copy-password">
        <span className="font-medium">Keep the backup password somewhere else.</span> It is not in this copy. If this server and the password are both lost, no backup can be opened.
      </div>
      {words.technical && <TechnicalDetails>{words.technical}</TechnicalDetails>}
      {problem && <ProblemAlert problem={problem} testId="server-copy-problem" />}
    </div>}>
    {storage.configured && <Button type="button" variant="outline" size="sm" disabled={busy || !storage.ready} focusableWhenDisabled onClick={() => void start()} data-testid="server-copy-now">
      {busy ? <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" /> : <Save aria-hidden="true" data-icon="inline-start" />}{busy ? "Copying…" : "Copy now"}
    </Button>}
    <span role="status" className="sr-only">{spoken}</span>
  </SettingRow>;
}
