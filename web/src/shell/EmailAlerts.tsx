import { useCallback, useEffect, useId, useRef, useState } from "react";
import type { FormEvent } from "react";
import { LoaderCircle, RefreshCw, Send } from "lucide-react";
import { EmailOutcome } from "@/components/email-outcome";
import { ProblemAlert } from "@/components/problem-alert";
import { SettingRow } from "@/components/setting-row";
import { Button } from "@/components/ui/button";
import { Field, FieldContent, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { NativeSelect } from "@/components/ui/native-select";
import { Skeleton } from "@/components/ui/skeleton";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { when } from "@/lib/alerts-api";
import { accountProblems, accountState, deliveryEntries, emailLine, getAccount, getAlertEmail, maxRecipients, OutmailError, passwordNeeded, readAccountRoute, recipientList, recipientsState, recipientsProblem, removeAccount, saveAccount, saveAlertEmail, securityChoices, sendTest, testHeadline, valuesOf, whatFailed, withSecurity } from "@/lib/outmail-api";
import type { Account, AccountField, AccountValues, AlertEmail, Security, TestResult } from "@/lib/outmail-api";
import { useShell } from "@/shell/context";
import { CronEmails, CustomerEmails, PasswordEmails } from "@/shell/CustomerEmails";
import { SavedLine, useRowForm } from "@/shell/SettingsNav";
import { useChange, useRead } from "@/websites/state";

// Settings, Alerts, by email: the account the panel sends through (with a
// test message), who gets alerts, and customers (CustomerEmails.tsx: disk
// space and failed cron jobs). The
// wording, the checks and the requests are lib/outmail-api.ts; this file is
// layout. The password is only ever typed: it is cleared once saved.

const textFields: readonly { key: keyof AccountValues; field: AccountField; label: string; hint: string; type?: string; autoComplete?: string; ltr?: boolean }[] = [
  { key: "server", field: "server", label: "Server name", hint: "From your mail service, such as smtp.example.com.", ltr: true },
  { key: "port", field: "port", label: "Port", hint: "587 for STARTTLS, 465 for TLS from the start.", ltr: true },
  { key: "username", field: "username", label: "User name", hint: "Often the whole email address.", ltr: true },
  { key: "password", field: "password", label: "Password", hint: "", type: "password", autoComplete: "new-password", ltr: true },
  { key: "fromName", field: "from_name", label: "From name (optional)", hint: "Who the messages show as, such as your business name." },
  { key: "fromAddress", field: "from_address", label: "From address", hint: "An address this account is allowed to send as.", ltr: true },
];

type Form = "save" | "remove" | "test" | "recipients";

const spinner = <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" />;

export type EmailForm = "account" | "test" | "recipients" | "customers" | "cron" | "password";

// onSaved tells Alerts to read again: its own lines say whether email is on.
// open says which form of the section is open; onOpen opens one or closes
// them all. What is typed in a closed form is kept until Save or Cancel.
export function EmailAlerts({ onSaved, open, onOpen }: { onSaved: () => void; open?: EmailForm; onOpen: (form: EmailForm | undefined) => void }) {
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
  const accountFocus = useRowForm(open === "account");
  const testFocus = useRowForm(open === "test");
  const recipientsFocus = useRowForm(open === "recipients");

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
    }).then((ok) => { if (ok) onOpen(undefined); });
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
    }).then((ok) => { if (ok) onOpen(undefined); });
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
    }).then((ok) => { if (ok) onOpen(undefined); });
  };

  const busy = Boolean(change.busy);
  const cancelAccount = () => {
    if (account.data) { setMade(account.data); setValues(valuesOf(account.data)); }
    setProblems({}); setRemoving(false); setStale(false); change.reset(); onOpen(undefined);
  };
  const cancelRecipients = () => {
    if (email.data) { setList(email.data); setTyped(email.data.recipients.join("\n")); setEnabled(email.data.enabled); }
    setWhy(""); setStale(false); change.reset(); onOpen(undefined);
  };
  const problem = account.problem ?? email.problem;
  const failure = (name: Form) => {
    const failed = change.failed(name);
    return failed && <ProblemAlert problem={failed} testId={`email-${name}-problem`}>
      {stale && <Button type="button" variant="outline" size="sm" onClick={() => loadSaved(name)}><RefreshCw aria-hidden="true" />Load what is saved now</Button>}
    </ProblemAlert>;
  };
  const testTo = to ?? email.data?.recipients[0] ?? "";
  const entries = email.data ? deliveryEntries(email.data.deliveries, when) : [];

  return <div className="divide-y divide-border" data-testid="email-alerts">
    {(problem || !values || !email.data) && <div className="flex flex-col gap-3 py-4">
      {problem ? <ProblemAlert problem={problem} onRetry={() => { account.retry(); email.retry(); }} retrying={account.loading || email.loading} testId="email-problem" />
        : <div role="status" aria-label="Loading email…"><Skeleton className="h-12 w-full" /></div>}
    </div>}

    {made && values && <SettingRow title="Email account" state={<>{accountState(saved ?? made)}{accountChanged && open !== "account" ? ". Changes not saved." : ""}</>} below={<>
      {open === "account" && <form ref={accountFocus.form} className="flex min-w-0 max-w-xl flex-col gap-4" onSubmit={submitAccount} noValidate aria-label="Outgoing email account" data-testid="email-account">
        <div className="text-sm text-muted-foreground">An account you already have. The panel sends through it.</div>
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
        <div className="flex flex-wrap items-center gap-2">
          <Button type="submit" disabled={busy} focusableWhenDisabled data-testid="email-save">{change.busy === "save" ? spinner : null}{change.busy === "save" ? "Saving…" : "Save account"}</Button>
          <Button type="button" variant="outline" disabled={busy} onClick={cancelAccount} data-testid="cancel-alerts-email-account">Cancel</Button>
          {made.set && !removing && <Button type="button" variant="ghost" className="text-destructive" disabled={busy} onClick={() => setRemoving(true)} data-testid="email-remove">Remove account</Button>}
          {made.set && removing && <>
            <Button type="button" variant="destructive" disabled={busy} focusableWhenDisabled onClick={remove} data-testid="email-remove-confirm">{change.busy === "remove" ? spinner : null}Remove it and its password</Button>
            <Button type="button" variant="outline" disabled={busy} onClick={() => setRemoving(false)}>Keep it</Button>
          </>}
        </div>
      </form>}
      <SavedLine testId="email-account-status" text={change.said("save") || change.said("remove")} />
      {open === "test" && saved?.set && <form ref={testFocus.form} className="flex min-w-0 max-w-xl flex-col gap-3" onSubmit={test} noValidate data-testid="email-test">
        <Field>
          <FieldLabel htmlFor={`${ids}-to`}>Send a test email to</FieldLabel>
          <Input id={`${ids}-to`} type="email" autoComplete="off" spellCheck={false} dir="ltr" value={testTo} disabled={busy} aria-describedby={accountChanged ? `${ids}-to-hint` : undefined} onChange={(event) => setTo(event.target.value)} data-testid="email-test-to" />
          {accountChanged && <FieldDescription id={`${ids}-to-hint`}>Sent with the account that is saved, not with your changes. Save those first to test them.</FieldDescription>}
        </Field>
        <div className="flex flex-wrap items-center gap-2">
          <Button type="submit" disabled={busy || !testTo.trim()} focusableWhenDisabled data-testid="email-test-send">
            {change.busy === "test" ? spinner : <Send className="rtl:-scale-x-100" aria-hidden="true" />}{change.busy === "test" ? "Sending…" : "Send the test"}
          </Button>
          <Button type="button" variant="outline" disabled={busy} onClick={() => { change.reset(); setResult(undefined); onOpen(undefined); }} data-testid="cancel-alerts-email-test">Close</Button>
        </div>
        {failure("test")}
        {result && <EmailOutcome result={result} headline={testHeadline(result)} testId="email-test-result" />}
      </form>}
    </>}>
      {saved?.set && open !== "test" && <Button ref={testFocus.button} type="button" variant="ghost" onClick={() => { change.reset(); setResult(undefined); onOpen("test"); }} data-testid="open-alerts-email-test"><Send className="rtl:-scale-x-100" aria-hidden="true" />Send a test</Button>}
      {open !== "account" && <Button ref={accountFocus.button} type="button" variant="outline" onClick={() => { if (!accountChanged) { change.reset(); setStale(false); } onOpen("account"); }} data-testid="change-alerts-email-account">{made.set ? "Change" : "Set up"}<span className="sr-only"> email account</span></Button>}
    </SettingRow>}

    {email.data && <SettingRow title="Alerts by email" state={<span data-testid="email-sending">{recipientsState(email.data, saved?.set ?? email.data.account_set)}{listChanged && open !== "recipients" ? ". Changes not saved." : ""}</span>} below={<>
      {open === "recipients" && <form ref={recipientsFocus.form} className="flex min-w-0 max-w-xl flex-col gap-3" onSubmit={submitRecipients} noValidate aria-label="Who gets alerts by email" data-testid="email-recipients-form">
        <Field data-invalid={why ? true : undefined}>
          <FieldLabel htmlFor={`${ids}-recipients`}>Email addresses</FieldLabel>
          <Textarea id={`${ids}-recipients`} rows={3} dir="ltr" spellCheck={false} value={typed} disabled={busy} aria-invalid={why ? true : undefined}
            aria-describedby={why ? `${ids}-recipients-hint ${ids}-recipients-error` : `${ids}-recipients-hint`}
            onChange={(event) => { if (list?.recipients.length === 0 && !typed.trim() && event.target.value.trim()) setEnabled(true); setTyped(event.target.value); setWhy(""); }} data-testid="email-recipients" />
          <FieldDescription id={`${ids}-recipients-hint`}>One a line, at most {maxRecipients}.</FieldDescription>
          {why && <FieldError id={`${ids}-recipients-error`} data-testid="email-recipients-error"><span className="sr-only">Error: </span>{why}</FieldError>}
        </Field>
        <Field orientation="horizontal">
          <Switch id={`${ids}-enabled`} checked={enabled} disabled={busy} onCheckedChange={(on) => setEnabled(on)} data-testid="email-enabled" />
          <FieldContent>
            <FieldLabel htmlFor={`${ids}-enabled`}>Email alerts</FieldLabel>
            {!(saved?.set ?? email.data.account_set) && <FieldDescription>{emailLine(email.data, false)}</FieldDescription>}
          </FieldContent>
        </Field>
        {failure("recipients")}
        <div className="flex flex-wrap items-center gap-2">
          <Button type="submit" disabled={busy} focusableWhenDisabled data-testid="email-recipients-save">{change.busy === "recipients" ? spinner : null}{change.busy === "recipients" ? "Saving…" : "Save addresses"}</Button>
          <Button type="button" variant="outline" disabled={busy} onClick={cancelRecipients} data-testid="cancel-alerts-recipients">Cancel</Button>
        </div>
      </form>}
      <SavedLine text={change.said("recipients")} />
      {entries.map((entry) => entry.delivered
        ? <div key={entry.headline} role="status" className="text-sm text-muted-foreground wrap-anywhere" data-testid="email-last-delivery" data-delivered="true">{entry.headline}</div>
        : <EmailOutcome key={entry.headline} result={entry} headline={entry.headline} testId="email-last-delivery" />)}
    </>}>
      {open !== "recipients" && <Button ref={recipientsFocus.button} type="button" variant="outline" onClick={() => { if (!listChanged) { change.reset(); setStale(false); } onOpen("recipients"); }} data-testid="change-alerts-recipients">{email.data.enabled || email.data.recipients.length > 0 ? "Change" : "Set up"}<span className="sr-only"> alerts by email</span></Button>}
    </SettingRow>}
    <CustomerEmails accountSet={saved?.set} open={open === "customers"} onOpen={(on) => onOpen(on ? "customers" : undefined)} />
    <CronEmails accountSet={saved?.set} open={open === "cron"} onOpen={(on) => onOpen(on ? "cron" : undefined)} />
    <PasswordEmails accountSet={saved?.set} open={open === "password"} onOpen={(on) => onOpen(on ? "password" : undefined)} />
  </div>;
}
