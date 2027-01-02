import { useEffect, useId, useRef, useState } from "react";
import { LoaderCircle } from "lucide-react";
import { ResultAlert } from "@/BackupParts";
import { ProblemAlert } from "@/components/problem-alert";
import { SectionHeader } from "@/components/section-header";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { StatusLight } from "@/components/ui/status-light";
import { getSiteBackups, jobFailure, pollIntervalMs, startWordPressUpdate, whatFailed as backupWhatFailed } from "@/lib/site-backups-api";
import type { JobResult, RunningJob } from "@/lib/site-backups-api";
import { afterUpdateWords, checkingLabel, checkWordPressUpdates, newestCore, updateList, updateParts, updatesSummary, updatingLabel, whatFailed } from "@/lib/wordpress-updates-api";
import type { WordPressUpdate, WordPressUpdates } from "@/lib/wordpress-updates-api";
import type { WebsiteDetail } from "@/lib/websites-api";
import { hostLabel, nextStepFor, serverWordsForCustomer } from "@/lib/your-host";
import { useShell } from "@/shell/context";
import { usePlanToolsOff } from "./plan-tools";
import type { Problem } from "./state";
import { problemFrom, useHostName } from "./state";

// The Overview's "WordPress updates": on request, which parts of the
// website's WordPress have a newer version on wordpress.org. The check
// runs as the website's user and changes nothing, and it can take a
// minute, so it runs only when asked, one at a time; a check still on its
// way when the page goes is cancelled.
//
// Who may update gets "Update all" after a check: the server backs the
// website up, updates every part the check listed, and asks for the
// home page again (sitebackups.UpdateWordPress). The job runs in the
// website's backup slot, so the page follows it on the website's backups
// and shows its result here; leaving the page stops only the following.
// A customer, its people and its reseller have it too, where the website's
// plan has it (canCheckWordPress); what only an admin can do is then said of
// the host. onEnded: the job made a backup and changed the website's files,
// so the page reads what it shows of both again.

const sectionClass = "rounded-lg border border-border bg-card flex flex-col gap-3 p-4 md:p-5";

export function WordPressUpdatesSection({ site, canUpdate, onEnded }: { site: WebsiteDetail; canUpdate: boolean; onEnded: () => void }) {
  const ids = useId();
  const hostName = useHostName();
  const { viewer } = useShell();
  const restricted = viewer.restricted;
  const canRestore = viewer.can("POST /api/v1/websites/sites/{account_id}/backups/restore") && !usePlanToolsOff().includes("backups");
  const words = afterUpdateWords(canRestore, hostLabel(hostName));
  const [answer, setAnswer] = useState<WordPressUpdates>();
  const [problem, setProblem] = useState<Problem>();
  const [busy, setBusy] = useState(false);
  const [said, setSaid] = useState("");
  const running = useRef<AbortController | null>(null);
  const update = useUpdate(site, { restricted, hostName, words }, onEnded);
  useEffect(() => () => running.current?.abort(), []);
  // Another website on the same page: what was found was for the last one.
  useEffect(() => { running.current?.abort(); setAnswer(undefined); setProblem(undefined); setSaid(""); }, [site.account_id]);
  // A finished update makes the list out of date: check again to see what is left.
  useEffect(() => { if (update.result) setAnswer(undefined); }, [update.result]);

  const run = async () => {
    if (running.current) return;
    const controller = new AbortController();
    running.current = controller;
    setBusy(true); setProblem(undefined); setSaid(checkingLabel);
    try {
      const found = await checkWordPressUpdates(site.account_id, { signal: controller.signal });
      setAnswer(found);
      setSaid(`${updatesSummary(found)}.`);
    } catch (error) {
      if (controller.signal.aborted) return;
      setProblem(problemFrom(error, whatFailed, restricted, hostName));
      setSaid("");
    } finally {
      if (running.current === controller) { running.current = null; setBusy(false); }
    }
  };

  const core = answer ? newestCore(answer) : undefined;
  const due = answer !== undefined && updatesSummary(answer) !== "Up to date";
  const updating = update.phase !== "idle";
  // Without a backup the backup itself failed, and nothing was updated.
  const stopped = update.result?.status === "failed" && !update.result.snapshot ? jobFailure(update.result, hostLabel(hostName)) : undefined;
  return <section className={sectionClass} aria-labelledby={`${ids}-heading`} aria-busy={busy} data-testid="wordpress-updates">
    <SectionHeader id={`${ids}-heading`} title="WordPress updates" level={3} actions={<Button variant="outline" size="sm" onClick={run} disabled={busy || updating} data-testid="wordpress-updates-check">
      {busy && <LoaderCircle className="animate-spin motion-reduce:animate-none" aria-hidden="true" />}
      {busy ? "Checking…" : answer ? "Check again" : "Check for updates"}
    </Button>}>
      {!answer && "See which newer versions of WordPress, its plugins and its themes are out. Checking changes nothing."}
    </SectionHeader>
    <p role="status" className={busy ? "text-sm text-foreground" : "sr-only"} data-testid="wordpress-updates-status">{said}</p>
    {/* The header's button checks again; the alert needs no second one. */}
    {problem && <ProblemAlert problem={problem} testId="wordpress-updates-problem" />}
    <p role="status" className={updating ? "flex items-center gap-2 text-sm text-foreground" : "sr-only"} data-testid="wordpress-updates-progress">
      {updating && <LoaderCircle className="size-4 animate-spin motion-reduce:animate-none" aria-hidden="true" />}{updating ? updatingLabel : update.result ? `${update.result.status === "failed" ? "The WordPress update failed" : "The WordPress update finished"}.` : ""}
    </p>
    {update.problem && <ProblemAlert problem={update.problem} testId="wordpress-update-problem" />}
    {update.result && <div className="flex flex-col gap-2">
      <ResultAlert result={restricted ? { ...update.result, message: serverWordsForCustomer(update.result.message, hostName) } : update.result} timezone={update.timezone} testId="wordpress-update-result" />
      {update.result.status === "failed" && update.result.snapshot && <p className="text-sm text-foreground" data-testid="wordpress-update-restore">
        {words.failed}
      </p>}
      {stopped && <p className="text-sm text-foreground" data-testid="wordpress-update-next">
        <span className="font-medium">Next step:</span> {nextStepFor(restricted, stopped.adminNext, stopped.customerNext)}
      </p>}
    </div>}
    {answer && !problem && <div className="flex flex-col gap-3" data-testid="wordpress-updates-result" data-due={String(due)}>
      <StatusLight tone={due ? "warning" : "success"} label={`${updatesSummary(answer)} · WordPress ${answer.version}`} at={answer.checked_at} />
      {core && <UpdateList title="WordPress" items={[{ ...core, name: "WordPress" }]} testId="wordpress-updates-core" />}
      {answer.plugins.length > 0 && <UpdateList title="Plugins" items={answer.plugins} testId="wordpress-updates-plugins" />}
      {answer.themes.length > 0 && <UpdateList title="Themes" items={answer.themes} testId="wordpress-updates-themes" />}
      {due && !canUpdate && <p className="text-sm text-foreground" data-testid="wordpress-updates-next">
        To update, open WordPress admin and go to Dashboard, then Updates. Take a backup first under Backups, so the website can go back if an update breaks it.
      </p>}
      {due && canUpdate && <div>
        <Button size="sm" onClick={() => update.setConfirm(true)} disabled={updating} data-testid="wordpress-update-open">Update all</Button>
      </div>}
    </div>}
    {answer && <Dialog open={update.confirm} onOpenChange={update.setConfirm}>
      <DialogContent className="sm:max-w-lg" data-testid="wordpress-update-dialog">
        <DialogHeader>
          <DialogTitle className="wrap-anywhere leading-snug">Update WordPress on <bdi translate="no">{site.domain}</bdi>?</DialogTitle>
          <DialogDescription className="text-start">This updates {updateList(answer)}.</DialogDescription>
        </DialogHeader>
        <ul className="m-0 flex list-disc flex-col gap-1 ps-5 text-sm text-foreground">
          <li>The panel backs the website up first. If the backup fails, nothing is updated.</li>
          <li>Visitors may see a short maintenance message while WordPress updates.</li>
          <li>{words.dialog}</li>
        </ul>
        <DialogFooter>
          <DialogClose render={<Button type="button" variant="outline" />} data-testid="wordpress-update-cancel">Cancel</DialogClose>
          <Button type="button" onClick={() => update.start(updateParts(answer))} data-testid="wordpress-update-confirm">Back up and update</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>}
  </section>;
}

const lostResult: Omit<Problem, "next"> = {
  what: "The update's result was not recorded.",
  why: "The update stopped without a result, usually because the panel restarted while it ran. Some parts may have been updated.",
  technical: "GET backups: running is empty and last_update is older than the job this page started",
  status: 0,
};

// The update job: start it, then read the website's backups until the job
// is done and its result is there.
function useUpdate(site: WebsiteDetail, reader: { restricted: boolean; hostName: string | undefined; words: ReturnType<typeof afterUpdateWords> }, onEnded: () => void) {
  const [confirm, setConfirm] = useState(false);
  const [phase, setPhase] = useState<"idle" | "starting" | "running">("idle");
  const [result, setResult] = useState<JobResult>();
  const [timezone, setTimezone] = useState("UTC");
  const [problem, setProblem] = useState<Problem>();
  const job = useRef<AbortController | null>(null);
  useEffect(() => () => job.current?.abort(), []);
  useEffect(() => { job.current?.abort(); job.current = null; setPhase("idle"); setResult(undefined); setProblem(undefined); }, [site.account_id]);

  const follow = async (job: RunningJob, signal: AbortSignal) => {
    for (;;) {
      await new Promise((done) => setTimeout(done, pollIntervalMs));
      if (signal.aborted) return;
      const backups = await getSiteBackups(site.account_id, { signal });
      if (backups.running?.kind === "update") continue;
      setTimezone(backups.timezone);
      // A result older than this job is the last one's: the job ended
      // without one (the panel restarted while it ran).
      const last = backups.last_update;
      if (last && Date.parse(last.started_at) >= Date.parse(job.started_at)) setResult(last);
      else setProblem({ ...lostResult, next: reader.words.lost });
      onEnded();
      return;
    }
  };

  const start = async (parts: Parameters<typeof startWordPressUpdate>[2]) => {
    if (job.current) return;
    const controller = new AbortController();
    job.current = controller;
    setConfirm(false); setPhase("starting"); setResult(undefined); setProblem(undefined);
    let started = false;
    try {
      const running = await startWordPressUpdate(site.account_id, site.revision, parts, { signal: controller.signal });
      started = true;
      setPhase("running");
      await follow(running, controller.signal);
    } catch (error) {
      if (controller.signal.aborted) return;
      // Once started, the job runs on whatever this page could read.
      setProblem(started
        ? { ...problemFrom(error, "The update's progress could not be read.", reader.restricted, reader.hostName), what: "The update's progress could not be read.", next: reader.words.follow }
        : problemFrom(error, backupWhatFailed.update, reader.restricted, reader.hostName));
    } finally {
      if (job.current === controller) { job.current = null; setPhase("idle"); }
    }
  };
  return { confirm, setConfirm, phase, result, timezone, problem, start };
}

function UpdateList({ title, items, testId }: { title: string; items: WordPressUpdate[]; testId: string }) {
  const ids = useId();
  return <div className="flex flex-col gap-1">
    <h4 id={`${ids}-title`} className="text-sm font-medium text-muted-foreground">{title}</h4>
    <ul aria-labelledby={`${ids}-title`} className="m-0 flex list-none flex-col divide-y divide-border p-0 text-sm" data-testid={testId}>
      {items.map((item) => <li key={item.name} className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1 py-2" data-name={item.name}>
        <span className="min-w-0 wrap-anywhere text-foreground" translate="no">{item.name}</span>
        <span className="text-muted-foreground tabular-nums" dir="ltr">
          <bdi>{item.version}</bdi> <span aria-hidden="true">→</span><span className="sr-only"> to </span> <bdi className="font-medium text-foreground">{item.update_version}</bdi>
        </span>
      </li>)}
    </ul>
  </div>;
}
