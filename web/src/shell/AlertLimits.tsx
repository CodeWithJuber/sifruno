import { useCallback, useEffect, useId, useState } from "react";
import type { FormEvent } from "react";
import { LoaderCircle, RefreshCw } from "lucide-react";
import { Disclosure } from "@/components/disclosure";
import { ProblemAlert } from "@/components/problem-alert";
import { SettingRow } from "@/components/setting-row";
import { Button } from "@/components/ui/button";
import { Field, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { AlertsError, checkedSummary, checkMinutes, getLimits, limitFields, limitOf, limitProblem, limitsHelp, readLimitsRoute, saveLimits, saveLimitsRoute, whatFailed, whatIsChecked } from "@/lib/alerts-api";
import type { LimitField, Limits, SavedLimits } from "@/lib/alerts-api";
import { useShell } from "@/shell/context";
import { SavedLine, useRowForm } from "@/shell/SettingsNav";
import { useChange, useRead } from "@/websites/state";

// Settings, Alerts: what is checked, and the limits from which the alerts
// about disk space and traffic start.

type Typed = Record<LimitField, string>;
const typedOf = (limits: Limits): Typed => ({ disk: String(limits.disk), website_disk: String(limits.website_disk), website_traffic: String(limits.website_traffic) });
const same = (a: Typed, b: Typed) => limitFields.every(({ field }) => a[field].trim() === b[field]);

export function AlertLimits({ open, onOpen }: { open: boolean; onOpen: (open: boolean) => void }) {
  const ids = useId();
  const { viewer } = useShell();
  const load = useCallback((signal: AbortSignal) => getLimits({ signal }), []);
  const { data, problem, loading, retry, replace } = useRead<SavedLimits>(undefined, load, whatFailed["read-limits"], viewer.can(readLimitsRoute));
  const change = useChange<"save">();
  // made is what the form was filled from: a save names its revision, so
  // what another admin saved since is refused (409) and not replaced.
  const [made, setMade] = useState<SavedLimits>();
  const [typed, setTyped] = useState<Typed>();
  const [wrong, setWrong] = useState<Partial<Typed>>({});
  const [stale, setStale] = useState(false);
  const focus = useRowForm(open);
  const touched = Boolean(made && typed && !same(typed, typedOf(made)));
  const take = (limits: SavedLimits) => { setMade(limits); setTyped(typedOf(limits)); setWrong({}); setStale(false); };
  useEffect(() => { if (data && !touched) take(data); }, [data]);

  const begin = () => { if (!touched) change.reset(); onOpen(true); };
  const cancel = () => { if (data) take(data); change.reset(); onOpen(false); };
  const loadSaved = () => { setMade(undefined); setTyped(undefined); setWrong({}); setStale(false); change.reset(); void retry(); };
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (change.busy || !made || !typed) return;
    const problems = Object.fromEntries(limitFields.flatMap(({ field }) => limitProblem(typed[field]) ? [[field, limitProblem(typed[field])]] : [])) as Partial<Typed>;
    setWrong(problems); setStale(false);
    const first = limitFields.find(({ field }) => problems[field]);
    if (first) { document.getElementById(`${ids}-${first.field}`)?.focus(); return; }
    const limits: Limits = { disk: limitOf(typed.disk)!, website_disk: limitOf(typed.website_disk)!, website_traffic: limitOf(typed.website_traffic)! };
    void change.run("save", whatFailed["save-limits"], async () => {
      try { return await saveLimits(limits, made.revision, viewer.session?.csrf_token ?? ""); } catch (error) {
        if (error instanceof AlertsError) {
          setStale(error.stale);
          if (error.field && error.field !== "webhook") setWrong({ [error.field]: error.why });
        }
        throw error;
      }
    }, (saved) => {
      take(saved);
      replace(saved);
      return `Saved. The next check goes by them, within ${checkMinutes} minutes.`;
    }).then((ok) => { if (ok) onOpen(false); });
  };

  const busy = Boolean(change.busy);
  const failed = change.failed("save");
  return <SettingRow title="What is checked" testId="alert-limits" state={<>{checkedSummary}{touched && !open ? " Changes not saved." : ""}</>} below={<>
    {open && made && typed && <form ref={focus.form} className="flex min-w-0 max-w-xl flex-col gap-4" onSubmit={submit} noValidate aria-label="Limits from which alerts start" data-testid="alert-limits-form">
      <p className="max-w-prose text-sm text-muted-foreground" id={`${ids}-help`}>{limitsHelp}</p>
      <FieldGroup className="gap-4">
        {limitFields.map(({ field, label }) => <Field key={field} data-invalid={wrong[field] ? true : undefined}>
          <FieldLabel htmlFor={`${ids}-${field}`}>{label}</FieldLabel>
          <div className="flex items-center gap-2">
            <Input id={`${ids}-${field}`} type="text" inputMode="numeric" autoComplete="off" className="max-w-20 tabular-nums" value={typed[field]} disabled={busy} aria-invalid={wrong[field] ? true : undefined}
              aria-describedby={[`${ids}-${field}-unit`, `${ids}-help`, wrong[field] ? `${ids}-${field}-error` : ""].filter(Boolean).join(" ")}
              onChange={(event) => { setTyped({ ...typed, [field]: event.target.value }); setWrong({ ...wrong, [field]: undefined }); }} data-testid={`alert-limit-${field}`} />
            <span id={`${ids}-${field}-unit`} className="text-sm text-muted-foreground">% or more</span>
          </div>
          {wrong[field] && <FieldError id={`${ids}-${field}-error`} data-testid={`alert-limit-${field}-error`}><span className="sr-only">Error: </span>{wrong[field]}</FieldError>}
        </Field>)}
      </FieldGroup>
      {failed && <ProblemAlert problem={failed} testId="alert-limits-save-problem">
        {stale && <Button type="button" variant="outline" size="sm" onClick={loadSaved} data-testid="alert-limits-load-saved"><RefreshCw aria-hidden="true" />Load what is saved now</Button>}
      </ProblemAlert>}
      <div className="flex flex-wrap items-center gap-2">
        <Button type="submit" disabled={busy} focusableWhenDisabled data-testid="alert-limits-save">{busy ? <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" /> : null}{busy ? "Saving…" : "Save limits"}</Button>
        <Button type="button" variant="outline" disabled={busy} onClick={cancel} data-testid="cancel-alert-limits">Cancel</Button>
        {!same(typed, typedOf(made.standard)) && <Button type="button" variant="ghost" disabled={busy} onClick={() => { setTyped(typedOf(made.standard)); setWrong({}); }} data-testid="alert-limits-standard">Fill in the standard limits</Button>}
      </div>
    </form>}
    <SavedLine testId="alert-limits-status" text={change.said("save")} />
    {problem && <ProblemAlert problem={problem} onRetry={retry} retrying={loading} testId="alert-limits-problem" />}
    {data && <Disclosure label="The full list" testId="alerts-checked">
      <ul role="list" className="flex list-disc flex-col gap-1 ps-4">
        {whatIsChecked(data).map((line) => <li key={line}>{line}</li>)}
      </ul>
    </Disclosure>}
  </>}>
    {data && viewer.can(saveLimitsRoute) && !open && <Button ref={focus.button} type="button" variant="outline" onClick={begin} data-testid="change-alert-limits">Change limits</Button>}
  </SettingRow>;
}
