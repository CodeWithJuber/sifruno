import { useCallback, useEffect, useId, useRef, useState } from "react";
import { ProblemAlert } from "@/components/problem-alert";
import { SectionHeader } from "@/components/section-header";
import { SettingRow, SettingRows } from "@/components/setting-row";
import { Disclosure } from "@/components/disclosure";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Skeleton } from "@/components/ui/skeleton";
import { StatusLight } from "@/components/ui/status-light";
import { Textarea } from "@/components/ui/textarea";
import { TechnicalDetails } from "@/BackupParts";
import { formatDateTime } from "@/lib/format";
import {
  addressProblem, blockingWords, changeRoutes, coversWords, firewallWarning, firewallWords, getSecurity, installSecurity, installWords, openName, parseAddress,
  blockedMoreWords, isLoopback, rulesWords, securityRoute, serviceName, setNeverBlock, setSigninBlocking, startFirewall, technicalDetails, unblockAddress, whatFailed, yourAddressWords,
} from "@/lib/security-api";
import type { BlockedAddress, SecurityReport } from "@/lib/security-api";
import { useShell } from "@/shell/context";
import { BusyButton } from "@/websites/busy-button";
import { useChange, useRead } from "@/websites/state";

// Security, Firewall and sign-in blocking: whether the firewall runs and
// what it lets in, sign-in blocking (fail2ban), the addresses blocked from
// signing in now, and the addresses never blocked. Admins only: every route
// is adminOnly. The words, the checks and the requests are
// lib/security-api.ts; this file is layout.

type Change = "install" | "blocking" | "unblock" | "neverBlock" | "firewall";
const tone = { ok: "success", warn: "warning", off: "neutral" } as const;
const when = (iso: string) => formatDateTime(iso, "auto");
const Address = ({ value }: { value: string }) => <bdi dir="ltr" translate="no" className="font-mono text-foreground">{value}</bdi>;

function useSecurity() {
  const { viewer } = useShell();
  const allowed = viewer.can(securityRoute);
  const load = useCallback((signal: AbortSignal) => getSecurity({ signal }), []);
  const read = useRead<SecurityReport>(undefined, load, whatFailed.read, allowed);
  const change = useChange<Change>();
  const csrf = viewer.session?.csrf_token ?? "";
  const { retry } = read;
  // While fail2ban and firewalld are being installed, the page reads again
  // every few seconds until the install ends.
  const installing = read.data?.install.state === "running";
  useEffect(() => {
    if (!installing) return;
    const timer = setTimeout(() => void retry(), 4000);
    return () => clearTimeout(timer);
  }, [installing, read.data, retry]);
  const run = (name: Change, work: () => Promise<SecurityReport>, said: string) =>
    change.run(name, whatFailed[name], work, (now) => { read.replace(now); return said; });
  return { ...read, allowed, change, csrf, run, may: (route: string) => viewer.can(route) };
}
type Model = ReturnType<typeof useSecurity>;

function Install({ model, report }: { model: Model; report: SecurityReport }) {
  const installed = report.firewall.installed && report.blocking.installed;
  const state = report.install.state;
  const problem = model.change.failed("install");
  if (installed && state !== "failed" && state !== "interrupted") return null;
  return <SettingRow title="fail2ban and firewalld" testId="security-install" data-state={state || "none"}
    state={state === "running" ? installWords.running : state ? installWords[state] : "Not installed. The firewall and sign-in blocking need them; installing changes nothing else and turns neither on."}
    below={<>
      {problem && <ProblemAlert problem={problem} testId="security-install-problem" />}
      {model.change.said("install") && <p role="status" className="text-sm">{model.change.said("install")}</p>}
      {report.install.detail && <TechnicalDetails><span dir="ltr" translate="no" className="block text-start whitespace-pre-wrap">{report.install.detail}</span></TechnicalDetails>}
    </>}>
    {model.may(changeRoutes.install) && state !== "running" && <BusyButton busy={model.change.busy === "install"} busyLabel="Starting…" disabled={model.change.busy !== undefined}
      onClick={() => void model.run("install", () => installSecurity(model.csrf), "The install started.")} data-testid="security-install-start">{state ? "Try again" : "Install"}</BusyButton>}
  </SettingRow>;
}

function Firewall({ model, report }: { model: Model; report: SecurityReport }) {
  const [asking, setAsking] = useState(false);
  const cancel = useRef<HTMLButtonElement>(null);
  const words = firewallWords(report.firewall);
  const problem = model.change.failed("firewall");
  const working = model.change.busy === "firewall";
  const f = report.firewall;
  const may = model.may(changeRoutes.firewall) && f.installed && !f.running;
  const open = async () => {
    if (await model.run("firewall", () => startFirewall(model.csrf), "The firewall is on.")) setAsking(false);
  };
  return <SettingRow title="Firewall" testId="security-firewall" data-running={f.running}
    state={<div className="flex min-w-0 flex-col gap-1">
      <StatusLight tone={tone[words.tone]} label={words.title} />
      {f.running && f.zones.length <= 1 && <ul role="list" data-testid="security-firewall-open" className="flex flex-col gap-0.5">
        {[...f.services, ...f.ports].map((entry) => <li key={entry}>{openName(entry, report.ssh_ports)}</li>)}
      </ul>}
      {f.running && f.zones.length > 1 && f.zones.map((z) => <div key={z.name} className="flex flex-col gap-0.5" data-testid="security-firewall-zone" data-zone={z.name}>
        <span className="font-medium text-foreground">Zone <bdi dir="ltr" translate="no">{z.name}</bdi>{z.default ? " (the default)" : ""}</span>
        <ul role="list" className="flex flex-col gap-0.5 ps-3">
          {[...z.services, ...z.ports].map((entry) => <li key={entry}>{openName(entry, report.ssh_ports)}</li>)}
          {z.services.length + z.ports.length === 0 && <li>Nothing</li>}
        </ul>
      </div>)}
    </div>}
    below={<>
      {model.change.said("firewall") && <p role="status" className="text-sm">{model.change.said("firewall")}</p>}
      {problem && !asking && <ProblemAlert problem={problem} testId="security-firewall-problem" />}
    </>}>
    {may && <Button variant="outline" onClick={() => { model.change.reset(); setAsking(true); }} data-testid="security-firewall-start">Turn on…</Button>}
    <Dialog open={asking} onOpenChange={(next) => { if (!next && !working) setAsking(false); }}>
      {asking && <DialogContent className="sm:max-w-lg" showCloseButton={false} initialFocus={cancel} data-testid="security-firewall-confirm">
        <DialogHeader>
          <DialogTitle>Turn the firewall on?</DialogTitle>
          <DialogDescription>{firewallWarning(report)}</DialogDescription>
        </DialogHeader>
        <div className="flex flex-col gap-2 text-sm">
          <p className="font-medium">It will let in:</p>
          <ul role="list" className="flex list-disc flex-col gap-0.5 ps-5" data-testid="security-firewall-opens">
            {report.opens.map((entry) => <li key={entry}>{openName(entry, report.ssh_ports)}</li>)}
          </ul>
        </div>
        {problem && <ProblemAlert problem={problem} testId="security-firewall-problem" />}
        <DialogFooter>
          <DialogClose ref={cancel} render={<Button type="button" variant="outline" />} disabled={working} data-testid="security-firewall-cancel">{problem ? "Close" : "Not now"}</DialogClose>
          <BusyButton type="button" busy={working} busyLabel="Turning on…" disabled={!report.ssh_ports.length} onClick={() => void open()} data-testid="security-firewall-confirm-start">{problem ? "Try again" : "Turn on"}</BusyButton>
        </DialogFooter>
      </DialogContent>}
    </Dialog>
  </SettingRow>;
}

function Blocking({ model, report }: { model: Model; report: SecurityReport }) {
  const words = blockingWords(report);
  const b = report.blocking;
  const problem = model.change.failed("blocking");
  const may = model.may(changeRoutes.blocking) && b.installed;
  const next = !b.on;
  return <SettingRow title="Sign-in blocking" testId="security-blocking" data-on={b.on}
    state={<div className="flex min-w-0 flex-col gap-1">
      <StatusLight tone={tone[words.tone]} label={words.title} />
      <span>{rulesWords(b)}</span>
      <span>Covers {coversWords(b)}</span>
      {next && !report.firewall.running && b.installed && <span>It works through the firewall, so turn the firewall on first.</span>}
      {next && (!report.your_address || isLoopback(report.your_address)) && <span data-testid="security-blocking-own-address">The panel cannot see the address you connect from, so add it under Never blocked first.</span>}
    </div>}
    below={<>
      {model.change.said("blocking") && <p role="status" className="text-sm">{model.change.said("blocking")}</p>}
      {problem && <ProblemAlert problem={problem} testId="security-blocking-problem" />}
    </>}>
    {may && <BusyButton variant="outline" busy={model.change.busy === "blocking"} busyLabel={next ? "Turning on…" : "Turning off…"} disabled={model.change.busy !== undefined || (next && !report.firewall.running)}
      onClick={() => void model.run("blocking", () => setSigninBlocking(next, model.csrf), next ? "Sign-in blocking is on." : "Sign-in blocking is off. Blocked addresses can sign in again.")}
      data-testid="security-blocking-toggle">{next ? "Turn on" : "Turn off"}</BusyButton>}
  </SettingRow>;
}

function Blocked({ model, report }: { model: Model; report: SecurityReport }) {
  const [asked, setAsked] = useState<BlockedAddress>();
  const cancel = useRef<HTMLButtonElement>(null);
  const problem = model.change.failed("unblock");
  const working = model.change.busy === "unblock";
  const may = model.may(changeRoutes.unblock);
  const unblock = async () => {
    if (!asked) return;
    const row = asked;
    if (await model.run("unblock", () => unblockAddress(row.address, row.service, model.csrf), `${row.address} can sign in to ${serviceName(row.service)} again.`)) setAsked(undefined);
  };
  return <section aria-labelledby="security-blocked-heading" className="flex flex-col gap-3" data-testid="security-blocked">
    <SectionHeader id="security-blocked-heading" title="Blocked from signing in" level={3}>Addresses that failed to sign in too often. Each is let in again by itself at the time shown.</SectionHeader>
    {model.change.said("unblock") && <p role="status" className="text-sm">{model.change.said("unblock")}</p>}
    {blockedMoreWords(report) && <p className="text-sm text-muted-foreground" data-testid="security-blocked-more">{blockedMoreWords(report)}</p>}
    {report.blocked.length === 0
      ? <p className="text-sm text-muted-foreground" data-testid="security-blocked-none">No address is blocked now.</p>
      : <ul role="list" className="flex flex-col divide-y divide-border rounded-lg border border-border">
        {report.blocked.map((row) => <li key={`${row.jail} ${row.address}`} className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1 px-4 py-3 text-sm" data-testid="security-blocked-row" data-address={row.address} data-service={row.service}>
          <span className="flex min-w-0 flex-col gap-0.5">
            <Address value={row.address} />
            <span className="text-muted-foreground">{serviceName(row.service)} · since {when(row.since)} · until {when(row.until)}</span>
          </span>
          {may && <Button size="sm" variant="ghost" onClick={() => { model.change.reset(); setAsked(row); }} data-testid="security-unblock">Unblock…<span className="sr-only"> {row.address}</span></Button>}
        </li>)}
      </ul>}
    <Dialog open={asked !== undefined} onOpenChange={(open) => { if (!open && !working) setAsked(undefined); }}>
      {asked && <DialogContent className="sm:max-w-md" showCloseButton={false} initialFocus={cancel} data-testid="security-unblock-confirm">
        <DialogHeader>
          <DialogTitle>Unblock <Address value={asked.address} />?</DialogTitle>
          <DialogDescription>It can try to sign in to {serviceName(asked.service)} again at once. If it fails {report.blocking.max_retry} more times it is blocked again, for longer.</DialogDescription>
        </DialogHeader>
        {problem && <ProblemAlert problem={problem} testId="security-unblock-problem" />}
        <DialogFooter>
          <DialogClose ref={cancel} render={<Button type="button" variant="outline" />} disabled={working} data-testid="security-unblock-cancel">{problem ? "Close" : "Not now"}</DialogClose>
          <BusyButton type="button" busy={working} busyLabel="Unblocking…" onClick={() => void unblock()} data-testid="security-unblock-confirm-button">{problem ? "Try again" : "Unblock"}</BusyButton>
        </DialogFooter>
      </DialogContent>}
    </Dialog>
  </section>;
}

function NeverBlock({ model, report }: { model: Model; report: SecurityReport }) {
  const id = useId();
  const saved = report.never_block.join("\n");
  const [text, setText] = useState(saved);
  const [wrong, setWrong] = useState("");
  useEffect(() => setText(saved), [saved]);
  const problem = model.change.failed("neverBlock");
  const may = model.may(changeRoutes.neverBlock);
  const save = () => {
    const lines = text.split(/[\s,]+/).filter(Boolean);
    const bad = lines.find((line) => parseAddress(line) === undefined);
    if (bad !== undefined) { setWrong(`${bad}: ${addressProblem(bad)}`); return; }
    setWrong("");
    const list = [...new Set(lines.map((line) => parseAddress(line) as string))];
    void model.run("neverBlock", () => setNeverBlock(list, model.csrf), "The list is saved.");
  };
  return <section aria-labelledby="security-never-heading" className="flex flex-col gap-3" data-testid="security-never">
    <SectionHeader id="security-never-heading" title="Never blocked" level={3}>These addresses are never blocked, however often they fail to sign in.</SectionHeader>
    <ul role="list" className="flex flex-col gap-1 text-sm text-muted-foreground">
      <li data-testid="security-server-addresses">This server's own addresses: {report.server_addresses.length ? report.server_addresses.map((a, i) => <span key={a}>{i > 0 && ", "}<Address value={a} /></span>) : "none found"}.</li>
      <li data-testid="security-your-address" data-loopback={!report.your_address || isLoopback(report.your_address)}>{report.your_address && !isLoopback(report.your_address)
        ? <>You are signed in from <Address value={report.your_address} />{report.your_address_safe ? `, ${yourAddressWords(report)}` : `. ${yourAddressWords(report)}`}</>
        : yourAddressWords(report)}</li>
    </ul>
    <label htmlFor={`${id}-list`} className="text-sm font-medium">Your list, one address or network per line (IPv4 only)</label>
    <Textarea id={`${id}-list`} value={text} onChange={(e) => { setText(e.target.value); setWrong(""); }} rows={4} dir="ltr" translate="no" className="max-w-md font-mono text-xs"
      readOnly={!may} aria-invalid={wrong ? true : undefined} aria-describedby={wrong ? `${id}-wrong` : undefined} data-testid="security-never-list" />
    {wrong && <p id={`${id}-wrong`} className="text-sm text-destructive" data-testid="security-never-wrong">{wrong}</p>}
    {problem && <ProblemAlert problem={problem} testId="security-never-problem" />}
    {model.change.said("neverBlock") && <p role="status" className="text-sm">{model.change.said("neverBlock")}</p>}
    {may && <div><BusyButton variant="outline" busy={model.change.busy === "neverBlock"} busyLabel="Saving…" disabled={model.change.busy !== undefined || text === saved}
      onClick={save} data-testid="security-never-save">Save list</BusyButton></div>}
  </section>;
}

export function FirewallPage() {
  const model = useSecurity();
  const { data, problem, loading, retry } = model;
  if (!model.allowed) return null;
  return <section aria-labelledby="security-heading" className="flex flex-col gap-6" data-testid="security-firewall-page">
    <div className="flex flex-col gap-3">
      <h2 id="security-heading" tabIndex={-1} className="sr-only outline-none">Firewall and sign-in blocking</h2>
      {problem && <ProblemAlert problem={problem} onRetry={retry} retrying={loading} testId="security-problem" />}
      {!data && !problem && <div role="status" aria-label="Loading the firewall…"><Skeleton className="h-24 w-full" /></div>}
      {data && <SettingRows labelledBy="security-heading">
        <Install model={model} report={data} />
        <Firewall model={model} report={data} />
        <Blocking model={model} report={data} />
      </SettingRows>}
    </div>
    {data && !data.firewall.running && data.firewall.installed && <Alert variant="warning" data-testid="security-firewall-off">
      <AlertTitle>The firewall is off</AlertTitle>
      <AlertDescription>Every program that listens on a port can be reached from the internet. Turn the firewall on to let in only what this server needs.</AlertDescription>
    </Alert>}
    {data && data.blocking.installed && <Blocked model={model} report={data} />}
    {data && <NeverBlock model={model} report={data} />}
    {data && <>
      <Disclosure label="What this does not cover">
        <p>Email sign-ins (IMAP and sending mail) are not blocked yet. Sign-in blocking blocks IPv4 addresses only: an address that reaches the server over IPv6 is never blocked, however often it fails, so the never-block list takes IPv4 only. Removing Sifruno leaves fail2ban and firewalld installed and running, without Sifruno's jails.</p>
      </Disclosure>
      <TechnicalDetails><span dir="ltr" translate="no" className="block text-start whitespace-pre-wrap" data-testid="security-technical">{technicalDetails(data)}</span></TechnicalDetails>
    </>}
  </section>;
}
