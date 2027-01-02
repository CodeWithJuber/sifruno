import { useEffect, useId, useRef, useState } from "react";
import { LoaderCircle } from "lucide-react";
import { ResultAlert } from "@/BackupParts";
import { ProblemAlert } from "@/components/problem-alert";
import { SectionHeader } from "@/components/section-header";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { StatusLight } from "@/components/ui/status-light";
import { useLanguage } from "@/hooks/use-language";
import { formatWhen, getSiteBackups, jobFailure, pollIntervalMs, startWordPressUpdate, whatFailed as backupWhatFailed } from "@/lib/site-backups-api";
import type { JobResult, RunningJob, SiteBackups } from "@/lib/site-backups-api";
import { t, tx } from "@/lib/i18n";
import { afterUpdateWords, checkingLabel, checkWordPressUpdates, mayHaveChanged, newestCore, updateList, updateParts, updatesDue, updatesSummary, updateProgress, updateView, whatFailed } from "@/lib/wordpress-updates-api";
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
// backups, as the Overview read them, say what was under way or ended before
// this view of the page: a running update is followed, and a result is shown
// for an hour, then as one line (updateView).
// A customer, its people and its reseller have it too, where the website's
// plan has it (canCheckWordPress); what only an admin can do is then said of
// the host. onEnded: the job made a backup and changed the website's files,
// so the page reads what it shows of both again.

const sectionClass = "rounded-lg border border-border bg-card flex flex-col gap-3 p-4 md:p-5";

// A sentence kept as data; it is translated where it is drawn.
const msg = <Text extends string>(text: Text): Text => text;

export function WordPressUpdatesSection({ site, backups, canUpdate, onEnded }: { site: WebsiteDetail; backups?: SiteBackups; canUpdate: boolean; onEnded: () => void }) {
  useLanguage();
  const ids = useId();
  const hostName = useHostName();
  const { viewer } = useShell();
  const restricted = viewer.restricted;
  const canRestore = viewer.can("POST /api/v1/websites/sites/{account_id}/backups/restore") && !usePlanToolsOff().includes("backups");
  const words = afterUpdateWords(canRestore, hostName ? t("{name} (your host)", { name: hostName }) : t("your host"));
  // What the page read of another website is not this one's.
  const known = backups?.domain === site.domain ? backups : undefined;
  const [answer, setAnswer] = useState<WordPressUpdates>();
  const [problem, setProblem] = useState<Problem>();
  const [busy, setBusy] = useState(false);
  const [said, setSaid] = useState("");
  const running = useRef<AbortController | null>(null);
  const update = useUpdate(site, known, { restricted, hostName, words }, onEnded);
  useEffect(() => () => running.current?.abort(), []);
  // Another website on the same page: what was found was for the last one.
  useEffect(() => { running.current?.abort(); setAnswer(undefined); setProblem(undefined); setSaid(""); }, [site.account_id]);
  // A finished update makes the list out of date: check again to see what is left.
  useEffect(() => { if (update.result) setAnswer(undefined); }, [update.result]);

  const run = async () => {
    if (running.current) return;
    const controller = new AbortController();
    running.current = controller;
    setBusy(true); setProblem(undefined); setSaid(t(checkingLabel));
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
  const due = answer !== undefined && updatesDue(answer) > 0;
  const updating = update.phase !== "idle";
  // What this view followed to its end comes before what the page read.
  const before = updating || update.result || update.problem ? undefined : updateView(known);
  const quiet = before?.kind === "quiet" ? before.result : undefined;
  const result = update.result ?? (before?.kind === "result" ? before.result : undefined);
  const timezone = update.result ? update.timezone : known?.timezone ?? "UTC";
  const forReader = (text: string) => restricted ? serverWordsForCustomer(text, hostName) : text;
  // Without a backup the backup itself failed, and nothing was updated.
  const stopped = result?.status === "failed" && !result.snapshot ? jobFailure(result, hostLabel(hostName)) : undefined;
  return <section className={sectionClass} aria-labelledby={`${ids}-heading`} aria-busy={busy} data-testid="wordpress-updates">
    <SectionHeader id={`${ids}-heading`} title={t("WordPress updates")} level={3} actions={<Button variant="outline" size="sm" onClick={run} disabled={busy || updating} data-testid="wordpress-updates-check">
      {busy && <LoaderCircle className="animate-spin motion-reduce:animate-none" aria-hidden="true" />}
      {busy ? t("Checking…") : answer ? t("Check again") : t("Check for updates")}
    </Button>}>
      {!answer && t("See which newer versions of WordPress, its plugins and its themes are out. Checking changes nothing.")}
    </SectionHeader>
    <p role="status" className={busy ? "text-sm text-foreground" : "sr-only"} data-testid="wordpress-updates-status">{said}</p>
    {/* The header's button checks again; the alert needs no second one. */}
    {problem && <ProblemAlert problem={problem} testId="wordpress-updates-problem" />}
    <p role="status" className={updating ? "flex items-center gap-2 text-sm text-foreground" : "sr-only"} data-testid="wordpress-updates-progress">
      {updating && <LoaderCircle className="size-4 animate-spin motion-reduce:animate-none" aria-hidden="true" />}{update.phase !== "idle" ? t(updateProgress(update.phase)) : update.result ? update.result.status === "failed" ? t("The WordPress update failed.") : t("The WordPress update finished.") : ""}
    </p>
    {update.problem && <ProblemAlert problem={update.problem} testId="wordpress-update-problem" />}
    {result && <div className="flex flex-col gap-2">
      <ResultAlert result={{ ...result, message: forReader(result.message) }} timezone={timezone} testId="wordpress-update-result" />
      {mayHaveChanged(result) && <p className="text-sm text-foreground" data-testid="wordpress-update-restore">
        {words.failed}
      </p>}
      {stopped && <p className="text-sm text-foreground" data-testid="wordpress-update-next">
        <span className="font-medium">{t("Next step:")}</span> {nextStepFor(restricted, stopped.adminNext, stopped.customerNext)}
      </p>}
    </div>}
    {quiet && <p className="bidi-page text-sm text-muted-foreground" data-testid="wordpress-update-last" data-status={quiet.status}>
      {quiet.status === "failed"
        ? <>{t("The last update from here failed {when}.", { when: formatWhen(quiet.finished_at, timezone) })} <bdi>{forReader(quiet.message)}</bdi>{mayHaveChanged(quiet) && !canRestore && <> {words.failed}</>}</>
        : t("Last updated from here {when}.", { when: formatWhen(quiet.finished_at, timezone) })}
    </p>}
    {answer && !problem && <div className="flex flex-col gap-3" data-testid="wordpress-updates-result" data-due={String(due)}>
      <StatusLight tone={due ? "warning" : "success"} label={`${updatesSummary(answer)} · WordPress ${answer.version}`} at={answer.checked_at} />
      {core && <UpdateList title="WordPress" items={[{ ...core, name: "WordPress" }]} testId="wordpress-updates-core" />}
      {answer.plugins.length > 0 && <UpdateList title={t("Plugins")} items={answer.plugins} testId="wordpress-updates-plugins" />}
      {answer.themes.length > 0 && <UpdateList title={t("Themes")} items={answer.themes} testId="wordpress-updates-themes" />}
      {due && !canUpdate && <p className="text-sm text-foreground" data-testid="wordpress-updates-next">
        {t("To update, open WordPress admin and go to Dashboard, then Updates. Take a backup first under Backups, so the website can go back if an update breaks it.")}
      </p>}
      {due && canUpdate && <div>
        <Button size="sm" onClick={() => update.setConfirm(true)} disabled={updating || busy} data-testid="wordpress-update-open">{t("Update all")}</Button>
      </div>}
    </div>}
    {answer && <Dialog open={update.confirm} onOpenChange={update.setConfirm}>
      <DialogContent className="sm:max-w-lg" data-testid="wordpress-update-dialog">
        <DialogHeader>
          <DialogTitle className="wrap-anywhere leading-snug">{tx("Update WordPress on {domain}?", { domain: <bdi key="domain" translate="no">{site.domain}</bdi> })}</DialogTitle>
          <DialogDescription className="text-start">{t("This updates {list}.", { list: updateList(answer) })}</DialogDescription>
        </DialogHeader>
        <ul className="m-0 flex list-disc flex-col gap-1 ps-5 text-sm text-foreground">
          <li>{t("The panel backs the website up first. If the backup fails, nothing is updated.")}</li>
          <li>{t("Visitors may see a short maintenance message while WordPress updates.")}</li>
          <li>{words.dialog}</li>
        </ul>
        <DialogFooter>
          <DialogClose render={<Button type="button" variant="outline" />} data-testid="wordpress-update-cancel">{t("Cancel")}</DialogClose>
          <Button type="button" onClick={() => update.start(updateParts(answer))} data-testid="wordpress-update-confirm">{t("Back up and update")}</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>}
  </section>;
}

const lostWhat = msg("The update's result was not recorded.");
const lostWhy = msg("The update stopped without a result, usually because the panel restarted while it ran. Some parts may have been updated.");
const lostTechnical = "GET backups: running is empty and last_update is older than the job this page followed";
const followWhat = msg("The update's progress could not be read.");

// The update job: start it, or take up the one that runs (known, the
// website's backups as the page read them), then read the backups until the
// job is done and its result is there.
function useUpdate(site: WebsiteDetail, known: SiteBackups | undefined, reader: { restricted: boolean; hostName: string | undefined; words: ReturnType<typeof afterUpdateWords> }, onEnded: () => void) {
  const [confirm, setConfirm] = useState(false);
  const [phase, setPhase] = useState<"idle" | "starting" | "running">("idle");
  const [result, setResult] = useState<JobResult>();
  const [timezone, setTimezone] = useState("UTC");
  const [problem, setProblem] = useState<Problem>();
  const job = useRef<AbortController | null>(null);
  useEffect(() => () => { job.current?.abort(); job.current = null; }, []);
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
      else setProblem({ what: lostWhat, why: t(lostWhy), next: reader.words.lost, technical: lostTechnical, status: 0 });
      onEnded();
      return;
    }
  };

  const go = async (begin: (signal: AbortSignal) => Promise<RunningJob>) => {
    if (job.current) return;
    const controller = new AbortController();
    job.current = controller;
    setConfirm(false); setPhase("starting"); setResult(undefined); setProblem(undefined);
    let started = false;
    try {
      const running = await begin(controller.signal);
      started = true;
      setPhase("running");
      await follow(running, controller.signal);
    } catch (error) {
      if (controller.signal.aborted) return;
      // Once started, the job runs on whatever this page could read.
      setProblem(started
        ? { ...problemFrom(error, followWhat, reader.restricted, reader.hostName), what: followWhat, next: reader.words.follow }
        : problemFrom(error, backupWhatFailed.update, reader.restricted, reader.hostName));
    } finally {
      if (job.current === controller) { job.current = null; setPhase("idle"); }
    }
  };
  const start = (parts: Parameters<typeof startWordPressUpdate>[2]) => go((signal) => startWordPressUpdate(site.account_id, site.revision, parts, { signal }));
  // After a reload, or started elsewhere: each new read of the backups that
  // shows an update is followed, unless one is already.
  const latest = useRef(go);
  latest.current = go;
  useEffect(() => {
    const view = updateView(known);
    if (view.kind === "running") void latest.current(async () => view.job);
  }, [known]);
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
          <bdi>{item.version}</bdi> <span aria-hidden="true">→</span><span className="sr-only"> {t("to")} </span> <bdi className="font-medium text-foreground">{item.update_version}</bdi>
        </span>
      </li>)}
    </ul>
  </div>;
}
