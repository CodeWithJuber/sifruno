import { useCallback, useEffect, useId, useRef, useState } from "react";
import type { FormEvent } from "react";
import { LoaderCircle, RefreshCw } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
import { Button } from "@/components/ui/button";
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { emptyLimits, getPhpLimits, hasLimits, limitProblems, limitRange, normalizeLimits, PhpLimitsError, readRoute, sameLimits, savedLimits, savePhpLimits, saveRoute, suggestedLimits, whatFailed } from "@/lib/php-limits-api";
import type { PhpLimits, PhpLimitValues } from "@/lib/php-limits-api";
import { phpSettingRules } from "@/lib/php-settings-api";
import type { PhpSettingName } from "@/lib/php-settings-api";
import { useShell } from "@/shell/context";
import { useChange, useRead } from "@/websites/state";

// Settings, What customers may change: for each of the six settings, the
// highest value a customer may set on its own website. An empty one stays
// the admin's. The checks and the requests are lib/php-limits-api.ts.
export function CustomersPhp() {
  const ids = useId();
  const { viewer } = useShell();
  const allowed = viewer.can(readRoute);
  const canSave = viewer.can(saveRoute);
  const load = useCallback((signal: AbortSignal) => getPhpLimits({ signal }), []);
  const { data, problem, loading, retry, replace } = useRead<PhpLimits>(undefined, load, whatFailed.read, allowed);
  const [values, setValues] = useState<PhpLimitValues>(emptyLimits);
  const [shown, setShown] = useState<Partial<Record<PhpSettingName, boolean>>>({});
  const [refused, setRefused] = useState<{ field: PhpSettingName; why: string; value: string }>();
  const [stale, setStale] = useState(false);
  const change = useChange<"save">();
  const refs = useRef<Partial<Record<PhpSettingName, HTMLInputElement | null>>>({});
  // The form takes what is saved when it loads, after a save, and when the
  // admin asks for it after a stale save; a refresh keeps what is typed.
  const adopt = useRef(true);
  // The revision those values had. A save names it, not the newest one read:
  // another admin's save, seen by a refresh while this form was changed, is
  // then refused as changed meanwhile instead of being written over.
  const from = useRef(0);
  const dirty = !sameLimits(normalizeLimits(values), data?.values ?? emptyLimits);
  useEffect(() => {
    if (!data || (!adopt.current && dirty)) return;
    adopt.current = false;
    from.current = data.revision;
    setValues(data.values);
    setShown({});
    // Only a new answer decides; typing does not.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [data]);
  if (!allowed) return null;

  const problems = limitProblems(values);
  const why = (name: PhpSettingName) => (refused?.field === name && values[name] === refused.value ? refused.why : "") || (shown[name] ? problems[name] ?? "" : "");

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (change.busy || !data) return;
    const next = normalizeLimits(values);
    setValues(next);
    setShown(Object.fromEntries(phpSettingRules.map((rule) => [rule.name, true])));
    setRefused(undefined);
    setStale(false);
    const first = phpSettingRules.find((rule) => problems[rule.name]);
    if (first) { refs.current[first.name]?.focus(); return; }
    let field: PhpSettingName | undefined;
    const ok = await change.run("save", whatFailed.save, async () => {
      try {
        return await savePhpLimits(next, from.current, viewer.session?.csrf_token ?? "");
      } catch (error) {
        if (error instanceof PhpLimitsError) {
          if (error.field) { field = error.field; setRefused({ field: error.field, why: error.why, value: next[error.field] }); }
          setStale(error.stale);
        }
        throw error;
      }
    }, (record) => {
      adopt.current = true;
      replace(record);
      return savedLimits(record.values);
    });
    // The field the server refused, once the form is enabled again.
    if (!ok && field) { const name = field; window.requestAnimationFrame(() => refs.current[name]?.focus()); }
  };
  const loadSaved = () => { adopt.current = true; change.reset(); setStale(false); retry(); };

  const failure = change.failed("save");
  const notice = change.said("save");
  return <section id="customers-php" aria-labelledby="customers-php-heading" className="flex scroll-mt-20 flex-col gap-3" data-testid="customers-php">
    <div>
      <h2 id="customers-php-heading" tabIndex={-1} className="outline-none">What customers may change</h2>
      <div className="mt-1 max-w-prose text-sm text-muted-foreground">PHP settings: the highest value a customer may set on its own websites. Leave one empty to be the only one who changes it. You can always set more for one website, on its Settings tab.</div>
    </div>
    {problem && <ProblemAlert problem={problem} onRetry={retry} retrying={loading} testId="customers-php-problem" />}
    {!data && !problem && <div className="flex flex-col gap-3" role="status" aria-label="Loading what customers may change…"><Skeleton className="h-9 w-full max-w-md" /><Skeleton className="h-9 w-full max-w-md" /></div>}
    {data && <>
      {!hasLimits(data.values) && <p className="text-sm text-foreground" data-testid="customers-php-not-set">Nothing is set yet: customers see their PHP settings, and only you can change them.</p>}
      <form className="flex min-w-0 flex-col gap-4" onSubmit={(event) => void submit(event)} noValidate data-testid="customers-php-form">
        <FieldGroup className="grid items-start gap-4 sm:grid-cols-2">
          {phpSettingRules.map((rule) => {
            const message = why(rule.name);
            const id = `${ids}-${rule.name}`;
            return <Field key={rule.name} data-invalid={message ? true : undefined}>
              <FieldLabel htmlFor={id}>{rule.label}</FieldLabel>
              <Input ref={(node) => { refs.current[rule.name] = node; }} id={id} type="text" inputMode={rule.kind === "size" ? "text" : "numeric"} autoComplete="off" spellCheck={false} dir="ltr"
                value={values[rule.name]} disabled={!canSave || Boolean(change.busy)}
                aria-invalid={message ? true : undefined} aria-describedby={[`${id}-hint`, message ? `${id}-error` : ""].filter(Boolean).join(" ")}
                onChange={(event) => { const value = event.target.value; setValues((v) => ({ ...v, [rule.name]: value })); }}
                onBlur={() => { if (values[rule.name]) setShown((s) => ({ ...s, [rule.name]: true })); }}
                data-testid={`customers-php-${rule.name}`} />
              <FieldDescription id={`${id}-hint`}><bdi dir="ltr" translate="no">{rule.name}</bdi>: <bdi>{limitRange(rule)}</bdi>{rule.name === "memory_limit" ? ", and never more than the website's own memory" : ""}. Empty: only you change it.</FieldDescription>
              {message && <FieldError id={`${id}-error`} data-testid={`customers-php-${rule.name}-error`}><span className="sr-only">Error: </span>{message}</FieldError>}
            </Field>;
          })}
        </FieldGroup>
        <p className="max-w-prose text-sm text-muted-foreground">A higher value a website has already stays until its customer changes that setting.</p>
        {failure && !refused && <ProblemAlert problem={failure} testId="customers-php-save-problem">
          {stale && <Button type="button" variant="outline" size="sm" onClick={loadSaved} data-testid="customers-php-load-saved"><RefreshCw aria-hidden="true" />Load what is saved now</Button>}
        </ProblemAlert>}
        {stale && <p className="text-sm text-muted-foreground" data-testid="customers-php-stale-hint">Loading what is saved replaces what you typed here.</p>}
        {canSave && <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
          <Button type="submit" disabled={Boolean(change.busy)} focusableWhenDisabled data-testid="customers-php-save">
            {change.busy ? <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" /> : null}{change.busy ? "Saving…" : "Save"}
          </Button>
          <Button type="button" variant="outline" disabled={Boolean(change.busy)} onClick={() => { setValues(suggestedLimits); setRefused(undefined); }} data-testid="customers-php-suggest">Fill in suggested limits</Button>
          <p role="status" className="min-w-0 text-sm wrap-anywhere text-muted-foreground" data-testid="customers-php-status">{notice && !dirty ? notice : dirty ? "Not saved yet." : ""}</p>
        </div>}
      </form>
    </>}
  </section>;
}
