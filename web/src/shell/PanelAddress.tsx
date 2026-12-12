import { useCallback } from "react";
import { CircleAlert, Info, TriangleAlert } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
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
  return <section aria-labelledby="panel-address-reach-heading" className="flex min-w-0 flex-col gap-3" data-testid="panel-address-reach" data-kind={view.kind}>
    <h3 id="panel-address-reach-heading" className="text-base font-medium">Where it answers</h3>
    {view.kind === "https"
      ? <>
        <div className="text-sm">People open the panel over HTTPS at {view.addresses.length === 1 ? "this address" : "these addresses"}:</div>
        <ul role="list" className="flex flex-col rounded-lg border border-border" data-testid="panel-address-addresses">
          {view.addresses.map((address) => <li key={address} className="min-w-0 border-t border-border px-3 py-2 first:border-t-0">
            <bdi dir="ltr" translate="no" className="font-mono text-sm wrap-anywhere">{address}</bdi>
          </li>)}
        </ul>
        <div className="text-sm text-muted-foreground">On the server itself it also answers at <bdi dir="ltr" translate="no" className="font-mono">{view.loopback}</bdi>.</div>
      </>
      : <Alert variant="info" data-testid="panel-address-loopback">
        <Info aria-hidden="true" />
        <AlertTitle>The panel answers on this server only</AlertTitle>
        <AlertDescription className="flex min-w-0 flex-col gap-3">
          <div>It was started without an HTTPS listener, so it answers only at <bdi dir="ltr" translate="no" className="font-mono">{view.loopback}</bdi> on the server itself, and nobody can open it from another computer by name.</div>
          <div>To open it from your computer now, forward the port over SSH, putting the user you sign in to the server with in place of YOUR-USER and your server's address in place of SERVER, then open <bdi dir="ltr" translate="no" className="font-mono">{view.loopback}</bdi> in your browser:</div>
          <Command text={view.tunnel} label="Copy the SSH command" testId="panel-address-tunnel" />
          <div>To let people open it over HTTPS by its name, give it names as shown under "Change the names or the certificate" below.</div>
        </AlertDescription>
      </Alert>}
  </section>;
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
  if (!view) return null;
  return <section aria-labelledby="panel-address-certificate-heading" className="flex min-w-0 flex-col gap-3" data-testid="panel-address-certificate" data-kind={view.kind} data-tone={view.tone}>
    <h3 id="panel-address-certificate-heading" className="text-base font-medium">Certificate</h3>
    <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
      <span className="font-medium" data-testid="panel-address-certificate-title">{view.title}</span>
      <StatusLight tone={view.tone} label={view.status} />
    </div>
    <ul role="list" className="flex max-w-prose flex-col gap-2 text-sm" data-testid="panel-address-certificate-lines">
      {view.lines.map((line) => <li key={line} className="wrap-anywhere">{line}</li>)}
    </ul>
    {view.problems.map((problem) => <CertificateProblem key={problem.what} problem={problem} />)}
    {view.whyNot && <Alert variant="info" data-testid="panel-address-why-not">
      <Info aria-hidden="true" />
      <AlertTitle>{view.whyNot.title}</AlertTitle>
      <AlertDescription className="flex min-w-0 flex-col gap-2">
        <div>{view.whyNot.why}</div>
        <div><span className="font-medium">Next step:</span> {view.whyNot.next}</div>
      </AlertDescription>
    </Alert>}
  </section>;
}

function Change({ report }: { report: Report }) {
  const view = changeView(report);
  return <section aria-labelledby="panel-address-change-heading" className="flex min-w-0 flex-col gap-3" data-testid="panel-address-change">
    <h3 id="panel-address-change-heading" className="text-base font-medium">Change the names or the certificate</h3>
    <div className="max-w-prose text-sm">{view.intro}</div>
    {view.commands.map((command, index) => <Command key={command} text={command} label={view.commands.length > 1 ? `Copy command ${index + 1}` : "Copy the command"} testId={`panel-address-command-${index + 1}`} />)}
    <ul role="list" className="flex max-w-prose list-disc flex-col gap-1 ps-5 text-sm text-muted-foreground" data-testid="panel-address-notes">
      {view.notes.map((note) => <li key={note} className="wrap-anywhere">{note}</li>)}
    </ul>
  </section>;
}

export function PanelAddress() {
  const { viewer } = useShell();
  const allowed = viewer.can(readRoute);
  const load = useCallback((signal: AbortSignal) => getPanelAddress({ signal }), []);
  const { data, problem, loading, retry } = useRead<Report>(undefined, load, whatFailed, allowed);
  if (!allowed) return null;
  return <section id="panel-address" aria-labelledby="panel-address-heading" className="flex scroll-mt-20 flex-col gap-6" data-testid="panel-address">
    <div>
      <h2 id="panel-address-heading" tabIndex={-1} className="outline-none">Panel address</h2>
      <div className="mt-1 text-sm text-muted-foreground">Where people open this panel, and the certificate it shows them there.</div>
    </div>
    {problem && <ProblemAlert problem={problem} onRetry={retry} retrying={loading} testId="panel-address-problem" />}
    {!data && !problem && <div className="flex flex-col gap-3" role="status" aria-label="Loading the panel's address…"><Skeleton className="h-9 w-full max-w-md" /><Skeleton className="h-9 w-full max-w-md" /></div>}
    {data && <>
      <Reach report={data} />
      <Certificate report={data} />
      <Change report={data} />
      <TechnicalDetails><span dir="ltr" translate="no" className="block text-start" data-testid="panel-address-technical">{technicalDetails(data)}</span></TechnicalDetails>
    </>}
  </section>;
}
