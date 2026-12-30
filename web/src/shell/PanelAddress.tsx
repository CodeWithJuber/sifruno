import { useCallback } from "react";
import { CircleAlert, TriangleAlert } from "lucide-react";
import { Disclosure } from "@/components/disclosure";
import { ProblemAlert } from "@/components/problem-alert";
import { SectionHeader } from "@/components/section-header";
import { SettingRow, SettingRows } from "@/components/setting-row";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Skeleton } from "@/components/ui/skeleton";
import { StatusLight } from "@/components/ui/status-light";
import { CopyButton, TechnicalDetails } from "@/BackupParts";
import { formatDateTime } from "@/lib/format";
import { certificateView, changeView, getPanelAddress, reachView, readRoute, technicalDetails, whatFailed } from "@/lib/panel-address";
import type { CertificateProblem as Problem, PanelAddress as Report } from "@/lib/panel-address";
import { useShell } from "@/shell/context";
import { useRead } from "@/websites/state";

// Settings, Panel address: where people open this panel, the certificate
// it shows them there and when that is renewed, and how to change the
// names (the installer again; this page changes nothing). Admins only: the
// route is adminOnly, so a customer and an admin viewing as one never get
// the section. The words, the checks and the request are
// lib/panel-address.ts; this file is layout.

const day = (iso: string) => formatDateTime(iso, "date");
const datetime = (iso: string) => formatDateTime(iso, "datetime");

// A command to type on the server: left to right in any language, never
// translated, with a button that copies it.
function Command({ text, label, testId }: { text: string; label: string; testId: string }) {
  return <div className="flex min-w-0 flex-col gap-2" data-testid={testId}>
    <pre dir="ltr" translate="no" className="m-0 max-w-full overflow-x-auto rounded-lg border border-border bg-muted p-3 text-start font-mono text-xs whitespace-pre-wrap break-all text-foreground"><code>{text}</code></pre>
    <CopyButton text={text} label={label} testId={`${testId}-copy`} />
  </div>;
}

function Reach({ report }: { report: Report }) {
  const view = reachView(report);
  return <SettingRow title="Address" testId="panel-address-reach" data-kind={view.kind} state={view.kind === "https"
    ? <>
      <ul role="list" data-testid="panel-address-addresses">
        {view.addresses.map((address) => <li key={address}><bdi dir="ltr" translate="no" className="font-mono text-foreground">{address}</bdi></li>)}
      </ul>
      <div>On the server itself it also answers at <bdi dir="ltr" translate="no" className="font-mono">{view.loopback}</bdi>.</div>
    </>
    : <div data-testid="panel-address-loopback">This server only, at <bdi dir="ltr" translate="no" className="font-mono">{view.loopback}</bdi>. It was started without HTTPS, so nobody can open it from another computer by name.</div>}
    below={view.kind !== "https" && <Disclosure label="Open it from your computer">
      <p>Forward the port over SSH, putting the user you sign in to the server with in place of YOUR-USER and your server's address in place of SERVER, then open <bdi dir="ltr" translate="no" className="font-mono">{view.loopback}</bdi> in your browser.</p>
      <Command text={view.tunnel} label="Copy the SSH command" testId="panel-address-tunnel" />
      <p>To let people open it over HTTPS by its name, give it names as shown under “Names and certificate” below.</p>
    </Disclosure>} />;
}

// The Alert's own role: alert for an ended certificate (destructive), none
// for a warning, which is on the page from the start.
function CertificateProblem({ problem }: { problem: Problem }) {
  const Icon = problem.tone === "danger" ? CircleAlert : TriangleAlert;
  return <Alert variant={problem.tone === "danger" ? "destructive" : "warning"} data-testid="panel-address-certificate-problem" data-tone={problem.tone}>
    <Icon aria-hidden="true" />
    <AlertTitle>{problem.what}</AlertTitle>
    <AlertDescription className="flex min-w-0 flex-col gap-2">
      <div>{problem.why}</div>
      <div><span className="font-medium">Next step:</span> {problem.next}</div>
      {problem.technical && <TechnicalDetails>{problem.technical}</TechnicalDetails>}
    </AlertDescription>
  </Alert>;
}

function Certificate({ report }: { report: Report }) {
  const view = certificateView(report, new Date(), day, datetime);
  const https = report.https;
  if (!view || !https) return null;
  const ends = view.kind === "lets_encrypt" ? https.lets_encrypt?.not_after : https.certificate.not_after;
  return <SettingRow title="Certificate" testId="panel-address-certificate" data-kind={view.kind} data-tone={view.tone}
    state={<div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
      <span className="text-foreground" data-testid="panel-address-certificate-title">{view.title}{ends ? `, until ${day(ends)}` : ""}</span>
      <StatusLight tone={view.tone} label={view.status} />
    </div>}
    below={<>
      {view.problems.map((problem) => <CertificateProblem key={problem.what} problem={problem} />)}
      {view.whyNot && <Disclosure label={view.whyNot.title} testId="panel-address-why-not">
        <p>{view.whyNot.why}</p>
        <p><span className="font-medium text-foreground">Next step:</span> {view.whyNot.next}</p>
      </Disclosure>}
      <Disclosure label="About this certificate">
        <ul role="list" className="flex flex-col gap-2" data-testid="panel-address-certificate-lines">
          {view.lines.map((line) => <li key={line} className="wrap-anywhere">{line}</li>)}
        </ul>
      </Disclosure>
    </>} />;
}

function Change({ report }: { report: Report }) {
  const view = changeView(report);
  return <SettingRow title="Names and certificate" testId="panel-address-change" state="Set by the installer. This page changes nothing."
    below={<Disclosure label="How to change them" testId="change-panel-address" bodyClassName="text-foreground">
      <p>{view.intro}</p>
      {view.commands.map((command, index) => <Command key={command} text={command} label={view.commands.length > 1 ? `Copy command ${index + 1}` : "Copy the command"} testId={`panel-address-command-${index + 1}`} />)}
      <ul role="list" className="flex list-disc flex-col gap-1 ps-5 text-muted-foreground" data-testid="panel-address-notes">
        {view.notes.map((note) => <li key={note} className="wrap-anywhere">{note}</li>)}
      </ul>
    </Disclosure>} />;
}

export function PanelAddress() {
  const { viewer } = useShell();
  const allowed = viewer.can(readRoute);
  const load = useCallback((signal: AbortSignal) => getPanelAddress({ signal }), []);
  const { data, problem, loading, retry } = useRead<Report>(undefined, load, whatFailed, allowed);
  if (!allowed) return null;
  return <section id="panel-address" aria-labelledby="panel-address-heading" className="flex scroll-mt-20 flex-col gap-3" data-testid="panel-address">
    <SectionHeader id="panel-address-heading" title="Panel address" tabIndex={-1}>Where people open this panel.</SectionHeader>
    {problem && <ProblemAlert problem={problem} onRetry={retry} retrying={loading} testId="panel-address-problem" />}
    {!data && !problem && <div role="status" aria-label="Loading the panel's address…"><Skeleton className="h-16 w-full" /></div>}
    {data && <>
      <SettingRows labelledBy="panel-address-heading">
        <Reach report={data} />
        <Certificate report={data} />
        <Change report={data} />
      </SettingRows>
      <TechnicalDetails><span dir="ltr" translate="no" className="block text-start" data-testid="panel-address-technical">{technicalDetails(data)}</span></TechnicalDetails>
    </>}
  </section>;
}
