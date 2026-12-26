import { useCallback, useEffect, useState } from "react";
import { Button } from "@/components/ui/button";
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { getPlans, keptPlan, planFailed, planSummary, readPlansRoute } from "@/lib/plans-api";
import type { PlanList } from "@/lib/plans-api";
import { useShell } from "@/shell/context";
import { useRead } from "@/websites/state";

// The plan for a website about to be made or moved. Nothing shows where
// there are no plans, so the form is as it was. value is a plan's ID, or ""
// for none. A value the person can no longer see here is taken out of the
// form with onChange(""), and the field says so.
export function PlanChoice({ id, value, onChange, none, disabled }: { id: string; value: string; onChange: (plan: string) => void; none: string; disabled?: boolean }) {
  const { viewer } = useShell();
  const canRead = viewer.can(readPlansRoute);
  const load = useCallback((signal: AbortSignal) => getPlans({ signal }), []);
  const { data, problem, retry } = useRead<PlanList>(undefined, load, planFailed.read, canRead);
  const [dropped, setDropped] = useState("");
  const kept = keptPlan(value, data?.plans, Boolean(problem) || !canRead);
  useEffect(() => {
    if (kept === value) return;
    setDropped(value);
    onChange(kept);
  }, [kept, value, onChange]);

  if (problem && !data) return <div className="flex flex-wrap items-center gap-2 text-sm text-muted-foreground" data-testid="plan-choice-problem">
    <span>{dropped && "The plan chosen before was taken out. "}The plans could not be loaded, so none can be chosen here. You can put the website on a plan afterwards.</span>
    <Button type="button" variant="outline" size="sm" onClick={retry}>Try again</Button>
  </div>;
  const gone = dropped && !value && !data?.plans.some((p) => p.id === dropped) && <p role="status" className="text-sm" data-testid="plan-choice-gone">The plan chosen before is no longer there, so no plan is chosen now.</p>;
  if (data && data.plans.length === 0) return gone || null;
  // A plan chosen before is shown from the start, not only once it has a name.
  if (!data && !value) return null;
  const picked = data?.plans.find((p) => p.id === value);
  return <Field>
    <FieldLabel htmlFor={id}>Plan</FieldLabel>
    <FieldDescription className="text-start" id={`${id}-hint`}>{picked ? planSummary(picked.limits) : data ? none : "The plan chosen before is being looked up."}</FieldDescription>
    {gone}
    <NativeSelect id={id} className="max-w-full" value={picked ? value : ""} disabled={disabled || !data} aria-describedby={`${id}-hint`} onChange={(event) => { setDropped(""); onChange(event.target.value); }} data-testid="plan-choice">
      <NativeSelectOption value="">{data ? "No plan" : "Loading the plans…"}</NativeSelectOption>
      {data?.plans.map((p) => <NativeSelectOption key={p.id} value={p.id}>{p.name}</NativeSelectOption>)}
    </NativeSelect>
  </Field>;
}
