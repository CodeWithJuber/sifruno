import { Fragment, useEffect, useRef, useState } from "react";
import { Link } from "@tanstack/react-router";
import { Check, Copy, RefreshCw } from "lucide-react";
import { InstallerSteps } from "@/components/command-line";
import { Disclosure } from "@/components/disclosure";
import { ProblemAlert } from "@/components/problem-alert";
import type { Problem } from "@/components/problem-alert";
import { Button } from "@/components/ui/button";
import { StatusLight } from "@/components/ui/status-light";
import { checkDns, whatFailed } from "@/lib/dns-check-api";
import type { DnsCheck } from "@/lib/dns-check-api";
import { checkedWhen, checkIntro, checkLabel, checkingLabel, checkNamesChanged, checkResult, checkSummary, checkTiming, dnsHelp, unknownValue } from "@/lib/dns-help";
import type { Address, CheckedName, PointTo, Words } from "@/lib/dns-help";
import { formatDateTime } from "@/lib/format";
import { BusyButton } from "@/websites/busy-button";
import { usePlanToolsOff } from "@/websites/plan-tools";
import { hostLabel } from "@/lib/your-host";
import { problemFrom } from "@/websites/state";

// How to point a domain at this server: the records to set, with this
// server's address and a Copy button on each value a person types
// elsewhere, then the short email check with the Email page for the steps.
// The words are lib/dns-help.ts. Shown folded under the domain that needs
// it: a website's Domains and SSL page, and the end of New website. The
// caller's summary carries the card's title (dnsTitle).
//
// With check, the card also offers "Check now" (the Main domain's card,
// when the panel knows this server's address and the login may use the
// check): the server looks up the card's names and each record line says
// what DNS gave. Nothing is looked up until the button is pressed.

// Words with the names the panel did not write in <bdi>.
export function DnsWords({ words }: { words: Words }) {
  return <>{words.map((part, index) => typeof part === "string" ? part : <bdi key={index} translate="no">{part.name}</bdi>)}</>;
}

export function dnsTitle(domain: string): Words {
  return dnsHelp({ domain, address: { state: "unknown" }, admin: false }).title;
}

// One value with its own Copy button and status line. A refused clipboard
// says so where the button is, and how to copy it by hand.
export function CopyValue({ value, label, testId }: { value: string; label: string; testId: string }) {
  const [state, setState] = useState<"" | "copied" | "failed">("");
  useEffect(() => {
    if (state !== "copied") return;
    const timer = window.setTimeout(() => setState(""), 2000);
    return () => window.clearTimeout(timer);
  }, [state]);
  const copy = async () => {
    setState("");
    try { await navigator.clipboard.writeText(value); setState("copied"); } catch { setState("failed"); }
  };
  return <span className="flex min-w-0 flex-col gap-1">
    <span className="flex min-w-0 flex-wrap items-center gap-1">
      <code className="min-w-0 rounded-lg bg-background px-1 font-mono text-sm wrap-anywhere text-foreground" dir="ltr" translate="no" data-testid={testId}><bdi>{value}</bdi></code>
      <Button type="button" variant="outline" size="icon-xs" className="shrink-0 pointer-coarse:min-h-11 pointer-coarse:min-w-11" onClick={() => void copy()} data-testid={`${testId}-copy`}>
        {state === "copied" ? <Check aria-hidden="true" /> : <Copy aria-hidden="true" />}<span className="sr-only">Copy the {label} <bdi>{value}</bdi></span>
      </Button>
    </span>
    <span role="status" className={state === "failed" ? "text-xs text-foreground" : "sr-only"} data-testid={`${testId}-status`}>
      {state === "copied" ? `${label[0].toUpperCase()}${label.slice(1)} copied` : state === "failed" ? "Copy failed. Select the text and copy it with the keyboard." : ""}
    </span>
  </span>;
}

// "Check now": one check at a time, its answer for this website, or why
// there is none, and what the live region says. A check still on its way
// when the card goes is cancelled. The DNS zone's box uses it too, for the
// name servers in the same answer.
export function useDnsCheck(accountId: string | undefined, admin: boolean, hostName?: string) {
  const [answer, setAnswer] = useState<{ accountId: string; check: DnsCheck }>();
  const [problem, setProblem] = useState<Problem>();
  const [busy, setBusy] = useState(false);
  const [said, setSaid] = useState("");
  const running = useRef<AbortController | null>(null);
  useEffect(() => () => running.current?.abort(), []);
  const run = async () => {
    if (!accountId || running.current) return;
    const controller = new AbortController();
    running.current = controller;
    setBusy(true);
    setProblem(undefined);
    setSaid(checkingLabel);
    try {
      const check = await checkDns(accountId, { signal: controller.signal });
      setAnswer({ accountId, check });
      setSaid(checkSummary(check.names, check.point_to));
    } catch (error) {
      if (controller.signal.aborted) return;
      setProblem(problemFrom(error, whatFailed, !admin, hostName));
      setSaid("");
    } finally {
      if (running.current === controller) {
        running.current = null;
        setBusy(false);
      }
    }
  };
  return { check: answer && answer.accountId === accountId ? answer.check : undefined, problem, busy, said, run };
}

// What the check found for one record's name, under the record. pointTo:
// the address the server compared with.
function CheckedLine({ name, pointTo, admin, hostName, testId }: { name: CheckedName; pointTo: PointTo; admin: boolean; hostName?: string; testId: string }) {
  const result = checkResult(name, admin, hostName, pointTo);
  return <div className="mt-3 flex min-w-0 flex-col gap-1 border-t border-border pt-3" data-testid={testId} data-state={name.state}>
    <StatusLight tone={result.tone} label={result.label} />
    {result.addresses.length > 0 && <p className="min-w-0 text-muted-foreground" data-testid={`${testId}-addresses`}>
      {result.addressesLead}{" "}
      {result.addresses.map((address, index) => <Fragment key={address}>{index > 0 && ", "}<code className="font-mono text-xs wrap-anywhere text-foreground" dir="ltr" translate="no"><bdi>{address}</bdi></code></Fragment>)}
    </p>}
    {result.why && <p className="text-foreground" data-testid={`${testId}-why`}>{result.why}</p>}
    {result.next && <p className="text-muted-foreground" data-testid={`${testId}-next`}>{result.next}</p>}
    {result.technical && <Disclosure label="Technical details" technical testId={`${testId}-technical`}>{result.technical}</Disclosure>}
  </div>;
}

export function DnsHelp({ id, domain, names, address, admin, hostName, check, accountId }: { id: string; domain: string; names?: readonly string[]; address: Address; admin: boolean; hostName?: string; check?: { accountId: string }; accountId?: string }) {
  const view = dnsHelp({ domain, names, address, admin, hostName });
  // A website whose plan leaves email out has no Email page for its customer.
  const emailPage = !usePlanToolsOff().includes("email");
  // Offered only with an address to compare with.
  const offer = check !== undefined && address.state === "known";
  const dns = useDnsCheck(offer ? check.accountId : undefined, admin, hostName);
  const answered = dns.check?.names ?? [];
  const answerFor = (name: string) => answered.find((answer) => answer.name === name);
  const changed = dns.check !== undefined && view.records.some((record) => !answerFor(record.name));
  return <div id={id} className="mt-2 flex min-w-0 flex-col gap-3 text-sm" data-testid="dns-help" data-address={address.state} data-records={view.records.length}>
    <p className="text-foreground" data-testid="dns-help-where">{view.where}</p>
    <ul role="list" className="flex flex-col divide-y divide-border rounded-lg border border-border" aria-label="DNS records">
      {view.records.map((record, index) => {
        const answer = answerFor(record.name);
        return <li key={record.name} className="px-3 py-3" data-testid="dns-record" data-name={record.name} data-type={record.type}>
          <dl className="flex flex-wrap items-start gap-x-8 gap-y-2">
            <div className="flex flex-col gap-1">
              <dt className="text-xs text-muted-foreground">Type</dt>
              <dd className="font-medium text-foreground" data-testid="dns-record-type" translate="no">{record.type}</dd>
            </div>
            <div className="flex min-w-0 flex-col gap-1">
              <dt className="text-xs text-muted-foreground">Name</dt>
              <dd className="min-w-0"><CopyValue value={record.name} label="name" testId={`${id}-name-${index}`} /></dd>
            </div>
            <div className="flex min-w-0 flex-col gap-1">
              <dt className="text-xs text-muted-foreground">Value</dt>
              <dd className="min-w-0">{record.value
                ? <CopyValue value={record.value} label="address" testId={`${id}-value-${index}`} />
                : <span className="text-foreground" data-testid={`${id}-value-${index}`}>{unknownValue}</span>}</dd>
            </div>
          </dl>
          {answer && dns.check && <CheckedLine name={answer} pointTo={dns.check.point_to} admin={admin} hostName={hostName} testId={`${id}-check-${index}`} />}
        </li>;
      })}
    </ul>
    {offer && <div className="flex flex-col gap-2" data-testid="dns-check">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        <BusyButton type="button" variant="outline" size="sm" busy={dns.busy} busyLabel={checkingLabel} onClick={() => void dns.run()} aria-describedby={`${id}-check-intro`} className="pointer-coarse:min-h-11" data-testid="dns-check-now">
          <RefreshCw aria-hidden="true" />{checkLabel}
        </BusyButton>
        <span id={`${id}-check-intro`} className="sr-only">{checkIntro}</span>
      </div>
      {dns.check && <p className="text-muted-foreground" data-testid="dns-check-when">{checkedWhen(formatDateTime(dns.check.checked_at, "auto"))}</p>}
      {dns.check && <p className="text-foreground" data-testid="dns-check-timing">{checkTiming(dns.check.names)}</p>}
      {changed && <p className="text-foreground" data-testid="dns-check-names-changed">{checkNamesChanged}</p>}
      {dns.problem && <ProblemAlert problem={dns.problem} testId="dns-check-problem" />}
      <div role="status" className="sr-only" data-testid="dns-check-announcer">{dns.said}</div>
    </div>}
    {view.address && <p className="text-foreground" role={address.state === "loading" ? "status" : undefined} data-testid="dns-help-address">
      {view.address.why}{view.address.next && <> <span className="text-muted-foreground">{view.address.next}</span></>}
    </p>}
    {view.address?.install && <Disclosure label="How to give the panel the address" bodyClassName="max-w-none">
      <InstallerSteps step={view.address.install} testId={`${id}-address-install`} className="text-foreground" />
    </Disclosure>}
    <p className="text-muted-foreground" data-testid="dns-help-other-type">{view.otherType}</p>
    {/* A check's answer says the same, beside what it found. */}
    {!dns.check && <p className="text-muted-foreground" data-testid="dns-help-timing">{view.timing}</p>}
    <p className="text-foreground" data-testid="dns-help-email">{view.email.text}{" "}
      {/* The email page of the website this stands on, when there is one. */}
      {emailPage ? <Link {...(accountId ? { to: "/websites/sites/$accountId/email", params: { accountId } } : { to: "/email" })} hash={view.email.hash} className="font-medium text-primary underline underline-offset-4 pointer-coarse:inline-flex pointer-coarse:min-h-11 pointer-coarse:items-center" data-testid="dns-help-email-link">{view.email.link}</Link> : `Ask ${hostLabel(hostName)} what to check first.`}
    </p>
  </div>;
}
