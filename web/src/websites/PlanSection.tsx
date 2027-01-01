import { useCallback, useEffect, useId, useRef, useState } from "react";
import type { FormEvent } from "react";
import { Link } from "@tanstack/react-router";
import { CircleCheck, LoaderCircle } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
import { SettingRow } from "@/components/setting-row";
import { Button } from "@/components/ui/button";
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { planCountsSentence } from "@/lib/plan-counts";
import { getPlans, leftOutSentence, planFailed, planWords, setWebsitePlan, standingWords } from "@/lib/plans-api";
import type { PlanList } from "@/lib/plans-api";
import type { WebsiteDetail } from "@/lib/websites-api";
import { useShell } from "@/shell/context";
import { useChange, useRead } from "@/websites/state";
import type { Announcer } from "@/websites/state";

// The website's plan on its Settings, for whoever may set it: which one it
// is on ("Custom" for none) and, behind "Change", putting it on another. The limits below can
// still be changed by hand; the website then stays on its plan and reads as
// changed.
export function PlanRow({ site, onChanged, onReload, announcer }: { site: WebsiteDetail; onChanged: (site: WebsiteDetail) => void; onReload: () => void; announcer: Announcer }) {
  const ids = useId();
  const { viewer } = useShell();
  const load = useCallback((signal: AbortSignal) => getPlans({ signal }), []);
  const plans = useRead<PlanList>(undefined, load, planFailed.read);
  const current = plans.data?.plans.find((p) => p.id === site.plan?.id);
  const [chosen, setChosen] = useState<string>();
  const [open, setOpen] = useState(false);
  const value = chosen ?? current?.id ?? "";
  const picked = plans.data?.plans.find((p) => p.id === value);
  const change = useChange<"plan">(announcer);
  const busy = change.busy === "plan";
  const failure = change.failed("plan");
  const differs = Boolean(site.plan && site.plan.standing && site.plan.standing !== "same");
  // Choosing the plan the website is on again is offered only where its
  // limits differ from it.
  const canSave = Boolean(plans.data) && (value !== (current?.id ?? "") || (differs && value !== ""));

  const selectRef = useRef<HTMLSelectElement>(null);
  const openRef = useRef<HTMLButtonElement>(null);
  // The form takes the focus when it opens and gives it back when it closes.
  const was = useRef(false);
  useEffect(() => { if (open) selectRef.current?.focus(); else if (was.current) openRef.current?.focus(); was.current = open; }, [open]);

  const save = async (event: FormEvent) => {
    event.preventDefault();
    if (!plans.data || !canSave || busy) return;
    const name = picked?.name;
    let next: WebsiteDetail | undefined;
    const ok = await change.run("plan", planFailed.put,
      async () => { next = await setWebsitePlan(site.account_id, value, site.revision, viewer.session?.csrf_token ?? "", plans.data!.revision); return next; },
      () => name ? `${site.domain} is on the plan ${name} and has its limits.` : `${site.domain} is on no plan. Its limits stay as they are.`);
    if (ok && next) { setChosen(undefined); setOpen(false); onChanged(next); plans.retry(); }
  };

  const none = plans.data?.plans.length === 0;
  // What only its customers are held to.
  const extra = site.plan && [planCountsSentence(site.plan, site.plan.tools_off), leftOutSentence(site.plan.tools_off, "Not included for its customers")].filter(Boolean).join(" ");
  return <SettingRow title="Plan" testId="site-plan" state={<>
    <span data-testid="site-plan-state">
      {site.plan ? <><bdi>{site.plan.name}</bdi>{differs && site.plan.standing ? `. ${standingWords[site.plan.standing]}.` : ""}{extra && `${differs ? "" : "."} ${extra}`}</> : site.plan_unknown ? "The website may be on a plan: the server could not read its plans." : "Custom: this website is on no plan."}
    </span>
    {none && <> There are no plans yet. <Link to="/customers/plans" className="text-primary underline-offset-4 hover:underline">Make one</Link></>}
  </>} below={<>
    {plans.problem && <ProblemAlert problem={plans.problem} onRetry={() => { if (site.plan_unknown) onReload(); return plans.retry(); }} testId="site-plan-problem" />}
    {!open && change.said("plan") && <div className="flex items-start gap-2 text-sm text-foreground" data-testid="site-plan-outcome">
      <CircleCheck className="size-4 shrink-0 translate-y-0.5 text-success" aria-hidden="true" />{change.said("plan")}
    </div>}
    {open && plans.data && <form className="flex flex-col gap-4" onSubmit={(event) => void save(event)} aria-label={`Change the plan of ${site.domain}`}>
      <Field className="max-w-sm">
        <FieldLabel htmlFor={ids}>New plan</FieldLabel>
        <NativeSelect id={ids} ref={selectRef} className="w-full" value={value} disabled={busy} aria-describedby={`${ids}-effect`} onChange={(event) => { setChosen(event.target.value); change.reset(); }} data-testid="site-plan-select">
          <NativeSelectOption value="">Custom (no plan)</NativeSelectOption>
          {plans.data.plans.map((p) => <NativeSelectOption key={p.id} value={p.id}>{p.name}</NativeSelectOption>)}
        </NativeSelect>
        <FieldDescription id={`${ids}-effect`} data-testid="site-plan-effect">
          {picked ? `${planWords(picked)} Changing the plan restarts the website’s PHP.` : `Custom leaves the limits as they are.${site.plan?.tools_off ? " Its customers can then use every tool." : ""}`}
        </FieldDescription>
      </Field>
      {failure && <ProblemAlert problem={failure} testId="site-plan-change-problem" retryLabel="Reload this website" onReload={() => { change.reset(); setChosen(undefined); setOpen(false); plans.retry(); onReload(); }} />}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" disabled={busy || !canSave} focusableWhenDisabled={busy} data-testid="site-plan-save">
          {busy && <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" />}
          {busy ? "Changing…" : value && value === current?.id ? "Apply the plan’s limits" : "Change plan"}
        </Button>
        <Button type="button" variant="outline" disabled={busy} onClick={() => { change.reset(); setChosen(undefined); setOpen(false); }} data-testid="site-plan-cancel">Cancel</Button>
      </div>
    </form>}
  </>}>
    {!open && plans.data && !none && <Button ref={openRef} variant="outline" onClick={() => { change.reset(); setOpen(true); }} data-testid="change-plan">Change<span className="sr-only"> plan</span></Button>}
  </SettingRow>;
}
