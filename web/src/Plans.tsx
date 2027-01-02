import { useCallback, useEffect, useId, useRef, useState } from "react";
import type { FormEvent } from "react";
import { Link } from "@tanstack/react-router";
import { CircleCheck, LoaderCircle, Plus } from "lucide-react";
import { Disclosure } from "@/components/disclosure";
import { PageActions } from "@/components/page-actions";
import { ProblemAlert } from "@/components/problem-alert";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { RowItem, RowMenu } from "@/components/row-menu";
import { useLeaveGuard } from "@/lib/leave-guard";
import { planCounts, planCountsSentence } from "@/lib/plan-counts";
import { applyPlan, deletePlan, differenceSentence, differing, getPlans, leftOutSentence, planDraft, planFailed, planFormStart, planRunRest, planSummary, planTools, readPlanDraft, savePlan, setWebsitePlan, standingWords, websitesCount, changePlansRoute } from "@/lib/plans-api";
import type { Plan, PlanDraft, PlanField, PlanList, PlanWebsite } from "@/lib/plans-api";
import { useShell } from "@/shell/context";
import { problemFrom, useChange, useRead } from "@/websites/state";
import type { Problem } from "@/websites/state";

// Customers, Plans: the limits the host sells under one name, one row each.
// Changing a
// plan changes no website; the page then says which websites differ and
// applies the plan to them one request each, so closing it in the middle
// leaves each website either changed or not, which the next read shows.

const panel = "rounded-lg border border-border bg-card p-4 md:px-6";
// The columns once the list has room for them; narrower, a row stacks and
// each limit is named beside its figure.
const columns = "@3xl:grid @3xl:grid-cols-[minmax(0,2fr)_repeat(4,minmax(0,1fr))_minmax(0,1.5fr)_minmax(0,1.5fr)_2rem] @3xl:items-start @3xl:gap-3";

// What was just done, and what it did not do.
type Said = { done: string; more?: string };

export function Plans() {
  const { viewer } = useShell();
  const load = useCallback((signal: AbortSignal) => getPlans({ signal }), []);
  const { data, problem, loading, retry, replace } = useRead<PlanList>("plans", load, planFailed.read);
  // The plan whose form is open: an id, "new", or none.
  const [editing, setEditing] = useState<string>();
  const [said, setSaid] = useState<Said>();
  const canChange = viewer.can(changePlansRoute);
  const saved = (next: PlanList, message: Said) => { replace(next); setEditing(undefined); setSaid(message); };

  const none = data?.plans.length === 0;
  const newButton = canChange && data && editing !== "new" && <Button onClick={() => { setEditing("new"); setSaid(undefined); }} data-testid="new-plan"><Plus aria-hidden="true" data-icon="inline-start" />New plan</Button>;
  const form = (plan?: Plan) => data && <PlanForm list={data} plan={plan} onSaved={saved} onCancel={() => setEditing(undefined)} onReload={() => { if (plan) setEditing(undefined); retry(); }} />;

  return <div className="flex w-full flex-col gap-4" data-testid="plans">
    {!none && <PageActions>{newButton}</PageActions>}
    {problem && <ProblemAlert problem={problem} onRetry={retry} retrying={loading} testId="plans-problem" />}
    {!data && !problem && <div className="flex flex-col gap-3" role="status" aria-label="Loading the plans…"><Skeleton className="h-12 w-full" /><Skeleton className="h-12 w-full" /></div>}
    <div role="status" className="empty:sr-only" data-testid="plans-status">{said && <Alert variant="success" role={undefined}>
      <CircleCheck aria-hidden="true" /><AlertTitle className="wrap-anywhere">{said.done}</AlertTitle>{said.more && <AlertDescription className="wrap-anywhere">{said.more}</AlertDescription>}
    </Alert>}</div>
    {data && <>
      {!data.websites_known && <Alert variant="warning" role="status" data-testid="plans-websites-unknown">
        <AlertTitle>Which websites are on each plan is not known</AlertTitle>
        <AlertDescription>The Panel helper did not answer. Reload in a minute; if it keeps happening, look at it on the Server health page.</AlertDescription>
      </Alert>}
      {canChange && editing === "new" && <div className={panel}>{form()}</div>}
      {none && editing !== "new" && <div className={panel}><Empty className="px-0 py-0 md:px-0" data-testid="plans-empty">
        <EmptyHeader>
          <EmptyTitle level={2}>No plans yet</EmptyTitle>
          <EmptyDescription>A plan is a set of limits under one name, such as Starter, that you put websites on.</EmptyDescription>
        </EmptyHeader>
        {newButton && <EmptyContent>{newButton}</EmptyContent>}
      </Empty></div>}
      {!none && <div className={`${panel} @container`}>
        <div className={`hidden border-b border-border pb-2 text-xs font-medium text-muted-foreground ${columns}`} aria-hidden="true">
          <span>Plan</span><span>Disk</span><span>Memory</span><span>CPU</span><span>Processes</span><span>Disk speed</span><span>Websites</span>
        </div>
        <ul role="list" aria-label="Plans" className="divide-y divide-border">
          {data.plans.map((plan) => <li key={plan.id} className="py-3 first:pt-0 last:pb-0 @3xl:first:pt-3">
            {editing === plan.id ? form(plan) : <PlanRow plan={plan} list={data} canChange={canChange} onEdit={() => { setEditing(plan.id); setSaid(undefined); }} onSaved={saved} onReload={retry} />}
          </li>)}
        </ul>
      </div>}
    </>}
  </div>;
}

function PlanRow({ plan, list, canChange, onEdit, onSaved, onReload }: { plan: Plan; list: PlanList; canChange: boolean; onEdit: () => void; onSaved: (next: PlanList, message: Said) => void; onReload: () => void }) {
  const ids = useId();
  const { viewer } = useShell();
  const [asking, setAsking] = useState(false);
  const [applying, setApplying] = useState<PlanWebsite[]>();
  // Change and Delete would take the running list and its Stop away.
  const [running, setRunning] = useState(false);
  const change = useChange<"delete">();
  const failure = change.failed("delete");
  const { earlier, own } = differing(plan);
  const different = [...earlier, ...own];
  const remove = () => void change.run("delete", planFailed.delete, () => deletePlan(plan.id, list.revision, viewer.session?.csrf_token ?? ""), (next) => {
    onSaved(next, { done: `The plan ${plan.name} was deleted.` });
    return "";
  });
  const counts = planCountsSentence(plan, plan.tools_off);
  // The same figures, in the same units, as the form takes them.
  const limits = planDraft(plan.name, plan.limits);
  const figures = [["Disk", `${limits.disk} GB`], ["Memory", `${limits.memory} GB`], ["CPU", limits.cpu], ["Processes", limits.processes], ["Disk speed", `${limits.speed} MB/s, ${Number(limits.operations).toLocaleString(globalThis.panelLocale)} operations/s`]];

  return <section className="flex flex-col gap-3 text-sm" aria-labelledby={`${ids}-name`} data-testid="plan" data-plan={plan.name}>
    <div className={`relative flex flex-col gap-1 ${columns}`}>
      <h2 id={`${ids}-name`} className="min-w-0 text-sm font-medium wrap-anywhere @max-3xl:pe-12"><bdi>{plan.name}</bdi></h2>
      <dl className="m-0 flex flex-wrap gap-x-4 gap-y-1 @3xl:contents" data-testid="plan-limits">
        {figures.map(([label, value]) => <div key={label} className="flex min-w-0 gap-1">
          <dt className="text-muted-foreground @3xl:sr-only">{label}</dt>
          <dd className="m-0 text-foreground tabular-nums">{value}</dd>
        </div>)}
      </dl>
      <div className="min-w-0">
        {!list.websites_known
          ? <span className="text-muted-foreground">Not known</span>
          : plan.websites.length === 0
            ? <span className="text-muted-foreground" data-testid="plan-websites">No websites</span>
            : <Disclosure label={websitesCount(plan.websites.length)} bodyClassName="ps-0" className="-mt-1" testId="plan-websites">
              <ul role="list" className="flex flex-col gap-1">
                {plan.websites.map((w) => <li key={w.account_id} className="flex min-w-0 flex-col">
                  <SiteLink website={w} />{w.standing !== "same" && <span className="text-muted-foreground">{standingWords[w.standing]}</span>}
                </li>)}
              </ul>
              <Link to="/websites" search={{ plan: plan.name }} className="mt-2 inline-block text-primary underline-offset-4 hover:underline" data-testid="plan-websites-list">Show {plan.websites.length === 1 ? "it" : "them"} in Websites</Link>
            </Disclosure>}
      </div>
      {canChange && <div className="@max-3xl:absolute @max-3xl:end-0 @max-3xl:top-0 @3xl:-mt-1">
        <RowMenu label={`More actions for ${plan.name}`} disabled={running} testId="plan-actions">
          <RowItem onClick={onEdit} testId="edit-plan">Change plan</RowItem>
          <RowItem danger onClick={() => { change.reset(); setAsking(true); }} testId="delete-plan">Delete plan</RowItem>
        </RowMenu>
      </div>}
    </div>
    {counts && <p className="text-muted-foreground wrap-anywhere" data-testid="plan-counts">{counts}</p>}
    {plan.tools_off.length > 0 && <p className="text-muted-foreground wrap-anywhere" data-testid="plan-left-out">{leftOutSentence(plan.tools_off)}</p>}
    {plan.other_accounts.length > 0 && <p className="text-muted-foreground wrap-anywhere">Also named by hosting accounts that are not websites here: {plan.other_accounts.join(", ")}.</p>}
    {different.length > 0 && !applying && <div className="flex flex-wrap items-center gap-x-4 gap-y-2" data-testid="plan-difference">
      <span>{differenceSentence(plan)}</span>
      {canChange && <Button variant="outline" size="sm" onClick={() => setApplying(different)} data-testid="review-plan">{earlier.length ? `Apply to ${websitesCount(earlier.length)}…` : "Review…"}</Button>}
    </div>}
    {applying && <ApplyPanel plan={plan} revision={list.revision} websites={applying} onRunning={setRunning} onDone={onReload} onClose={() => { setApplying(undefined); onReload(); }} />}
    {asking && <div className="flex flex-col gap-3" data-testid="delete-plan-confirm">
      <p>Delete the plan <bdi className="font-medium">{plan.name}</bdi>? No website changes. A plan that websites are on is not deleted.</p>
      <div className="flex flex-wrap gap-2">
        <Button variant="outline" autoFocus disabled={Boolean(change.busy)} onClick={() => { change.reset(); setAsking(false); }}>Keep it</Button>
        <Button variant="destructive" disabled={Boolean(change.busy) || running} focusableWhenDisabled onClick={remove} data-testid="confirm-delete-plan">
          {change.busy && <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" />}{change.busy ? "Deleting…" : "Delete the plan"}
        </Button>
      </div>
      {failure && <ProblemAlert problem={failure} testId="delete-plan-problem" retryLabel="Reload the plans" onReload={() => { change.reset(); setAsking(false); onReload(); }} />}
    </div>}
  </section>;
}

function SiteLink({ website }: { website: PlanWebsite }) {
  return <Link to="/websites/sites/$accountId/settings" params={{ accountId: website.account_id }} className="min-w-0 text-primary underline-offset-4 wrap-anywhere hover:underline"><bdi translate="no">{website.domain}</bdi></Link>;
}

type Outcome = { state: "waiting" | "working" | "done" | "skipped" } | { state: "failed"; problem: Problem };

// The websites that differ, each with a box: those with the old limits are
// ticked, those changed by hand are not and are never changed unless ticked.
// While it runs, the card keeps it open (onRunning) and leaving the page
// asks first: leaving sends no more, and the results are on this page only.
function ApplyPanel({ plan, revision, websites, onRunning, onDone, onClose }: { plan: Plan; revision: number; websites: PlanWebsite[]; onRunning: (running: boolean) => void; onDone: () => void; onClose: () => void }) {
  const ids = useId();
  const { viewer } = useShell();
  const [ticked, setTicked] = useState<Set<string>>(() => new Set(websites.filter((w) => w.standing === "earlier").map((w) => w.account_id)));
  const [outcomes, setOutcomes] = useState<Record<string, Outcome>>({});
  const [running, setRunning] = useState(false);
  const [finished, setFinished] = useState("");
  const stop = useRef(false);
  useEffect(() => { stop.current = false; return () => { stop.current = true; }; }, []);
  useLeaveGuard(running, "Leave this page? The website being changed now still gets the plan. The ones after it are not changed.");

  const apply = async () => {
    const chosen = websites.filter((w) => ticked.has(w.account_id));
    stop.current = false;
    setRunning(true); onRunning(true); setFinished("");
    setOutcomes(Object.fromEntries(chosen.map((w) => [w.account_id, { state: "waiting" }])));
    const ended = await applyPlan(chosen, (w) => setWebsitePlan(w.account_id, plan.id, w.revision, viewer.session?.csrf_token ?? "", revision), () => stop.current,
      (id, outcome) => setOutcomes((all) => ({ ...all, [id]: outcome.state === "failed" ? { state: "failed", problem: problemFrom(outcome.error, planFailed.put) } : outcome })));
    setRunning(false); onRunning(false);
    setFinished([`${ended.done} of ${websitesCount(chosen.length)} now ${ended.done === 1 ? "has" : "have"} the limits of ${plan.name}.`, planRunRest(ended)].filter(Boolean).join(" "));
    onDone();
  };

  return <div className="flex flex-col gap-3 border-t border-border pt-3 text-sm" data-testid="apply-plan">
    <h3 id={`${ids}-heading`} className="text-sm font-medium">Apply <bdi>{plan.name}</bdi> to websites</h3>
    <p className="text-muted-foreground">Each website restarts its PHP as it gets the new limits. A disk limit is never set below what a website uses.</p>
    <p data-testid="apply-limits"><span className="font-medium">The plan:</span> {planSummary(plan.limits)}</p>
    <ul role="list" aria-labelledby={`${ids}-heading`} className="divide-y divide-border">
      {websites.map((w) => {
        const outcome = outcomes[w.account_id];
        return <li key={w.account_id} className="flex flex-col gap-1 py-2" data-testid="apply-row" data-domain={w.domain} data-state={outcome?.state ?? "idle"}>
          <div className="flex items-start gap-3">
            <Checkbox id={`${ids}-${w.account_id}`} checked={ticked.has(w.account_id)} disabled={running || Boolean(finished)}
              onCheckedChange={(on) => setTicked((all) => { const next = new Set(all); if (on) next.add(w.account_id); else next.delete(w.account_id); return next; })} />
            <label htmlFor={`${ids}-${w.account_id}`} className="flex min-w-0 flex-col gap-1">
              <span className="font-medium wrap-anywhere"><bdi translate="no">{w.domain}</bdi></span>
              <span className="text-muted-foreground">{standingWords[w.standing]}: {planSummary(w.limits)}</span>
            </label>
          </div>
          {outcome && <div className="ps-6" data-testid="apply-outcome">
            {outcome.state === "waiting" && "Waiting"}
            {outcome.state === "working" && "Changing…"}
            {outcome.state === "done" && "Done."}
            {outcome.state === "skipped" && "Not tried."}
            {outcome.state === "failed" && <ProblemAlert problem={outcome.problem} testId="apply-problem" />}
          </div>}
        </li>;
      })}
    </ul>
    <p role="status" className="empty:sr-only" data-testid="apply-finished">{finished}</p>
    <div className="flex flex-wrap gap-2">
      {!finished && <Button onClick={() => void apply()} disabled={running || ticked.size === 0} focusableWhenDisabled={running} data-testid="apply-now">
        {running && <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" />}{running ? "Applying…" : `Apply to ${websitesCount(ticked.size)}`}
      </Button>}
      {running
        ? <Button variant="outline" onClick={() => { stop.current = true; }}>Stop after this one</Button>
        : <Button variant="outline" onClick={onClose} data-testid="apply-close">{finished ? "Close" : "Cancel"}</Button>}
    </div>
  </div>;
}

// group: a limit a person rarely changes is kept under "More limits", and how
// many of a thing its customers can have stands together.
const fields: { name: PlanField; label: string; hint?: string; mode: "text" | "numeric" | "decimal"; group?: "more" | "counts" }[] = [
  { name: "name", label: "Name", mode: "text" },
  { name: "disk", label: "Disk, in GB", mode: "decimal" },
  { name: "memory", label: "Memory, in GB", mode: "decimal" },
  { name: "cpu", label: "CPUs", hint: "1 is one CPU's full time.", mode: "decimal" },
  { name: "traffic_gib", label: "Traffic a month, in GB", hint: "Empty is no number. Nothing is cut off: each website’s page shows what is used, and alerts tell you at 80% and when it is used up.", mode: "numeric" },
  { name: "processes", label: "Processes", mode: "numeric", group: "more" },
  { name: "speed", label: "Disk speed, in MB a second", mode: "numeric", group: "more" },
  { name: "operations", label: "Disk operations a second", mode: "numeric", group: "more" },
  ...planCounts.map(({ id, label, hint }) => ({ name: id, label, hint, mode: "numeric", group: "counts" }) as const),
];

function PlanForm({ list, plan, onSaved, onCancel, onReload }: { list: PlanList; plan?: Plan; onSaved: (next: PlanList, message: Said) => void; onCancel: () => void; onReload: () => void }) {
  const ids = useId();
  const { viewer } = useShell();
  // The list can be read again while the form is open; a change stays with
  // the values it was opened with and the revision they had. A new plan
  // replaces nothing, so the revision as it is now does.
  const [start] = useState(() => planFormStart(list, plan));
  const [draft, setDraft] = useState<PlanDraft>(() => planDraft(start.name, start.limits, start.counts));
  const [toolsOff, setToolsOff] = useState<readonly string[]>(start.toolsOff);
  const [tried, setTried] = useState(false);
  const change = useChange<"save">();
  const inputs = useRef<Partial<Record<PlanField, HTMLInputElement | null>>>({});
  const read = readPlanDraft(draft, start.limits);
  const busy = change.busy === "save";
  const failure = change.failed("save");

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (busy) return;
    setTried(true);
    const wrong = fields.find((f) => read.errors[f.name]);
    if (wrong || !read.limits || !read.counts) {
      const field = inputs.current[wrong?.name ?? "name"];
      const fold = field?.closest("details");
      if (fold) fold.open = true;
      field?.focus();
      return;
    }
    const { limits, counts } = read;
    await change.run("save", planFailed.save, () => savePlan(plan?.id, read.name, limits, counts, toolsOff, plan ? start.revision : list.revision, viewer.session?.csrf_token ?? ""), (next) => {
      const now = next.plans.find((p) => p.name === read.name);
      const different = now ? differenceSentence(now) : "";
      onSaved(next, { done: `Saved the plan ${read.name}.`, more: different ? `No website was changed: ${different}` : undefined });
      return "";
    });
  };

  const input = (f: (typeof fields)[number]) => {
    const error = tried ? read.errors[f.name] : undefined;
    const describedBy = [f.hint ? `${ids}-${f.name}-hint` : "", error ? `${ids}-${f.name}-error` : ""].filter(Boolean).join(" ") || undefined;
    return <Field key={f.name} data-invalid={error ? "true" : undefined}>
      <FieldLabel htmlFor={`${ids}-${f.name}`}>{f.label}</FieldLabel>
      <Input id={`${ids}-${f.name}`} ref={(el) => { inputs.current[f.name] = el; }} type="text" inputMode={f.mode} autoComplete="off" spellCheck={false}
        dir={f.name === "name" ? "auto" : "ltr"} autoFocus={f.name === "name"} value={draft[f.name] ?? ""} readOnly={busy}
        aria-invalid={error ? true : undefined} aria-describedby={describedBy} data-testid={`plan-${f.name}`}
        onChange={(event) => { const value = event.target.value; setDraft((d) => ({ ...d, [f.name]: value })); }} />
      {f.hint && <FieldDescription id={`${ids}-${f.name}-hint`}>{f.hint}</FieldDescription>}
      {error && <FieldError id={`${ids}-${f.name}-error`}>{error}</FieldError>}
    </Field>;
  };

  return <form className="flex max-w-sm flex-col gap-4" onSubmit={(event) => void submit(event)} noValidate aria-label={plan ? `Change the plan ${start.name}` : "New plan"} data-testid="plan-form">
    <h2 className="wrap-anywhere">{plan ? <>Change <bdi>{start.name}</bdi></> : "New plan"}</h2>
    {plan && <p className="text-sm text-muted-foreground">Its websites keep their limits until you apply the plan to them. What their customers can have and use changes as soon as you save.</p>}
    <FieldGroup className="gap-4">{fields.filter((f) => !f.group).map(input)}</FieldGroup>
    <Disclosure label="More limits" bodyClassName="ps-0 text-foreground">
      <FieldGroup className="gap-4">{fields.filter((f) => f.group === "more").map(input)}</FieldGroup>
    </Disclosure>
    <FieldSet className="gap-3" aria-describedby={`${ids}-counts-hint`} data-testid="plan-counts-fields">
      <FieldLegend variant="label">How many its customers can have on a website</FieldLegend>
      <FieldDescription id={`${ids}-counts-hint`}>Leave a field empty for no limit from this plan. You can always add more yourself, and a website that already has more keeps them.</FieldDescription>
      <FieldGroup className="gap-4">{fields.filter((f) => f.group === "counts").map(input)}</FieldGroup>
    </FieldSet>
    <FieldSet className="gap-2" aria-describedby={`${ids}-tools-hint`} data-testid="plan-tools">
      <FieldLegend variant="label">What its customers can use</FieldLegend>
      <FieldDescription id={`${ids}-tools-hint`}>Untick what this plan leaves out. You keep every tool yourself, and what a customer has set up already keeps working.</FieldDescription>
      <div className="flex flex-col">
        {planTools.map((tool) => <label key={tool.id} className="flex min-h-9 items-start gap-3 py-2 text-sm pointer-coarse:min-h-11">
          <Checkbox checked={!toolsOff.includes(tool.id)} disabled={busy} aria-describedby={tool.detail ? `${ids}-${tool.id}-tool` : undefined} data-testid="plan-tool" data-tool={tool.id}
            onCheckedChange={(on) => setToolsOff((off) => on ? off.filter((id) => id !== tool.id) : [...off, tool.id])} />
          <span className="flex min-w-0 flex-col">{tool.label}{tool.detail && <span id={`${ids}-${tool.id}-tool`} className="text-xs text-muted-foreground">{tool.detail}</span>}</span>
        </label>)}
      </div>
    </FieldSet>
    {failure && <ProblemAlert problem={failure} testId="plan-save-problem" retryLabel={plan ? "Close the form and reload the plans" : "Reload the plans"} onReload={[0, 404, 409].includes(failure.status) ? () => { change.reset(); onReload(); } : undefined} />}
    <div className="flex flex-wrap gap-2">
      <Button type="submit" disabled={busy} focusableWhenDisabled data-testid="save-plan">{busy && <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" />}{busy ? "Saving…" : "Save plan"}</Button>
      <Button type="button" variant="outline" disabled={busy} onClick={onCancel}>Cancel</Button>
    </div>
  </form>;
}
