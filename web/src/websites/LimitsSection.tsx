import { useEffect, useId, useRef, useState } from "react";
import type { FormEvent } from "react";
import { CircleCheck, LoaderCircle, RotateCcw } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
import { SettingRow } from "@/components/setting-row";
import { useSectionLanding } from "@/hooks/use-section-landing";
import { Button } from "@/components/ui/button";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import {
  changedSentence, changeSiteLimits, defaultReason, defaultsFor, defaultsSentence, draftOf, hasDiskSpeed, limitsAnchor, limitsChange, limitsEffect, limitsInForce, limitsPreview,
  noteLimit, noteProblem, readAccountPlan, readDraft, sameLimits,
} from "@/lib/site-limits";
import type { LimitField, LimitsDraft } from "@/lib/site-limits";
import type { WebsiteDetail } from "@/lib/websites-api";
import { canIncreaseDisk, diskLimitText, diskProblem, increaseDisk } from "@/lib/websites-api";
import type { Announcer } from "./state";
import { useChange, useRead } from "./state";

// The Settings page's rows for the disk limit and for Limits: how many processes, how much memory and how
// much CPU a website may use at one time and how fast it may read and write
// the disk, with the form that changes them.
// The website page shows it to a viewer who may change an account's plan
// (the server's admin). What the form checks, sends and says is in
// lib/site-limits.ts; this file is the layout. The section's id, limitsAnchor,
// is the target of the Overview's link to it.
export interface LimitsSectionProps {
  site: WebsiteDetail;
  // The website as the server now has it, after a change.
  onChanged: (site: WebsiteDetail) => void;
  // Read the website again: after a change whose answer is not a website.
  onReload: () => void;
  announcer: Announcer;
}

// The website's disk limit, and a larger one. Only a plan with a smaller
// limit lowers it.
export function DiskRow({ site, onChanged, onReload, announcer }: LimitsSectionProps) {
  const ids = useId();
  const [open, setOpen] = useState(false);
  const [value, setValue] = useState("");
  const [tried, setTried] = useState(false);
  // The limit the last change set: once a plan changes it, "is … now" is over.
  const [saved, setSaved] = useState<number>();
  const change = useChange<"disk">(announcer);
  const inputRef = useRef<HTMLInputElement>(null);
  const openRef = useRef<HTMLButtonElement>(null);
  const failure = change.failed("disk");
  const reloadable = Boolean(failure && (failure.status === 409 || failure.status === 0 || failure.status >= 500));
  const error = diskProblem(site, value);
  const shown = tried ? error : undefined;
  const busy = change.busy === "disk";
  // The form takes the focus when it opens and gives it back when it closes.
  const was = useRef(false);
  useEffect(() => { if (open) inputRef.current?.focus(); else if (was.current) openRef.current?.focus(); was.current = open; }, [open]);

  const begin = () => { change.reset(); setValue(""); setTried(false); setOpen(true); };
  const save = async (event: FormEvent) => {
    event.preventDefault();
    if (busy || reloadable) return;
    setTried(true);
    if (error) { inputRef.current?.focus(); return; }
    const ok = await change.run("disk", "The disk limit was not increased.", () => increaseDisk(site, value), (next) => {
      onChanged(next);
      setSaved(next.quota_mib);
      return `The disk limit of ${next.domain} is ${diskLimitText(next.quota_mib ?? 0)} now.`;
    });
    if (ok) setOpen(false);
  };

  return <SettingRow id="disk-limit" className="scroll-mt-20" title="Disk limit" testId="site-disk" state={site.quota_mib ? diskLimitText(site.quota_mib) : "None set"} below={<>
    {!open && saved === site.quota_mib && change.said("disk") && <Done text={change.said("disk")} testId="site-disk-outcome" />}
    {open && <form onSubmit={save} noValidate className="flex flex-col gap-4" aria-label={`Increase the disk limit of ${site.domain}`}>
      <Field className="max-w-64" data-invalid={shown ? "true" : undefined}>
        <FieldLabel htmlFor={ids}>New limit, in GB</FieldLabel>
        <Input id={ids} ref={inputRef} inputMode="decimal" autoComplete="off" maxLength={10} value={value} readOnly={busy} disabled={reloadable}
          aria-invalid={shown ? true : undefined} aria-describedby={`${ids}-help`} data-testid="disk-limit"
          onChange={(event) => { setValue(event.target.value); setTried(false); change.reset(); }} />
        {shown ? <FieldError id={`${ids}-help`}>{shown}</FieldError>
          : <FieldDescription id={`${ids}-help`}>More than the {diskLimitText(site.quota_mib ?? 0)} it has now. It cannot be lowered here: only a plan with a smaller disk limit does that.</FieldDescription>}
      </Field>
      {failure && <ProblemAlert testId="disk-problem" problem={failure} {...(reloadable ? { retryLabel: "Reload this website", onReload: () => { change.reset(); setOpen(false); onReload(); } } : {})} />}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" disabled={busy || reloadable} focusableWhenDisabled={busy} data-testid="save-disk">{busy && <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" />}{busy ? "Increasing…" : "Increase disk limit"}</Button>
        <Button type="button" variant="outline" disabled={busy} onClick={() => { change.reset(); setOpen(false); }} data-testid="cancel-disk">Cancel</Button>
      </div>
    </form>}
  </>}>
    {!open && canIncreaseDisk(site) && <Button ref={openRef} variant="outline" onClick={begin} data-testid="change-disk">Increase</Button>}
  </SettingRow>;
}

// What a change did, under its row.
function Done({ text, testId }: { text: string; testId: string }) {
  return <div className="flex items-start gap-2 text-sm text-foreground" data-testid={testId}>
    <CircleCheck className="size-4 shrink-0 translate-y-0.5 text-success" aria-hidden="true" />{text}
  </div>;
}

const fields: { name: LimitField; label: string; hint?: string; mode: "numeric" | "decimal" }[] = [
  { name: "processes", label: "Processes", mode: "numeric" },
  { name: "memory", label: "Memory, in GB", mode: "decimal" },
  { name: "cpu", label: "CPUs", hint: "1 is one CPU's full time; 0.5 is half of it.", mode: "decimal" },
  { name: "speed", label: "Disk speed, in MB a second", hint: "Reading and writing may each go this fast.", mode: "numeric" },
  { name: "operations", label: "Disk operations a second", hint: "Many small files need more of these.", mode: "numeric" },
];
const order: LimitField[] = ["processes", "memory", "cpu", "speed", "operations"];
const diskFields: readonly LimitField[] = ["speed", "operations"];

export function LimitsRow({ site, onChanged, onReload, announcer }: LimitsSectionProps) {
  const ids = useId();
  const change = limitsChange(site);
  const start = site.limits ?? defaultsFor(undefined);
  const [open, setOpen] = useState(false);
  const [draft, setDraft] = useState<LimitsDraft>(() => draftOf(start));
  const [note, setNote] = useState("");
  const [touched, setTouched] = useState<Partial<Record<LimitField, boolean>>>({});
  const [tried, setTried] = useState(false);
  const [unchanged, setUnchanged] = useState(false);
  // The plan name is read when the form opens and sent back unchanged.
  const plan = useRead(undefined, (signal) => readAccountPlan(site.account_id, { signal }), "The website's plan could not be read.", open);
  const c = useChange<"limits">(announcer);
  const headingRef = useRef<HTMLHeadingElement>(null);
  const openRef = useRef<HTMLButtonElement>(null);
  const inputs = useRef<Partial<Record<LimitField | "note", HTMLInputElement | null>>>({});
  // Where focus goes once the form closes: the heading after a change, the
  // button that opened it after Cancel.
  const after = useRef<"heading" | "button" | undefined>(undefined);
  // Pressing one of the form's buttons blurs the field first. Marking the
  // field then would show its message, move the button down and lose the
  // click; the button's own action checks every field anyway.
  const pressing = useRef(false);

  // Arriving from a link to this section: bring it into view, and keep it
  // there while the sections above it load.
  const sectionRef = useRef<HTMLDivElement>(null);
  useSectionLanding(limitsAnchor, sectionRef, headingRef);

  useEffect(() => {
    if (open) { inputs.current.processes?.focus(); return; }
    if (!after.current) return;
    (after.current === "heading" ? headingRef : openRef).current?.focus();
    after.current = undefined;
  }, [open]);

  // A server that does not limit disk speed gets no fields for it.
  const shownFields = fields.filter((f) => hasDiskSpeed(start) || !diskFields.includes(f.name));
  const read = readDraft(draft, start);
  const noteError = noteProblem(note);
  const busy = c.busy === "limits";
  const shown = (name: LimitField) => (touched[name] || tried) ? read.errors[name] : undefined;

  const begin = () => {
    c.reset();
    setDraft(draftOf(start)); setNote(""); setTouched({}); setTried(false); setUnchanged(false);
    setOpen(true);
  };
  const cancel = () => { c.reset(); after.current = "button"; setOpen(false); };
  const edit = (name: LimitField, value: string) => { setDraft((d) => ({ ...d, [name]: value })); setUnchanged(false); };
  const toDefaults = () => { setDraft(draftOf(defaultsFor(start))); setUnchanged(false); setTouched({ processes: true, memory: true, cpu: true, speed: true, operations: true }); };

  const save = async (event: FormEvent) => {
    event.preventDefault();
    if (busy) return;
    setTried(true);
    const wrong = order.find((name) => read.errors[name]);
    if (wrong || noteError) { inputs.current[wrong ?? "note"]?.focus(); return; }
    if (!read.limits || !plan.data) return;
    if (sameLimits(read.limits, site.limits)) { setUnchanged(true); return; }
    const limits = read.limits;
    const name = plan.data.plan;
    let next: WebsiteDetail | undefined;
    const ok = await c.run("limits", "The limits were not changed.",
      async () => { next = await changeSiteLimits(site, name, limits, note); return next; },
      (value) => value?.limits ? changedSentence(site.domain, value.limits) : `The limits of ${site.domain} changed. The page is reading the website again to show them.`);
    if (!ok) return;
    after.current = "heading";
    setOpen(false);
    if (next) onChanged(next); else onReload();
  };

  const failed = c.failed("limits");
  // A refusal whose cause is a page out of date, or an answer that never
  // came, offers a fresh read of the website.
  const reloadable = Boolean(failed && (failed.status === 409 || failed.status === 0 || failed.status >= 500));
  const notice = c.said("limits");

  return <SettingRow ref={sectionRef} id={limitsAnchor} className="scroll-mt-20" title="Limits" headingRef={headingRef} testId="site-limits" data-open={String(open)} data-busy={busy ? "limits" : ""}
    state={<span data-testid="site-limits-state">
      {limitsInForce(site.limits)}{site.limits ? " Shared by its PHP, SFTP sessions and cron jobs." : ""}
      {change.kind === "blocked" && <> <span data-testid="site-limits-blocked">{change.why}</span></>}
    </span>} below={<>
    {notice && !open && <Done text={notice} testId="site-limits-outcome" />}

    {open && <form className="flex flex-col gap-4" onSubmit={save} noValidate
      onPointerDownCapture={(event) => { pressing.current = event.target instanceof Element && event.target.closest("button") !== null; }}
      onClickCapture={() => { pressing.current = false; }} aria-label={`Change the limits of ${site.domain}`} data-testid="site-limits-form">
      <div className="grid gap-4 sm:grid-cols-3">
        {shownFields.map((f) => {
          const error = shown(f.name);
          const describedBy = [f.hint ? `${ids}-${f.name}-hint` : "", error ? `${ids}-${f.name}-error` : ""].filter(Boolean).join(" ") || undefined;
          return <Field key={f.name} data-invalid={error ? "true" : undefined}>
            <FieldLabel htmlFor={`${ids}-${f.name}`}>{f.label}</FieldLabel>
            <Input id={`${ids}-${f.name}`} ref={(el) => { inputs.current[f.name] = el; }}
              type="text" inputMode={f.mode} autoComplete="off" spellCheck={false} maxLength={12}
              value={draft[f.name] ?? ""} readOnly={busy} aria-invalid={error ? true : undefined} aria-describedby={describedBy}
              onChange={(event) => edit(f.name, event.target.value)} onBlur={() => { if (pressing.current) { pressing.current = false; return; } setTouched((t) => ({ ...t, [f.name]: true })); }}
              data-testid={`limits-${f.name}`} />
            {f.hint && <FieldDescription id={`${ids}-${f.name}-hint`}>{f.hint}</FieldDescription>}
            {error && <FieldError id={`${ids}-${f.name}-error`} data-testid={`limits-${f.name}-error`}>{error}</FieldError>}
          </Field>;
        })}
      </div>

      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        <output htmlFor={shownFields.map((f) => `${ids}-${f.name}`).join(" ")} aria-live="off" className="min-w-0 grow basis-64 text-sm font-medium text-foreground" data-testid="limits-preview">
          {limitsPreview(read.limits)}
        </output>
        <Button type="button" variant="ghost" size="sm" disabled={busy} onClick={toDefaults} data-testid="limits-defaults">
          <RotateCcw aria-hidden="true" />Use the defaults
        </Button>
      </div>
      <div className="text-sm text-muted-foreground">{defaultsSentence(start)}</div>

      <Field data-invalid={noteError ? "true" : undefined}>
        <FieldLabel htmlFor={`${ids}-note`}>Why, for the server's history (optional)</FieldLabel>
        <Input id={`${ids}-note`} ref={(el) => { inputs.current.note = el; }} type="text" autoComplete="off" maxLength={noteLimit}
          value={note} readOnly={busy} aria-invalid={noteError ? true : undefined}
          aria-describedby={`${ids}-note-hint${noteError ? ` ${ids}-note-error` : ""}`}
          onChange={(event) => setNote(event.target.value)} data-testid="limits-note" />
        <FieldDescription id={`${ids}-note-hint`}>Left empty, the history says “{defaultReason}”.</FieldDescription>
        {noteError && <FieldError id={`${ids}-note-error`}>{noteError}</FieldError>}
      </Field>

      <div className="text-sm text-foreground" data-testid="limits-effect">{limitsEffect(site)}</div>

      {plan.loading && !plan.data && <div className="text-sm text-muted-foreground" aria-busy="true" data-testid="limits-plan-reading">Reading the website's plan…</div>}
      {plan.problem && !plan.data && <ProblemAlert problem={plan.problem} testId="limits-plan-problem" onRetry={plan.retry} />}
      {unchanged && <div role="status" className="text-sm text-foreground" data-testid="limits-unchanged">These are the limits in force already. Change a field, or cancel.</div>}
      {failed && <ProblemAlert problem={failed} testId="limits-problem" {...(reloadable ? { retryLabel: "Reload this website", onReload: () => { c.reset(); after.current = "heading"; setOpen(false); onReload(); } } : {})} />}

      <div className="flex flex-wrap gap-2">
        <Button type="submit" disabled={busy || !plan.data} focusableWhenDisabled={busy} data-testid="save-limits">
          {busy && <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" />}{busy ? "Saving limits…" : "Save limits"}
        </Button>
        <Button type="button" variant="outline" disabled={busy} onClick={cancel} data-testid="cancel-limits">Cancel</Button>
      </div>
    </form>}
  </>}>
    {change.kind === "ready" && !open && <Button ref={openRef} variant="outline" onClick={begin} data-testid="change-limits">Change<span className="sr-only"> limits</span></Button>}
  </SettingRow>;
}
