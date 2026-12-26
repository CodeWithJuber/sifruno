import { useEffect, useId, useRef, useState } from "react";
import type { FormEvent, RefObject } from "react";
import { Link } from "@tanstack/react-router";
import { CircleAlert, CircleCheck, CircleDashed, Info, LoaderCircle, Trash2, TriangleAlert } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Progress } from "@/components/ui/progress";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { ProblemAlert } from "@/components/problem-alert";
import type { Problem } from "@/components/problem-alert";
import {
  canCloseCustomer, changedNext, changedTitle, changesFor, checkLine, confirmFieldLabel, confirmHeading, confirmHint, confirmLabel, confirmProblem, defaultChoices, deleteRoute,
  dialogDescription, dialogTitle, domainsLine, firstOpen, isDone, keptState, keptWho, kindLine, leaveLine, loginGoesLine, loginsAfter, missingLine, noWebsites, noticeOf,
  orderLine, outcomeWord, partlyLine, planClose, problemOf, readBackupsRoute, reconcile, reportOf, rowsFor, runClose, sharedNote, startBackupRoute, staysFor, stepLabel, stopNext,
  stoppedNext, typedReset, websitesCount,
} from "@/lib/close-customer";
import type { Change, Choice, CloseEnd, Deleted, Outcome, Row, Step, Stop } from "@/lib/close-customer";
import type { CustomerLogin } from "@/lib/customers-api";
import { listCustomers, removeCustomer } from "@/lib/customers-api";
import { afterDeleteBackups, afterDeleteTechnical, backupOffer, backupProgress, deleteLists, offerNote, progressText, waitText } from "@/lib/delete-website";
import { useLeaveGuard } from "@/lib/leave-guard";
import { unownedWords } from "@/lib/people";
import { getSiteBackups, pollIntervalMs, startBackup } from "@/lib/site-backups-api";
import type { SiteBackups } from "@/lib/site-backups-api";
import { stateFact } from "@/lib/website-view";
import { deletedSummary, deleteWebsite, listWebsites } from "@/lib/websites-api";
import type { Website } from "@/lib/websites-api";
import { useShell } from "@/shell/context";

// Close customer, from the Customers page: one customer's websites, each
// kept or deleted (with a last backup first, offered as the Delete website
// dialog offers it), one typed confirmation, then the run (backups, each
// delete one at a time, the login last) and its report, with Try again
// from the first step not done. The plan, the stops, Try again and every
// new sentence are lib/close-customer.ts; what a delete takes and leaves is
// lib/delete-website.ts, word for word. This file lays them out.
//
// Focus: the dialog's title stays in place through the whole job. Before a
// view swaps out the control that has focus, focus goes to the title (the
// Base UI dialog would otherwise take focus for itself some milliseconds
// after the focused control is removed), and then to the new view's main
// control.

export { canCloseCustomer };
export interface CloseNotice { text: string; tone: "done" | "partial"; unowned: boolean }

type Read = { data?: SiteBackups; failed?: boolean };
interface Run { steps: Step[]; outcomes: (Outcome | undefined)[]; index: number; end?: CloseEnd; stopping: boolean; rereading: boolean; rereadProblem?: Problem }

export function CloseCustomerDialog({ login, open, logins, siteOf, onOpenChange, onFinished, returnFocus }: {
  login: CustomerLogin | undefined; open: boolean; logins: readonly CustomerLogin[]; siteOf: (id: string) => Website | undefined;
  onOpenChange: (open: boolean) => void; onFinished: (notice: CloseNotice) => void; returnFocus: () => HTMLElement | null;
}) {
  const [round, setRound] = useState(0);
  const [running, setRunning] = useState(false);
  const titleRef = useRef<HTMLHeadingElement>(null);
  useEffect(() => { if (open) { setRound((n) => n + 1); setRunning(false); } }, [open]);
  // A run in progress is ended by Stop, not by Escape or a click outside.
  return <Dialog open={open} disablePointerDismissal onOpenChange={(next) => { if (!next && running) return; onOpenChange(next); }}>
    <DialogContent showCloseButton={false} className="sm:max-w-2xl" initialFocus={titleRef} finalFocus={() => returnFocus() ?? true} data-testid="close-customer-dialog">
      {login && <Job key={round} login={login} logins={logins} siteOf={siteOf} titleRef={titleRef} onRunning={setRunning} onClose={() => onOpenChange(false)} onFinished={onFinished} />}
    </DialogContent>
  </Dialog>;
}

function Job({ login, logins, siteOf, titleRef, onRunning, onClose, onFinished }: {
  login: CustomerLogin; logins: readonly CustomerLogin[]; siteOf: (id: string) => Website | undefined; titleRef: RefObject<HTMLHeadingElement | null>;
  onRunning: (running: boolean) => void; onClose: () => void; onFinished: (notice: CloseNotice) => void;
}) {
  const { viewer } = useShell();
  const can = {
    delete: viewer.can(deleteRoute),
    backups: viewer.can(readBackupsRoute),
    backUp: viewer.can(startBackupRoute),
  };
  const username = login.username;
  // The websites as they were when the dialog opened; a list read again
  // meanwhile does not move a choice under the admin's pointer. They are
  // replaced only when a website chosen for deletion changed, and the admin
  // chooses again.
  const [{ rows, missing }, setListed] = useState(() => rowsFor(username, logins, siteOf));
  const rowsRef = useRef(rows);
  rowsRef.current = rows;
  const [choices, setChoices] = useState<Map<string, Choice>>(() => defaultChoices(rows));
  const [backUp, setBackUp] = useState<Map<string, boolean>>(new Map());
  const [reads, setReads] = useState<Map<string, Read>>(new Map());
  const [run, setRun] = useState<Run>();
  // Choose again: what changed, websites deleted by the earlier run, and a
  // new key so the typed name starts empty.
  const [changes, setChanges] = useState<Change[]>([]);
  const [earlier, setEarlier] = useState<Deleted[]>([]);
  const [asked, setAsked] = useState(0);
  // The page's copy of each website, replaced by the server's when it is
  // read again: a delete sends the revision it has.
  const fresh = useRef(new Map<string, Website | undefined>(rows.map((row) => [row.id, siteOf(row.id)])));
  const lastRead = useRef<{ sites: Website[]; logins: CustomerLogin[] } | undefined>(undefined);
  const stop = useRef(false);
  const live = run !== undefined && (!run.end || run.rereading);
  useEffect(() => { onRunning(live); }, [live, onRunning]);
  useEffect(() => () => { stop.current = true; }, []);
  useLeaveGuard(live, "Leave this page? The close stops after the step being sent. Steps already sent cannot be undone; the rest are not sent.");

  // Each website chosen for delete: its backups, read once, as the Delete
  // website dialog reads them.
  useEffect(() => {
    if (!can.backups) return;
    for (const row of rows) {
      if (choices.get(row.id) !== "delete" || row.state === "partly_deleted" || reads.has(row.id)) continue;
      setReads((now) => new Map(now).set(row.id, {}));
      getSiteBackups(row.id).then(
        (data) => setReads((now) => new Map(now).set(row.id, { data })),
        () => setReads((now) => new Map(now).set(row.id, { failed: true })),
      );
    }
  }, [choices, rows, reads, can.backups]);

  const offerOf = (id: string) => { const read = reads.get(id); return backupOffer(read?.data, Boolean(read?.failed), can.backups && can.backUp); };
  const backsUp = (id: string) => offerOf(id).kind === "offer" && (backUp.get(id) ?? true);
  const configured = [...reads.values()].find((read) => read.data)?.data?.configured;
  const keptCount = rows.filter((row) => choices.get(row.id) !== "delete").length;

  // Focus to the title, which stays, before a view swaps out the focused control.
  const park = () => titleRef.current?.focus({ preventScroll: true });

  const readBoth = () => Promise.all([listWebsites(), listCustomers()]).then(([sites, list]) => ({ sites, logins: list.items }));

  // A website chosen for deletion changed: back to the question, with the
  // websites as they are now. A website deleted by this run is not listed
  // again; the choices of the websites that did not change stay.
  const chooseAgain = (steps: Step[], end: CloseEnd) => {
    const now = lastRead.current;
    const report = reportOf(username, steps, end, keptCount, earlier);
    const deletedIds = new Set(report.deleted.map((item) => item.id));
    const changed = new Set((end.changes ?? []).map((change) => change.id));
    if (now) for (const site of now.sites) fresh.current.set(site.account_id, site);
    const listed = now ? rowsFor(username, now.logins, (key) => now.sites.find((site) => site.account_id === key), rows.map((row) => row.id)) : { rows, missing };
    const kept = listed.rows.filter((row) => !deletedIds.has(row.id));
    park();
    setListed({ rows: kept, missing: listed.missing });
    setChoices(new Map(kept.map((row) => [row.id, changed.has(row.id) ? "keep" : choices.get(row.id) ?? "keep"])));
    setReads((old) => new Map([...old].filter(([key]) => !changed.has(key))));
    setEarlier(report.deleted);
    setChanges(end.changes ?? []);
    setAsked((n) => n + 1);
    setRun(undefined);
    onFinished({ ...noticeOf(report), unowned: false });
  };

  const execute = async (steps: Step[], before: (Outcome | undefined)[]) => {
    stop.current = false;
    const end = await runClose(steps, before, {
      startBackup: (id) => startBackup(id),
      readBackups: can.backups ? (id) => getSiteBackups(id) : undefined,
      deleteSite: async (id) => {
        const site = fresh.current.get(id);
        if (!site) throw new Error("not in the websites list");
        // The delete route needs the domain typed; the one confirmation
        // above stands for it, so the panel sends it.
        const done = await deleteWebsite(site, site.domain);
        return { detail: deletedSummary(done) };
      },
      removeLogin: async () => { await removeCustomer(username); },
      check: async (outcomes) => {
        const now = await readBoth();
        lastRead.current = now;
        const stays = staysFor(username, now.logins);
        if (stays) return stays;
        const found = changesFor(username, rowsRef.current, steps, outcomes, now, (state) => stateFact(state).text);
        if (found.length === 0) for (const site of now.sites) if (fresh.current.has(site.account_id)) fresh.current.set(site.account_id, site);
        return found;
      },
      listed: async (step) => step.kind === "login"
        ? (await listCustomers()).items.some((item) => item.username === step.username)
        : (await listWebsites()).some((site) => site.account_id === step.id),
      sleep: (ms) => new Promise((resolve) => window.setTimeout(resolve, ms)),
      stopped: () => stop.current,
      now: () => new Date(),
      pollMs: pollIntervalMs,
      onStep: (index) => setRun((now) => now && { ...now, index }),
      onOutcome: (index, outcome) => setRun((now) => { if (!now) return now; const outcomes = [...now.outcomes]; outcomes[index] = outcome; return { ...now, outcomes }; }),
    });
    if (end.changes?.length) { chooseAgain(steps, end); return; }
    park();
    setRun((now) => now && { ...now, outcomes: end.outcomes, end, stopping: false, rereading: false });
    const kept = rowsRef.current.filter((row) => choices.get(row.id) !== "delete");
    const report = reportOf(username, steps, end, kept.length, earlier);
    onFinished({ ...noticeOf(report), unowned: report.loginRemoved && kept.some((row) => row.others.length === 0) });
  };

  const start = (steps: Step[]) => {
    park();
    setChanges([]);
    setRun({ steps, outcomes: steps.map(() => undefined), index: 0, stopping: false, rereading: false });
    void execute(steps, []);
  };

  // Try again: the websites and logins are read again first; nothing is
  // sent if that read fails.
  const tryAgain = async () => {
    if (!run?.end) return;
    const { steps, end } = run;
    park();
    setRun({ ...run, rereading: true, rereadProblem: undefined });
    let now: { sites: Website[]; logins: CustomerLogin[] };
    try { now = await readBoth(); }
    catch (error) {
      // The running view (and its focused Stop) goes: focus to the title first.
      park();
      setRun((old) => old && { ...old, rereading: false, rereadProblem: { ...problemOf(error, "The websites and logins could not be read again."), what: "Nothing was sent: the panel could not read the websites and logins again.", next: "Try again in a minute." } });
      return;
    }
    lastRead.current = now;
    const outcomes = reconcile(steps, end.outcomes, { siteIds: new Set(now.sites.map((site) => site.account_id)), usernames: new Set(now.logins.map((item) => item.username)) });
    setRun({ steps, outcomes, index: firstOpen(outcomes, steps.length), stopping: false, rereading: false });
    void execute(steps, outcomes);
  };

  const finished = Boolean(run?.end && !run.rereading);
  const title = !run ? dialogTitle(username) : !finished ? `Closing ${username}` : run.end && run.end.at === undefined ? `Closed ${username}` : `${username} is not closed yet`;
  return <div className="grid min-w-0 gap-4">
    <DialogHeader>
      <DialogTitle ref={titleRef} tabIndex={-1} className="wrap-anywhere leading-snug outline-none" data-testid="close-customer-title">{title}</DialogTitle>
      <DialogDescription className="text-start wrap-anywhere" data-testid="close-customer-description">
        {!run ? dialogDescription(rows.length) : !finished ? "One step at a time, in the order below." : reportOf(username, run.steps, run.end!, keptCount, earlier).summary}
      </DialogDescription>
    </DialogHeader>
    {!run
      ? <Question key={asked} username={username} people={login.people.length} rows={rows} missing={missing} changes={changes} earlier={earlier} choices={choices} setChoice={(id, choice) => setChoices((now) => new Map(now).set(id, choice))}
        canDelete={can.delete} reads={reads} offerOf={offerOf} backsUp={backsUp} setBackUp={(id, on) => setBackUp((now) => new Map(now).set(id, on))} siteOf={(id) => fresh.current.get(id) ?? siteOf(id)}
        onCancel={onClose} onStart={() => start(planClose(username, rows, choices, new Set(rows.filter((row) => choices.get(row.id) === "delete" && backsUp(row.id)).map((row) => row.id))))} />
      : <RunView username={username} run={run} rows={rows} choices={choices} configured={configured} earlier={earlier}
        onStop={() => { stop.current = true; setRun((now) => now && { ...now, stopping: true }); }} onTryAgain={() => void tryAgain()} onClose={onClose} />}
  </div>;
}

// ---- The question ------------------------------------------------------------------

function Question({ username, people, rows, missing, changes, earlier, choices, setChoice, canDelete, reads, offerOf, backsUp, setBackUp, siteOf, onCancel, onStart }: {
  username: string; people: number; rows: Row[]; missing: number; changes: Change[]; earlier: Deleted[]; choices: Map<string, Choice>; setChoice: (id: string, choice: Choice) => void; canDelete: boolean;
  reads: Map<string, Read>; offerOf: (id: string) => ReturnType<typeof backupOffer>; backsUp: (id: string) => boolean; setBackUp: (id: string, on: boolean) => void;
  siteOf: (id: string) => Website | undefined; onCancel: () => void; onStart: () => void;
}) {
  const ids = useId();
  const [typed, setTyped] = useState("");
  const [error, setError] = useState("");
  // A name typed for other choices does not confirm these.
  const [reset, setReset] = useState(false);
  const fieldRef = useRef<HTMLInputElement>(null);
  const changed = () => { if (typed !== "") { setTyped(""); setReset(true); setError(""); } };
  const choose = (id: string, choice: Choice) => { if (choice !== (choices.get(id) ?? "keep")) changed(); setChoice(id, choice); };
  const tick = (id: string, on: boolean) => { if (on !== backsUp(id)) changed(); setBackUp(id, on); };
  const deleting = rows.filter((row) => choices.get(row.id) === "delete");
  const backups = deleting.filter((row) => backsUp(row.id)).length;
  const reading = deleting.some((row) => row.state !== "partly_deleted" && offerOf(row.id).kind === "reading");
  const submit = (event: FormEvent) => {
    event.preventDefault();
    const wrong = confirmProblem(typed, username) || (reading ? "Wait until the backups of each website to delete are read: they decide whether a backup is made first." : "");
    setError(wrong);
    if (wrong) { fieldRef.current?.focus(); return; }
    onStart();
  };
  return <form className="grid min-w-0 gap-4" onSubmit={submit} noValidate data-testid="close-customer-form">
    {changes.length > 0 && <Alert variant="warning" role="alert" data-testid="close-changed">
      <TriangleAlert aria-hidden="true" />
      <AlertTitle className="wrap-anywhere">{changedTitle}</AlertTitle>
      <AlertDescription className="flex min-w-0 flex-col gap-2">
        <ul role="list" className="m-0 flex list-none flex-col gap-1.5 p-0">
          {changes.map((change) => <li key={change.id} className="flex min-w-0 flex-col" data-testid="close-change" data-domain={change.domain}>
            {/* The spaces keep the lines apart when read as one text. */}
            <bdi className="font-medium wrap-anywhere" translate="no">{change.domain}</bdi>{" "}
            {change.what.map((line) => <span key={line} className="wrap-anywhere">{line} </span>)}
            <span className="wrap-anywhere text-muted-foreground">{change.now}</span>
          </li>)}
        </ul>
        {earlier.length > 0 && <div className="wrap-anywhere" data-testid="close-earlier">Deleted before this: {earlier.map((item) => item.domain).join(", ")}.</div>}
        <div className="wrap-anywhere"><span className="font-medium">Next step:</span> {changedNext}</div>
      </AlertDescription>
    </Alert>}
    <section aria-labelledby={`${ids}-sites`} className="flex min-w-0 flex-col gap-2">
      <h3 id={`${ids}-sites`} className="text-sm font-medium text-foreground">{rows.length === 0 ? noWebsites : `${username}'s ${rows.length === 1 ? "website" : `${rows.length} websites`}`}</h3>
      {rows.length > 0 && <ul role="list" className="m-0 flex list-none flex-col gap-2 p-0" data-testid="close-websites">
        {rows.map((row) => <WebsiteChoice key={row.id} row={row} choice={choices.get(row.id) ?? "keep"} onChoice={(choice) => choose(row.id, choice)} canDelete={canDelete}
          site={siteOf(row.id)} read={reads.get(row.id)} offer={offerOf(row.id)} backsUp={backsUp(row.id)} onBackUp={(on) => tick(row.id, on)} />)}
      </ul>}
      {missing > 0 && <div className="text-xs text-muted-foreground" data-testid="close-missing">{missingLine(missing)}</div>}
    </section>

    <section aria-labelledby={`${ids}-confirm-heading`} className="flex min-w-0 flex-col gap-2 rounded-lg border border-destructive/40 p-3" data-testid="close-confirm">
      <h3 id={`${ids}-confirm-heading`} className="text-sm font-medium text-foreground" data-testid="close-confirm-heading">{confirmHeading(deleting.length)}</h3>
      {deleting.length > 0 && <ul role="list" className="m-0 flex list-disc flex-col gap-0.5 ps-5 marker:text-muted-foreground" data-testid="close-delete-list">
        {deleting.map((row) => <li key={row.id} className="wrap-anywhere"><bdi translate="no">{row.domain}</bdi></li>)}
      </ul>}
      {deleting.length > 0 && <div className="wrap-anywhere text-foreground" data-testid="close-domains-line">{domainsLine(deleting.length)}</div>}
      <div className="wrap-anywhere text-foreground" data-testid="close-login-line">{loginGoesLine(username, people)}</div>
      <div className="wrap-anywhere text-muted-foreground" data-testid="close-order-line">{orderLine(backups, deleting.length)}</div>
      {deleting.length > 0 && <div className="wrap-anywhere text-muted-foreground" data-testid="close-check-line">{checkLine}</div>}
      <Field data-invalid={error ? true : undefined} className="min-w-0">
        <FieldLabel htmlFor={`${ids}-typed`} className="flex-wrap gap-x-1">Type <span className="font-mono wrap-anywhere" translate="no">{username}</span> to confirm</FieldLabel>
        <Input id={`${ids}-typed`} ref={fieldRef} type="text" autoComplete="off" autoCapitalize="none" autoCorrect="off" spellCheck={false} maxLength={64} translate="no"
          aria-label={confirmFieldLabel(username)} aria-invalid={error ? true : undefined} aria-describedby={`${ids}-typed-hint${error ? ` ${ids}-typed-error` : ""}`}
          value={typed} onChange={(event) => { setTyped(event.target.value.trim()); setReset(false); if (error) setError(""); }} data-testid="close-typed" />
        <FieldDescription id={`${ids}-typed-hint`}>{confirmHint}</FieldDescription>
        {reset && <div role="status" className="text-sm text-warning wrap-anywhere" data-testid="close-typed-reset">{typedReset}</div>}
        {error && <FieldError id={`${ids}-typed-error`} className="wrap-anywhere" data-testid="close-typed-error">{error}</FieldError>}
      </Field>
      <div className="text-xs text-muted-foreground wrap-anywhere" data-testid="close-leave-line">{leaveLine}</div>
    </section>

    <DialogFooter>
      <Button type="button" variant="outline" onClick={onCancel} data-testid="close-cancel">Keep the customer</Button>
      <Button type="submit" variant="destructive" data-testid="close-confirm-button"><Trash2 aria-hidden="true" data-icon="inline-start" />{confirmLabel(deleting.length)}</Button>
    </DialogFooter>
  </form>;
}

// One website: keep or delete; when shared, why it starts as keep; when
// deleted, what goes and what stays (deleteLists) and a last backup.
function WebsiteChoice({ row, choice, onChoice, canDelete, site, read, offer, backsUp, onBackUp }: {
  row: Row; choice: Choice; onChoice: (choice: Choice) => void; canDelete: boolean; site: Website | undefined; read: Read | undefined;
  offer: ReturnType<typeof backupOffer>; backsUp: boolean; onBackUp: (on: boolean) => void;
}) {
  const ids = useId();
  const shared = sharedNote(row.others);
  const partly = row.state === "partly_deleted";
  const lists = site && !partly ? deleteLists(site, { logins: loginsAfter(row), backups: read?.data?.configured, snapshots: read?.data && !read.data.snapshots_error ? read.data.snapshots.length : undefined }) : undefined;
  const running = backupProgress(read?.data, undefined);
  const note = offerNote(offer);
  const list = "m-0 flex list-disc flex-col gap-1 ps-5 marker:text-muted-foreground wrap-anywhere";
  return <li className={`flex min-w-0 flex-col gap-2 rounded-lg border p-3 ${choice === "delete" ? "border-destructive/40" : "border-border"}`} data-testid="close-website" data-domain={row.domain} data-choice={choice} data-shared={row.others.length > 0 ? "yes" : "no"}>
    <div className="flex min-w-0 flex-wrap items-center justify-between gap-x-3 gap-y-2">
      <span className="flex min-w-0 flex-col">
        <bdi id={`${ids}-name`} className="min-w-0 font-medium wrap-anywhere text-foreground" translate="no">{row.domain}</bdi>
        <span className="text-xs text-muted-foreground">{stateFact(row.state).text}</span>
      </span>
      <RadioGroup variant="segmented" value={choice} onValueChange={(value) => onChoice(value as Choice)} aria-labelledby={`${ids}-name`} data-testid="close-choice">
        <RadioGroupItem value="keep" data-testid="close-keep">Keep</RadioGroupItem>
        <RadioGroupItem value="delete" disabled={!canDelete} data-testid="close-delete">Delete</RadioGroupItem>
      </RadioGroup>
    </div>
    {shared && <div className="flex min-w-0 items-start gap-1.5 text-xs text-warning" data-testid="close-shared"><TriangleAlert className="mt-px size-3.5 shrink-0" aria-hidden="true" /><span className="min-w-0 wrap-anywhere">{shared}</span></div>}
    {choice === "keep" && <div className="text-xs text-muted-foreground wrap-anywhere" data-testid="close-kept-line">{keptState(stateFact(row.state).text)} {unownedWords(row.others.length === 0 ? 1 : 0, 1)}</div>}
    {choice === "delete" && partly && <div className="wrap-anywhere text-foreground" data-testid="close-partly">{partlyLine}</div>}
    {choice === "delete" && lists && <>
      <div className="grid gap-3 sm:grid-cols-2">
        <section aria-labelledby={`${ids}-gone`} className="flex min-w-0 flex-col gap-1" data-testid="close-gone">
          <h4 id={`${ids}-gone`} className="text-sm font-medium">Deleted for good</h4>
          <ul className={list}>{lists.gone.map((line) => <li key={line}>{line}</li>)}</ul>
        </section>
        <section aria-labelledby={`${ids}-stays`} className="flex min-w-0 flex-col gap-1" data-testid="close-stays">
          <h4 id={`${ids}-stays`} className="text-sm font-medium">Stays</h4>
          <ul className={list}>{lists.stays.map((line) => <li key={line}>{line}</li>)}</ul>
        </section>
      </div>
      <section aria-labelledby={`${ids}-backup`} className="flex min-w-0 flex-col gap-1.5 rounded-lg border border-border p-2.5" data-testid="close-backup" data-offer={offer.kind}>
        <h4 id={`${ids}-backup`} className="text-sm font-medium">A last backup</h4>
        {offer.kind === "offer" && <label className="flex min-h-9 cursor-pointer items-start gap-2 text-foreground pointer-coarse:min-h-11">
          <Checkbox className="mt-0.5" checked={backsUp} onCheckedChange={(on) => onBackUp(Boolean(on))} aria-describedby={`${ids}-backup-hint`} data-testid="close-back-up" />
          <span className="flex min-w-0 flex-col gap-0.5"><span className="font-medium">Back up first</span>
            <span id={`${ids}-backup-hint`} className="text-muted-foreground wrap-anywhere">Makes a backup of the website now, on your backup storage. Optional: you can delete without it.</span></span>
        </label>}
        {offer.kind === "reading" && <div className="text-muted-foreground" data-testid="close-backup-reading">Reading this website's backups…</div>}
        {note && <div className="text-foreground wrap-anywhere" data-testid="close-backup-note">{note}</div>}
        {running.kind === "running" && <div className="flex flex-col gap-1 text-foreground wrap-anywhere" data-testid="close-backup-running"><span>{progressText(running)}</span><span className="text-muted-foreground">{waitText}</span></div>}
      </section>
    </>}
  </li>;
}

// ---- The run and its report -----------------------------------------------------------

const isStop = (outcome: Outcome | undefined): outcome is Stop => outcome !== undefined && !isDone(outcome);

function StepIcon({ outcome, now }: { outcome: Outcome | undefined; now: boolean }) {
  const icon = "size-4 shrink-0 translate-y-0.5";
  if (!outcome || now) return now ? <LoaderCircle className={`${icon} text-muted-foreground motion-safe:animate-spin`} aria-hidden="true" /> : <CircleDashed className={`${icon} text-muted-foreground`} aria-hidden="true" />;
  if (outcome.result === "done" || outcome.result === "gone") return <CircleCheck className={`${icon} text-success`} aria-hidden="true" />;
  if (outcome.result === "unknown" || outcome.result === "blocked" || outcome.result === "stays") return <TriangleAlert className={`${icon} text-warning`} aria-hidden="true" />;
  return <CircleAlert className={`${icon} text-destructive`} aria-hidden="true" />;
}

function RunView({ username, run, rows, choices, configured, earlier, onStop, onTryAgain, onClose }: {
  username: string; run: Run; rows: Row[]; choices: Map<string, Choice>; configured: boolean | undefined; earlier: Deleted[];
  onStop: () => void; onTryAgain: () => void; onClose: () => void;
}) {
  const ids = useId();
  const stopRef = useRef<HTMLButtonElement>(null);
  const actionRef = useRef<HTMLButtonElement>(null);
  const finished = Boolean(run.end && !run.rereading);
  const end = run.end;
  // Focus moves to the new view's main control once it is drawn; the
  // title held it meanwhile.
  useEffect(() => {
    const target = finished ? actionRef.current : stopRef.current;
    if (target && document.activeElement !== target) target.focus({ preventScroll: true });
  }, [finished, run.rereading]);
  const total = run.steps.length;
  const doneCount = run.outcomes.filter((o) => o?.result === "done" || o?.result === "gone").length;
  const current = run.steps[run.index];
  const steps = <ol role="list" aria-label="Steps" className="m-0 flex list-none flex-col gap-1 p-0" data-testid="close-steps">
    {run.steps.map((step, i) => {
      const outcome = run.outcomes[i];
      // A step sent again after a lost answer shows as running, not as its old outcome.
      const now = !finished && i === run.index && !isDone(outcome);
      return <li key={`${step.kind}-${i}`} className="flex min-w-0 items-start gap-2" data-testid="close-step" data-kind={step.kind} data-result={now ? "running" : outcome?.result ?? "not-sent"}>
        <StepIcon outcome={outcome} now={now} />
        <span className="min-w-0 wrap-anywhere"><span className="text-foreground">{stepLabel(step)}</span> <span className="text-muted-foreground">· {now ? outcomeWord(undefined, true) : outcomeWord(outcome, false)}</span></span>
      </li>;
    })}
  </ol>;

  if (!finished || !end) return <div className="flex min-w-0 flex-col gap-4" data-testid="close-run" data-state="running">
    <Progress value={doneCount} max={total} aria-label={`${doneCount} of ${total} steps done`} />
    <div role="status" className="flex min-w-0 flex-col gap-0.5" data-testid="close-progress">
      <span className="font-medium text-foreground wrap-anywhere">{run.rereading ? "Reading the websites and logins again…" : current ? stepLabel(current) : ""}</span>
      {!run.rereading && current?.kind === "backup" && <span className="text-muted-foreground">The panel checks every 5 seconds until the backup has ended.</span>}
    </div>
    {steps}
    <div className="text-xs text-muted-foreground wrap-anywhere">{leaveLine}</div>
    <DialogFooter>
      <Button ref={stopRef} type="button" variant="outline" onClick={onStop} disabled={run.stopping || run.rereading} focusableWhenDisabled data-testid="close-stop">
        {run.stopping ? "Stopping after this step…" : "Stop"}
      </Button>
    </DialogFooter>
  </div>;

  const report = reportOf(username, run.steps, end, rows.filter((row) => choices.get(row.id) !== "delete").length, earlier);
  const at = end.at;
  const stopped = at !== undefined ? run.outcomes[at] : undefined;
  const kept = rows.filter((row) => choices.get(row.id) !== "delete");
  const afterLine = afterDeleteBackups(configured);
  return <div className="flex min-w-0 flex-col gap-4" data-testid="close-run" data-state="finished" data-finished={report.finished ? "yes" : "no"}>
    {steps}
    {at !== undefined && isStop(stopped) && <Alert variant={stopped.result === "refused" || stopped.result === "partly" ? "destructive" : "warning"} role="alert" data-testid="close-stop-problem" data-kind={stopped.result === "refused" && stopped.ran ? "failed" : stopped.result}>
      {stopped.result === "refused" || stopped.result === "partly" ? <CircleAlert aria-hidden="true" /> : <TriangleAlert aria-hidden="true" />}
      <AlertTitle className="wrap-anywhere">{stopped.problem.what}</AlertTitle>
      <AlertDescription className="flex min-w-0 flex-col gap-2">
        <div className="font-medium" data-testid="close-stop-kind">{kindLine(stopped)}</div>
        <div className="wrap-anywhere" data-testid="close-stop-why">{stopped.problem.why}</div>
        <div className="wrap-anywhere" data-testid="close-stop-next"><span className="font-medium">Next step:</span> {stopNext(stopped, run.steps[at])}</div>
        {stopped.problem.technical && <details>
          <summary className="w-fit cursor-pointer text-muted-foreground underline-offset-4 hover:text-foreground hover:underline">Technical details</summary>
          <div translate="no" className="mt-2 rounded-lg border border-border bg-card p-2 font-mono text-xs wrap-anywhere whitespace-pre-wrap text-foreground">{stopped.problem.technical}</div>
        </details>}
      </AlertDescription>
    </Alert>}
    {at !== undefined && end.stopped && !isStop(stopped) && <Alert variant="info" data-testid="close-stopped">
      <Info aria-hidden="true" /><AlertTitle className="wrap-anywhere">{stoppedNext(run.steps[at])}</AlertTitle>
    </Alert>}
    {run.rereadProblem && <ProblemAlert problem={run.rereadProblem} testId="close-reread-problem" />}

    {report.deleted.length > 0 && <section aria-labelledby={`${ids}-deleted`} className="flex min-w-0 flex-col gap-2" data-testid="close-deleted">
      <h3 id={`${ids}-deleted`} className="text-sm font-medium text-foreground">Deleted ({report.deleted.length})</h3>
      <ul role="list" className="m-0 flex list-none flex-col gap-2 p-0">
        {report.deleted.map((item) => <li key={item.id} className="flex min-w-0 flex-col gap-1" data-testid="close-deleted-item" data-domain={item.domain}>
          <bdi className="font-medium wrap-anywhere text-foreground" translate="no">{item.domain}</bdi>
          {afterLine && <span className="wrap-anywhere text-foreground" data-testid="close-deleted-backups">{afterLine} <Link to="/server/backups" className="text-primary underline underline-offset-4 hover:decoration-2">Open Backups</Link></span>}
          <details>
            <summary className="w-fit cursor-pointer text-muted-foreground underline-offset-4 hover:text-foreground hover:underline">Technical details</summary>
            <div translate="no" className="mt-2 rounded-lg border border-border bg-card p-2 font-mono text-xs wrap-anywhere whitespace-pre-wrap text-foreground" data-testid="close-deleted-technical">{[item.detail, afterLine ? afterDeleteTechnical(item.id) : ""].filter(Boolean).join("\n")}</div>
          </details>
        </li>)}
      </ul>
    </section>}
    {report.partly.length > 0 && <section aria-labelledby={`${ids}-partly`} className="flex min-w-0 flex-col gap-1" data-testid="close-partly-deleted">
      <h3 id={`${ids}-partly`} className="text-sm font-medium text-foreground">{stateFact("partly_deleted").text} ({report.partly.length})</h3>
      <ul role="list" className="m-0 flex list-disc flex-col gap-0.5 ps-5 marker:text-muted-foreground">{report.partly.map((item) => <li key={item.id} className="wrap-anywhere"><bdi translate="no">{item.domain}</bdi></li>)}</ul>
    </section>}
    {report.notDeleted.length > 0 && <section aria-labelledby={`${ids}-not`} className="flex min-w-0 flex-col gap-1" data-testid="close-not-deleted">
      <h3 id={`${ids}-not`} className="text-sm font-medium text-foreground">Not deleted yet ({report.notDeleted.length})</h3>
      <ul role="list" className="m-0 flex list-disc flex-col gap-0.5 ps-5 marker:text-muted-foreground">{report.notDeleted.map((item) => <li key={item.id} className="wrap-anywhere"><bdi translate="no">{item.domain}</bdi></li>)}</ul>
    </section>}
    {kept.length > 0 && <section aria-labelledby={`${ids}-kept`} className="flex min-w-0 flex-col gap-2" data-testid="close-kept">
      <h3 id={`${ids}-kept`} className="text-sm font-medium text-foreground">Kept ({websitesCount(kept.length)})</h3>
      <ul role="list" className="m-0 flex list-none flex-col gap-1.5 p-0">
        {kept.map((row) => <li key={row.id} className="flex min-w-0 flex-col" data-testid="close-kept-item" data-domain={row.domain}>
          <bdi className="font-medium wrap-anywhere text-foreground" translate="no">{row.domain}</bdi>
          <span className="text-muted-foreground wrap-anywhere">{keptState(stateFact(row.state).text)} {keptWho(row, username, report.loginRemoved)}</span>
        </li>)}
      </ul>
      {report.loginRemoved && kept.some((row) => row.others.length === 0) && <Link to="/websites" search={{ customer: "none" }} className="w-fit text-primary underline underline-offset-4 hover:decoration-2" data-testid="close-no-customer-link">Show websites with no customer</Link>}
    </section>}
    <div className="flex min-w-0 items-start gap-2" data-testid="close-login-result" data-removed={report.loginGone ? "already" : report.loginRemoved ? "yes" : "no"}>
      {report.loginRemoved ? <CircleCheck className="size-4 shrink-0 translate-y-0.5 text-success" aria-hidden="true" /> : <CircleDashed className="size-4 shrink-0 translate-y-0.5 text-muted-foreground" aria-hidden="true" />}
      <span className="wrap-anywhere text-foreground">{report.loginGone ? `The login ${username} was already removed, not by this run. They cannot sign in.` : report.loginRemoved ? `Removed ${username}'s login. They are signed out and cannot sign in again.` : `The login ${username} was not removed: they can still sign in.`}</span>
    </div>
    <DialogFooter>
      {report.finished
        ? <Button ref={actionRef} key="close" type="button" onClick={onClose} data-testid="close-done">Close</Button>
        : <>
          <Button key="close" type="button" variant="outline" onClick={onClose} data-testid="close-done">Close</Button>
          <Button ref={actionRef} key="again" type="button" onClick={onTryAgain} data-testid="close-try-again">Try again</Button>
        </>}
    </DialogFooter>
  </div>;
}

// The page's line after the dialog closes.
export function CloseNoticeAlert({ notice }: { notice: CloseNotice }) {
  return <Alert variant={notice.tone === "done" ? "success" : "warning"} role="status" data-testid="close-customer-notice" data-tone={notice.tone}>
    {notice.tone === "done" ? <CircleCheck aria-hidden="true" /> : <TriangleAlert aria-hidden="true" />}
    <AlertTitle className="wrap-anywhere">{notice.text}</AlertTitle>
    {notice.tone !== "done" && <AlertDescription>Open Close customer again from the same row: it lists the websites as they are now.</AlertDescription>}
    {notice.tone === "done" && notice.unowned && <AlertDescription><Link to="/websites" search={{ customer: "none" }} className="text-primary underline underline-offset-4 hover:decoration-2">Show websites with no customer</Link></AlertDescription>}
  </Alert>;
}

export const closeMenuLabel = "Close customer…";
