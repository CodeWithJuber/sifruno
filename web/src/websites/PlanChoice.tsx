import { useCallback } from "react";
import { Button } from "@/components/ui/button";
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { getPlans, planFailed, planSummary, readPlansRoute } from "@/lib/plans-api";
import type { PlanList } from "@/lib/plans-api";
import { useShell } from "@/shell/context";
import { useRead } from "@/websites/state";

// The plan for a website about to be made or moved. Nothing shows where
// there are no plans, so the form is as it was. value is a plan's ID, or ""
// for none.
export function PlanChoice({ id, value, onChange, none, disabled }: { id: string; value: string; onChange: (plan: string) => void; none: string; disabled?: boolean }) {
  const { viewer } = useShell();
  const load = useCallback((signal: AbortSignal) => getPlans({ signal }), []);
  const { data, problem, retry } = useRead<PlanList>(undefined, load, planFailed.read, viewer.can(readPlansRoute));
  if (problem && !data) return <div className="flex flex-wrap items-center gap-2 text-sm text-muted-foreground" data-testid="plan-choice-problem">
    <span>The plans could not be loaded, so none can be chosen here. You can put the website on a plan afterwards.</span>
    <Button type="button" variant="outline" size="sm" onClick={retry}>Try again</Button>
  </div>;
  if (!data || data.plans.length === 0) return null;
  const picked = data.plans.find((p) => p.id === value);
  return <Field>
    <FieldLabel htmlFor={id}>Plan</FieldLabel>
    <FieldDescription className="text-start" id={`${id}-hint`}>{picked ? planSummary(picked.limits) : none}</FieldDescription>
    <NativeSelect id={id} className="max-w-full" value={picked ? value : ""} disabled={disabled} aria-describedby={`${id}-hint`} onChange={(event) => onChange(event.target.value)} data-testid="plan-choice">
      <NativeSelectOption value="">No plan</NativeSelectOption>
      {data.plans.map((p) => <NativeSelectOption key={p.id} value={p.id}>{p.name}</NativeSelectOption>)}
    </NativeSelect>
  </Field>;
}
