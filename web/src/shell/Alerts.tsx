import { useCallback, useEffect, useId, useRef, useState } from "react";
import type { FormEvent } from "react";
import { Link } from "@tanstack/react-router";
import { ChevronRight, CircleAlert, CircleCheck, LoaderCircle, RefreshCw, Send, TriangleAlert } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
import { Button } from "@/components/ui/button";
import { Field, FieldContent, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { Switch } from "@/components/ui/switch";
import { AlertsError, checkMinutes, deliveryLine, findingTone, fixLink, getAlerts, readRoute, saveAlerts, saveRoute, sendingLine, sendTestAlert, statusLine, testRoute, webhookHelp, webhookProblem, when, whatFailed, whatIsChecked } from "@/lib/alerts-api";
import type { AlertsState, Finding } from "@/lib/alerts-api";
import { useShell } from "@/shell/context";
import { EmailAlerts } from "@/shell/EmailAlerts";
import { useChange, useRead } from "@/websites/state";

// Settings, Alerts: what needs attention now, with a link to the screen
// that fixes each; where alerts go (one webhook address, never shown once
// saved; by email, EmailAlerts.tsx); on/off, Save, and a test. The wording, the checks and the
// requests are lib/alerts-api.ts; this file is layout.

const linkClass = "inline-flex w-fit items-center gap-1 text-sm text-primary underline-offset-4 hover:underline";

function FixLink({ finding }: { finding: Finding }) {
  const link = fixLink(finding);
  if (!link) return null;
  const inner = <>{link.label}<ChevronRight className="size-4 shrink-0 rtl:rotate-180" aria-hidden="true" /></>;
  // Under the title, past its icon (ms: the start side in either direction).
  const props = { className: `${linkClass} ms-6`, "data-testid": "alerts-finding-link" };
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
  return <section aria-labelledby="alerts-now-heading" className="flex flex-col gap-3" data-testid="alerts-now">
    <h3 id="alerts-now-heading" className="text-base font-medium">Needs attention now</h3>
    <p className="flex min-w-0 items-start gap-2 text-sm text-foreground" data-testid={fine ? "alerts-fine" : "alerts-summary"}>
      {fine ? <CircleCheck className="mt-0.5 size-4 shrink-0 text-muted-foreground" aria-hidden="true" /> : <CircleAlert className="mt-0.5 size-4 shrink-0 text-destructive" aria-hidden="true" />}
      <span className="min-w-0">{statusLine(state, now)}</span>
    </p>
    {!fine && <ul role="list" className="flex flex-col rounded-lg border border-border" data-testid="alerts-findings">
      {state.findings.map((f) => <li key={f.key} className="flex min-w-0 flex-col gap-1 border-t border-border p-3 first:border-t-0" data-testid="alerts-finding" data-kind={f.kind} data-tone={findingTone(f)}>
        <FindingTitle finding={f} />
        <span className="min-w-0 ps-6 text-sm text-muted-foreground wrap-anywhere">{f.detail}</span>
        <span className="ps-6 text-xs text-muted-foreground" data-testid="alerts-finding-since">Since {when(f.since)}</span>
        <FixLink finding={f} />
      </li>)}
    </ul>}
  </section>;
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
  // The form takes what is saved when it loads and after a save, and a save
  // names that revision: what is read again since (the header's refresh, a
  // test, a save of the email forms) may be another admin's, which must be
  // refused (409) and not replaced.
  const adopt = useRef(true);
  const [revision, setRevision] = useState(0);
  useEffect(() => {
    if (!data || !adopt.current) return;
    adopt.current = false;
    setRevision(data.revision);
    setEnabled(data.enabled);
    setMode("keep");
    setTyped("");
    setShown(false);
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

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (change.busy || !data) return;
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
        return await saveAlerts(enabled, webhook, revision, viewer.session?.csrf_token ?? "");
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
  return <section id="alerts" aria-labelledby="alerts-heading" className="flex scroll-mt-20 flex-col gap-4" data-testid="alerts">
    <div>
      <h2 id="alerts-heading" tabIndex={-1} className="outline-none">Alerts</h2>
      <div className="mt-1 text-sm text-muted-foreground">The panel checks this server every {checkMinutes} minutes and tells you when something needs attention.</div>
    </div>
    {problem && <ProblemAlert problem={problem} onRetry={retry} retrying={loading} testId="alerts-problem" />}
    {!data && !problem && <div className="flex flex-col gap-3" role="status" aria-label="Loading alerts…"><Skeleton className="h-9 w-full max-w-md" /><Skeleton className="h-9 w-full max-w-md" /></div>}
    {data && <>
      <NeedsAttention state={data} />
      <section aria-labelledby="alerts-checked-heading" className="flex flex-col gap-2" data-testid="alerts-checked">
        <h3 id="alerts-checked-heading" className="text-base font-medium">What is checked</h3>
        <ul role="list" className="flex list-disc flex-col gap-1 ps-5 text-sm">
          {whatIsChecked.map((line) => <li key={line}>{line}</li>)}
        </ul>
      </section>
      {canSave && <form className="flex min-w-0 flex-col gap-4" onSubmit={(event) => void submit(event)} noValidate aria-labelledby="alerts-send-heading" data-testid="alerts-form">
        <h3 id="alerts-send-heading" className="text-base font-medium">Send alerts to</h3>
        <p className="max-w-prose text-sm text-muted-foreground" id={`${ids}-help`}>{webhookHelp}</p>
        {data.webhook_set && mode !== "replace" && <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-2" data-testid="alerts-webhook-set">
          {mode === "remove"
            ? <p className="min-w-0 text-sm wrap-anywhere" data-testid="alerts-webhook-removing">The address for <bdi translate="no">{data.webhook_host}</bdi> will be removed when you save.</p>
            : <p className="min-w-0 text-sm wrap-anywhere" data-testid="alerts-webhook-host">Set: <bdi translate="no" className="font-medium">{data.webhook_host}</bdi> (the address is hidden)</p>}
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
            onChange={(event) => setTyped(event.target.value)} onBlur={() => { if (typed) setShown(true); }} data-testid="alerts-webhook-input" />
          <FieldDescription id={`${ids}-webhook-hint`}>An https:// address. Once saved it is not shown again, only its host name.</FieldDescription>
          {fieldWhy && <FieldError id={`${ids}-webhook-error`} data-testid="alerts-webhook-error"><span className="sr-only">Error: </span>{fieldWhy}</FieldError>}
          {mode === "replace" && <Button type="button" variant="ghost" size="sm" className="w-fit" disabled={Boolean(change.busy)} onClick={() => { setMode("keep"); setTyped(""); setServerWhy(undefined); }} data-testid="alerts-cancel-replace">Cancel</Button>}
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
        <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
          <Button type="submit" disabled={Boolean(change.busy)} focusableWhenDisabled data-testid="alerts-save">
            {change.busy === "save" ? <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" /> : null}{change.busy === "save" ? "Saving…" : "Save"}
          </Button>
          <p role="status" className="min-w-0 text-sm wrap-anywhere text-muted-foreground" data-testid="alerts-status">{change.said("save") || (dirty ? "Not saved yet." : "")}</p>
        </div>
      </form>}
      {canTest && <section aria-labelledby="alerts-test-heading" className="flex min-w-0 flex-col gap-3" data-testid="alerts-test-section">
        <h3 id="alerts-test-heading" className="sr-only">Test alert</h3>
        <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
          <Button type="button" variant="outline" disabled={Boolean(change.busy) || !data.webhook_set} focusableWhenDisabled onClick={test} aria-describedby={`${ids}-test-hint`} data-testid="alerts-test">
            {change.busy === "test" ? <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" /> : <Send className="rtl:-scale-x-100" aria-hidden="true" />}{change.busy === "test" ? "Sending…" : "Send a test alert"}
          </Button>
          <p id={`${ids}-test-hint`} className="min-w-0 text-sm text-muted-foreground">{data.webhook_set ? "Sends a message marked as a test to the saved address, whether alerts are on or off." : "Save a webhook address first."}</p>
        </div>
        {testFailure && <ProblemAlert problem={testFailure} testId="alerts-test-problem" />}
        {last && <div role="status" className="flex min-w-0 items-start gap-2 text-sm" data-testid="alerts-last-delivery" data-delivered={String(last.ok)}>
          {last.ok ? <CircleCheck className="mt-0.5 size-4 shrink-0 text-muted-foreground" aria-hidden="true" /> : <CircleAlert className="mt-0.5 size-4 shrink-0 text-destructive" aria-hidden="true" />}
          <span className="flex min-w-0 flex-col"><span className="font-medium">{last.headline}</span><span className="text-muted-foreground wrap-anywhere">{last.reason}</span></span>
        </div>}
      </section>}
      {canSave && <EmailAlerts onSaved={retry} />}
    </>}
  </section>;
}
