import { useCallback, useRef, useState } from "react";
import type { FormEvent, Ref } from "react";
import { Link } from "@tanstack/react-router";
import { Check, Info, LoaderCircle, Undo2 } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
import type { Problem } from "@/components/problem-alert";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldDescription, FieldError, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { maxResellerCustomers, maxWebsites, resellerFieldFor } from "@/lib/customers-api";
import type { CustomerLogin, ResellerGrant } from "@/lib/customers-api";
import { getPlans, planFailed, planSummary } from "@/lib/plans-api";
import type { Plan, PlanList } from "@/lib/plans-api";
import { aboutResellers, atItsNumber, checkCustomers, checkWebsitesNumber, choosePlan, endWords, limitHint, resellerStays, websitesHint, websitesTyped } from "@/lib/resellers";
import { useRead } from "@/websites/state";
import { RetryButton } from "@/components/retry-button";

// An admin's dialogs about resellers, inside the Customers page's own
// (Customers.tsx). Their words are in lib/resellers.ts.

type Errors = { customers?: string; websites?: string; plans?: string };

// Make a customer a reseller, change what it may have, or end it. under: the
// customers it has now. capacity: the logins this server keeps.
export function ResellerForm({ login, under, capacity, save, onDone, onCancel }: {
  login: CustomerLogin; under: readonly string[]; capacity: number; save: (login: CustomerLogin, grant?: ResellerGrant) => Promise<Problem | undefined>;
  onDone: () => void; onCancel: () => void;
}) {
  const limit = login.reseller?.customers;
  const [value, setValue] = useState(String(limit ?? 10));
  const [sites, setSites] = useState(String(login.reseller?.websites ?? 0));
  const [picked, setPicked] = useState<readonly string[]>(login.reseller?.plans ?? []);
  const [errors, setErrors] = useState<Errors>({});
  const [busy, setBusy] = useState<"save" | "end">();
  const [problem, setProblem] = useState<Problem>();
  const field = useRef<HTMLInputElement>(null);
  const sitesField = useRef<HTMLInputElement>(null);
  const plansField = useRef<HTMLFieldSetElement>(null);
  const load = useCallback((signal: AbortSignal) => getPlans({ signal }), []);
  const plans = useRead<PlanList>(undefined, load, planFailed.read);
  const typed = websitesTyped(sites);
  // One that was deleted since is not sent: the server would refuse it.
  const chosen = plans.data ? picked.filter((id) => plans.data!.plans.some((plan) => plan.id === id)) : [...picked];
  const check = (text: string) => checkCustomers(text, under.length, maxResellerCustomers);
  const send = async (kind: "save" | "end", grant?: ResellerGrant) => {
    setBusy(kind); setProblem(undefined);
    const refused = await save(login, grant);
    if (!refused) { onDone(); return; }
    setBusy(undefined);
    const at = resellerFieldFor(refused.status, refused.technical);
    if (!at) { setProblem(refused); return; }
    setErrors({ [at]: refused.why });
    (at === "websites" ? sitesField : plansField).current?.focus();
  };
  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (busy) return;
    const wrong: Errors = { customers: check(value), websites: checkWebsitesNumber(sites, maxWebsites) };
    if (!wrong.websites && typed > 0 && chosen.length === 0) wrong.plans = choosePlan;
    setErrors(wrong);
    const first = wrong.customers ? field : wrong.websites ? sitesField : wrong.plans ? plansField : undefined;
    if (first) { first.current?.focus(); return; }
    void send("save", { customers: Number(value.trim()), websites: typed, plans: typed > 0 ? chosen : [] });
  };
  const reached = errors.websites ? "" : atItsNumber(typed, login.websites.length);
  return <form method="post" noValidate onSubmit={submit} className="grid gap-4" data-testid="reseller-form">
    <DialogHeader>
      <DialogTitle className="leading-snug wrap-anywhere">{limit === undefined ? <>Make <bdi translate="no">{login.username}</bdi> a reseller</> : <>Reseller limit of <bdi translate="no">{login.username}</bdi></>}</DialogTitle>
      <DialogDescription className="text-start" data-testid="reseller-about">{aboutResellers}</DialogDescription>
    </DialogHeader>
    <Field data-invalid={errors.customers ? true : undefined}>
      <FieldLabel htmlFor="reseller-customers">How many customers it may have</FieldLabel>
      <FieldDescription id="reseller-customers-hint" className="text-start">{limitHint(limit === undefined ? undefined : under.length, maxResellerCustomers, capacity)}</FieldDescription>
      <Input id="reseller-customers" ref={field} type="text" inputMode="numeric" autoComplete="off" maxLength={9} className="max-w-32 tabular-nums" value={value}
        aria-invalid={errors.customers ? true : undefined} aria-describedby={errors.customers ? "reseller-customers-hint reseller-customers-error" : "reseller-customers-hint"}
        onChange={(event) => { setValue(event.target.value); if (errors.customers) setErrors({ ...errors, customers: check(event.target.value) }); }} data-testid="reseller-customers" />
      {errors.customers && <FieldError id="reseller-customers-error" data-testid="reseller-customers-error">{errors.customers}</FieldError>}
    </Field>
    <Field data-invalid={errors.websites ? true : undefined}>
      <FieldLabel htmlFor="reseller-websites">How many websites it may have in all</FieldLabel>
      <FieldDescription id="reseller-websites-hint" className="text-start">{websitesHint(login.websites.length, maxWebsites)}</FieldDescription>
      <Input id="reseller-websites" ref={sitesField} type="text" inputMode="numeric" autoComplete="off" maxLength={9} className="max-w-32 tabular-nums" value={sites}
        aria-invalid={errors.websites ? true : undefined} aria-describedby={errors.websites ? "reseller-websites-hint reseller-websites-error" : "reseller-websites-hint"}
        onChange={(event) => { setSites(event.target.value); if (errors.websites) setErrors({ ...errors, websites: checkWebsitesNumber(event.target.value, maxWebsites) }); }} data-testid="reseller-websites" />
      {errors.websites && <FieldError id="reseller-websites-error" data-testid="reseller-websites-error">{errors.websites}</FieldError>}
      {reached && <FieldDescription role="status" className="text-start text-foreground" data-testid="reseller-websites-reached">{reached}</FieldDescription>}
    </Field>
    {typed > 0 && <PlansPicker ref={plansField} plans={plans.data?.plans} problem={plans.problem} retry={plans.retry} picked={chosen} error={errors.plans}
      onChange={(next) => { setPicked(next); if (errors.plans) setErrors({ ...errors, plans: next.length > 0 ? undefined : choosePlan }); }} />}
    {limit !== undefined && <div className="flex flex-col items-start gap-2 text-sm text-muted-foreground wrap-anywhere">
      <span data-testid="reseller-end-words">{endWords(login.username, under.length)}</span>
      {under.length === 0 && <Button type="button" variant="outline" size="sm" disabled={Boolean(busy)} onClick={() => void send("end")} data-testid="end-reseller">
        {busy === "end" ? <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" /> : <Undo2 aria-hidden="true" data-icon="inline-start" />}Make it an ordinary customer
      </Button>}
    </div>}
    {problem && <ProblemAlert problem={problem} testId="reseller-problem" />}
    <DialogFooter>
      <Button type="button" variant="outline" disabled={Boolean(busy)} onClick={onCancel}>Cancel</Button>
      <Button type="submit" disabled={Boolean(busy)} data-testid="confirm-reseller">
        {busy === "save" ? <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" /> : <Check aria-hidden="true" data-icon="inline-start" />}
        {busy === "save" ? "Saving…" : limit === undefined ? "Make a reseller" : "Save limit"}
      </Button>
    </DialogFooter>
  </form>;
}

// The plans a reseller may put a website it makes on. Without one on the
// server there is nothing to choose, and one is made first.
function PlansPicker({ ref, plans, problem, retry, picked, error, onChange }: {
  ref: Ref<HTMLFieldSetElement>; plans?: readonly Plan[]; problem?: Problem; retry: () => Promise<unknown>; picked: readonly string[]; error?: string; onChange: (next: string[]) => void;
}) {
  return <FieldSet ref={ref} tabIndex={-1} className="gap-2 outline-none" aria-describedby={error ? "reseller-plans-hint reseller-plans-error" : "reseller-plans-hint"} aria-invalid={error ? true : undefined} data-invalid={error ? true : undefined} data-testid="reseller-plans">
    <FieldLegend variant="label">Plans it may use</FieldLegend>
    {plans?.length === 0
      ? <div id="reseller-plans-hint" className="flex flex-col items-start gap-1 text-sm text-foreground" data-testid="reseller-no-plan">
        <span>There is no plan on this server yet. A website the reseller makes takes its limits from one.</span>
        <Link to="/customers/plans" className="text-primary underline underline-offset-4 hover:decoration-2" data-testid="make-a-plan">Make a plan first</Link>
      </div>
      : <FieldDescription id="reseller-plans-hint" className="text-start">Every website it makes gets the limits of one of these.</FieldDescription>}
    {!plans && problem && <div className="flex flex-wrap items-center gap-2 text-sm" data-testid="reseller-plans-problem">
      <span>The plans could not be loaded.</span>
      <RetryButton onRetry={retry} />
    </div>}
    {!plans && !problem && <div role="status" className="text-sm text-muted-foreground">Loading the plans…</div>}
    {plans && plans.length > 0 && <div className="grid max-h-56 gap-1 overflow-y-auto rounded-lg border border-border p-2">
      {plans.map((plan) => <label key={plan.id} className="flex min-h-9 cursor-pointer items-start gap-2 rounded-lg px-2 py-1 text-sm text-foreground hover:bg-muted pointer-coarse:min-h-11">
        <Checkbox name="plans" value={plan.id} className="mt-0.5" checked={picked.includes(plan.id)} data-testid="pick-plan" data-plan={plan.name}
          onCheckedChange={(checked) => onChange(checked ? [...picked, plan.id] : picked.filter((id) => id !== plan.id))} />
        <span className="flex min-w-0 flex-col">
          <bdi className="wrap-anywhere" translate="no">{plan.name}</bdi>
          <span className="text-xs text-muted-foreground">{planSummary(plan.limits)}</span>
        </span>
      </label>)}
    </div>}
    {error && <FieldError id="reseller-plans-error" data-testid="reseller-plans-error">{error}</FieldError>}
  </FieldSet>;
}

// Remove login or Close customer, asked for a reseller that still has
// customers: the server refuses it, so the dialog says what comes first.
export function ResellerStays({ username, under, onShow, onClose }: { username: string; under: readonly string[]; onShow: () => void; onClose: () => void }) {
  const words = resellerStays(username, under);
  return <div className="grid gap-4" data-testid="reseller-stays">
    <DialogHeader>
      <DialogTitle className="leading-snug wrap-anywhere">{words.title}</DialogTitle>
      <DialogDescription className="text-start wrap-anywhere">{words.text}</DialogDescription>
    </DialogHeader>
    <Alert variant="info">
      <Info aria-hidden="true" />
      <AlertTitle>What to do first</AlertTitle>
      <AlertDescription className="wrap-anywhere">{words.next}</AlertDescription>
    </Alert>
    <DialogFooter>
      <Button type="button" variant="outline" onClick={onClose}>Close</Button>
      <Button type="button" autoFocus onClick={onShow} data-testid="show-resellers-customers">{under.length === 1 ? "Show its customer" : "Show its customers"}</Button>
    </DialogFooter>
  </div>;
}
