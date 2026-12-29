import { useEffect, useId, useRef, useState } from "react";
import type { FormEvent } from "react";
import { CircleCheck, LoaderCircle, RotateCcw } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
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
import { diskProblem, increaseDisk, maxDiskMiB } from "@/lib/websites-api";
import type { Announcer } from "./state";
import { useChange, useRead } from "./state";

// The Settings tab's Limits: how many processes, how much memory and how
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

// The same panel as the other Settings sections (WebsitesPage.tsx, panel).
const sectionClass = "rounded-lg border border-border bg-card flex scroll-mt-20 flex-col gap-4 p-4 md:p-6";

export function DiskSection({ site, onChanged, onReload, announcer }: LimitsSectionProps) {
  const ids = useId();
  const [value, setValue] = useState("");
  const change = useChange<"disk">(announcer);
  const failure = change.failed("disk");
  const reloadable = failure && (failure.status === 409 || failure.status === 0 || failure.status >= 500);
  const error = diskProblem(site, value);
  const busy = change.busy === "disk";

  const save = async (event: FormEvent) => {
    event.preventDefault();
    if (busy || error || reloadable) return;
    await change.run("disk", "The disk limit was not increased.", () => increaseDisk(site, value), next => {
      onChanged(next);
      return `The disk limit for ${next.domain} increased to ${next.quota_mib} MiB.`;
    });
  };

  return <section className={sectionClass} aria-labelledby={`${ids}-heading`} data-testid="site-disk">
    <div className="flex flex-col gap-1">
      <h3 id={`${ids}-heading`}>Disk space</h3>
      <p className="text-sm text-muted-foreground">Current limit: {site.quota_mib} MiB. You can increase this limit here. Only a plan with a smaller disk limit lowers it.</p>
    </div>
    <form onSubmit={save} className="flex flex-col gap-3">
      <Field className="max-w-sm">
        <FieldLabel htmlFor={ids}>New total limit (MiB)</FieldLabel>
        <Input id={ids} inputMode="numeric" required value={value} disabled={busy || reloadable}
          aria-invalid={Boolean(value && error)} aria-describedby={`${ids}-help`}
          onChange={event => { setValue(event.target.value); change.reset(); }} />
        {value && error ? <FieldError id={`${ids}-help`}>{error}</FieldError>
          : <FieldDescription id={`${ids}-help`}>1024 MiB = 1 GiB. Maximum: {maxDiskMiB} MiB.</FieldDescription>}
      </Field>
      <Button type="submit" className="w-fit" disabled={busy || Boolean(error) || reloadable}>{busy ? "Increasing…" : "Increase disk limit"}</Button>
    </form>
    {failure && <ProblemAlert testId="disk-problem" problem={failure} {...(reloadable ? { retryLabel: "Reload this website", onReload: () => { change.reset(); setValue(""); onReload(); } } : {})} />}
  </section>;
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

export function LimitsSection({ site, onChanged, onReload, announcer }: LimitsSectionProps) {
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
  const sectionRef = useRef<HTMLElement>(null);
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

  return <section ref={sectionRef} id={limitsAnchor} className={sectionClass} aria-labelledby={`${ids}-heading`} data-testid="site-limits" data-open={String(open)} data-busy={busy ? "limits" : ""}>
    <h2 id={`${ids}-heading`} ref={headingRef} tabIndex={-1} className="sr-only scroll-mt-24 outline-none">Limits</h2>
    <div className="flex flex-wrap items-center justify-between gap-x-6 gap-y-3">
      <div className="flex min-w-0 grow basis-64 flex-col gap-1">
        <h3>Limits</h3>
        <div className="text-sm text-muted-foreground" data-testid="site-limits-state">
          {limitsInForce(site.limits)}{site.limits ? " Shared by its PHP, SFTP sessions and cron jobs." : ""}
          {change.kind === "blocked" && <> <span data-testid="site-limits-blocked">{change.why}</span></>}
        </div>
      </div>
      {change.kind === "ready" && !open && <Button ref={openRef} variant="outline" onClick={begin} data-testid="change-limits">Change limits</Button>}
    </div>

    {notice && !open && <div className="flex items-start gap-2 text-sm text-foreground" data-testid="site-limits-outcome">
      <CircleCheck className="size-4 shrink-0 translate-y-0.5 text-success" aria-hidden="true" />{notice}
    </div>}

    {open && <form className="flex flex-col gap-4 border-t border-border pt-4" onSubmit={save} noValidate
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
      <div className="-mt-2 text-sm text-muted-foreground">{defaultsSentence(start)}</div>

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
  </section>;
}
