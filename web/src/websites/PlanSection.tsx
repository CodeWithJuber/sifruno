import { useCallback, useId, useState } from "react";
import { Link } from "@tanstack/react-router";
import { LoaderCircle } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
import { Button } from "@/components/ui/button";
import { FieldLabel } from "@/components/ui/field";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { getPlans, planFailed, planSummary, setWebsitePlan, standingWords } from "@/lib/plans-api";
import type { PlanList } from "@/lib/plans-api";
import type { WebsiteDetail } from "@/lib/websites-api";
import { useShell } from "@/shell/context";
import { useChange, useRead } from "@/websites/state";
import type { Announcer } from "@/websites/state";

// The website's plan on its Settings, for whoever may set it: which one it
// is on ("Custom" for none) and putting it on another. The limits below can
// still be changed by hand; the website then stays on its plan and reads as
// changed.
export function PlanSection({ site, onChanged, onReload, announcer }: { site: WebsiteDetail; onChanged: (site: WebsiteDetail) => void; onReload: () => void; announcer: Announcer }) {
  const ids = useId();
  const { viewer } = useShell();
  const load = useCallback((signal: AbortSignal) => getPlans({ signal }), []);
  const plans = useRead<PlanList>(undefined, load, planFailed.read);
  const current = plans.data?.plans.find((p) => p.id === site.plan?.id);
  const [chosen, setChosen] = useState<string>();
  const value = chosen ?? current?.id ?? "";
  const picked = plans.data?.plans.find((p) => p.id === value);
  const change = useChange<"plan">(announcer);
  const busy = change.busy === "plan";
  const failure = change.failed("plan");
  const differs = Boolean(site.plan && site.plan.standing && site.plan.standing !== "same");
  // Choosing the plan the website is on again is offered only where its
  // limits differ from it.
  const canSave = Boolean(plans.data) && (value !== (current?.id ?? "") || (differs && value !== ""));

  const save = async () => {
    if (!plans.data || !canSave || busy) return;
    const name = picked?.name;
    let next: WebsiteDetail | undefined;
    const ok = await change.run("plan", planFailed.put,
      async () => { next = await setWebsitePlan(site.account_id, value, site.revision, viewer.session?.csrf_token ?? "", plans.data!.revision); return next; },
      () => name ? `${site.domain} is on the plan ${name} and has its limits.` : `${site.domain} is on no plan. Its limits stay as they are.`);
    if (ok && next) { setChosen(undefined); onChanged(next); plans.retry(); }
  };

  return <section className="flex flex-col gap-3 rounded-lg border border-border bg-card p-4 md:p-6" aria-labelledby={`${ids}-heading`} data-testid="site-plan">
    <div className="flex flex-col gap-1">
      <h3 id={`${ids}-heading`}>Plan</h3>
      <p className="text-sm text-muted-foreground wrap-anywhere" data-testid="site-plan-state">
        {site.plan ? <><bdi>{site.plan.name}</bdi>{differs && site.plan.standing ? `. ${standingWords[site.plan.standing]}.` : "."}</> : site.plan_unknown ? "The website may be on a plan: the server could not read its plans." : "Custom: this website is on no plan."}
      </p>
    </div>
    {plans.problem && <ProblemAlert problem={plans.problem} onRetry={() => { if (site.plan_unknown) onReload(); return plans.retry(); }} testId="site-plan-problem" />}
    {plans.data && plans.data.plans.length === 0 && <p className="text-sm">No plans yet. <Link to="/customers/plans" className="text-primary underline underline-offset-4">Make one under Customers, Plans.</Link></p>}
    {plans.data && plans.data.plans.length > 0 && <>
      <div className="flex flex-wrap items-end gap-3">
        <div className="flex min-w-0 flex-col gap-2">
          <FieldLabel htmlFor={ids}>Change to</FieldLabel>
          <NativeSelect id={ids} className="max-w-full min-w-48" value={value} disabled={busy} onChange={(event) => { setChosen(event.target.value); change.reset(); }} data-testid="site-plan-select">
            <NativeSelectOption value="">Custom (no plan)</NativeSelectOption>
            {plans.data.plans.map((p) => <NativeSelectOption key={p.id} value={p.id}>{p.name}</NativeSelectOption>)}
          </NativeSelect>
        </div>
        <Button variant="outline" disabled={busy || !canSave} focusableWhenDisabled={busy} onClick={() => void save()} data-testid="site-plan-save">
          {busy && <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" />}
          {busy ? "Changing…" : value && value === current?.id ? "Apply the plan’s limits" : "Change plan"}
        </Button>
      </div>
      <p className="text-sm text-muted-foreground" data-testid="site-plan-effect">
        {picked ? `${planSummary(picked.limits)} Changing the plan restarts the website’s PHP.` : "Custom leaves the limits as they are."}
      </p>
    </>}
    {change.said("plan") && <p className="text-sm" data-testid="site-plan-outcome">{change.said("plan")}</p>}
    {failure && <ProblemAlert problem={failure} testId="site-plan-change-problem" retryLabel="Reload this website" onReload={() => { change.reset(); setChosen(undefined); plans.retry(); onReload(); }} />}
  </section>;
}
