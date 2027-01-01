import { Link } from "@tanstack/react-router";
import { memo, useMemo } from "react";
import { Search } from "lucide-react";
import { InstallerSteps } from "@/components/command-line";
import { DnsWords } from "@/components/dns-help";
import { ProblemAlert } from "@/components/problem-alert";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Input } from "@/components/ui/input";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { Skeleton } from "@/components/ui/skeleton";
import { StatusLight } from "@/components/ui/status-light";
import { TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { certificateFilterActive, certificateFilterFrom, certificateFilterSearch, certificateLines, certificatesCount, certificateShowOptions, endWords, filterCertificates, namesWords, noCertificateFilter, stateWords } from "@/lib/certificates";
import type { CertificateFilter, CertificateLine, CertificateShow } from "@/lib/certificates";
import { certificatesSetUp } from "@/lib/dns-help";
import { listWebsites } from "@/lib/websites-api";
import type { Website } from "@/lib/websites-api";
import { searchFromRows } from "@/lib/website-view";
import { useShell } from "@/shell/context";
import { useRead } from "@/websites/state";
import { linkButton, useAddressFilter } from "@/WebsitesPage";

// Certificates: every website with its certificate, when it ends, and what
// keeps one from being there. It only looks: each row opens the website's
// own Domains and SSL page, or its Settings where the cause is there.

const panel = "rounded-lg border border-border bg-card";
// Under this width a row stacks, as the Websites list's do.
const narrow = "@max-[46rem]:p-0";

export function CertificatesPage() {
  const { viewer } = useShell();
  const allowed = !viewer.restricted;
  const { data, problem, loading, retry } = useRead<Website[]>("certificates", (signal) => listWebsites({ signal }), "The websites' certificates could not be read.", allowed);
  const { off, lines } = useMemo(() => certificateLines(data ?? []), [data]);
  if (!allowed) return null;
  return <div className="flex w-full flex-col gap-6" data-testid="certificates-page">
    {problem && <ProblemAlert problem={data ? { ...problem, next: `${problem.next} The list is from the last successful read.`.trim() } : problem} onRetry={retry} retrying={loading} testId="certificates-problem" />}
    {!data && !problem && <div role="status" aria-label="Reading the websites' certificates…" className="flex flex-col gap-3"><Skeleton className="h-10" /><Skeleton className="h-48" /></div>}
    {data && off && <Alert variant="warning" data-testid="certificates-off">
      <AlertTitle>Certificates are not set up on this server</AlertTitle>
      <AlertDescription className="flex min-w-0 flex-col gap-2">
        <div>No website gets a certificate, and none is renewed.</div>
        <InstallerSteps step={certificatesSetUp} testId="certificates-install" className="text-foreground" />
      </AlertDescription>
    </Alert>}
    {data && (lines.length === 0
      ? <Empty className={panel} data-testid="certificates-empty">
        <EmptyHeader>
          <EmptyTitle level={2}>No websites yet</EmptyTitle>
          <EmptyDescription>A website's certificate is listed here once the website is made.</EmptyDescription>
        </EmptyHeader>
      </Empty>
      : <CertificateList lines={lines} off={off} />)}
  </div>;
}

function CertificateList({ lines, off }: { lines: CertificateLine[]; off: boolean }) {
  const [filter, setFilter] = useAddressFilter(certificateFilterFrom, certificateFilterSearch);
  const active = certificateFilterActive(filter);
  const shown = useMemo(() => filterCertificates(lines, filter), [lines, filter]);
  return <div className="flex min-w-0 flex-col gap-4">
    <p className="max-w-prose text-sm text-muted-foreground">
      {off ? undefined : "The panel gets a certificate from Let's Encrypt for each running website whose domain points at this server, and renews it 30 days before it ends. "}
      The panel's own certificate is in <Link to="/settings" hash="panel-address" className="text-foreground underline underline-offset-4" data-testid="certificates-panel-own">Settings</Link>.
    </p>
    {(lines.length >= searchFromRows || active) && <ListFilter filter={filter} onChange={setFilter} />}
    <div role="status" className="text-sm text-muted-foreground tabular-nums" data-testid="certificates-count">{certificatesCount(lines, shown.length, active)}</div>
    {shown.length === 0
      ? <Empty className={panel} data-testid="certificates-no-match">
        <EmptyHeader><EmptyTitle level={2}>No website matches</EmptyTitle></EmptyHeader>
        <EmptyContent><Button type="button" variant="outline" onClick={() => setFilter(noCertificateFilter)} data-testid="certificates-clear">Clear search and filter</Button></EmptyContent>
      </Empty>
      : <CertificateTable lines={shown} off={off} />}
  </div>;
}

function ListFilter({ filter, onChange }: { filter: CertificateFilter; onChange: (next: CertificateFilter, typing?: boolean) => void }) {
  return <div className="flex flex-wrap items-center gap-2" role="search" aria-label="Find a domain">
    <div className="relative min-w-0 grow basis-64">
      <Search className="pointer-events-none absolute start-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
      <Input type="search" name="certificates-search" autoComplete="off" autoCapitalize="none" spellCheck={false} maxLength={100} className="ps-9" aria-label="Search by domain" placeholder="Domain…"
        value={filter.query} onChange={(event) => onChange({ ...filter, query: event.target.value }, true)} data-testid="certificates-search" />
    </div>
    <NativeSelect aria-label="Which websites" value={filter.show} onChange={(event) => onChange({ ...filter, show: event.target.value as CertificateShow })} data-testid="certificates-show">
      {certificateShowOptions.map((option) => <NativeSelectOption key={option.value} value={option.value}>{option.label}</NativeSelectOption>)}
    </NativeSelect>
  </div>;
}

// The shell draws again every few seconds; the rows only when they changed.
const CertificateTable = memo(function CertificateTable({ lines, off }: { lines: CertificateLine[]; off: boolean }) {
  return <div className={`${panel} @container overflow-hidden`}>
    <div className="overflow-x-auto focus-visible:-outline-offset-2" role="region" aria-label="Websites' certificates" tabIndex={0}>
      <table className="w-full caption-bottom text-sm @max-[46rem]:block" data-testid="certificates-table">
        <caption className="sr-only">Each website's certificate, when it ends, and whether visitors are always sent to https.</caption>
        <TableHeader className="@max-[46rem]:hidden">
          <TableRow className="hover:bg-transparent">
            <TableHead scope="col">Website</TableHead>
            <TableHead scope="col">Certificate</TableHead>
            <TableHead scope="col">Ends</TableHead>
            <TableHead scope="col">Always use HTTPS</TableHead>
            <TableHead scope="col"><span className="sr-only">Its page</span></TableHead>
          </TableRow>
        </TableHeader>
        <tbody className="@max-[46rem]:block [&_tr:last-child]:border-0">{lines.map((line) => <CertificateRow key={line.account_id} line={line} off={off} />)}</tbody>
      </table>
    </div>
  </div>;
});

const nothing = <span className="text-muted-foreground" aria-hidden="true">–</span>;
const narrowOnly = "text-muted-foreground @min-[46rem]:hidden";

function CertificateRow({ line, off }: { line: CertificateLine; off: boolean }) {
  const state = stateWords(line, off), end = endWords(line);
  return <TableRow data-testid="certificate-row" data-domain={line.domain} data-state={line.state} data-needs={String(line.needs)}
    className="@max-[46rem]:flex @max-[46rem]:flex-wrap @max-[46rem]:items-baseline @max-[46rem]:gap-x-4 @max-[46rem]:gap-y-1 @max-[46rem]:px-4 @max-[46rem]:py-3 @max-[46rem]:hover:bg-transparent">
    <th scope="row" className={`px-3 py-2 text-start align-top font-medium wrap-anywhere text-foreground @min-[46rem]:min-w-44 @max-[46rem]:basis-full ${narrow}`}>
      <bdi translate="no">{line.domain}</bdi>
      {line.stopped && <span className="block text-xs font-normal text-muted-foreground">{line.stopped}</span>}
      {line.others.length > 0 && <span className="block text-xs font-normal text-muted-foreground" data-testid="certificate-others">and <DnsWords words={namesWords(line.others)} /></span>}
    </th>
    <TableCell className={`align-top whitespace-normal ${narrow} @max-[46rem]:basis-full`}>
      <span className="flex min-w-0 flex-col gap-1">
        <StatusLight tone={state.tone} label={state.label} />
        {line.why && <span className="max-w-prose text-xs text-muted-foreground wrap-anywhere" data-testid="certificate-why"><DnsWords words={line.why} /></span>}
        {line.copied && line.state === "valid" && <span className="text-xs text-muted-foreground">Copied from the old server</span>}
        {line.own && <span className="text-xs text-muted-foreground" data-testid="certificate-own">The website's own certificate</span>}
        {line.unreached.length > 0 && <StatusLight tone="warning" label={<>Check the DNS of <DnsWords words={namesWords(line.unreached)} /></>} />}
        {line.uncovered.length > 0 && <StatusLight tone="neutral" label={<>{line.own ? "Not named in it: " : off ? "Not for " : "Not yet for "}<DnsWords words={namesWords(line.uncovered)} /></>} />}
      </span>
    </TableCell>
    <TableCell className={`align-top whitespace-nowrap tabular-nums @max-[46rem]:whitespace-normal ${narrow} ${end ? "" : "@max-[46rem]:hidden"}`} data-testid="certificate-end">{end
      ? <><span className={narrowOnly}>{line.state === "expired" ? "Ended " : "Ends "}</span>{end.day}{end.left && <span className="block text-xs text-muted-foreground @max-[46rem]:inline"><span className="@min-[46rem]:hidden">, </span>{end.left}</span>}</>
      : nothing}</TableCell>
    <TableCell className={`align-top ${narrow} ${line.forced === undefined ? "@max-[46rem]:hidden" : ""}`} data-testid="certificate-forced">{line.forced === undefined ? nothing
      : <><span className={narrowOnly}>Always use HTTPS: </span>{line.forced ? "On" : <span className="text-muted-foreground">Off</span>}</>}</TableCell>
    <TableCell className={`text-end align-top ${narrow} @max-[46rem]:basis-full @max-[46rem]:pt-2 @max-[46rem]:text-start`}>
      {line.fix === "settings"
        ? <Link to="/websites/sites/$accountId/settings" params={{ accountId: line.account_id }} className={linkButton("outline", "", "sm")} data-testid="certificate-open">Open Settings<span className="sr-only">: <bdi translate="no">{line.domain}</bdi></span></Link>
        : <Link to="/websites/sites/$accountId/domains" params={{ accountId: line.account_id }} hash={line.own ? "own-certificate" : line.needs && !off ? undefined : "certificate"} className={linkButton("outline", "", "sm")} data-testid="certificate-open">Open<span className="sr-only">: <bdi translate="no">{line.domain}</bdi></span></Link>}
    </TableCell>
  </TableRow>;
}
