import { useEffect, useId, useMemo, useRef, useState } from "react";
import type { FormEvent } from "react";
import { CircleAlert, CircleCheck, Pause, Play, TriangleAlert } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Disclosure } from "@/components/disclosure";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Progress } from "@/components/ui/progress";
import type { CustomerLogin } from "@/lib/customers-api";
import {
  againHint, againLabel, againTicks, alreadyHeading, changedNext, changedNow, confirmLabel, dialogDescription, dialogTitle, defaultTicks, offersFor, offersOf, otherNote,
  outcomeOf, planFor, planProblem, progressLine, reasonsDiffer, reasonsDifferWords, reportTitle, runSteps, runSummary, runTone, settleEnd, sharedNote, signInLine, suspendedSince, tallyOf, tickable, tickedLine,
  unknownNext, unknownNow,
} from "@/lib/customer-websites";
import type { Job, Offer, Result, RunEnd, Step, Whose } from "@/lib/customer-websites";
import { formatDateTime } from "@/lib/format";
import { useLeaveGuard } from "@/lib/leave-guard";
import { noReasonGiven, reasonCount, reasonHint, reasonLabel, reasonProblem } from "@/lib/suspend-reason";
import { stateFact } from "@/lib/website-view";
import { getWebsite, setWebsiteState } from "@/lib/websites-api";
import type { Website } from "@/lib/websites-api";
import { SuspensionReason } from "@/websites/SuspensionReason";
import { problemFrom } from "@/websites/state";

// Suspend or resume several websites: all of one customer's, from the
// Customers page, or the ones ticked in the Websites list. The question
// (which websites, one reason), then the run (one request per website, with
// Stop), then the report. The logic and every
// sentence are in lib/customer-websites.ts; this file lays them out.

// login: whose websites; ids: the ticked ones, which may be anyone's.
export type CustomerWebsitesJob = { job: Job; login: CustomerLogin; ids?: undefined } | { job: Job; ids: readonly string[]; login?: undefined };
// keep: the ticked websites a finished run left out, which stay ticked.
export interface JobOutcome { summary: string; tone: "done" | "partial" | "none"; keep?: readonly string[] }

interface RunState { steps: Step[]; index: number; results: Result[]; stopping: boolean; end?: RunEnd }

export function CustomerWebsitesDialog({ asked, open, logins, siteOf, onOpenChange, onChanged, onFinished, returnFocus }: {
  asked: CustomerWebsitesJob | undefined; open: boolean; logins: readonly CustomerLogin[]; siteOf: (id: string) => Website | undefined;
  onOpenChange: (open: boolean) => void;
  // Each website the server changed, as it answered, so the row shows it at once.
  onChanged: (site: Website) => void;
  onFinished: (outcome: JobOutcome) => void;
  returnFocus: () => HTMLElement | null;
}) {
  const [run, setRun] = useState<RunState>();
  const [round, setRound] = useState(0);
  // Each opening starts a new question.
  useEffect(() => { if (open) { setRun(undefined); setRound((n) => n + 1); } }, [open]);
  const running = Boolean(run && !run.end);
  const stop = useRef(false);
  // Leaving the page stops a run after the website being sent.
  useEffect(() => () => { stop.current = true; }, []);
  useLeaveGuard(running, `Leave this page? The website being ${asked?.job === "resume" ? "resumed" : "suspended"} now still changes. The ones after it do not.`);
  // The last finished run, and the page's copy of each website when it
  // ended. When the list is read again (the page does on close), a website
  // whose outcome was unknown is settled by that read, and the report and
  // the page's notice say what it found. A copy that is still the one from
  // before is not a read, so it settles nothing.
  const siteOfNow = useRef(siteOf);
  siteOfNow.current = siteOf;
  const finished = useRef<{ job: Job; username: Whose; total: number; end: RunEnd; seen: Map<string, Website | undefined> }>(undefined);
  useEffect(() => {
    const last = finished.current;
    if (!last) return;
    const next = settleEnd(last.end, (id) => { const site = siteOf(id); return site && site !== last.seen.get(id) ? site : undefined; });
    if (next === last.end) return;
    const before = last.end;
    finished.current = { ...last, end: next };
    setRun((now) => now?.end === before ? { ...now, end: next, results: next.results } : now);
    onFinished(outcomeOf(last.job, last.username, next, last.total));
  }, [siteOf, onFinished]);

  const start = async (job: Job, username: Whose, steps: Step[]) => {
    stop.current = false;
    finished.current = undefined;
    setRun({ steps, index: 0, results: [], stopping: false });
    const end = await runSteps<Website>(job, steps, {
      send: async (step) => {
        const site = siteOf(step.id);
        // Only a website the list had is offered, so this is the page's own copy.
        if (!site) throw new Error("not in the websites list");
        const next = await setWebsiteState(site, step.state, step.reason !== undefined ? { reason: step.reason } : {});
        return { state: next.state, suspension_warning: next.suspension_warning, site: next };
      },
      reread: async (id) => { const now = await getWebsite(id); onChanged(now); return now; },
      problemOf: (error) => problemFrom(error, job === "suspend" ? "The website was not suspended." : "The website was not resumed."),
      stopped: () => stop.current,
      onStep: (index) => setRun((now) => now && { ...now, index }),
      onResult: (results, site) => { if (site) onChanged(site); setRun((now) => now && { ...now, results: [...results] }); },
    });
    setRun((now) => now && { ...now, results: end.results, end, stopping: false });
    finished.current = { job, username, total: steps.length, end, seen: new Map(end.results.map((r) => [r.id, siteOfNow.current(r.id)])) };
    onFinished(outcomeOf(job, username, end, steps.length));
  };

  return <Dialog open={open} disablePointerDismissal={Boolean(run)} onOpenChange={(next) => { if (!next && running) return; onOpenChange(next); }}>
    <DialogContent showCloseButton={false} className="sm:max-w-lg" data-testid="customer-websites-dialog" data-job={asked?.job} finalFocus={() => returnFocus() ?? true}>
      {asked && (run
        ? <RunView job={asked.job} username={asked.login?.username} run={run} onStop={() => { stop.current = true; setRun((now) => now && { ...now, stopping: true }); }} onClose={() => onOpenChange(false)} />
        : <Question key={round} asked={asked} logins={logins} siteOf={siteOf} onCancel={() => onOpenChange(false)} onStart={(steps) => void start(asked.job, asked.login?.username, steps)} />)}
    </DialogContent>
  </Dialog>;
}

// ---- The question ----------------------------------------------------------------

function Question({ asked, logins, siteOf, onCancel, onStart }: {
  asked: CustomerWebsitesJob; logins: readonly CustomerLogin[]; siteOf: (id: string) => Website | undefined;
  onCancel: () => void; onStart: (steps: Step[]) => void;
}) {
  const ids = useId();
  const { job, login } = asked;
  // The websites as they were when the dialog opened; a list read again
  // meanwhile does not move a box under the admin's pointer.
  const [{ offers, missing }] = useState(() => asked.login ? offersFor(job, asked.login.username, logins, siteOf) : offersOf(job, asked.ids, siteOf));
  const [ticked, setTicked] = useState<Set<string>>(() => defaultTicks(job, offers));
  const [reason, setReason] = useState("");
  const [again, setAgain] = useState(false);
  const reasonRef = useRef<HTMLInputElement>(null);
  const listRef = useRef<HTMLFieldSetElement>(null);
  const changing = offers.filter((offer) => offer.group === "change");
  const already = offers.filter((offer) => offer.group === "already");
  const other = offers.filter((offer) => offer.group === "other");
  const reasonWrong = job === "suspend" ? reasonProblem(reason) : "";
  // Turning "Also give this reason…" off, or emptying the reason, unticks
  // the already-suspended ones, so nothing is sent for them.
  const againOn = again && reason.trim() !== "" && !reasonWrong;
  const steps = useMemo(() => planFor(job, offers, ticked, reason, again), [job, offers, ticked, reason, again]);
  const problem = planProblem(job, steps, reason);
  // Nothing ticked is said at once: the button is not usable then, so a
  // click would not say it.
  const listProblem = !reasonWrong && problem ? problem : "";
  const shownTicked = offers.filter((offer) => ticked.has(offer.id) && tickable(job, offer, againOn)).length;
  const offered = offers.filter((offer) => tickable(job, offer, againOn)).length;
  const toggle = (id: string, on: boolean) => setTicked((now) => { const next = new Set(now); if (on) next.add(id); else next.delete(id); return next; });
  const setAgainTo = (on: boolean) => {
    setAgain(on);
    setTicked((now) => { const next = new Set(now); for (const id of againTicks(offers)) if (on) next.add(id); else next.delete(id); return next; });
  };
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (reasonWrong) { reasonRef.current?.focus(); return; }
    if (problem) { listRef.current?.querySelector<HTMLElement>("[role=checkbox]:not([data-disabled])")?.focus(); return; }
    onStart(steps);
  };
  const listed = offers.length + missing;
  const signIn = signInLine(job, login?.username, Boolean(login?.disabled));
  return <form className="grid min-w-0 gap-4" onSubmit={submit} noValidate data-testid="customer-websites-form">
    <DialogHeader>
      <DialogTitle className="leading-snug wrap-anywhere" data-testid="customer-websites-title">{dialogTitle(job, login?.username, listed)}</DialogTitle>
      <DialogDescription className="text-start">{dialogDescription(job)}</DialogDescription>
    </DialogHeader>
    {signIn && <div className="text-sm text-muted-foreground wrap-anywhere" data-testid="customer-websites-signin">{signIn}</div>}
    {job === "suspend" && <Field data-invalid={reasonWrong ? true : undefined} className="min-w-0">
      <FieldLabel htmlFor={`${ids}-reason`}>{reasonLabel}</FieldLabel>
      <Input id={`${ids}-reason`} ref={reasonRef} type="text" dir="auto" autoComplete="off" enterKeyHint="done" value={reason} onChange={(event) => setReason(event.target.value)} autoFocus
        aria-invalid={reasonWrong ? true : undefined} aria-describedby={`${ids}-hint ${ids}-count${reasonWrong ? ` ${ids}-error` : ""}`} data-testid="customer-websites-reason" />
      <FieldDescription id={`${ids}-hint`} className="wrap-anywhere">{reasonHint} The same reason goes to each website you tick.</FieldDescription>
      <div id={`${ids}-count`} className="text-xs text-muted-foreground tabular-nums" data-testid="customer-websites-reason-count">{reasonCount(reason)}</div>
      {reasonWrong && <FieldError id={`${ids}-error`} className="wrap-anywhere" data-testid="customer-websites-reason-error">{reasonWrong}</FieldError>}
    </Field>}
    {job === "resume" && reasonsDiffer(offers) && <Alert variant="warning" data-testid="customer-websites-reasons-differ"><TriangleAlert aria-hidden="true" /><AlertTitle className="wrap-anywhere">{reasonsDifferWords}</AlertTitle></Alert>}
    <fieldset ref={listRef} className="flex min-w-0 flex-col gap-2" aria-describedby={listProblem ? `${ids}-list-error` : undefined} data-testid="customer-websites-list">
      <legend className="flex w-full flex-wrap items-baseline justify-between gap-x-3 text-sm font-medium text-foreground">
        <span>{job === "suspend" ? "Websites to suspend" : "Websites to resume"}</span>
        <span className="text-xs font-normal text-muted-foreground tabular-nums" aria-live="polite" data-testid="customer-websites-ticked">{tickedLine(shownTicked, offered)}</span>
      </legend>
      <div className="flex max-h-[min(40dvh,22rem)] min-w-0 flex-col gap-1 overflow-y-auto overscroll-contain rounded-lg border border-border p-1" data-testid="customer-websites-scroll">
        {changing.map((offer) => <OfferRow key={offer.id} job={job} offer={offer} checked={ticked.has(offer.id)} enabled onChange={(on) => toggle(offer.id, on)} />)}
        {already.length > 0 && <>
          <div className="shrink-0 px-2 pt-2 text-xs font-medium text-muted-foreground" data-testid="customer-websites-already">{alreadyHeading(job, already.length)}</div>
          {already.map((offer) => <OfferRow key={offer.id} job={job} offer={offer} checked={againOn && ticked.has(offer.id)} enabled={tickable(job, offer, againOn)} onChange={(on) => toggle(offer.id, on)} />)}
        </>}
        {other.map((offer) => <OfferRow key={offer.id} job={job} offer={offer} checked={false} enabled={false} onChange={() => undefined} />)}
      </div>
      {missing > 0 && <div className="text-xs text-muted-foreground" data-testid="customer-websites-missing">{missing === 1 ? "1 website given to this login is" : `${missing} websites given to this login are`} no longer on the server.</div>}
      {listProblem && <FieldError id={`${ids}-list-error`} data-testid="customer-websites-list-error">{listProblem}</FieldError>}
    </fieldset>
    {job === "suspend" && already.length > 0 && <div className="flex min-w-0 flex-col gap-1">
      <label className="flex min-h-9 cursor-pointer items-start gap-2 text-sm text-foreground has-data-disabled:cursor-not-allowed">
        <Checkbox checked={againOn} disabled={!(reason.trim() !== "" && !reasonWrong)} onCheckedChange={(on) => setAgainTo(Boolean(on))} aria-describedby={`${ids}-again-hint`} data-testid="customer-websites-again" />
        <span className="min-w-0 wrap-anywhere">{againLabel(already.length)}</span>
      </label>
      <div id={`${ids}-again-hint`} className="ps-6 text-xs text-muted-foreground wrap-anywhere" data-testid="customer-websites-again-hint">{againHint(reason)}</div>
    </div>}
    <DialogFooter>
      <Button type="button" variant="outline" onClick={onCancel} autoFocus={job === "resume"} data-testid="customer-websites-cancel">{listed === 1 ? (job === "suspend" ? "Keep it live" : "Keep it suspended") : job === "suspend" ? "Keep them live" : "Keep them suspended"}</Button>
      <Button type="submit" variant={job === "suspend" ? "destructive" : "default"} aria-disabled={problem ? true : undefined} data-testid="customer-websites-confirm">
        {job === "suspend" ? <Pause aria-hidden="true" data-icon="inline-start" /> : <Play aria-hidden="true" data-icon="inline-start" />}{confirmLabel(job, steps.length)}
      </Button>
    </DialogFooter>
  </form>;
}

// One website in the list: its box, domain and state; a note when another
// login opens it or it is left out; for a suspended one, since when and why.
// shrink-0: in the scrolling list a row keeps its height instead of being
// squeezed over the next one.
function OfferRow({ job, offer, checked, enabled, onChange }: { job: Job; offer: Offer; checked: boolean; enabled: boolean; onChange: (on: boolean) => void }) {
  // Only where the job changes it: a live website on Resume is not touched.
  const shared = offer.group === "change" ? sharedNote(job, offer.others) : "";
  const state = stateFact(offer.state).text;
  return <label className={`flex min-h-9 min-w-0 shrink-0 items-start gap-2 rounded-lg px-2 py-2 text-sm text-foreground pointer-coarse:min-h-11 ${enabled ? "cursor-pointer hover:bg-muted" : "cursor-not-allowed"}`}
    data-testid="customer-websites-item" data-domain={offer.domain} data-group={offer.group} data-shared={offer.others.length > 0 ? "yes" : "no"}>
    <Checkbox checked={checked} disabled={!enabled} onCheckedChange={(on) => onChange(Boolean(on))} data-testid="customer-websites-tick" />
    <span className="flex min-w-0 flex-col gap-1">
      <span className="flex min-w-0 flex-wrap items-baseline gap-x-2">
        <bdi className="min-w-0 font-medium wrap-anywhere" translate="no">{offer.domain}</bdi>
        <span className="text-xs text-muted-foreground">{offer.state === "suspended" ? suspendedSince(offer, (iso) => formatDateTime(iso, "date")) : state}</span>
      </span>
      {offer.state === "suspended" && (offer.reason
        ? <SuspensionReason reason={offer.reason} className="text-xs text-muted-foreground" testId="customer-websites-item-reason" />
        : <span className="text-xs text-muted-foreground" data-testid="customer-websites-item-reason">{noReasonGiven}</span>)}
      {shared && <span className="flex min-w-0 items-start gap-1 text-xs text-warning" data-testid="customer-websites-shared"><TriangleAlert className="size-4 shrink-0" aria-hidden="true" /><span className="min-w-0 wrap-anywhere">{shared}</span></span>}
      {offer.group === "other" && <span className="text-xs text-muted-foreground wrap-anywhere">{otherNote(offer.state)}</span>}
    </span>
  </label>;
}

// ---- The run and its report -----------------------------------------------------------

function RunView({ job, username, run, onStop, onClose }: { job: Job; username: Whose; run: RunState; onStop: () => void; onClose: () => void }) {
  const total = run.steps.length;
  const actionRef = useRef<HTMLButtonElement>(null);
  const finished = Boolean(run.end);
  // Stop becomes Close in the same place, so focus stays on it when the run ends.
  useEffect(() => {
    if (!finished) return;
    const timer = window.setTimeout(() => { if (document.activeElement !== actionRef.current) actionRef.current?.focus(); }, 50);
    return () => window.clearTimeout(timer);
  }, [finished]);
  const line = progressLine(job, run.index, total);
  const past = job === "suspend" ? "suspended" : "resumed";
  if (!run.end) return <div className="flex min-w-0 flex-col gap-4" data-testid="customer-websites-run" data-state="running">
    <DialogHeader>
      <DialogTitle className="wrap-anywhere">{job === "suspend" ? "Suspending" : "Resuming"} {username === undefined ? "the websites" : <><bdi translate="no">{username}</bdi>'s websites</>}</DialogTitle>
      <DialogDescription>One at a time. Stop finishes the website being {past} and sends no more.</DialogDescription>
    </DialogHeader>
    <Progress value={run.results.length} max={total} aria-label={line} />
    <div role="status" className="flex min-w-0 flex-col gap-1 text-sm" data-testid="customer-websites-progress">
      <span className="font-medium tabular-nums text-foreground">{line}</span>
      <bdi className="min-w-0 wrap-anywhere text-muted-foreground" translate="no">{run.steps[run.index]?.domain}</bdi>
    </div>
    <DialogFooter>
      <Button ref={actionRef} type="button" variant="outline" autoFocus onClick={onStop} disabled={run.stopping} focusableWhenDisabled data-testid="customer-websites-stop">
        {run.stopping ? "Stopping after this one…" : "Stop"}
      </Button>
    </DialogFooter>
  </div>;
  const t = tallyOf(run.end, total);
  const tone = runTone(t);
  const notDone = run.end.results.filter((r) => r.result !== "done");
  const warned = run.end.results.filter((r): r is Extract<Result, { result: "done" }> => r.result === "done" && Boolean(r.warning));
  return <div className="flex min-w-0 flex-col gap-4" data-testid="customer-websites-run" data-state="finished" data-tone={tone}>
    <DialogHeader>
      <DialogTitle className="flex min-w-0 items-start gap-2 wrap-anywhere" data-testid="customer-websites-report-title">
        {tone === "done" ? <CircleCheck className="size-5 shrink-0 text-success" aria-hidden="true" data-testid="customer-websites-mark-done" /> : <TriangleAlert className="size-5 shrink-0 text-warning" aria-hidden="true" data-testid="customer-websites-mark-warning" />}
        <span className="min-w-0">{reportTitle(job, t)}</span>
      </DialogTitle>
      <DialogDescription className="text-start wrap-anywhere" data-testid="customer-websites-summary">{runSummary(job, username, t)}</DialogDescription>
    </DialogHeader>
    {(notDone.length > 0 || warned.length > 0) && <ul role="list" aria-label={`Not ${past} as asked, or not confirmed`} className="flex max-h-72 min-w-0 flex-col gap-2 overflow-y-auto" data-testid="customer-websites-failed">
      {notDone.map((result) => <li key={result.id} className={`flex min-w-0 flex-col gap-1 rounded-lg border p-3 text-sm ${result.result === "unknown" ? "border-warning/40" : "border-destructive/40"}`} data-testid="customer-websites-failure" data-domain={result.domain} data-result={result.result} data-now={result.result === "unknown" || result.result === "changed" ? result.now ?? "unread" : undefined}>
        <span className="flex min-w-0 items-start gap-2 font-medium text-foreground">
          {result.result === "unknown" ? <TriangleAlert className="size-4 shrink-0 translate-y-0.5 text-warning" aria-hidden="true" /> : <CircleAlert className="size-4 shrink-0 translate-y-0.5 text-destructive" aria-hidden="true" />}
          <span className="min-w-0 wrap-anywhere"><bdi translate="no">{result.domain}</bdi>: {result.problem.what}</span>
        </span>
        <span className="wrap-anywhere text-foreground" data-testid="customer-websites-failure-why">{result.problem.why}</span>
        {result.result === "changed" && <span className="wrap-anywhere text-foreground" data-testid="customer-websites-failure-now">{changedNow(job, result.now)}</span>}
        {result.result === "unknown" && <span className="wrap-anywhere text-foreground" data-testid="customer-websites-failure-now">{unknownNow(job, result.now)}</span>}
        <span className="wrap-anywhere"><span className="font-medium">Next step:</span> {result.result === "changed" ? changedNext(job) : result.result === "unknown" ? unknownNext(job, result.now) : result.problem.next}</span>
        {result.problem.technical && <Disclosure label="Technical details" technical>{result.problem.technical}</Disclosure>}
      </li>)}
      {warned.map((result) => <li key={result.id} className="flex min-w-0 flex-col gap-1 rounded-lg border border-warning/40 p-3 text-sm" data-testid="customer-websites-warning" data-domain={result.domain}>
        <span className="flex min-w-0 items-start gap-2 font-medium text-foreground">
          <TriangleAlert className="size-4 shrink-0 translate-y-0.5 text-warning" aria-hidden="true" />
          <bdi className="min-w-0 wrap-anywhere" translate="no">{result.domain}</bdi>
        </span>
        <span className="wrap-anywhere text-foreground">{result.warning}</span>
      </li>)}
    </ul>}
    {run.end.untried.length > 0 && <div className="flex min-w-0 flex-col gap-1 text-sm" data-testid="customer-websites-untried">
      <span className="font-medium text-foreground">Not tried, so not changed</span>
      <ul role="list" className="m-0 flex max-h-40 list-none flex-col gap-1 overflow-y-auto p-0 text-muted-foreground">
        {run.end.untried.map((step) => <li key={step.id} className="wrap-anywhere" data-testid="customer-websites-untried-item"><bdi translate="no">{step.domain}</bdi></li>)}
      </ul>
      <span className="text-muted-foreground">{username === undefined ? "They are still ticked in the list." : "To change them, open the same menu again: it lists the websites as they are now."}</span>
    </div>}
    <DialogFooter>
      <Button ref={actionRef} key="run-action" type="button" autoFocus onClick={onClose} data-testid="customer-websites-close">Close</Button>
    </DialogFooter>
  </div>;
}

// The page's line after the dialog closes: a done mark only when all was done.
export function JobNotice({ outcome, next = "Open the same menu again to see each website as it is now." }: { outcome: JobOutcome; next?: string }) {
  return <Alert variant={outcome.tone === "done" ? "success" : "warning"} role="status" data-testid="customer-websites-notice" data-tone={outcome.tone}>
    {outcome.tone === "done" ? <CircleCheck aria-hidden="true" /> : <TriangleAlert aria-hidden="true" />}
    <AlertTitle className="wrap-anywhere">{outcome.summary}</AlertTitle>
    {outcome.tone !== "done" && <AlertDescription>{next}</AlertDescription>}
  </Alert>;
}
