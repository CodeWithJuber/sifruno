import { useCallback, useEffect, useId, useRef, useState } from "react";
import type { FormEvent } from "react";
import { Link } from "@tanstack/react-router";
import { ChevronRight, CircleAlert, CircleCheck, LoaderCircle, RefreshCw, Send, TriangleAlert } from "lucide-react";
import { Disclosure } from "@/components/disclosure";
import { ProblemAlert } from "@/components/problem-alert";
import { SectionHeader } from "@/components/section-header";
import { SettingRow, SettingRows } from "@/components/setting-row";
import { Button } from "@/components/ui/button";
import { Field, FieldContent, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { Switch } from "@/components/ui/switch";
import { AlertsError, checkedSummary, deliveryLine, findingTone, fixLink, getAlerts, readRoute, saveAlerts, saveRoute, sendingLine, sendTestAlert, statusLine, testRoute, webhookHelp, webhookHow, webhookProblem, webhookState, when, whatFailed, whatIsChecked } from "@/lib/alerts-api";
import type { AlertsState, Finding } from "@/lib/alerts-api";
import { useShell } from "@/shell/context";
import { EmailAlerts } from "@/shell/EmailAlerts";
import type { EmailForm } from "@/shell/EmailAlerts";
import { SavedLine, useRowForm } from "@/shell/SettingsNav";
import { useChange, useRead } from "@/websites/state";

// Settings, Alerts: what needs attention now, with a link to the screen
// that fixes each; what is checked; and where alerts go (one webhook address,
// never shown once saved; by email, EmailAlerts.tsx). Each is a row; its form
// opens on press, one at a time. The wording, the checks and the requests are
// lib/alerts-api.ts; this file is layout.

const linkClass = "inline-flex w-fit items-center gap-1 text-sm text-primary underline-offset-4 hover:underline";

function FixLink({ finding }: { finding: Finding }) {
  const link = fixLink(finding);
  if (!link) return null;
  const inner = <>{link.label}<ChevronRight className="size-4 shrink-0 rtl:rotate-180" aria-hidden="true" /></>;
  const props = { className: linkClass, "data-testid": "alerts-finding-link" };
  switch (link.page) {
    case "server": return <Link to="/server" {...props}>{inner}</Link>;
    case "storage": return <Link to="/server/storage" {...props}>{inner}</Link>;
    case "backups": return <Link to="/server/backups" {...props}>{inner}</Link>;
    case "accounts": return <Link to="/customers/accounts" {...props}>{inner}</Link>;
    case "site-domains": return <Link to="/websites/sites/$accountId/domains" params={{ accountId: link.accountId }} {...props}>{inner}</Link>;
    case "site-backups": return <Link to="/websites/sites/$accountId/backups" params={{ accountId: link.accountId }} {...props}>{inner}</Link>;
    case "site-files": return <Link to="/websites/sites/$accountId/files" params={{ accountId: link.accountId }} {...props}>{inner}</Link>;
    case "site-settings": return <Link to="/websites/sites/$accountId/settings" params={{ accountId: link.accountId }} {...props}>{inner}</Link>;
  }
}

// How urgent a finding is, as Home shows it (findingTone): a problem, or a
// warning that needs a look soon. The icon repeats the words, which a
// screen reader hears first.
function FindingTitle({ finding }: { finding: Finding }) {
  const danger = findingTone(finding) === "danger";
  return <span className="flex min-w-0 items-start gap-2">
    {danger ? <CircleAlert className="mt-0.5 size-4 shrink-0 text-destructive" aria-hidden="true" /> : <TriangleAlert className="mt-0.5 size-4 shrink-0 text-warning" aria-hidden="true" />}
    <span className="min-w-0 font-medium wrap-anywhere"><span className="sr-only">{danger ? "Problem: " : "Warning: "}</span>{finding.title}</span>
  </span>;
}

function NeedsAttention({ state }: { state: AlertsState }) {
  const now = new Date();
  const fine = state.findings.length === 0;
  return <SettingRow title="Right now" testId="alerts-now" state={<span className="flex min-w-0 items-start gap-2 text-foreground" data-testid={fine ? "alerts-fine" : "alerts-summary"}>
    {fine ? <CircleCheck className={`mt-0.5 size-4 shrink-0 ${state.checked_at ? "text-success" : "text-muted-foreground"}`} aria-hidden="true" /> : <CircleAlert className="mt-0.5 size-4 shrink-0 text-destructive" aria-hidden="true" />}
    <span className="min-w-0">{statusLine(state, now)}</span>
  </span>} below={!fine && <ul role="list" className="flex flex-col divide-y divide-border border-t border-border" data-testid="alerts-findings">
    {state.findings.map((f) => <li key={f.key} className="flex min-w-0 flex-col gap-1 py-3 last:pb-0" data-testid="alerts-finding" data-kind={f.kind} data-tone={findingTone(f)}>
      <FindingTitle finding={f} />
      <span className="min-w-0 ps-6 text-sm text-muted-foreground wrap-anywhere">{f.detail}</span>
      <span className="flex flex-wrap items-center gap-x-4 ps-6">
        <span className="text-xs text-muted-foreground" data-testid="alerts-finding-since">Since {when(f.since)}</span>
        <FixLink finding={f} />
      </span>
    </li>)}
  </ul>} />;
}

type Mode = "keep" | "replace" | "remove";

export function AlertsSettings() {
  const ids = useId();
  const { viewer } = useShell();
  const load = useCallback((signal: AbortSignal) => getAlerts({ signal }), []);
  const allowed = viewer.can(readRoute);
  const { data, problem, loading, retry, replace } = useRead<AlertsState>(undefined, load, whatFailed.read, allowed);
  const [enabled, setEnabled] = useState(false);
  const [mode, setMode] = useState<Mode>("keep");
  const [typed, setTyped] = useState("");
  const [shown, setShown] = useState(false);
  const [serverWhy, setServerWhy] = useState<{ why: string; value: string }>();
  const [stale, setStale] = useState(false);
  const change = useChange<"save" | "test">();
  const input = useRef<HTMLInputElement | null>(null);
  // Which row's form is open: the webhook's, or one of those by email.
  const [open, setOpen] = useState<"webhook" | EmailForm>();
  const focus = useRowForm(open === "webhook");
  // The form takes what is saved when it loads and after a save, and a save
  // names that revision: what is read again since (the header's refresh, a
  // test, a save of the email forms) may be another admin's, which must be
  // refused (409) and not replaced.
  const adopt = useRef(true);
  const [made, setMade] = useState<AlertsState>();
  const take = (state: AlertsState) => {
    setMade(state);
    setEnabled(state.enabled);
    setMode("keep");
    setTyped("");
    setShown(false);
    setServerWhy(undefined);
  };
  useEffect(() => {
    if (!data || !adopt.current) return;
    adopt.current = false;
    take(data);
  }, [data]);

  if (!allowed) return null;
  const canSave = viewer.can(saveRoute);
  const canTest = viewer.can(testRoute);
  const entering = Boolean(data) && (mode === "replace" || (mode === "keep" && !data?.webhook_set));
  const value = typed.trim();
  const fieldWhy = (serverWhy && serverWhy.value === value ? serverWhy.why : "") || (shown && entering && value !== "" ? webhookProblem(value) : "");
  // The address sent: only a new one, or "" to remove the saved one.
  const webhook = mode === "remove" ? "" : entering && value !== "" ? value : undefined;
  const dirty = Boolean(data) && (enabled !== data?.enabled || webhook !== undefined);
  // Changed by the person since the form was filled: kept while another row's
  // form is open, until Save or Cancel.
  const touched = Boolean(made) && (enabled !== made?.enabled || webhook !== undefined);
  const begin = () => {
    if (!touched && data) { take(data); setStale(false); change.reset(); }
    setOpen("webhook");
  };
  const cancel = () => {
    if (data) take(data);
    setStale(false); change.reset(); setOpen(undefined);
  };

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (change.busy || !data || !made) return;
    setServerWhy(undefined); setStale(false);
    if (mode === "replace" && value === "") { setShown(true); input.current?.focus(); return; }
    if (webhook) {
      setShown(true);
      if (webhookProblem(webhook)) { input.current?.focus(); return; }
    }
    let refused = false;
    const sentValue = value;
    const ok = await change.run("save", whatFailed.save, async () => {
      try {
        return await saveAlerts(enabled, webhook, made!.revision, viewer.session?.csrf_token ?? "");
      } catch (error) {
        if (error instanceof AlertsError) {
          if (error.field === "webhook") { refused = true; setServerWhy({ why: error.why, value: sentValue }); }
          setStale(error.stale);
        }
        throw error;
      }
    }, (state) => {
      adopt.current = true;
      replace(state);
      return `Saved. ${sendingLine(state)}`;
    });
    if (ok) setOpen(undefined);
    if (!ok && refused) window.requestAnimationFrame(() => input.current?.focus());
  };

  const test = () => {
    if (change.busy) return;
    void change.run("test", whatFailed.test, () => sendTestAlert(viewer.session?.csrf_token ?? ""), (state) => {
      // Keep what is typed; take the new last delivery.
      replace(state);
      return state.last_delivery?.delivered ? "Test alert delivered." : "The test alert was not delivered.";
    });
  };
  const loadSaved = () => { adopt.current = true; change.reset(); setStale(false); retry(); };

  const saveFailure = change.failed("save");
  const testFailure = change.failed("test");
  const last = data?.last_delivery ? deliveryLine(data.last_delivery) : undefined;
  const failed = data?.last_delivery && !last?.ok;
  return <section id="alerts" aria-labelledby="alerts-heading" className="flex scroll-mt-20 flex-col gap-3" data-testid="alerts">
    <SectionHeader id="alerts-heading" title="Alerts" tabIndex={-1} />
    {problem && <ProblemAlert problem={problem} onRetry={retry} retrying={loading} testId="alerts-problem" />}
    {!data && !problem && <div className="flex flex-col gap-3" role="status" aria-label="Loading alerts…"><Skeleton className="h-16 w-full" /><Skeleton className="h-16 w-full" /></div>}
    {data && <SettingRows labelledBy="alerts-heading">
      <NeedsAttention state={data} />
      <SettingRow title="What is checked" state={checkedSummary} below={<Disclosure label="The full list" testId="alerts-checked">
        <ul role="list" className="flex list-disc flex-col gap-1 ps-4">
          {whatIsChecked.map((line) => <li key={line}>{line}</li>)}
        </ul>
      </Disclosure>} />
      <SettingRow title="Webhook" state={<>{webhookState(data)}{touched && open !== "webhook" ? ". Changes not saved." : ""}</>} below={<>
        {open === "webhook" && canSave && <form ref={focus.form} className="flex min-w-0 flex-col gap-4" onSubmit={(event) => void submit(event)} noValidate aria-label="Webhook alerts" data-testid="alerts-form">
          <div className="flex min-w-0 flex-col gap-1">
            <div className="max-w-prose text-sm text-muted-foreground" id={`${ids}-help`}>{webhookHelp}</div>
            <Disclosure label="Where to get one">{webhookHow}</Disclosure>
          </div>
          {data.webhook_set && mode !== "replace" && <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-2" data-testid="alerts-webhook-set">
            {mode === "remove"
              ? <div className="min-w-0 text-sm wrap-anywhere" data-testid="alerts-webhook-removing">The address for <bdi translate="no">{data.webhook_host}</bdi> will be removed when you save.</div>
              : <div className="min-w-0 text-sm wrap-anywhere" data-testid="alerts-webhook-host">Set: <bdi translate="no" className="font-medium">{data.webhook_host}</bdi> (the address is hidden)</div>}
            <div className="flex flex-wrap gap-2">
              {mode === "remove"
                ? <Button type="button" variant="outline" size="sm" disabled={Boolean(change.busy)} onClick={() => setMode("keep")} data-testid="alerts-keep">Keep it</Button>
                : <>
                  <Button type="button" variant="outline" size="sm" disabled={Boolean(change.busy)} onClick={() => { setMode("replace"); setTyped(""); setShown(false); window.requestAnimationFrame(() => input.current?.focus()); }} data-testid="alerts-replace">Replace</Button>
                  <Button type="button" variant="outline" size="sm" disabled={Boolean(change.busy)} onClick={() => setMode("remove")} data-testid="alerts-remove">Remove</Button>
                </>}
            </div>
          </div>}
          {entering && <Field data-invalid={fieldWhy ? true : undefined} className="max-w-xl">
            <FieldLabel htmlFor={`${ids}-webhook`}>{mode === "replace" ? "New webhook address" : "Webhook address"}</FieldLabel>
            <Input ref={input} id={`${ids}-webhook`} type="url" inputMode="url" autoComplete="off" spellCheck={false} dir="ltr" value={typed} disabled={Boolean(change.busy)}
              placeholder="https://" aria-invalid={fieldWhy ? true : undefined}
              aria-describedby={[`${ids}-webhook-hint`, fieldWhy ? `${ids}-webhook-error` : ""].filter(Boolean).join(" ")}
              onChange={(event) => { if (!data.webhook_set && !typed.trim() && event.target.value.trim()) setEnabled(true); setTyped(event.target.value); }} onBlur={() => { if (typed) setShown(true); }} data-testid="alerts-webhook-input" />
            <FieldDescription id={`${ids}-webhook-hint`}>Starts with https://. It is not shown again once saved.</FieldDescription>
            {fieldWhy && <FieldError id={`${ids}-webhook-error`} data-testid="alerts-webhook-error"><span className="sr-only">Error: </span>{fieldWhy}</FieldError>}
            {mode === "replace" && <Button type="button" variant="ghost" size="sm" className="w-fit" disabled={Boolean(change.busy)} onClick={() => { setMode("keep"); setTyped(""); setServerWhy(undefined); }} data-testid="alerts-cancel-replace">Keep the saved address</Button>}
          </Field>}
          <Field orientation="horizontal" className="max-w-xl">
            <Switch id={`${ids}-enabled`} checked={enabled} disabled={Boolean(change.busy)} aria-describedby={`${ids}-enabled-hint`}
              onCheckedChange={(on) => setEnabled(on)} data-testid="alerts-enabled" />
            <FieldContent>
              <FieldLabel htmlFor={`${ids}-enabled`}>Send alerts</FieldLabel>
              <FieldDescription id={`${ids}-enabled-hint`} data-testid="alerts-sending">{sendingLine(data)}</FieldDescription>
            </FieldContent>
          </Field>
          {saveFailure && !serverWhy && <ProblemAlert problem={saveFailure} testId="alerts-save-problem">
            {stale && <Button type="button" variant="outline" size="sm" onClick={loadSaved} data-testid="alerts-load-saved"><RefreshCw aria-hidden="true" />Load what is saved now</Button>}
          </ProblemAlert>}
          <div className="flex flex-wrap items-center gap-2">
            <Button type="submit" disabled={Boolean(change.busy)} focusableWhenDisabled data-testid="alerts-save">
              {change.busy === "save" ? <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" /> : null}{change.busy === "save" ? "Saving…" : "Save"}
            </Button>
            <Button type="button" variant="outline" disabled={Boolean(change.busy)} onClick={cancel} data-testid="cancel-alerts-webhook">Cancel</Button>
          </div>
        </form>}
        <SavedLine testId="alerts-status" saved={Boolean(change.said("save"))} text={change.said("save") || (open === "webhook" && dirty ? "Not saved yet." : "")} />
        {testFailure && <ProblemAlert problem={testFailure} testId="alerts-test-problem" />}
        {last && <div role="status" className="flex min-w-0 items-start gap-2 text-sm" data-testid="alerts-last-delivery" data-delivered={String(last.ok)}>
          {failed && <CircleAlert className="mt-0.5 size-4 shrink-0 text-destructive" aria-hidden="true" />}
          <span className="flex min-w-0 flex-col"><span className={failed ? "font-medium" : "text-muted-foreground"}>{last.headline}</span>{failed && <span className="text-muted-foreground wrap-anywhere">{last.reason}</span>}</span>
        </div>}
      </>}>
        {canTest && data.webhook_set && <Button type="button" variant="ghost" disabled={Boolean(change.busy)} focusableWhenDisabled onClick={test} data-testid="alerts-test">
          {change.busy === "test" ? <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" /> : <Send className="rtl:-scale-x-100" aria-hidden="true" />}{change.busy === "test" ? "Sending…" : "Send a test"}
        </Button>}
        {canSave && open !== "webhook" && <Button ref={focus.button} type="button" variant="outline" onClick={begin} data-testid="change-alerts-webhook">{data.webhook_set ? "Change" : "Set up"}<span className="sr-only"> webhook alerts</span></Button>}
      </SettingRow>
      {canSave && <EmailAlerts onSaved={retry} open={open === "webhook" ? undefined : open} onOpen={setOpen} />}
    </SettingRows>}
  </section>;
}
