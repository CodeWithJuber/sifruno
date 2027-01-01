import { Link } from "@tanstack/react-router";
import { Search } from "lucide-react";
import { CopyValue } from "@/components/dns-help";
import { ProblemAlert } from "@/components/problem-alert";
import { SettingRow, SettingRows } from "@/components/setting-row";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Input } from "@/components/ui/input";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { Skeleton } from "@/components/ui/skeleton";
import { StatusLight } from "@/components/ui/status-light";
import { TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { dnsZonesRoute, filterZones, leadsTo, noZoneFilter, parentZone, readDnsZones, unreadProblem, zoneAction, zoneFilterActive, zoneFilterFrom, zoneFilterSearch, zoneNeedsWords, zoneShowOptions, zoneStateWords, zonesCount, zonesFailed } from "@/lib/dns-zones";
import type { DnsZones, ZoneFilter, ZoneLine, ZoneShow } from "@/lib/dns-zones";
import { searchFromRows } from "@/lib/website-view";
import { useShell } from "@/shell/context";
import { useRead } from "@/websites/state";
import { linkButton, useAddressFilter } from "@/WebsitesPage";

// DNS: the server's two name servers, and every website with whether this
// server answers for its domain. It only looks: each row opens the DNS part
// of the website's own Domains and SSL page, where records are changed.

const panel = "rounded-lg border border-border bg-card";
// Under this width a row stacks, as the Websites list's do.
const narrow = "@max-[42rem]:p-0";

export function DnsZonesPage() {
  const { viewer } = useShell();
  const allowed = viewer.can(dnsZonesRoute);
  const { data, problem, loading, retry } = useRead<DnsZones>("dns", (signal) => readDnsZones({ signal }), zonesFailed, allowed);
  if (!allowed) return null;
  return <div className="flex w-full flex-col gap-6" data-testid="dns-page">
    {problem && <ProblemAlert problem={data ? { ...problem, next: `${problem.next} The list is from the last successful read.`.trim() } : problem} onRetry={retry} retrying={loading} testId="dns-page-problem" />}
    {!data && !problem && <div role="status" aria-label="Reading the websites' DNS…" className="flex flex-col gap-3"><Skeleton className="h-28" /><Skeleton className="h-48" /></div>}
    {data && !data.available && <Empty className={panel} data-testid="dns-page-off">
      <EmptyHeader>
        <EmptyTitle level={2}>This server does not host DNS</EmptyTitle>
        <EmptyDescription>Your websites' domains use name servers somewhere else, and that works. To host their DNS here, run the installer again on the server with <code translate="no">--dns</code>.</EmptyDescription>
      </EmptyHeader>
    </Empty>}
    {data?.available && <>
      <NameServers zones={data} />
      <ZoneList zones={data.zones} ready={data.ready} retry={retry} retrying={loading} />
    </>}
  </div>;
}

// What a domain's registrar has to be told, once for every website.
function NameServers({ zones }: { zones: DnsZones }) {
  if (!zones.ready) return <Alert variant="warning" role="status" data-testid="dns-page-not-ready">
    <AlertTitle>DNS cannot be turned on for a website yet</AlertTitle>
    <AlertDescription>{zones.not_ready}</AlertDescription>
  </Alert>;
  return <SettingRows label="This server's name servers">
    <SettingRow level={2} title="Name servers" state="A domain uses its DNS zone here once its registrar names these two." testId="dns-page-nameservers"
      below={<ul role="list" className="grid gap-3 sm:grid-cols-2">{zones.nameservers.map((name) => <li key={name} className="flex min-w-0 flex-col gap-1">
        <CopyValue value={name} label="name server" testId="dns-page-nameserver" />
        <span className="text-xs text-muted-foreground">leads to <span className="font-mono" dir="ltr" translate="no">{leadsTo(zones, name)}</span>{zones.second?.name === name ? ", the second name server" : ""}</span>
      </li>)}</ul>} />
  </SettingRows>;
}

function ZoneList({ zones, ready, retry, retrying }: { zones: ZoneLine[]; ready: boolean; retry: () => unknown; retrying: boolean }) {
  const [filter, setFilter] = useAddressFilter(zoneFilterFrom, zoneFilterSearch);
  const many = zones.length >= searchFromRows;
  const active = zoneFilterActive(filter);
  const shown = filterZones(zones, filter);
  const clear = () => setFilter(noZoneFilter);
  const unread = unreadProblem(zones);
  if (zones.length === 0) return <Empty className={panel} data-testid="dns-page-empty">
    <EmptyHeader>
      <EmptyTitle level={2}>No websites yet</EmptyTitle>
      <EmptyDescription>A website's domain is listed here once the website is made.</EmptyDescription>
    </EmptyHeader>
  </Empty>;
  return <section className="flex min-w-0 flex-col gap-4" aria-labelledby="dns-websites-heading">
    <h2 id="dns-websites-heading">Websites' domains</h2>
    {unread && <ProblemAlert problem={unread} onRetry={retry} retrying={retrying} testId="dns-page-unread" />}
    {(many || active) && <ListFilter filter={filter} onChange={setFilter} />}
    <div role="status" className="text-sm text-muted-foreground tabular-nums" data-testid="dns-page-count">{zonesCount(zones, shown.length, active)}</div>
    {shown.length === 0
      ? <Empty className={panel} data-testid="dns-page-no-match">
        <EmptyHeader><EmptyTitle level={3}>No website matches</EmptyTitle></EmptyHeader>
        <EmptyContent><Button type="button" variant="outline" onClick={clear} data-testid="dns-page-clear">Clear search and filter</Button></EmptyContent>
      </Empty>
      : <ZoneTable zones={shown} all={zones} ready={ready} />}
  </section>;
}

function ListFilter({ filter, onChange }: { filter: ZoneFilter; onChange: (next: ZoneFilter, typing?: boolean) => void }) {
  return <div className="flex flex-wrap items-center gap-2" role="search" aria-label="Find a domain">
    <div className="relative min-w-0 grow basis-64">
      <Search className="pointer-events-none absolute start-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
      <Input type="search" name="dns-search" autoComplete="off" autoCapitalize="none" spellCheck={false} maxLength={100} className="ps-9" aria-label="Search by domain" placeholder="Domain…"
        value={filter.query} onChange={(event) => onChange({ ...filter, query: event.target.value }, true)} data-testid="dns-page-search" />
    </div>
    <NativeSelect aria-label="Which websites" value={filter.show} onChange={(event) => onChange({ ...filter, show: event.target.value as ZoneShow })} data-testid="dns-page-show">
      {zoneShowOptions.map((option) => <NativeSelectOption key={option.value} value={option.value}>{option.label}</NativeSelectOption>)}
    </NativeSelect>
  </div>;
}

function ZoneTable({ zones, all, ready }: { zones: ZoneLine[]; all: ZoneLine[]; ready: boolean }) {
  return <div className={`${panel} @container overflow-hidden`}>
    <div className="overflow-x-auto focus-visible:-outline-offset-2" role="region" aria-label="Websites' domains and their DNS" tabIndex={0}>
      <table className="w-full caption-bottom text-sm @max-[42rem]:block" data-testid="dns-page-table">
        <caption className="sr-only">Each website's domain, whether this server hosts its DNS, and its records.</caption>
        <TableHeader className="@max-[42rem]:hidden">
          <TableRow className="hover:bg-transparent">
            <TableHead scope="col">Domain</TableHead>
            <TableHead scope="col">DNS</TableHead>
            <TableHead scope="col">Records</TableHead>
            <TableHead scope="col">DNSSEC</TableHead>
            <TableHead scope="col"><span className="sr-only">Its DNS records</span></TableHead>
          </TableRow>
        </TableHeader>
        <tbody className="@max-[42rem]:block [&_tr:last-child]:border-0">{zones.map((zone) => <ZoneRow key={zone.account_id} zone={zone} all={all} ready={ready} />)}</tbody>
      </table>
    </div>
  </div>;
}

const light = { hosted: "success", none: "neutral", not_read: "danger" } as const;
const narrowOnly = "text-muted-foreground @min-[42rem]:hidden";

function ZoneRow({ zone, all, ready }: { zone: ZoneLine; all: ZoneLine[]; ready: boolean }) {
  const here = zone.state === "hosted", parent = parentZone(zone, all);
  return <TableRow data-testid="dns-page-row" data-domain={zone.domain} data-state={zone.state} data-needs={zone.needs}
    className="@max-[42rem]:flex @max-[42rem]:flex-wrap @max-[42rem]:items-baseline @max-[42rem]:gap-x-4 @max-[42rem]:gap-y-1 @max-[42rem]:px-4 @max-[42rem]:py-3 @max-[42rem]:hover:bg-transparent">
    <th scope="row" className={`px-3 py-3 text-start align-middle font-medium wrap-anywhere text-foreground @min-[42rem]:min-w-44 @max-[42rem]:basis-full ${narrow}`} translate="no">{zone.domain}</th>
    <TableCell className={`whitespace-normal ${narrow} @max-[42rem]:basis-full`}>
      <span className="flex min-w-0 flex-col gap-1">
        <StatusLight tone={light[zone.state]} label={parent ? <>In the zone of <bdi translate="no">{parent}</bdi></> : zoneStateWords[zone.state]} />
        {zone.needs && <StatusLight tone="warning" label={zoneNeedsWords[zone.needs]} />}
      </span>
    </TableCell>
    <TableCell className={`tabular-nums ${narrow} ${here ? "" : "@max-[42rem]:hidden"}`} data-testid="dns-page-records">{here
      ? <>{zone.records}<span className={narrowOnly}> {zone.records === 1 ? "record" : "records"}</span></> : <span className="text-muted-foreground" aria-hidden="true">–</span>}</TableCell>
    <TableCell className={`${narrow} ${here ? "" : "@max-[42rem]:hidden"}`} data-testid="dns-page-signed">{here
      ? <><span className={narrowOnly}>DNSSEC: </span>{zone.signed ? "Signed" : <span className="text-muted-foreground">Off</span>}</> : <span className="text-muted-foreground" aria-hidden="true">–</span>}</TableCell>
    <TableCell className={`text-end ${narrow} @max-[42rem]:basis-full @max-[42rem]:pt-2 @max-[42rem]:text-start`}>
      <Link to="/websites/sites/$accountId/domains" params={{ accountId: zone.account_id }} hash="dns" className={linkButton("outline", "", "sm")} data-testid="dns-page-open">{zoneAction(zone, ready, all)}<span className="sr-only">: {zone.domain}</span></Link>
    </TableCell>
  </TableRow>;
}
