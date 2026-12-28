import { useEffect, useId, useRef, useState } from "react";
import type { FormEvent } from "react";
import { CircleCheck, Info, LoaderCircle, Lock, RotateCcw } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
import { useSectionLanding } from "@/hooks/use-section-landing";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import {
  draftOf, editableSet, getPhpSettings, limitOf, lockNote, otherSettings, PhpSettingsApiError, phpSettingRules, phpSettingsChange, phpSettingsRoutes, rangeText,
  readPhpDraft, rowsOf, sameSet, savedSentence, savePhpSettings, sourceText, valueText, whatFailed,
} from "@/lib/php-settings-api";
import type { PhpDraft, PhpSetting, PhpSettingKind, PhpSettingName, PhpSettingRow, PhpSettings } from "@/lib/php-settings-api";
import type { WebsiteDetail } from "@/lib/websites-api";
import { hostLabelStart, onlyYourHostCan, serverWordsForCustomer } from "@/lib/your-host";
import { useShell } from "@/shell/context";
import { AIHelpAutomatic, RaisedByAIHelp } from "./AIHelpAutomatic";
import type { Announcer } from "./state";
import { useChange, useHostName, useRead } from "./state";

// The Settings tab's PHP settings: the six limits PHP applies to this
// website (memory, upload, form post, run time, input time, form fields),
// each with its value, where it came from and what is allowed, then any
// other setting a server move brought. An admin changes the six with the
// form; a customer, and an admin viewing as one, change those the admin
// allows on Settings, up to its limits, and read the rest with who to ask.
// What the form checks, sends and says is in
// lib/php-settings-api.ts; this file is the layout.
export interface PhpSettingsSectionProps {
  site: WebsiteDetail;
  // The website as the page now has it: after a save, with the new revision.
  onChanged: (site: WebsiteDetail) => void;
  // Read the website again: after a refusal whose cause is a page out of date.
  onReload: () => void;
  announcer: Announcer;
}

export const phpSettingsAnchor = "php-settings";

// The same panel as the other Settings sections (WebsitesPage.tsx, panel).
const sectionClass = "rounded-lg border border-border bg-card flex scroll-mt-20 flex-col gap-4 p-4 md:p-6";

export function PhpSettingsSection({ site, onChanged, onReload, announcer }: PhpSettingsSectionProps) {
  const ids = useId();
  const { viewer } = useShell();
  const hostName = useHostName();
  const read = useRead<PhpSettings>(undefined, (signal) => getPhpSettings(site.account_id, { signal }), whatFailed.read);
  const view = read.data;
  // A customer's login, and an admin viewing as one, may change what the
  // server says is open to it; nothing until an admin allows something.
  const customer = viewer.restricted;
  const canSave = viewer.can(phpSettingsRoutes.save) && (!customer || Boolean(view?.editable.length));
  const c = useChange<"save">(announcer);
  const [open, setOpen] = useState(false);
  const [draft, setDraft] = useState<PhpDraft>({});
  const [touched, setTouched] = useState<Partial<Record<PhpSettingName, boolean>>>({});
  const [tried, setTried] = useState(false);
  const [unchanged, setUnchanged] = useState(false);
  // The server's message for each value it refused (HTTP 422), by its row.
  const [refused, setRefused] = useState<PhpDraft>({});
  // The field to focus once the messages are on the page.
  const [focusName, setFocusName] = useState<PhpSettingName>();
  const headingRef = useRef<HTMLHeadingElement>(null);
  const openRef = useRef<HTMLButtonElement>(null);
  const inputs = useRef<Partial<Record<PhpSettingName, HTMLInputElement | null>>>({});
  // Where focus goes once the form closes: the heading after a save or a
  // re-read, the button that opened it after Cancel.
  const after = useRef<"heading" | "button" | undefined>(undefined);
  const lastError = useRef<unknown>(undefined);
  // Pressing one of the form's buttons blurs the field first. Marking the
  // field then would show its message, move the button down and lose the
  // click; the button's own action checks every field anyway.
  const pressing = useRef(false);

  // Arriving from a link to this section (search's "PHP settings"): bring
  // it into view, and keep it there while the sections above it load.
  const sectionRef = useRef<HTMLElement>(null);
  useSectionLanding(phpSettingsAnchor, sectionRef, headingRef);

  // Another change to the website (its PHP version, its limits) moved its
  // revision on: read the settings again, so a save sends the new one.
  const latest = useRef(view);
  latest.current = view;
  const retry = read.retry;
  useEffect(() => { if (latest.current && site.revision > latest.current.revision) retry(); }, [site.revision, retry]);

  useEffect(() => {
    if (open) { inputs.current[phpSettingRules.find((r) => view?.editable.includes(r.name))?.name ?? "memory_limit"]?.focus(); return; }
    if (!after.current) return;
    (after.current === "heading" ? headingRef : openRef).current?.focus();
    after.current = undefined;
    // Only on opening and closing.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);

  useEffect(() => {
    if (!focusName) return;
    inputs.current[focusName]?.focus();
    setFocusName(undefined);
  }, [focusName]);

  const busy = c.busy === "save";
  const change = phpSettingsChange(site.state, customer);
  const checked = view ? readPhpDraft(draft, view) : { settings: [], errors: {} as PhpDraft };
  const serverSaid = (name: PhpSettingName) => { const said = refused[name]; return said && customer ? serverWordsForCustomer(said, hostName) : said; };
  const shown = (name: PhpSettingName) => serverSaid(name) ?? ((touched[name] || tried) ? checked.errors[name] : undefined);

  const begin = () => {
    if (!view) return;
    c.reset();
    setDraft(draftOf(view)); setTouched({}); setTried(false); setUnchanged(false); setRefused({});
    setOpen(true);
  };
  const cancel = () => { c.reset(); setRefused({}); after.current = "button"; setOpen(false); };
  const edit = (name: PhpSettingName, value: string) => {
    setDraft((d) => ({ ...d, [name]: value })); setUnchanged(false);
    setRefused((r) => { if (!(name in r)) return r; const rest = { ...r }; delete rest[name]; return rest; });
  };
  const toDefault = (name: PhpSettingName, label: string) => {
    edit(name, "");
    setTouched((t) => ({ ...t, [name]: true }));
    setFocusName(name);
    announcer.say("php-default", `${label} cleared. It takes effect when you save.`);
  };
  // After a refusal whose cause is the page being out of date, or an
  // answer that never came: read the website and its settings again.
  const rereadAll = () => { retry(); onReload(); };

  const save = async (event: FormEvent) => {
    event.preventDefault();
    if (busy || !view) return;
    setTried(true); setRefused({}); setUnchanged(false);
    const wrong = phpSettingRules.find((r) => checked.errors[r.name]);
    if (wrong) { setFocusName(wrong.name); return; }
    if (sameSet(checked.settings, editableSet(view))) { setUnchanged(true); return; }
    const settings = checked.settings;
    let next: PhpSettings | undefined;
    lastError.current = undefined;
    const ok = await c.run("save", whatFailed.save,
      async () => {
        try { next = await savePhpSettings(site.account_id, settings, view.revision, { memoryLimitMax: view.memory_limit_max, limitsRevision: view.limits_revision }); return next; }
        catch (error) { lastError.current = error; throw error; }
      },
      (value) => savedSentence(site.domain, value));
    if (ok && next) {
      read.replace(next);
      onChanged({ ...site, revision: next.revision });
      after.current = "heading";
      setOpen(false);
      return;
    }
    const error = lastError.current;
    if (!(error instanceof PhpSettingsApiError)) return;
    if (error.status === 409) {
      // The website changed or was busy: show it as it is now.
      rereadAll();
      after.current = "heading";
      setOpen(false);
      return;
    }
    const first = phpSettingRules.find((r) => error.fields[r.name]);
    if (first) { setRefused(error.fields); setFocusName(first.name); }
  };

  const failed = c.failed("save");
  const reloadable = Boolean(failed && (failed.status === 0 || failed.status >= 500));
  const problem = failed && <ProblemAlert problem={failed} testId="php-settings-problem"
    {...(reloadable ? { retryLabel: "Reload this website", onReload: () => { c.reset(); after.current = "heading"; setOpen(false); rereadAll(); } } : {})} />;
  const notice = c.said("save");
  const rows = view ? rowsOf(view) : [];
  const others = view ? otherSettings(view) : [];
  const editableRows = rows.filter((row) => row.editable);
  const fixedRows = rows.filter((row) => !row.editable);
  // In a customer's list, a setting that is not open to it says whose it is.
  const whose = (row: PhpSettingRow) => customer && canSave && !row.editable ? onlyYourHostCan("change this", hostName) : undefined;

  return <section ref={sectionRef} id={phpSettingsAnchor} className={sectionClass} aria-labelledby={`${ids}-heading`} data-testid="php-settings"
    data-mode={!canSave ? "read" : customer ? "customer" : "admin"} data-open={String(open)} data-busy={busy ? "save" : ""} data-revision={view?.revision ?? ""}>
    <h2 id={`${ids}-heading`} ref={headingRef} tabIndex={-1} className="sr-only scroll-mt-24 outline-none">PHP settings</h2>
    <div className="flex flex-wrap items-center justify-between gap-x-6 gap-y-3">
      <div className="flex min-w-0 grow basis-64 flex-col gap-1">
        <h3>PHP settings</h3>
        <div className="text-sm text-muted-foreground">The limits PHP applies to each request to this website.</div>
        {canSave && view && change.kind === "blocked" && <div className="text-sm text-muted-foreground" data-testid="php-settings-blocked">{change.why}</div>}
        {customer && view && <div className="text-sm text-foreground wrap-anywhere" data-testid="php-settings-host">{canSave ? `You can change these up to the limits ${hostName ? hostLabelStart(hostName) : "your host"} set.` : onlyYourHostCan("change these", hostName)}</div>}
      </div>
      {canSave && view && change.kind === "ready" && !open && <Button ref={openRef} variant="outline" onClick={begin} data-testid="change-php-settings">Change PHP settings</Button>}
    </div>

    <Alert variant="info" data-testid="php-settings-note">
      <Info aria-hidden="true" />
      <AlertDescription>
        PHP reads these settings from here. <code translate="no" className="font-mono text-xs">php_value</code> lines in <code translate="no" className="font-mono text-xs">.htaccess</code> and <code translate="no" className="font-mono text-xs">.user.ini</code> files are ignored on this server.
      </AlertDescription>
    </Alert>

    {notice && !open && <div className="flex items-start gap-2 text-sm text-foreground" data-testid="php-settings-outcome">
      <CircleCheck className="size-4 shrink-0 translate-y-0.5 text-success" aria-hidden="true" />{notice}
    </div>}
    {!open && problem}

    {!view && read.loading && <div className="flex flex-col gap-3" aria-busy="true" data-testid="php-settings-reading">
      <span className="sr-only">Reading the PHP settings</span>
      {[0, 1, 2].map((row) => <Skeleton key={row} className="h-10 w-full" />)}
    </div>}
    {read.problem && <ProblemAlert problem={view ? { ...read.problem, next: `${read.problem.next} The list is from the last successful read.` } : read.problem} testId="php-settings-read-problem" onRetry={retry} />}

    {view && !open && <RaisedByAIHelp site={site} view={view} blocked={change.kind === "blocked"} announcer={announcer} onStale={rereadAll}
      onSaved={(next) => { c.reset(); read.replace(next); onChanged({ ...site, revision: next.revision }); }} />}

    {view && !open && <dl className="m-0 flex flex-col divide-y divide-border" data-testid="php-settings-list">
      {rows.map((row) => <SettingLine key={row.rule.name} row={row} memoryLimitMax={view.memory_limit_max} limit={limitOf(view, row.rule.name)} whose={whose(row)} />)}
    </dl>}

    {view && open && <form className="flex flex-col gap-6 border-t border-border pt-4" onSubmit={save} noValidate
      onPointerDownCapture={(event) => { pressing.current = event.target instanceof Element && event.target.closest("button") !== null; }}
      onClickCapture={() => { pressing.current = false; }} aria-label={`Change the PHP settings of ${site.domain}`} data-testid="php-settings-form">
      <div className="text-sm text-muted-foreground">Leave a field empty to keep the value from the move, or PHP's default.</div>
      {editableRows.map(({ rule, setting }) => {
        const error = shown(rule.name);
        const value = draft[rule.name] ?? "";
        const note = setting ? lockNote(setting) : undefined;
        const clearable = setting?.source === "panel" && value !== "";
        const describedBy = [`${ids}-${rule.name}-hint`, note ? `${ids}-${rule.name}-lock` : "", error ? `${ids}-${rule.name}-error` : ""].filter(Boolean).join(" ");
        return <Field key={rule.name} data-invalid={error ? "true" : undefined} data-testid="php-setting-field" data-name={rule.name}>
          <FieldLabel htmlFor={`${ids}-${rule.name}`} className="flex flex-wrap items-baseline gap-x-2">
            {rule.label}<code translate="no" className="font-mono text-xs font-normal text-muted-foreground"><bdi>{rule.name}</bdi></code>
          </FieldLabel>
          <div className="flex flex-wrap items-center gap-2">
            <Input id={`${ids}-${rule.name}`} ref={(el) => { inputs.current[rule.name] = el; }} className="max-w-48 grow basis-32"
              type="text" inputMode={rule.kind === "size" ? "text" : "numeric"} autoComplete="off" autoCapitalize="characters" spellCheck={false} maxLength={12}
              value={value} readOnly={busy} aria-invalid={error ? true : undefined} aria-describedby={describedBy}
              onChange={(event) => edit(rule.name, event.target.value)} onBlur={() => { if (pressing.current) { pressing.current = false; return; } setTouched((t) => ({ ...t, [rule.name]: true })); }}
              data-testid={`php-setting-input-${rule.name}`} />
            {clearable && <Button type="button" variant="ghost" size="sm" disabled={busy} onClick={() => toDefault(rule.name, rule.label)} data-testid={`php-setting-default-${rule.name}`}>
              <RotateCcw aria-hidden="true" />Use PHP's default<span className="sr-only"> for {rule.label}</span>
            </Button>}
          </div>
          <FieldDescription id={`${ids}-${rule.name}-hint`}>
            {rule.about} Allowed: <bdi>{rangeText(rule, view.memory_limit_max, limitOf(view, rule.name))}</bdi>. {nowText(rule.kind, setting, value)}
          </FieldDescription>
          {note && <div id={`${ids}-${rule.name}-lock`} className="flex items-start gap-2 text-sm text-muted-foreground"><Lock className="size-4 shrink-0 translate-y-0.5" aria-hidden="true" />{note}</div>}
          {error && <FieldError id={`${ids}-${rule.name}-error`} className="wrap-anywhere" data-testid={`php-setting-error-${rule.name}`}>{error}</FieldError>}
        </Field>;
      })}
      {fixedRows.length > 0 && <dl className="m-0 flex flex-col divide-y divide-border">
        {fixedRows.map((row) => <SettingLine key={row.rule.name} row={row} memoryLimitMax={view.memory_limit_max} whose={whose(row)} />)}
      </dl>}

      {unchanged && <div role="status" className="text-sm text-foreground" data-testid="php-settings-unchanged">These are the settings in force already. Change a value, or cancel.</div>}
      {problem}

      <div className="flex flex-wrap gap-2">
        <Button type="submit" disabled={busy} focusableWhenDisabled={busy} data-testid="save-php-settings">
          {busy && <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" />}{busy ? "Saving PHP settings…" : "Save PHP settings"}
        </Button>
        <Button type="button" variant="outline" disabled={busy} onClick={cancel} data-testid="cancel-php-settings">Cancel</Button>
      </div>
    </form>}

    {others.length > 0 && <div className="flex flex-col gap-2 border-t border-border pt-4" data-testid="php-settings-others">
      <h4 className="text-sm font-medium text-foreground">Also from the move</h4>
      <div className="text-sm text-muted-foreground">{canSave ? "Settings the move brought that cannot be changed here. They stay as they are." : "Settings the move brought. They stay as they are."}</div>
      <dl className="m-0 flex flex-col divide-y divide-border">
        {others.map((setting) => <OtherLine key={setting.name} setting={setting} />)}
      </dl>
    </div>}

    {view && !open && <AIHelpAutomatic site={site} revision={view.revision} announcer={announcer} />}
  </section>;
}

// What a field holds now, under it.
function nowText(kind: PhpSettingKind, setting: PhpSetting | undefined, draft: string): string {
  if (setting?.source === "panel") return draft === "" ? "Empty: once saved, the website uses the move's value if it brought one, else PHP's default." : `Set here now: ${valueText(kind, setting.value)}.`;
  if (setting) return `Now ${valueText(kind, setting.value)}, from the move. Leave it empty to keep that.`;
  return "Now PHP's default. Leave it empty to keep it.";
}

// One of the six as the list shows it: what it is, its value and where it
// came from, what is allowed (or, in a customer's list, that it is the
// host's), and whether the website's code can change it.
function SettingLine({ row, memoryLimitMax, limit, whose }: { row: PhpSettingRow; memoryLimitMax: string; limit?: string; whose?: string }) {
  const { rule, setting } = row;
  const note = setting ? lockNote(setting) : undefined;
  return <div className="grid gap-x-6 gap-y-1 py-3 first:pt-0 last:pb-0 md:grid-cols-[minmax(0,18rem)_minmax(0,1fr)]" data-testid="php-setting-row"
    data-name={rule.name} data-source={setting?.source ?? "default"} data-locked={String(Boolean(setting?.locked))}>
    <dt className="flex min-w-0 flex-col gap-1">
      <span className="flex flex-wrap items-baseline gap-x-2">
        <span className="text-sm font-medium text-foreground">{rule.label}</span>
        <code translate="no" className="font-mono text-xs wrap-anywhere text-muted-foreground"><bdi>{rule.name}</bdi></code>
      </span>
      <span className="text-xs text-muted-foreground">{rule.about}</span>
    </dt>
    <dd className="m-0 flex min-w-0 flex-col gap-1 text-sm">
      <span className="flex flex-wrap items-center gap-2">
        {setting && <bdi className="font-mono text-foreground tabular-nums" data-testid="php-setting-value">{valueText(rule.kind, setting.value)}</bdi>}
        <Badge variant={setting?.source === "panel" ? "secondary" : "outline"} data-testid="php-setting-source">{sourceText(setting)}</Badge>
      </span>
      {whose
        ? <span className="wrap-anywhere text-muted-foreground" data-testid="php-setting-whose">{whose}</span>
        : <span className="text-muted-foreground" data-testid="php-setting-range">Allowed: <bdi>{rangeText(rule, memoryLimitMax, limit)}</bdi></span>}
      {note && <span className="flex items-start gap-2 text-muted-foreground" data-testid="php-setting-lock"><Lock className="size-4 shrink-0 translate-y-0.5" aria-hidden="true" />{note}</span>}
    </dd>
  </div>;
}

// A moved setting outside the six: its PHP name, its value, and its lock.
function OtherLine({ setting }: { setting: PhpSetting }) {
  const note = lockNote(setting);
  return <div className="grid gap-x-6 gap-y-1 py-2 first:pt-0 last:pb-0 md:grid-cols-[minmax(0,18rem)_minmax(0,1fr)]" data-testid="php-other-row" data-name={setting.name} data-locked={String(setting.locked)}>
    <dt className="min-w-0"><code translate="no" className="font-mono text-xs wrap-anywhere text-foreground"><bdi>{setting.name}</bdi></code></dt>
    <dd className="m-0 flex min-w-0 flex-col gap-1 text-sm">
      <bdi className="font-mono wrap-anywhere text-foreground">{setting.value}</bdi>
      {note && <span className="flex items-start gap-2 text-muted-foreground"><Lock className="size-4 shrink-0 translate-y-0.5" aria-hidden="true" />{note}</span>}
    </dd>
  </div>;
}
