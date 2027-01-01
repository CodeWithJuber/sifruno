import { useCallback, useEffect, useRef, useState } from "react";
import { RefreshCw } from "lucide-react";
import { CopyValue, DnsWords } from "@/components/dns-help";
import { Disclosure } from "@/components/disclosure";
import { ProblemAlert } from "@/components/problem-alert";
import type { Problem } from "@/components/problem-alert";
import { SectionHeader } from "@/components/section-header";
import { Button } from "@/components/ui/button";
import { StatusLight } from "@/components/ui/status-light";
import { formatDateTime } from "@/lib/format";
import { checkMailHealth, MailHealthApiError, whatFailed } from "@/lib/mail-health-api";
import type { MailCheck, MailHealth as Health } from "@/lib/mail-health-api";
import { announce, checkAgainLabel, checkingLabel, checkWords, fallbackNote, healthIntro, healthTitle, lineView, ordered, stateWords, technicalLines, verdictWords, writeLabel } from "@/lib/mail-health";
import type { Reader } from "@/lib/mail-health";
import { recordHost } from "@/lib/website-email-api";
import { BusyButton } from "@/websites/busy-button";
import { problemFrom } from "@/websites/state";
import { panel } from "./parts";

// Mail health on a website's Email page: whether mail from the domain should
// reach inboxes, in one verdict, then a line per check with what is wrong
// and how to put it right; what is OK folds away. The words are
// lib/mail-health.ts. It checks once when the page opens, again on "Check
// again", and after the email records were written here (written, a
// counter the page raises after each write). The server allows one check
// every few seconds: a wait it asks for after a write is waited out once.

function useMailHealth(accountId: string, customer: boolean, hostName: string | undefined, written: number) {
  const [answer, setAnswer] = useState<{ accountId: string; health: Health }>();
  const [problem, setProblem] = useState<Problem>();
  const [busy, setBusy] = useState(false);
  const [said, setSaid] = useState("");
  const running = useRef<AbortController | null>(null);
  const retry = useRef<number | undefined>(undefined);
  // Read when a check fails, so that the host's name arriving starts no check.
  const reader = useRef({ customer, hostName });
  reader.current = { customer, hostName };
  useEffect(() => () => { running.current?.abort(); window.clearTimeout(retry.current); }, []);
  const run = useCallback(async (waitOnce = false) => {
    if (running.current) return;
    window.clearTimeout(retry.current);
    const controller = new AbortController();
    running.current = controller;
    setBusy(true);
    setProblem(undefined);
    setSaid(checkingLabel);
    try {
      const health = await checkMailHealth(accountId, { signal: controller.signal });
      setAnswer({ accountId, health });
      setSaid(announce(health));
    } catch (error) {
      if (controller.signal.aborted) return;
      if (waitOnce && error instanceof MailHealthApiError && error.status === 429 && error.retryAfter !== undefined && error.retryAfter <= 10) {
        retry.current = window.setTimeout(() => void run(), error.retryAfter * 1000);
        return;
      }
      setProblem(problemFrom(error, whatFailed, reader.current.customer, reader.current.hostName));
      setSaid("");
    } finally {
      if (running.current === controller) {
        running.current = null;
        setBusy(false);
      }
    }
  }, [accountId]);
  // Once when the page opens, and again after each write.
  useEffect(() => { void run(written > 0); }, [run, written]);
  return { health: answer?.accountId === accountId ? answer.health : undefined, problem, busy, said, run: () => void run() };
}

function Records({ check, domain, testId }: { check: MailCheck; domain: string; testId: string }) {
  return <ul role="list" className="flex min-w-0 flex-col divide-y divide-border rounded-lg border border-border" data-testid={`${testId}-records`}>
    {check.records.map((r, index) => <li key={`${r.type} ${r.name} ${index}`} className="px-3 py-3" data-testid="mail-health-record" data-type={r.type}>
      <dl className="grid min-w-0 gap-x-4 gap-y-1 sm:grid-cols-[4rem_minmax(0,1fr)]">
        <dt className="text-muted-foreground">Type</dt>
        <dd className="font-medium text-foreground" translate="no">{r.type}</dd>
        <dt className="text-muted-foreground">Name</dt>
        <dd className="min-w-0"><CopyValue value={r.type === "PTR" ? r.name : recordHost(r.name, domain)} label={`name of the ${r.type} record`} testId={`${testId}-name-${index}`} /></dd>
        <dt className="text-muted-foreground">Value</dt>
        <dd className="min-w-0"><CopyValue value={r.value} label={`value of the ${r.type} record`} testId={`${testId}-value-${index}`} /></dd>
      </dl>
    </li>)}
  </ul>;
}

function Line({ check, health, reader }: { check: MailCheck; health: Health; reader: Reader }) {
  const view = lineView(check, health, reader);
  const words = checkWords[check.check], state = stateWords[check.state];
  const testId = `mail-health-${check.check}`;
  const technical = technicalLines(check, health);
  return <li className="flex min-w-0 flex-col gap-2 py-3 text-sm" data-testid={testId} data-state={check.state} data-problem={check.problem ?? ""}>
    <div className="flex min-w-0 flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
      <span className="min-w-0 font-medium text-foreground">{words.title} <span className="text-xs font-normal text-muted-foreground" translate="no">{words.technical}</span></span>
      <StatusLight tone={state.tone} label={state.label} />
    </div>
    {view.why && <p className="text-foreground wrap-anywhere" data-testid={`${testId}-why`}><DnsWords words={view.why} /></p>}
    {view.next && <p className="text-muted-foreground wrap-anywhere" data-testid={`${testId}-next`}><DnsWords words={view.next} /></p>}
    {(view.fix === "add" || view.fix === "address") && <div className="flex min-w-0 flex-col gap-2">
      <p className="text-foreground">{view.lead}</p>
      <Records check={check} domain={health.domain} testId={testId} />
    </div>}
    {technical.length > 0 && <Disclosure label="Technical details" technical testId={`${testId}-technical`}>{technical.join("\n")}</Disclosure>}
  </li>;
}

export function MailHealth({ accountId, reader, written, onWrite, busy }: { accountId: string; reader: Reader; written: number; onWrite: () => void; busy: boolean }) {
  const mail = useMailHealth(accountId, reader.customer, reader.hostName, written);
  const health = mail.health;
  const verdict = health && verdictWords(health);
  const lines = health ? ordered(health.checks) : undefined;
  return <section id="email-health" aria-labelledby="email-health-heading" aria-busy={mail.busy} className={panel} data-testid="mail-health" data-verdict={health?.verdict ?? ""}>
    <SectionHeader id="email-health-heading" title={healthTitle} tabIndex={-1} actions={<>
      <BusyButton type="button" variant="outline" size="sm" busy={mail.busy} busyLabel={checkingLabel} onClick={mail.run} className="pointer-coarse:min-h-11" data-testid="mail-health-check">
        <RefreshCw aria-hidden="true" />{checkAgainLabel}
      </BusyButton>
    </>}>
      <p>{healthIntro}</p>
    </SectionHeader>
    {!health && !mail.problem && <p className="text-sm text-muted-foreground" data-testid="mail-health-checking">{checkingLabel}</p>}
    {health && verdict && <div className="flex min-w-0 flex-col gap-1">
      <p className="font-medium wrap-anywhere" data-testid="mail-health-verdict"><StatusLight tone={verdict.tone} label={verdict.words} at={health.checked_at} lead="checked" /></p>
      {health.fallback && <p className="text-sm text-muted-foreground" data-testid="mail-health-fallback">{fallbackNote}</p>}
    </div>}
    {/* One button for every record the zone here needs: the dialog lists them. */}
    {health && health.checks.some((c) => lineView(c, health, reader).fix === "write") && <div>
      <Button type="button" variant="outline" size="sm" disabled={busy} onClick={onWrite} className="pointer-coarse:min-h-11" data-testid="mail-health-write">{writeLabel}</Button>
    </div>}
    {mail.problem && <ProblemAlert problem={mail.problem} testId="mail-health-problem" />}
    {health && lines && lines.problems.length > 0 && <ul role="list" className="flex min-w-0 flex-col divide-y divide-border border-t border-border" data-testid="mail-health-problems">
      {lines.problems.map((c) => <Line key={c.check} check={c} health={health} reader={reader} />)}
    </ul>}
    {health && lines && lines.ok.length > 0 && <Disclosure label={lines.problems.length === 0 ? "Show the checks" : lines.ok.length === 1 ? "1 check is OK" : `${lines.ok.length} checks are OK`} bodyClassName="max-w-none ps-0" testId="mail-health-ok">
      <ul role="list" className="flex min-w-0 flex-col divide-y divide-border">
        {lines.ok.map((c) => <Line key={c.check} check={c} health={health} reader={reader} />)}
      </ul>
    </Disclosure>}
    {health && (health.name_server || health.fallback) && <Disclosure label="Technical details" technical testId="mail-health-technical">
      {[health.name_server ? `Asked ${health.name_server} for the domain's records.` : "", health.fallback ? `Asked this server's resolver for some of them: ${health.fallback}` : "", `Checked ${formatDateTime(health.checked_at, "datetime")}.`].filter(Boolean).join("\n")}
    </Disclosure>}
    <div role="status" className="sr-only" data-testid="mail-health-announcer">{mail.said}</div>
  </section>;
}
