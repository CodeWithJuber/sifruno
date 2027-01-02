import { useCallback, useEffect, useState } from "react";
import type { FormEvent, ReactNode } from "react";
import { Link } from "@tanstack/react-router";
import { LoaderCircle, RefreshCw } from "lucide-react";
import { Disclosure } from "@/components/disclosure";
import { EmailOutcome } from "@/components/email-outcome";
import { ProblemAlert } from "@/components/problem-alert";
import { SettingRow } from "@/components/setting-row";
import { Button } from "@/components/ui/button";
import { when } from "@/lib/alerts-api";
import { cronEmailEntries, customerEntries, customersNow, customersState, getCronEmails, getCustomerEmails, getPasswordEmails, OutmailError, passwordEmailEntries, saveCronEmails, saveCustomerEmails, savePasswordEmails, whatFailed } from "@/lib/outmail-api";
import type { CronEmails as CronState, CustomerEmails as DiskState, DeliveryEntry, PasswordEmails as PasswordState } from "@/lib/outmail-api";
import { useShell } from "@/shell/context";
import { SavedLine, useRowForm } from "@/shell/SettingsNav";
import { useChange, useRead } from "@/websites/state";

// Settings, Alerts: whether customers are emailed when a website of theirs
// runs out of disk space, when one of its cron jobs fails, and when it asks
// for a link to choose a new password. Each has its own switch, which is
// this one with its words. Before the first is turned on
// it says how many websites it writes about at once.

const spinner = <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" />;
// How many emails that did not go out are shown before the rest is folded: a
// mail server that refuses one address often refuses them all.
const failedShown = 3;
// How long after turning it on the first emails are looked for.
const firstEmailsMs = 8000;

interface Kind<State> {
  title: string;
  // The test ids start with this; change- and open buttons add to it.
  id: string;
  // After "Set up" and "Turn off", for a screen reader.
  about: string;
  load: (options: { signal: AbortSignal }) => Promise<State>;
  save: (enabled: boolean, revision: number, csrf: string) => Promise<State>;
  failure: string;
  explain: (state: State) => string;
  // What is so now, beside an account to send through; "" for nothing to say.
  now: (state: State, on: boolean) => string;
  offSaid: string;
  // Shown while it is on, after the line above.
  more?: (state: State) => ReactNode;
  entries: (state: State) => { failed: DeliveryEntry[]; sent: string[] };
}

const disk: Kind<DiskState> = {
  title: "Emails to customers about disk space", id: "customer-emails", about: "emails to customers about disk space",
  load: getCustomerEmails, save: saveCustomerEmails, failure: whatFailed.customers,
  explain: (data) => `A customer with an email address gets one email when a website has used ${data.percent}% of its disk space, and one when it is full. For a reseller's customers, the reseller gets it.`,
  now: customersNow,
  offSaid: "Turned off. No customer is emailed about disk space.",
  entries: (data) => customerEntries(data.sent, when),
};

const cron: Kind<CronState> = {
  title: "Emails to customers about failed cron jobs", id: "cron-emails", about: "emails to customers about failed cron jobs",
  load: getCronEmails, save: saveCronEmails, failure: whatFailed.cron,
  explain: () => "A customer with an email address gets an email when a cron job of a website fails, at most one a day for each website. It gives the job's schedule, when it ran and its exit code, never its command or output. A job is told of again only after it has worked or was changed. For a reseller's customers, the reseller gets it.",
  now: (_, on) => on ? "The panel looks at the websites every 15 minutes, one after the other."
    : "A job that is failing when you turn this on is written about too. Left out are websites whose cron jobs were saved before the panel kept their results: save those jobs again on the website's Cron jobs page.",
  more: ({ unrecorded: left }) => left.length > 0 && <div className="flex max-w-prose flex-col gap-2 text-sm" data-testid="cron-emails-left-out">
    <p>{left.length === 1 ? "1 website is left out: the results of its cron jobs are not kept. Its Cron jobs page says what to do." : `${left.length} websites are left out: the results of their cron jobs are not kept. Each one's Cron jobs page says what to do.`}</p>
    <Disclosure label={left.length === 1 ? "Show the website" : "Show the websites"} testId="cron-emails-left-out-list">
      <ul role="list" className="flex flex-col gap-1">{left.map((site) => <li key={site.account_id} className="wrap-anywhere"><Link to="/websites/sites/$accountId/cron" params={{ accountId: site.account_id }} className="font-medium text-primary underline underline-offset-4"><bdi>{site.domain}</bdi></Link></li>)}</ul>
    </Disclosure>
  </div>,
  offSaid: "Turned off. No customer is emailed about cron jobs.",
  entries: (data) => cronEmailEntries(data.sent, when),
};

const password: Kind<PasswordState> = {
  title: "Links for a forgotten password", id: "password-emails", about: "links for a forgotten password",
  load: getPasswordEmails, save: savePasswordEmails, failure: whatFailed.password,
  explain: () => "The sign-in page then has “Forgot your password?”. A customer with an email address gets a link that works once, for an hour. The new password is saved only with a code from the customer's authenticator app, so the email alone lets nobody in.",
  now: (data, on) => !data.address_set ? "The panel has no public address yet, so it cannot make links. Set one up first: the installation guide says how."
    : on ? "" : "Left out are admins, people a customer added and a reseller's customers. Whoever lost the phone too needs a new setup link from you.",
  offSaid: "Turned off. The sign-in page sends no links.",
  entries: (data) => passwordEmailEntries(data.sent, when),
};

interface Props { accountSet?: boolean; open: boolean; onOpen: (open: boolean) => void }

// accountSet: whether the account to send through is saved, as the row above
// knows it; undefined while that is not read.
export function CustomerEmails(props: Props) { return <EmailSwitch kind={disk} {...props} />; }
export function CronEmails(props: Props) { return <EmailSwitch kind={cron} {...props} />; }
export function PasswordEmails(props: Props) { return <EmailSwitch kind={password} {...props} />; }

function EmailSwitch<State extends { enabled: boolean; account_set: boolean; revision: number }>({ kind, accountSet, open, onOpen }: Props & { kind: Kind<State> }) {
  const { viewer } = useShell();
  const { id } = kind;
  const load = useCallback((signal: AbortSignal) => kind.load({ signal }), [kind]);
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

  const unread = problem && <ProblemAlert problem={problem} onRetry={retry} retrying={loading} testId={`${id}-problem`} />;
  if (!data) return unread ? <SettingRow title={kind.title} testId={id} below={unread} /> : null;
  const canSend = accountSet ?? data.account_set;
  const turn = (on: boolean) => {
    if (change.busy) return;
    setStale(false);
    void change.run(on ? "on" : "off", kind.failure, async () => {
      try { return await kind.save(on, data.revision, viewer.session?.csrf_token ?? ""); } catch (error) {
        if (error instanceof OutmailError) setStale(error.stale);
        throw error;
      }
    }, (state) => {
      replace(state);
      setTurnedOn(on ? Date.now() : 0);
      return on ? "Turned on." : kind.offSaid;
    }).then((ok) => { if (ok) onOpen(false); });
  };
  const failed = change.failed("on") ?? change.failed("off");
  const busy = Boolean(change.busy);
  const last = kind.entries(data);
  const outcome = (entry: (typeof last.failed)[number], i: number) => <EmailOutcome key={`${i} ${entry.headline}`} result={entry} headline={entry.headline} testId={`${id}-failed`} />;
  return <SettingRow title={kind.title} testId={id} state={<span data-testid={`${id}-state`}>{customersState(data, canSend)}</span>} below={<>
    {unread}
    {open && !data.enabled && <form ref={focus.form} className="flex min-w-0 max-w-prose flex-col gap-3 text-sm" onSubmit={(event: FormEvent) => { event.preventDefault(); turn(true); }} noValidate aria-label={kind.title} data-testid={`${id}-form`}>
      <p>{kind.explain(data)}</p>
      <p className="text-muted-foreground" data-testid={`${id}-now`}>{canSend ? kind.now(data, false) : "No email account is set up yet, so nothing is sent until you add one under Email account."}</p>
      <div className="flex flex-wrap items-center gap-2">
        <Button type="submit" disabled={busy} focusableWhenDisabled data-testid={`${id}-on`}>{change.busy === "on" ? spinner : null}{change.busy === "on" ? "Turning on…" : "Turn on"}</Button>
        <Button type="button" variant="outline" disabled={busy} onClick={() => { change.reset(); setStale(false); onOpen(false); }} data-testid={`${id}-cancel`}>Cancel</Button>
      </div>
    </form>}
    {failed && <ProblemAlert problem={failed} testId={`${id}-save-problem`}>
      {stale && <Button type="button" variant="outline" size="sm" onClick={() => { change.reset(); setStale(false); void retry(); }}><RefreshCw aria-hidden="true" />Load what is saved now</Button>}
    </ProblemAlert>}
    <SavedLine text={change.said("on") || change.said("off")} testId={`${id}-saved`} />
    {data.enabled && canSend && kind.now(data, true) && <p className="max-w-prose text-sm text-muted-foreground" data-testid={`${id}-now`}>{kind.now(data, true)}</p>}
    {data.enabled && canSend && kind.more?.(data)}
    {last.failed.slice(0, failedShown).map(outcome)}
    {last.failed.length > failedShown && <Disclosure label={`${last.failed.length - failedShown} more that may not have arrived`} testId={`${id}-more-failed`}>
      <div className="flex flex-col gap-3">{last.failed.slice(failedShown).map(outcome)}</div>
    </Disclosure>}
    {last.sent.length > 0 && <Disclosure label={last.sent.length === 1 ? "The last email" : `The last ${last.sent.length} emails`} testId={`${id}-sent`}>
      <ul role="list" className="flex flex-col gap-1">{last.sent.map((line, i) => <li key={`${i} ${line}`} className="wrap-anywhere">{line}</li>)}</ul>
    </Disclosure>}
  </>}>
    {data.enabled
      ? <Button ref={focus.button} type="button" variant="outline" disabled={busy} focusableWhenDisabled onClick={() => turn(false)} data-testid={`${id}-off`}>{change.busy === "off" ? spinner : null}{change.busy === "off" ? "Turning off…" : "Turn off"}<span className="sr-only"> {kind.about}</span></Button>
      : !open && <Button ref={focus.button} type="button" variant="outline" onClick={() => { change.reset(); setStale(false); onOpen(true); }} data-testid={`change-${id}`}>Set up<span className="sr-only"> {kind.about}</span></Button>}
  </SettingRow>;
}
