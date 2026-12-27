import { useEffect, useId, useRef, useState } from "react";
import type { FormEvent } from "react";
import { CircleCheck, LoaderCircle, Sparkles, TriangleAlert, Undo2 } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { AIHelpError, agreement, automaticRoute, automaticTitle, getAutomatic, turnedOnBy, turnOffAutomatic, turnOnAutomatic, whatFailed } from "@/lib/aihelp-api";
import type { Automatic, AutomaticLimit, LimitName } from "@/lib/aihelp-api";
import { when } from "@/lib/alerts-api";
import { checkValue, normalizeValue, overLimit, putBackSentence, putBackTo, raisedLead, raisedWhy, ruleOf, savePhpSettings, valueText } from "@/lib/php-settings-api";
import type { PhpSettings, RaisedByAI } from "@/lib/php-settings-api";
import type { WebsiteDetail } from "@/lib/websites-api";
import { useShell } from "@/shell/context";
import type { Announcer } from "./state";
import { useChange, useRead } from "./state";

// AI help that raises PHP limits by itself, in the PHP settings of one
// website: what it raised, with the way back, and the switch, which only an
// admin sees. What is agreed to and what is sent is in lib/aihelp-api.ts;
// this file is the layout.

const spinner = <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" />;

// The limits AI help raised that are still so. An admin has Put it back: one
// press, and the website's own php-settings route like any other change.
export function RaisedByAIHelp({ site, view, blocked, onSaved, onStale, announcer }: {
  site: WebsiteDetail; view: PhpSettings; blocked: boolean;
  onSaved: (next: PhpSettings) => void; onStale: () => void; announcer: Announcer;
}) {
  const c = useChange<string>(announcer);
  const said = useRef<HTMLDivElement>(null);
  const back = async (r: RaisedByAI) => {
    if (c.busy) return;
    let next: PhpSettings | undefined;
    const ok = await c.run(r.name, `${r.name} was not put back.`, async () => { next = await savePhpSettings(site.account_id, r.put_back, view.revision); return next; }, () => putBackSentence(site.domain, r));
    if (ok && next) { onSaved(next); said.current?.focus(); }
  };
  if (view.raised_by_ai.length === 0 && !c.notice) return null;
  const failed = c.failure?.problem;
  return <div className="flex flex-col gap-3" data-testid="ai-raised">
    <div ref={said} tabIndex={-1} className="outline-none">
      {c.notice && <div className="flex items-start gap-2 text-sm text-foreground wrap-anywhere" data-testid="ai-put-back-outcome">
        <CircleCheck className="size-4 shrink-0 translate-y-0.5 text-success" aria-hidden="true" />{c.notice}
      </div>}
    </div>
    {view.raised_by_ai.map((r) => <Alert key={r.name} data-testid="ai-raised-note" data-name={r.name}>
      <Sparkles aria-hidden="true" />
      <AlertDescription className="flex min-w-0 flex-col gap-3 text-foreground">
        <div className="wrap-anywhere"><span className="font-medium">{raisedLead(r)}</span> on <time dateTime={r.at}>{when(r.at)}</time>, {raisedWhy(r)}</div>
        {r.also && <div className="text-muted-foreground wrap-anywhere" data-testid="ai-raised-also">{r.also}</div>}
        {r.no_way_back && <div className="wrap-anywhere" data-testid="ai-no-way-back">{r.no_way_back}</div>}
        {r.can_put_back && !blocked && <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
          <Button type="button" variant="outline" size="sm" disabled={Boolean(c.busy)} focusableWhenDisabled onClick={() => void back(r)} data-testid="ai-put-back">
            {c.busy === r.name ? spinner : <Undo2 className="rtl:-scale-x-100" aria-hidden="true" />}{c.busy === r.name ? "Putting it back…" : "Put it back"}<span className="sr-only">: {r.name} to {putBackTo(r)}</span>
          </Button>
          <span className="text-sm text-muted-foreground">This also stops AI help from raising limits on this website by itself.</span>
        </div>}
      </AlertDescription>
    </Alert>)}
    {failed && <ProblemAlert problem={failed} testId="ai-put-back-problem" onRetry={() => { c.reset(); onStale(); }} retryLabel="Load the settings as they are now" />}
  </div>;
}

type Draft = Partial<Record<LimitName, string>>;

// A limit that can go higher than it is, so that a ceiling means something.
const canRise = (l: AutomaticLimit) => l.now !== "" && l.most !== "" && overLimit(ruleOf(l.name), l.most, l.now);

// revision is the website's: after any change of it, the switch is read again.
export function AIHelpAutomatic({ site, revision, announcer }: { site: WebsiteDetail; revision: number; announcer: Announcer }) {
  const ids = useId();
  const { viewer } = useShell();
  const allowed = viewer.can(automaticRoute);
  const read = useRead<Automatic>(undefined, (signal) => getAutomatic(site.account_id, { signal }), whatFailed.automatic, allowed);
  const c = useChange<"on" | "off">(announcer);
  const [open, setOpen] = useState(false);
  const [draft, setDraft] = useState<Draft>({});
  const [wrong, setWrong] = useState<Record<string, string>>({});
  const heading = useRef<HTMLHeadingElement>(null);
  const form = useRef<HTMLFormElement>(null);
  const retry = read.retry;
  const seen = useRef(revision);
  useEffect(() => { if (allowed && seen.current !== revision) { seen.current = revision; retry(); } }, [allowed, revision, retry]);
  // The words are what is agreed to, so they take the focus, not a field.
  const opened = useRef(false);
  useEffect(() => {
    if (open) form.current?.focus(); else if (opened.current) heading.current?.focus();
    opened.current = open;
  }, [open]);

  if (!allowed) return null;
  const a = read.data;
  if (!a) return read.problem ? <div className="border-t border-border pt-4"><ProblemAlert problem={read.problem} testId="ai-automatic-read-problem" onRetry={retry} /></div> : null;
  // Off, never on here, and no service to send to: nothing to offer.
  if (!a.ai_help_on && !a.on && !a.stopped) return null;

  const csrf = viewer.session?.csrf_token ?? "";
  const busy = Boolean(c.busy);
  const rising = a.limits.filter(canRise);
  const others = a.limits.filter((l) => !canRise(l));
  const words = agreement(a);
  const active = site.state === "active";
  const begin = () => {
    c.reset(); setWrong({});
    setDraft(Object.fromEntries(rising.map((l) => [l.name, a.on ? l.ceiling : l.ceiling || l.most])));
    setOpen(true);
  };
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (busy) return;
    const found: Record<string, string> = {}, ceilings: Draft = {};
    for (const l of rising) {
      const rule = ruleOf(l.name), value = normalizeValue(rule, draft[l.name] ?? "");
      if (!value) continue;
      const problem = checkValue(rule, value) ?? (overLimit(rule, value, l.most) ? `The ceiling can be at most ${l.most} here.` : !overLimit(rule, value, l.now) ? `The website has ${l.now} already, so a ceiling must be higher. Leave it empty to keep AI help away from this limit.` : undefined);
      if (problem) found[l.name] = problem;
      ceilings[l.name] = value;
    }
    if (Object.keys(ceilings).length === 0) found[rising[0].name] = "Enter a ceiling for at least one limit.";
    const show = (fields: Record<string, string>) => {
      setWrong(fields);
      const first = rising.find((l) => fields[l.name]);
      if (first) document.getElementById(`${ids}-${first.name}`)?.focus();
    };
    show(found);
    if (Object.keys(found).length) return;
    void c.run("on", whatFailed.automaticOn, async () => {
      try { return await turnOnAutomatic(site.account_id, ceilings, a.ai_help_revision, csrf); }
      catch (error) { if (error instanceof AIHelpError) show({ ...error.fields }); throw error; }
    }, (next) => { read.replace(next); setOpen(false); return `Saved. AI help may raise PHP limits of ${site.domain} by itself, up to your ceilings.`; });
  };
  const off = () => void c.run("off", whatFailed.automaticOff, () => turnOffAutomatic(site.account_id, csrf), (next) => {
    read.replace(next);
    return `AI help does not raise PHP limits of ${site.domain} by itself. Nothing is sent unless you press Send.`;
  });
  const failure = (name: "on" | "off") => {
    const failed = c.failed(name);
    return failed && <ProblemAlert problem={failed} testId={`ai-automatic-${name}-problem`} {...(failed.status === 409 || failed.status === 0 ? { onRetry: () => { c.reset(); setOpen(false); retry(); }, retryLabel: "Load it as it is now" } : {})} />;
  };
  const code = (name: string) => <code translate="no" className="font-mono text-xs font-normal text-muted-foreground"><bdi>{name}</bdi></code>;

  return <div className="flex flex-col gap-4 border-t border-border pt-4" data-testid="ai-automatic" data-on={String(a.on)} data-stopped={String(Boolean(a.stopped))}>
    <div className="flex flex-wrap items-start justify-between gap-x-6 gap-y-3">
      <div className="flex min-w-0 grow basis-64 flex-col gap-1">
        <h4 ref={heading} tabIndex={-1} className="flex flex-wrap items-center gap-2 text-sm font-medium text-foreground outline-none">{automaticTitle}<Badge variant={a.on ? "secondary" : "outline"} data-testid="ai-automatic-state">{a.on ? "On" : "Off"}</Badge></h4>
        {a.on
          ? <div className="text-sm text-muted-foreground wrap-anywhere" data-testid="ai-automatic-since">Since {when(a.since)}, turned on by {turnedOnBy(a)}. New log lines that say PHP hit a limit go to <bdi translate="no">{a.service}</bdi> without anyone reading them first. The panel looks at the log every {a.every_minutes} minutes; {a.asked_today} of {a.asks_a_day} requests were used in the last 24 hours.</div>
          : <div className="text-sm text-muted-foreground">When a page runs out of memory or time, the panel can ask your AI service and raise that one limit, up to a ceiling you set.</div>}
        {!a.on && !active && <div className="text-sm text-muted-foreground">This website is not active, so it cannot be turned on now.</div>}
      </div>
      {!open && <div className="flex flex-wrap gap-2">
        {a.on && <Button type="button" variant="outline" disabled={busy} onClick={begin} data-testid="ai-automatic-change">Change the ceilings</Button>}
        {a.on && <Button type="button" variant="outline" disabled={busy} focusableWhenDisabled onClick={off} data-testid="ai-automatic-off">{c.busy === "off" ? spinner : null}Turn off</Button>}
        {!a.on && a.ai_help_on && active && rising.length > 0 && <Button type="button" variant="outline" disabled={busy} onClick={begin} data-testid="ai-automatic-begin">{a.stopped ? "Turn it on again…" : "Turn on…"}</Button>}
      </div>}
    </div>

    {a.stopped && !open && <Alert variant="warning" data-testid="ai-automatic-stopped">
      <TriangleAlert aria-hidden="true" />
      <AlertTitle>AI help stopped raising limits here on <time dateTime={a.stopped.at}>{when(a.stopped.at)}</time></AlertTitle>
      <AlertDescription className="flex min-w-0 flex-col items-start gap-3">
        <div className="wrap-anywhere">{a.stopped.said}</div>
        <Button type="button" variant="outline" size="sm" disabled={busy} focusableWhenDisabled onClick={off} data-testid="ai-automatic-leave-off">{c.busy === "off" ? spinner : null}Leave it off</Button>
      </AlertDescription>
    </Alert>}

    {a.on && !open && <dl className="m-0 flex flex-col gap-1 text-sm" data-testid="ai-automatic-ceilings">
      {a.limits.filter((l) => l.ceiling).map((l) => <div key={l.name} className="flex flex-wrap items-baseline gap-x-2">
        <dt>{ruleOf(l.name).label} {code(l.name)}</dt>
        <dd className="m-0 text-muted-foreground">now <bdi>{l.now ? valueText(ruleOf(l.name).kind, l.now) : "not known"}</bdi>, at most <bdi className="text-foreground">{valueText(ruleOf(l.name).kind, l.ceiling)}</bdi></dd>
      </div>)}
    </dl>}
    {a.last && !open && <div className="text-sm text-muted-foreground wrap-anywhere" data-testid="ai-automatic-last">{when(a.last.at)}: {a.last.said}</div>}

    {open && <form ref={form} tabIndex={-1} className="flex flex-col gap-4 rounded-lg border border-border p-4 outline-none" onSubmit={submit} noValidate aria-labelledby={`${ids}-agree`} data-testid="ai-automatic-form">
      <div className="flex max-w-prose flex-col gap-3 text-sm">
        <h5 id={`${ids}-agree`} className="m-0 text-sm font-medium text-foreground">What you agree to</h5>
        <p className="m-0 font-medium text-foreground wrap-anywhere" data-testid="ai-automatic-agree">{words.lead(a.service)}</p>
        <ul className="m-0 flex list-disc flex-col gap-1 ps-5 text-muted-foreground">{words.points.map((point) => <li key={point}>{point}</li>)}</ul>
      </div>
      <h5 className="m-0 text-sm font-medium text-foreground">Ceilings</h5>
      <div className="grid gap-4 sm:grid-cols-2">
        {rising.map((l) => {
          const rule = ruleOf(l.name), error = wrong[l.name];
          return <Field key={l.name} data-invalid={error ? "true" : undefined}>
            <FieldLabel htmlFor={`${ids}-${l.name}`} className="flex flex-wrap items-baseline gap-x-2">{rule.label}{code(l.name)}</FieldLabel>
            <Input id={`${ids}-${l.name}`} className="max-w-48" type="text" inputMode={rule.kind === "size" ? "text" : "numeric"} autoComplete="off" autoCapitalize="characters" spellCheck={false} maxLength={12}
              value={draft[l.name] ?? ""} readOnly={busy} aria-invalid={error ? true : undefined} aria-describedby={`${ids}-${l.name}-hint${error ? ` ${ids}-${l.name}-error` : ""}`}
              onChange={(event) => { setDraft((d) => ({ ...d, [l.name]: event.target.value })); setWrong((w) => { const rest = { ...w }; delete rest[l.name]; return rest; }); }} data-testid={`ai-automatic-ceiling-${l.name}`} />
            <FieldDescription id={`${ids}-${l.name}-hint`}>Now <bdi>{valueText(rule.kind, l.now)}</bdi>. At most <bdi>{valueText(rule.kind, l.most)}</bdi> here. Leave it empty to keep AI help away from it.</FieldDescription>
            {error && <FieldError id={`${ids}-${l.name}-error`} className="wrap-anywhere" data-testid={`ai-automatic-error-${l.name}`}>{error}</FieldError>}
          </Field>;
        })}
      </div>
      <p className="m-0 max-w-prose text-sm text-muted-foreground">
        {others.length > 0 && <>Not raised here, because the website has the most it can or its value is not known: <bdi translate="no">{others.map((l) => l.name).join(", ")}</bdi>. </>}
        The largest upload is never raised by itself: PHP does not write to the log when a file is too large.
      </p>
      {failure("on")}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" disabled={busy} focusableWhenDisabled data-testid="ai-automatic-on">{c.busy === "on" ? spinner : null}{c.busy === "on" ? "Saving…" : a.on ? "Agree and save" : "Agree and turn on"}</Button>
        <Button type="button" variant="outline" disabled={busy} onClick={() => { c.reset(); setOpen(false); }} data-testid="ai-automatic-cancel">Cancel</Button>
      </div>
    </form>}
    {!open && failure("off")}
    {read.problem && <ProblemAlert problem={read.problem} testId="ai-automatic-read-problem" onRetry={retry} />}
    <p role="status" className="m-0 text-sm text-foreground wrap-anywhere empty:hidden" data-testid="ai-automatic-status">{!open && c.notice}</p>
  </div>;
}

