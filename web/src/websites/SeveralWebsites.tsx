import { useCallback, useEffect, useId, useMemo, useRef, useState } from "react";
import { Link } from "@tanstack/react-router";
import { Download, LoaderCircle, TriangleAlert, CircleCheck } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
import { Alert, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { Skeleton } from "@/components/ui/skeleton";
import { CustomerWebsitesDialog, JobNotice } from "@/customers/CustomerWebsites";
import type { CustomerWebsitesJob, JobOutcome } from "@/customers/CustomerWebsites";
import { menuLabel, stateRoute, websitesCount } from "@/lib/customer-websites";
import { useLeaveGuard } from "@/lib/leave-guard";
import { applyPlan, getPlans, planFailed, planWords, readPlansRoute, setPlanRoute, setWebsitePlan } from "@/lib/plans-api";
import type { PlanList, PlanRun } from "@/lib/plans-api";
import { canTick, jobsOf, noPlan, phpFailure, phpLeftOut, phpNow, phpRoute, phpRunText, phpVersionsRoute, planLeftOut, planNow, planRunText, tickShown, tickedOf, tickedSites, tickedText, websitesFile, websitesFileName } from "@/lib/several-websites";
import { replaceRow } from "@/lib/website-rows";
import { changePhpVersion, phpLabel } from "@/lib/websites-api";
import type { Website } from "@/lib/websites-api";
import { getPhpStatus } from "@/lib/wordpress-api";
import { useShell } from "@/shell/context";
import { problemFrom, useRead } from "@/websites/state";
import type { Problem } from "@/websites/state";
import { useLanguage } from "@/hooks/use-language";
import { t } from "@/lib/i18n";

// Several websites at once, in the admin's Websites list: the ticked ones,
// the bar under the list that says what can be done with them, and the two
// dialogs it opens. There is no route that changes several: each website
// gets a request of its own, one after another, with its own revision and
// its own result. The rules and the words are in lib/several-websites.ts.

export interface Several {
  // Whether the viewer may do anything to several, so the list has boxes.
  offered: boolean;
  ticked: ReadonlySet<string>;
  setTicked: (next: Set<string>) => void;
  notice: React.ReactNode;
  bar: React.ReactNode;
}

export function useSeveral(sites: Website[] | undefined, shown: readonly Website[], replace: (sites: Website[]) => void, reread: () => void): Several {
  const { viewer } = useShell();
  const canState = !viewer.restricted && viewer.can(stateRoute);
  const canPlan = !viewer.restricted && viewer.can(setPlanRoute) && viewer.can(readPlansRoute);
  const canPhp = !viewer.restricted && viewer.can(phpRoute) && viewer.can(phpVersionsRoute);
  const [ticked, setTicked] = useState<ReadonlySet<string>>(() => new Set());
  const [asked, setAsked] = useState<CustomerWebsitesJob>();
  const [open, setOpen] = useState(false);
  // The plan's dialog or the PHP version's, and the websites it is for.
  const [form, setForm] = useState<{ kind: "plan" | "php"; of: Website[] }>();
  const [formOpen, setFormOpen] = useState(false);
  const [outcome, setOutcome] = useState<JobOutcome>();
  const latest = useRef(sites);
  latest.current = sites;

  const chosen = useMemo(() => tickedSites(sites ?? [], ticked), [sites, ticked]);
  const jobs = jobsOf(chosen);
  const byId = useMemo(() => new Map((sites ?? []).map((site) => [site.account_id, site])), [sites]);
  const siteOf = useCallback((id: string) => byId.get(id), [byId]);
  // The server's answer becomes the row at once; the list is read again
  // when the dialog closes, for what an answer does not carry (the use).
  const apply = useCallback((next: Website) => { replace(replaceRow(latest.current ?? [], next)); }, [replace]);
  const finish = useCallback((done: JobOutcome) => setOutcome(done), []);
  const clear = () => setTicked(new Set());
  const ask = (job: "suspend" | "resume") => { setOutcome(undefined); setAsked({ job, ids: chosen.map((site) => site.account_id) }); setOpen(true); };
  const askFor = (kind: "plan" | "php") => { setOutcome(undefined); setForm({ kind, of: chosen }); setFormOpen(true); };
  // Everything was done: the ticks have served, but for the websites that
  // were left out. Otherwise they stay, so the rest can be tried again. Any
  // run reads the list again, a failed one too: a refusal means that the
  // list is old, and a lost answer may hide a change.
  const closed = () => { if (!outcome) return; if (outcome.tone === "done") setTicked(new Set(outcome.keep)); reread(); };
  // Back to the bar, or, once it is gone, to the box over the list (on a
  // phone, where there is none, the first website's).
  const overList = () => [...document.querySelectorAll<HTMLElement>('[data-testid="tick-all"], [data-testid="tick-website"]')].find((box) => box.checkVisibility()) ?? null;
  const returnFocus = () => document.querySelector<HTMLElement>('[data-testid="several-bar"] button') ?? overList();
  const unticked = tickedOf(shown, ticked) === "all" ? 0 : shown.filter(canTick).length;

  const offered = canState || canPlan || canPhp;
  const text = offered && chosen.length > 0 ? tickedText(chosen, shown) : "";
  return {
    offered, ticked, setTicked,
    notice: outcome && !open && !formOpen ? <JobNotice outcome={outcome} next="The list shows each website as it is now." /> : null,
    bar: offered ? <>
      <div role="status" className="sr-only" data-testid="several-count">{text}</div>
      {chosen.length > 0 && <section aria-label="The ticked websites" data-testid="several-bar"
        className="sticky bottom-3 z-10 flex flex-wrap items-center gap-x-4 gap-y-2 rounded-lg border border-input bg-card px-4 py-3 shadow-md">
        <span className="text-sm font-medium tabular-nums" data-testid="several-text">{text}</span>
        <div className="flex items-center gap-1 max-sm:ms-auto">
          {/* On a phone there is no box over the list. */}
          {unticked > 0 && <Button variant="ghost" size="sm" className="lg:hidden" onClick={() => setTicked(tickShown(shown, ticked, true))} data-testid="several-all">Tick all {unticked}</Button>}
          <Button variant="ghost" size="sm" onClick={() => { clear(); overList()?.focus(); }} data-testid="several-clear">Clear</Button>
        </div>
        {/* Two beside each other on a phone, in fewer words, so the bar stays low. */}
        <div className="flex flex-wrap items-center gap-2 max-sm:grid max-sm:w-full max-sm:grid-cols-2 sm:ms-auto">
          {canState && jobs.suspend > 0 && <Button variant="outline" size="sm" onClick={() => ask("suspend")} data-testid="several-suspend"><PhoneShort text={menuLabel("suspend", chosen.length)} /></Button>}
          {canState && jobs.resume > 0 && <Button variant="outline" size="sm" onClick={() => ask("resume")} data-testid="several-resume"><PhoneShort text={menuLabel("resume", chosen.length)} /></Button>}
          {canPlan && <Button variant="outline" size="sm" onClick={() => askFor("plan")} data-testid="several-plan">Change plan…</Button>}
          {canPhp && <Button variant="outline" size="sm" onClick={() => askFor("php")} data-testid="several-php"><PhoneShort text="Change PHP version…" /></Button>}
        </div>
      </section>}
      {canState && <CustomerWebsitesDialog asked={asked} open={open} logins={[]} siteOf={siteOf} returnFocus={returnFocus}
        onOpenChange={(next) => { setOpen(next); if (!next) closed(); }} onChanged={apply} onFinished={finish} />}
      {(canPlan || canPhp) && <FormDialog kind={form?.kind} websites={form?.of ?? []} siteOf={siteOf} open={formOpen} returnFocus={returnFocus}
        onOpenChange={(next) => { setFormOpen(next); if (!next) closed(); }} onChanged={apply} onFinished={finish} />}
    </> : null,
  };
}

// A button's words; on a phone the last word is heard but not seen:
// "Suspend websites…" is "Suspend…".
function PhoneShort({ text }: { text: string }) {
  const [, start, last, end] = /^(.*)( \w+)(…)$/.exec(text) ?? ["", text, "", ""];
  return <span>{start}<span className="max-sm:sr-only">{last}</span>{end}</span>;
}

// The box of one website, or of every website shown.
export function TickBox({ label, checked, some = false, onChange, testId }: { label: string; checked: boolean; some?: boolean; onChange: (on: boolean) => void; testId: string }) {
  return <Checkbox aria-label={label} checked={checked} indeterminate={some} onCheckedChange={(on) => onChange(Boolean(on))} data-testid={testId} />;
}

// ---- Another plan or PHP version for the ticked websites ----------------------------

type Outcome = { state: "waiting" | "working" | "done" | "skipped" } | { state: "failed"; problem: Problem };

interface FormProps {
  websites: readonly Website[]; siteOf: (id: string) => Website | undefined; onRunning: (running: boolean) => void; onClose: () => void;
  onChanged: (site: Website) => void; onFinished: (outcome: JobOutcome) => void;
}

function FormDialog({ kind, open, onOpenChange, returnFocus, ...form }: Omit<FormProps, "onRunning" | "onClose"> & { kind?: "plan" | "php"; open: boolean; onOpenChange: (open: boolean) => void; returnFocus: () => HTMLElement | null }) {
  const [running, setRunning] = useState(false);
  const Form = kind === "php" ? PhpForm : PlanForm;
  return <Dialog open={open} disablePointerDismissal={running} onOpenChange={(next) => { if (!next && running) return; onOpenChange(next); }}>
    <DialogContent showCloseButton={false} className="sm:max-w-lg" data-testid={`several-${kind ?? "plan"}-dialog`} finalFocus={() => returnFocus() ?? true}>
      {open && <Form {...form} onRunning={setRunning} onClose={() => onOpenChange(false)} />}
    </DialogContent>
  </Dialog>;
}

// What a form does to each website, and its words.
interface Change {
  // Begins every test id of the form.
  id: string;
  title: string;
  about: string;
  // Asked when the page is left during the run.
  leaving: string;
  // The choice is made, so the button can send it.
  chosen: boolean;
  // Why a website is left out, or "" when it changes; what it has now.
  leftOut: (site: Website) => string;
  now: (site: Website) => string;
  // The button, without and with the number of websites.
  button: (many?: string) => string;
  send: (site: Website) => Promise<Website>;
  failed: string;
  failureOf?: (error: unknown) => { unsure: boolean; halt: string };
  report: (run: PlanRun, total: number, leftOut: number) => string;
}

function PlanForm(props: FormProps) {
  const ids = useId();
  const { viewer } = useShell();
  const plans = useRead<PlanList>(undefined, useCallback((signal: AbortSignal) => getPlans({ signal }), []), planFailed.read);
  const [plan, setPlan] = useState("");
  const picked = plans.data?.plans.find((p) => p.id === plan);
  const none = plans.data?.plans.length === 0;
  return <ChangeForm {...props} change={{
    id: "several-plan", title: `Change the plan of ${props.websites.length === 1 ? "this website" : "these websites"}`,
    about: "Each website gets the plan's limits, and its PHP restarts. A disk limit is never set below what a website uses.",
    leaving: "Leave this page? The website being changed now still gets the plan. The ones after it are not changed.",
    chosen: plan !== "", leftOut: (site) => planLeftOut(site, plan, picked?.limits.disk_mib), now: planNow,
    button: (many) => many ? `Change the plan of ${many}` : "Change plan",
    send: (site) => setWebsitePlan(site.account_id, plan === noPlan ? "" : plan, site.revision, viewer.session?.csrf_token ?? "", plans.data?.revision ?? 0),
    failed: planFailed.put, report: (run, total, leftOut) => planRunText(run, total, plan === noPlan ? undefined : picked?.name, leftOut),
  }}>{(started) => <>
    {plans.problem && <ProblemAlert problem={plans.problem} onRetry={plans.retry} retrying={plans.loading} testId="several-plan-problem" />}
    {!plans.data && !plans.problem && <div role="status" aria-label="Loading the plans…"><Skeleton className="h-10 w-full" /></div>}
    {plans.data && <Field className="min-w-0">
      <FieldLabel htmlFor={`${ids}-plan`}>New plan</FieldLabel>
      <NativeSelect id={`${ids}-plan`} className="w-full" value={plan} disabled={started} onChange={(event) => setPlan(event.target.value)} aria-describedby={`${ids}-effect`} data-testid="several-plan-select">
        <NativeSelectOption value="" disabled>Choose a plan…</NativeSelectOption>
        {plans.data.plans.map((p) => <NativeSelectOption key={p.id} value={p.id}>{p.name}</NativeSelectOption>)}
        <NativeSelectOption value={noPlan}>Custom (no plan)</NativeSelectOption>
      </NativeSelect>
      <FieldDescription id={`${ids}-effect`} data-testid="several-plan-effect">
        {picked ? planWords(picked) : plan === noPlan ? "Custom leaves the limits as they are." : none ? <>There are no plans yet. <Link to="/customers/plans" className="text-primary underline underline-offset-4">Make one</Link></> : "The limits it gives show here."}
      </FieldDescription>
    </Field>}
  </>}</ChangeForm>;
}

// Only the versions the server has: installing one changes the server, and
// is done from a website's Settings.
function PhpForm(props: FormProps) {
  const ids = useId();
  const php = useRead(undefined, useCallback((signal: AbortSignal) => getPhpStatus({ signal }), []), "The installed PHP versions could not be read.");
  const [version, setVersion] = useState("");
  return <ChangeForm {...props} change={{
    id: "several-php", title: `Change the PHP version of ${props.websites.length === 1 ? "this website" : "these websites"}`,
    about: "Each website's PHP restarts on the new version. Look at each website afterwards: an old theme or plugin may not run on it.",
    leaving: "Leave this page? The website being changed now still gets the new PHP version. The ones after it are not changed.",
    chosen: version !== "", leftOut: (site) => phpLeftOut(site, version), now: phpNow,
    button: (many) => many ? `Change PHP on ${many}` : "Change PHP version",
    send: (site) => changePhpVersion(site, version), failed: "The PHP version was not changed.", failureOf: phpFailure,
    report: (run, total, leftOut) => phpRunText(run, total, version, leftOut),
  }}>{(started) => <>
    {php.problem && <ProblemAlert problem={php.problem} onRetry={php.retry} retrying={php.loading} testId="several-php-problem" />}
    {!php.data && !php.problem && <div role="status" aria-label="Loading the PHP versions…"><Skeleton className="h-10 w-full" /></div>}
    {php.data && <Field className="min-w-0">
      <FieldLabel htmlFor={`${ids}-version`}>New version</FieldLabel>
      <NativeSelect id={`${ids}-version`} className="w-full" value={version} disabled={started} onChange={(event) => setVersion(event.target.value)} aria-describedby={`${ids}-versions`} data-testid="several-php-select">
        <NativeSelectOption value="" disabled>Choose a version…</NativeSelectOption>
        {php.data.installed.map((option) => <NativeSelectOption key={option} value={option}>{phpLabel(option)}</NativeSelectOption>)}
      </NativeSelect>
      <FieldDescription id={`${ids}-versions`}>
        {php.data.installed.length === 0 ? "This server has no PHP version for websites yet." : "These versions are installed on this server."}{php.data.installable.length > 0 && " To install another one, open a website's Settings."}
      </FieldDescription>
    </Field>}
  </>}</ChangeForm>;
}

// What to change to, for which of them; then, in the same list, how each one
// went. children draws the choice; started: it cannot be changed any more.
function ChangeForm({ websites, siteOf, onRunning, onClose, onChanged, onFinished, change, children }: FormProps & { change: Change; children: (started: boolean) => React.ReactNode }) {
  const { id, leftOut } = change;
  const [off, setOff] = useState<ReadonlySet<string>>(() => new Set());
  const [outcomes, setOutcomes] = useState<Record<string, Outcome>>({});
  const [running, setRunning] = useState(false);
  const [stopping, setStopping] = useState(false);
  const [finished, setFinished] = useState("");
  const stop = useRef(false);
  useEffect(() => { stop.current = false; return () => { stop.current = true; }; }, []);
  useLeaveGuard(running, change.leaving);
  const closeRef = useRef<HTMLButtonElement>(null);
  useEffect(() => { if (finished) closeRef.current?.focus(); }, [finished]);

  const chosen = change.chosen ? websites.filter((site) => !off.has(site.account_id) && !leftOut(site)) : [];
  const run = async () => {
    if (chosen.length === 0) return;
    stop.current = false;
    setRunning(true); onRunning(true); setStopping(false);
    setOutcomes(Object.fromEntries(chosen.map((site) => [site.account_id, { state: "waiting" }])));
    const ended = await applyPlan(chosen, async (site) => { onChanged(await change.send(siteOf(site.account_id) ?? site)); },
      () => stop.current, (site, outcome) => setOutcomes((all) => ({ ...all, [site]: outcome.state === "failed" ? { state: "failed", problem: problemFrom(outcome.error, change.failed) } : outcome })), change.failureOf);
    setRunning(false); onRunning(false);
    const sent = new Set(chosen.map((site) => site.account_id));
    const keep = websites.filter((site) => !sent.has(site.account_id)).map((site) => site.account_id);
    const text = change.report(ended, chosen.length, keep.length);
    setFinished(text);
    onFinished({ summary: text, tone: ended.done === chosen.length ? "done" : ended.done === 0 ? "none" : "partial", keep });
  };

  const started = running || Boolean(finished);
  const allDone = chosen.every((site) => outcomes[site.account_id]?.state === "done");
  return <form className="grid min-w-0 gap-4" noValidate data-testid={`${id}-form`} data-state={finished ? "finished" : running ? "running" : "asking"} onSubmit={(event) => { event.preventDefault(); if (!started) void run(); }}>
    <DialogHeader>
      <DialogTitle className="leading-snug">{change.title}</DialogTitle>
      <DialogDescription className="text-start">{change.about}</DialogDescription>
    </DialogHeader>
    {children(started)}
    <ul role="list" aria-label="Websites" className="flex max-h-[min(40dvh,22rem)] min-w-0 flex-col divide-y divide-border overflow-y-auto overscroll-contain rounded-lg border border-border px-3" data-testid={`${id}-list`}>
      {websites.map((site) => {
        const why = leftOut(site), outcome = outcomes[site.account_id];
        const now = outcome?.state === "done" ? siteOf(site.account_id) ?? site : site;
        return <li key={site.account_id} className="flex min-w-0 shrink-0 flex-col gap-2 py-2" data-testid={`${id}-row`} data-domain={site.domain} data-state={outcome?.state ?? "idle"}>
          <label className="flex min-h-9 min-w-0 cursor-pointer items-start gap-2 text-sm has-data-disabled:cursor-default">
            <Checkbox checked={!why && !off.has(site.account_id)} disabled={started || Boolean(why)} className="mt-0.5"
              onCheckedChange={(on) => setOff((now) => { const next = new Set(now); if (on) next.delete(site.account_id); else next.add(site.account_id); return next; })} />
            <span className="flex min-w-0 flex-col">
              <bdi className="font-medium wrap-anywhere" translate="no">{site.domain}</bdi>
              <span className="text-xs text-muted-foreground wrap-anywhere">{site.state === "suspended" ? "Suspended. " : ""}{why || `Now: ${change.now(now)}`}</span>
            </span>
            {outcome && outcome.state !== "failed" && <span className="ms-auto flex shrink-0 items-center gap-1 text-xs text-muted-foreground" data-testid={`${id}-outcome`}>
              {outcome.state === "working" && <LoaderCircle className="size-4 motion-safe:animate-spin" aria-hidden="true" />}
              {outcome.state === "done" && <CircleCheck className="size-4 text-success" aria-hidden="true" />}
              {outcome.state === "waiting" ? "Waiting" : outcome.state === "working" ? "Changing…" : outcome.state === "done" ? "Changed" : "Not tried"}
            </span>}
          </label>
          {outcome?.state === "failed" && <ProblemAlert problem={outcome.problem} testId={`${id}-failed`} />}
        </li>;
      })}
    </ul>
    <div role="status" className="empty:sr-only" data-testid={`${id}-finished`}>{finished && <Alert variant={allDone ? "success" : "warning"} role={undefined}>
      {allDone ? <CircleCheck aria-hidden="true" /> : <TriangleAlert aria-hidden="true" />}<AlertTitle>{finished}</AlertTitle>
    </Alert>}</div>
    <DialogFooter>
      {finished ? <Button ref={closeRef} type="button" onClick={onClose} data-testid={`${id}-close`}>Close</Button>
        : running ? <Button type="button" variant="outline" disabled={stopping} focusableWhenDisabled onClick={() => { stop.current = true; setStopping(true); }} data-testid={`${id}-stop`}>{stopping ? "Stopping after this one…" : "Stop"}</Button>
          : <>
            <Button type="button" variant="outline" onClick={onClose} data-testid={`${id}-cancel`}>Cancel</Button>
            <Button type="submit" disabled={chosen.length === 0} data-testid={`${id}-confirm`}>{change.button(chosen.length ? websitesCount(chosen.length) : undefined)}</Button>
          </>}
    </DialogFooter>
  </form>;
}

// ---- The list as a file ------------------------------------------------------------

// The websites the list shows, in its order, for a spreadsheet. Made in the
// browser from what the list has read; nothing is asked of the server.
export function DownloadList({ sites, customers }: { sites: readonly Website[]; customers: ReadonlyMap<string, readonly string[]> | "none" | "unknown" }) {
  useLanguage();
  const save = () => {
    const url = URL.createObjectURL(new Blob([websitesFile(sites, customers)], { type: "text/csv;charset=utf-8" }));
    const link = document.createElement("a");
    link.href = url; link.download = websitesFileName(new Date()); link.click();
    window.setTimeout(() => URL.revokeObjectURL(url), 1000);
  };
  return <Button type="button" variant="ghost" size="sm" className="w-fit text-muted-foreground" onClick={save} data-testid="websites-download"><Download aria-hidden="true" />{t("Download this list (CSV)")}</Button>;
}
