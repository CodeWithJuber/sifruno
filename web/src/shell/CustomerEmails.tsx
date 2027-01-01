import { useCallback, useEffect, useState } from "react";
import type { FormEvent } from "react";
import { LoaderCircle, RefreshCw } from "lucide-react";
import { Disclosure } from "@/components/disclosure";
import { EmailOutcome } from "@/components/email-outcome";
import { ProblemAlert } from "@/components/problem-alert";
import { SettingRow } from "@/components/setting-row";
import { Button } from "@/components/ui/button";
import { when } from "@/lib/alerts-api";
import { customerEntries, customersNow, customersState, getCustomerEmails, OutmailError, saveCustomerEmails, whatFailed } from "@/lib/outmail-api";
import type { CustomerEmails as State } from "@/lib/outmail-api";
import { useShell } from "@/shell/context";
import { SavedLine, useRowForm } from "@/shell/SettingsNav";
import { useChange, useRead } from "@/websites/state";

// Settings, Alerts: whether a customer is emailed when a website of theirs
// runs out of disk space. Before it is turned on it says how many websites it
// writes about at once.

const spinner = <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" />;
// How many emails that did not go out are shown before the rest is folded: a
// mail server that refuses one address often refuses them all.
const failedShown = 3;
// How long after turning it on the first emails are looked for.
const firstEmailsMs = 8000;

// accountSet: whether the account to send through is saved, as the row above
// knows it; undefined while that is not read.
export function CustomerEmails({ accountSet, open, onOpen }: { accountSet?: boolean; open: boolean; onOpen: (open: boolean) => void }) {
  const { viewer } = useShell();
  const load = useCallback((signal: AbortSignal) => getCustomerEmails({ signal }), []);
  const { data, problem, loading, retry, replace } = useRead<State>(undefined, load, whatFailed.read);
  const change = useChange<"on" | "off">();
  const [stale, setStale] = useState(false);
  const focus = useRowForm(open);
  const [turnedOn, setTurnedOn] = useState(0);
  useEffect(() => {
    if (!turnedOn) return;
    const timer = window.setTimeout(() => void retry(), firstEmailsMs);
    return () => window.clearTimeout(timer);
  }, [turnedOn]);

  const unread = problem && <ProblemAlert problem={problem} onRetry={retry} retrying={loading} testId="customer-emails-problem" />;
  if (!data) return unread ? <SettingRow title="Emails to customers about disk space" testId="customer-emails" below={unread} /> : null;
  const canSend = accountSet ?? data.account_set;
  const turn = (on: boolean) => {
    if (change.busy) return;
    setStale(false);
    void change.run(on ? "on" : "off", whatFailed.customers, async () => {
      try { return await saveCustomerEmails(on, data.revision, viewer.session?.csrf_token ?? ""); } catch (error) {
        if (error instanceof OutmailError) setStale(error.stale);
        throw error;
      }
    }, (state) => {
      replace(state);
      setTurnedOn(on ? Date.now() : 0);
      return on ? "Turned on." : "Turned off. No customer is emailed about disk space.";
    }).then((ok) => { if (ok) onOpen(false); });
  };
  const failed = change.failed("on") ?? change.failed("off");
  const busy = Boolean(change.busy);
  const last = customerEntries(data.sent, when);
  const outcome = (entry: (typeof last.failed)[number], i: number) => <EmailOutcome key={`${i} ${entry.headline}`} result={entry} headline={entry.headline} testId="customer-emails-failed" />;
  return <SettingRow title="Emails to customers about disk space" testId="customer-emails" state={<span data-testid="customer-emails-state">{customersState(data, canSend)}</span>} below={<>
    {unread}
    {open && !data.enabled && <form ref={focus.form} className="flex min-w-0 max-w-prose flex-col gap-3 text-sm" onSubmit={(event: FormEvent) => { event.preventDefault(); turn(true); }} noValidate aria-label="Emails to customers about disk space" data-testid="customer-emails-form">
      <p>A customer with an email address gets one email when a website has used {data.percent}% of its disk space, and one when it is full. For a reseller's customers, the reseller gets it.</p>
      <p className="text-muted-foreground" data-testid="customer-emails-now">{canSend ? customersNow(data, false) : "No email account is set up yet, so nothing is sent until you add one under Email account."}</p>
      <div className="flex flex-wrap items-center gap-2">
        <Button type="submit" disabled={busy} focusableWhenDisabled data-testid="customer-emails-on">{change.busy === "on" ? spinner : null}{change.busy === "on" ? "Turning on…" : "Turn on"}</Button>
        <Button type="button" variant="outline" disabled={busy} onClick={() => { change.reset(); setStale(false); onOpen(false); }} data-testid="customer-emails-cancel">Cancel</Button>
      </div>
    </form>}
    {failed && <ProblemAlert problem={failed} testId="customer-emails-save-problem">
      {stale && <Button type="button" variant="outline" size="sm" onClick={() => { change.reset(); setStale(false); void retry(); }}><RefreshCw aria-hidden="true" />Load what is saved now</Button>}
    </ProblemAlert>}
    <SavedLine text={change.said("on") || change.said("off")} testId="customer-emails-saved" />
    {data.enabled && canSend && <p className="max-w-prose text-sm text-muted-foreground" data-testid="customer-emails-now">{customersNow(data, true)}</p>}
    {last.failed.slice(0, failedShown).map(outcome)}
    {last.failed.length > failedShown && <Disclosure label={`${last.failed.length - failedShown} more that may not have arrived`} testId="customer-emails-more-failed">
      <div className="flex flex-col gap-3">{last.failed.slice(failedShown).map(outcome)}</div>
    </Disclosure>}
    {last.sent.length > 0 && <Disclosure label={last.sent.length === 1 ? "The last email" : `The last ${last.sent.length} emails`} testId="customer-emails-sent">
      <ul role="list" className="flex flex-col gap-1">{last.sent.map((line, i) => <li key={`${i} ${line}`} className="wrap-anywhere">{line}</li>)}</ul>
    </Disclosure>}
  </>}>
    {data.enabled
      ? <Button ref={focus.button} type="button" variant="outline" disabled={busy} focusableWhenDisabled onClick={() => turn(false)} data-testid="customer-emails-off">{change.busy === "off" ? spinner : null}{change.busy === "off" ? "Turning off…" : "Turn off"}<span className="sr-only"> emails to customers about disk space</span></Button>
      : !open && <Button ref={focus.button} type="button" variant="outline" onClick={() => { change.reset(); setStale(false); onOpen(true); }} data-testid="change-customer-emails">Set up<span className="sr-only"> emails to customers about disk space</span></Button>}
  </SettingRow>;
}
