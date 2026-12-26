import { useCallback, useEffect, useId, useRef, useState } from "react";
import type { FormEvent } from "react";
import { CircleAlert, CircleCheck, LoaderCircle, RefreshCw, Send } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
import { Button } from "@/components/ui/button";
import { Field, FieldContent, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { NativeSelect } from "@/components/ui/native-select";
import { Skeleton } from "@/components/ui/skeleton";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { when } from "@/lib/alerts-api";
import { accountProblems, deliveryEntries, emailLine, getAccount, getAlertEmail, maxRecipients, OutmailError, passwordNeeded, readAccountRoute, recipientList, recipientsProblem, removeAccount, saveAccount, saveAlertEmail, securityChoices, sendTest, testHeadline, valuesOf, whatFailed, withSecurity } from "@/lib/outmail-api";
import type { Account, AccountField, AccountValues, AlertEmail, Security, TestResult } from "@/lib/outmail-api";
import { useShell } from "@/shell/context";
import { useChange, useRead } from "@/websites/state";

// Settings, Alerts, by email: the account the panel sends through, a test
// message, and who gets alerts. The wording, the checks and the requests are
// lib/outmail-api.ts; this file is layout. The password is only ever typed:
// it is cleared once saved.

const textFields: readonly { key: keyof AccountValues; field: AccountField; label: string; hint: string; type?: string; autoComplete?: string; ltr?: boolean }[] = [
  { key: "server", field: "server", label: "Server name", hint: "From your mail service, such as smtp.example.com.", ltr: true },
  { key: "port", field: "port", label: "Port", hint: "587 for STARTTLS, 465 for TLS from the start.", ltr: true },
  { key: "username", field: "username", label: "User name", hint: "Often the whole email address.", ltr: true },
  { key: "password", field: "password", label: "Password", hint: "", type: "password", autoComplete: "new-password", ltr: true },
  { key: "fromName", field: "from_name", label: "From name (optional)", hint: "Who the messages show as, such as your business name." },
  { key: "fromAddress", field: "from_address", label: "From address", hint: "An address this account is allowed to send as.", ltr: true },
];

function Outcome({ result, headline, testId }: { result: { delivered: boolean; reason: string; technical: string; next?: string }; headline: string; testId: string }) {
  return <div role="status" className="flex min-w-0 items-start gap-2 text-sm" data-testid={testId} data-delivered={String(result.delivered)}>
    {result.delivered ? <CircleCheck className="mt-0.5 size-4 shrink-0 text-muted-foreground" aria-hidden="true" /> : <CircleAlert className="mt-0.5 size-4 shrink-0 text-destructive" aria-hidden="true" />}
    <div className="flex min-w-0 flex-col gap-1">
      <span className="font-medium wrap-anywhere">{headline}</span>
      {result.reason && <span className="text-muted-foreground wrap-anywhere">{result.reason}</span>}
      {result.next && <span className="text-muted-foreground">{result.next}</span>}
      {result.technical && <details>
        <summary className="w-fit cursor-pointer text-muted-foreground underline-offset-4 hover:text-foreground hover:underline">Technical details</summary>
        <div translate="no" dir="ltr" className="mt-2 rounded-lg border border-border bg-card p-3 font-mono text-xs wrap-anywhere whitespace-pre-wrap">{result.technical}</div>
      </details>}
    </div>
  </div>;
}

type Form = "save" | "remove" | "test" | "recipients";

const spinner = <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" />;

// onSaved tells Alerts to read again: its own lines say whether email is on.
export function EmailAlerts({ onSaved }: { onSaved: () => void }) {
  const ids = useId();
  const { viewer } = useShell();
  const allowed = viewer.can(readAccountRoute);
  const loadAccount = useCallback((signal: AbortSignal) => getAccount({ signal }), []);
  const loadEmail = useCallback((signal: AbortSignal) => getAlertEmail({ signal }), []);
  const account = useRead<Account>(undefined, loadAccount, whatFailed.read, allowed);
  const email = useRead<AlertEmail>(undefined, loadEmail, whatFailed.read, allowed);

  // made and list are what each form was filled from. The header's refresh
  // reads again and leaves a changed form alone, so a save names the revision
  // it was made from, and another admin's save in between is refused (409)
  // instead of replaced.
  const [made, setMade] = useState<Account>();
  const [list, setList] = useState<AlertEmail>();
  const [values, setValues] = useState<AccountValues>();
  const [problems, setProblems] = useState<Partial<Record<AccountField, string>>>({});
  const [removing, setRemoving] = useState(false);
  const [to, setTo] = useState<string>();
  const [result, setResult] = useState<TestResult>();
  const [typed, setTyped] = useState("");
  const [enabled, setEnabled] = useState(false);
  const [why, setWhy] = useState("");
  const [stale, setStale] = useState(false);
  const change = useChange<Form>();
  const csrf = viewer.session?.csrf_token ?? "";

  // Each form takes what is saved when it loads, after its own save, and on
  // a refresh while nothing in it was changed.
  const adoptAccount = useRef(true);
  const adoptEmail = useRef(true);
  const accountChanged = Boolean(made && values && JSON.stringify(values) !== JSON.stringify(valuesOf(made)));
  const listChanged = Boolean(list && (typed !== list.recipients.join("\n") || enabled !== list.enabled));
  useEffect(() => {
    if (!account.data || (!adoptAccount.current && accountChanged)) return;
    adoptAccount.current = false;
    setMade(account.data); setValues(valuesOf(account.data)); setProblems({}); setRemoving(false);
  }, [account.data]);
  useEffect(() => {
    if (!email.data || (!adoptEmail.current && listChanged)) return;
    adoptEmail.current = false;
    setList(email.data);
    setTyped(email.data.recipients.join("\n")); setEnabled(email.data.enabled); setWhy("");
  }, [email.data]);

  if (!allowed) return null;
  const saved = account.data;
  // After a 409, only the form that was refused: the other keeps its changes.
  const loadSaved = (name: Form) => {
    if (name === "recipients") { adoptEmail.current = true; email.retry(); } else { adoptAccount.current = true; account.retry(); }
    change.reset(); setStale(false);
  };
  const noted = async <T,>(work: () => Promise<T>): Promise<T> => {
    try { return await work(); } catch (error) {
      if (error instanceof OutmailError) {
        setStale(error.stale);
        if (error.field === "recipients") setWhy(error.why);
        else if (error.field) setProblems({ [error.field]: error.why });
      }
      throw error;
    }
  };

  const submitAccount = (event: FormEvent) => {
    event.preventDefault();
    if (change.busy || !made || !values) return;
    const found = accountProblems(values, made);
    setProblems(found); setStale(false);
    const first = Object.keys(found)[0];
    if (first) { document.getElementById(`${ids}-${first}`)?.focus(); return; }
    void change.run("save", whatFailed.save, () => noted(() => saveAccount(values, made.revision, csrf)), (state) => {
      adoptAccount.current = true;
      account.replace(state);
      email.retry(); // what happens to an alert that was not sent
      setResult(undefined);
      onSaved();
      return "Saved. Send a test to check that it works.";
    });
  };
  const remove = () => {
    if (change.busy || !made) return;
    void change.run("remove", whatFailed.remove, () => noted(() => removeAccount(made.revision, csrf)), (state) => {
      adoptAccount.current = true;
      account.replace(state);
      email.retry();
      setResult(undefined);
      onSaved();
      return "The account and its password were removed.";
    });
  };
  const test = (event: FormEvent) => {
    event.preventDefault();
    const address = (to ?? email.data?.recipients[0] ?? "").trim();
    if (change.busy) return;
    setResult(undefined);
    void change.run("test", whatFailed.test, () => noted(() => sendTest(address, csrf)), (answer) => {
      setResult(answer);
      return "";
    });
  };
  const submitRecipients = (event: FormEvent) => {
    event.preventDefault();
    if (change.busy || !list) return;
    const addresses = recipientList(typed);
    const wrong = recipientsProblem(addresses, enabled);
    setWhy(wrong); setStale(false);
    if (wrong) { document.getElementById(`${ids}-recipients`)?.focus(); return; }
    void change.run("recipients", whatFailed.recipients, () => noted(() => saveAlertEmail(enabled, addresses, list.revision, csrf)), (next) => {
      adoptEmail.current = true;
      email.replace(next);
      onSaved();
      return `Saved. ${emailLine(next, next.account_set)}`;
    });
  };

  const busy = Boolean(change.busy);
  const problem = account.problem ?? email.problem;
  const failure = (name: Form) => {
    const failed = change.failed(name);
    return failed && <ProblemAlert problem={failed} testId={`email-${name}-problem`}>
      {stale && <Button type="button" variant="outline" size="sm" onClick={() => loadSaved(name)}><RefreshCw aria-hidden="true" />Load what is saved now</Button>}
    </ProblemAlert>;
  };
  const testTo = to ?? email.data?.recipients[0] ?? "";

  return <section aria-labelledby={`${ids}-heading`} className="flex min-w-0 flex-col gap-6" data-testid="email-alerts">
    <div className="flex flex-col gap-1">
      <h3 id={`${ids}-heading`} className="text-base font-medium">Send alerts by email</h3>
      <p className="max-w-prose text-sm text-muted-foreground">The panel sends through an email account you already have. It works beside a webhook, and either can be used alone.</p>
    </div>
    {problem && <ProblemAlert problem={problem} onRetry={() => { account.retry(); email.retry(); }} retrying={account.loading || email.loading} testId="email-problem" />}
    {(!values || !email.data) && !problem && <div role="status" aria-label="Loading email…"><Skeleton className="h-9 w-full max-w-md" /></div>}

    {made && values && <form className="flex min-w-0 max-w-xl flex-col gap-4" onSubmit={submitAccount} noValidate aria-labelledby={`${ids}-account`} data-testid="email-account">
      <h4 id={`${ids}-account`} className="text-sm font-medium">Outgoing email account</h4>
      <FieldGroup className="gap-4">
        <Field>
          <FieldLabel htmlFor={`${ids}-security`}>Encryption</FieldLabel>
          <NativeSelect id={`${ids}-security`} value={values.security} disabled={busy} onChange={(event) => setValues(withSecurity(values, event.target.value as Security))} data-testid="email-security">
            {securityChoices.map((c) => <option key={c.value} value={c.value}>{c.label}</option>)}
          </NativeSelect>
        </Field>
        {textFields.map((f) => {
          const wrong = problems[f.field];
          const hint = f.key !== "password" ? f.hint : !made.password_saved ? "It is saved on this server and never shown again."
            : passwordNeeded(values, made) ? "Needed again, because the server name or user name changed." : "A password is saved. Leave this empty to keep it.";
          return <Field key={f.key} data-invalid={wrong ? true : undefined}>
            <FieldLabel htmlFor={`${ids}-${f.field}`}>{f.label}</FieldLabel>
            <Input id={`${ids}-${f.field}`} type={f.type ?? "text"} inputMode={f.key === "port" ? "numeric" : undefined} autoComplete={f.autoComplete ?? "off"} spellCheck={false}
              dir={f.ltr ? "ltr" : "auto"} value={values[f.key]} disabled={busy} aria-invalid={wrong ? true : undefined}
              aria-describedby={wrong ? `${ids}-${f.field}-hint ${ids}-${f.field}-error` : `${ids}-${f.field}-hint`}
              onChange={(event) => { setValues({ ...values, [f.key]: event.target.value }); setProblems({ ...problems, [f.field]: undefined }); }} data-testid={`email-${f.field}`} />
            <FieldDescription id={`${ids}-${f.field}-hint`}>{hint}</FieldDescription>
            {wrong && <FieldError id={`${ids}-${f.field}-error`} data-testid={`email-${f.field}-error`}><span className="sr-only">Error: </span>{wrong}</FieldError>}
          </Field>;
        })}
      </FieldGroup>
      {failure("save")}
      {failure("remove")}
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        <Button type="submit" disabled={busy} focusableWhenDisabled data-testid="email-save">{change.busy === "save" ? spinner : null}{change.busy === "save" ? "Saving…" : "Save account"}</Button>
        {made.set && !removing && <Button type="button" variant="outline" disabled={busy} onClick={() => setRemoving(true)} data-testid="email-remove">Remove account</Button>}
        {made.set && removing && <>
          <Button type="button" variant="destructive" disabled={busy} focusableWhenDisabled onClick={remove} data-testid="email-remove-confirm">{change.busy === "remove" ? spinner : null}Remove it and its password</Button>
          <Button type="button" variant="outline" disabled={busy} onClick={() => setRemoving(false)}>Keep it</Button>
        </>}
        <p role="status" className="min-w-0 text-sm wrap-anywhere text-muted-foreground" data-testid="email-account-status">{change.said("save") || change.said("remove")}</p>
      </div>
    </form>}

    {saved?.set && <form className="flex min-w-0 max-w-xl flex-col gap-3" onSubmit={test} noValidate data-testid="email-test">
      <Field>
        <FieldLabel htmlFor={`${ids}-to`}>Send a test email to</FieldLabel>
        <Input id={`${ids}-to`} type="email" autoComplete="off" spellCheck={false} dir="ltr" value={testTo} disabled={busy} aria-describedby={`${ids}-to-hint`} onChange={(event) => setTo(event.target.value)} data-testid="email-test-to" />
        <FieldDescription id={`${ids}-to-hint`}>Uses the saved account. Save your changes first.</FieldDescription>
      </Field>
      <Button type="submit" variant="outline" className="w-fit" disabled={busy || !testTo.trim()} focusableWhenDisabled data-testid="email-test-send">
        {change.busy === "test" ? spinner : <Send className="rtl:-scale-x-100" aria-hidden="true" />}{change.busy === "test" ? "Sending…" : "Send a test email"}
      </Button>
      {failure("test")}
      {result && <Outcome result={result} headline={testHeadline(result)} testId="email-test-result" />}
    </form>}

    {email.data && <form className="flex min-w-0 max-w-xl flex-col gap-3" onSubmit={submitRecipients} noValidate aria-labelledby={`${ids}-who`} data-testid="email-recipients-form">
      <h4 id={`${ids}-who`} className="text-sm font-medium">Who gets alerts by email</h4>
      <Field data-invalid={why ? true : undefined}>
        <FieldLabel htmlFor={`${ids}-recipients`}>Email addresses</FieldLabel>
        <Textarea id={`${ids}-recipients`} rows={3} dir="ltr" spellCheck={false} value={typed} disabled={busy} aria-invalid={why ? true : undefined}
          aria-describedby={why ? `${ids}-recipients-hint ${ids}-recipients-error` : `${ids}-recipients-hint`}
          onChange={(event) => { setTyped(event.target.value); setWhy(""); }} data-testid="email-recipients" />
        <FieldDescription id={`${ids}-recipients-hint`}>One a line, at most {maxRecipients}.</FieldDescription>
        {why && <FieldError id={`${ids}-recipients-error`} data-testid="email-recipients-error"><span className="sr-only">Error: </span>{why}</FieldError>}
      </Field>
      <Field orientation="horizontal">
        <Switch id={`${ids}-enabled`} checked={enabled} disabled={busy} aria-describedby={`${ids}-enabled-hint`} onCheckedChange={(on) => setEnabled(on)} data-testid="email-enabled" />
        <FieldContent>
          <FieldLabel htmlFor={`${ids}-enabled`}>Email alerts</FieldLabel>
          <FieldDescription id={`${ids}-enabled-hint`} data-testid="email-sending">{emailLine(email.data, saved?.set ?? email.data.account_set)}</FieldDescription>
        </FieldContent>
      </Field>
      {failure("recipients")}
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        <Button type="submit" disabled={busy} focusableWhenDisabled data-testid="email-recipients-save">{change.busy === "recipients" ? spinner : null}{change.busy === "recipients" ? "Saving…" : "Save addresses"}</Button>
        <p role="status" className="min-w-0 text-sm wrap-anywhere text-muted-foreground">{change.said("recipients")}</p>
      </div>
      {deliveryEntries(email.data.deliveries, when).map((entry) => <Outcome key={entry.headline} result={entry} headline={entry.headline} testId="email-last-delivery" />)}
    </form>}
  </section>;
}
