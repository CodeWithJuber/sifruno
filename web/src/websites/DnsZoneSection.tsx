import { useEffect, useRef, useState } from "react";
import type { FormEvent, ReactNode } from "react";
import { FileDown, History, Pencil, Plus, RefreshCw, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Textarea } from "@/components/ui/textarea";
import { Disclosure } from "@/components/disclosure";
import { SettingRow } from "@/components/setting-row";
import { actorWords, canEdit, checkName, checkTtl, checkValues, customerIntro, defaultTtl, displayName, editableTypes, eventWords, keptWords, nameserverAddress, nameserverRepair, relativeName, zoneNameservers } from "@/lib/website-dns-api";
import type { DnsRecordSet, DnsRecordType, WebsiteDns } from "@/lib/website-dns-api";
import { CopyValue, DnsWords, useDnsCheck } from "@/components/dns-help";
import { StatusLight } from "@/components/ui/status-light";
import { checkedWhen, checkingLabel, nameServersChanged, nameServersCheckIntro, nameServersCheckLabel, nameServersNotRead, nameServersResult, nameServersSummary, nameServersTiming } from "@/lib/dns-help";
import { checkRound, dsFirst, dsFirstStands, dsGoesFirst, dsResult, signedAt, turnOffSignedEffects, zoneKeys } from "@/lib/dnssec";
import type { DsResult } from "@/lib/dnssec";
import { formatDateTime } from "@/lib/format";
import { dayLabel } from "@/lib/websites-api";
import { useShell } from "@/shell/context";
import { BusyButton } from "./busy-button";
import { DnssecBox, Effects, SignDialog, StopForm, StopSigningDialog } from "./DnssecBox";
import { ImportRecordsDialog } from "./ImportRecordsDialog";
import { useHostName } from "./state";
import { removeKey, useWebsiteDns } from "./use-website-dns";
import { ProblemAlert } from "@/components/problem-alert";
import { Outcome } from "@/WebsitesPage";

// A website's DNS zone on its Domains and SSL page. An admin turns DNS
// hosting on and off, adds, edits and removes the zone's records, and takes
// them over from the zone file of the domain's old DNS host, or from the one
// the website's move kept. A customer changes the records its host does not keep, and reads why the
// others are kept; it sees nothing here while its zone is not hosted on
// this server, as there is nothing it could do. Both can check whether the
// domain uses the zone's name servers yet (canCheck: the login may, and the
// panel knows this server's address to compare with). Each change names the
// zone serial the page showed; a refusal says why and what to do next.

const panel = "rounded-lg border border-border bg-card";
const body = "flex flex-col gap-3 px-4 pb-4 md:px-6";
// A value longer than this is cut, with a fold-out that shows and copies it.
const longValue = 48;
const valueHints: Record<DnsRecordType, string> = {
  A: "One IPv4 address per line, such as 203.0.113.10",
  AAAA: "One IPv6 address per line, such as 2001:db8::10",
  CNAME: "The one host name this name stands for, such as shop.example.net",
  MX: "A priority and a mail server per line, such as 10 mail.example.com",
  TXT: "One text per line, such as v=spf1 include:_spf.example.net -all",
};

export function DnsZoneSection({ accountId, revision, live, canCheck }: { accountId: string; revision: number; live: boolean; canCheck: boolean }) {
  const { viewer } = useShell();
  const hostName = useHostName();
  const customer = viewer.restricted;
  const d = useWebsiteDns(accountId, revision);
  const [editing, setEditing] = useState<DnsRecordSet | "new">();
  const [removing, setRemoving] = useState<DnsRecordSet>();
  const [turningOff, setTurningOff] = useState(false);
  const [signing, setSigning] = useState<false | "sign" | "stop">(false);
  const [importing, setImporting] = useState<false | "file" | "old">(false);
  const heading = useRef<HTMLHeadingElement>(null);
  const zone = d.zone;
  // Which zone the check's answer is about (checkRound).
  const [round, setRound] = useState({ keys: "", round: 0 });
  const next = zone?.hosted ? checkRound(round, zoneKeys(zone)) : round;
  if (next !== round) setRound(next);
  const canChange = live && viewer.can("POST /api/v1/websites/sites/{account_id}/dns/records");
  const region = <div aria-live="polite" className="sr-only" data-testid="dns-announcer">{d.announcement}</div>;
  const back = (ok: boolean) => { if (ok) { setEditing(undefined); setRemoving(undefined); setTurningOff(false); setSigning(false); setImporting(false); window.requestAnimationFrame(() => heading.current?.focus()); } };

  const header = <div className="flex items-center gap-3 p-4 md:px-6">
    <h2 id="dns-heading" ref={heading} tabIndex={-1} className="outline-none">DNS zone</h2>
    {zone?.hosted && <span className="sr-only" data-testid="dns-hosted">Hosted here</span>}
  </div>;

  if (customer && (zone ? !zone.hosted : !d.problem)) return null;
  if (!zone) return <section id="dns" className={`${panel} scroll-mt-20`} aria-labelledby="dns-heading" data-testid="dns-section">
    {header}
    <div className={body}>{d.problem
      ? <ProblemAlert problem={d.problem} onRetry={d.reload} testId="dns-problem" />
      : d.loading && <div aria-busy="true"><span className="sr-only">Loading the DNS zone…</span><Skeleton className="h-16 w-full" /></div>}</div>
    {region}
  </section>;

  const said = d.busy === undefined ? d.notice : "";
  const notice = !editing && !removing && !turningOff && !signing && !importing && said;
  const canDisable = zone.hosted && live && viewer.can("POST /api/v1/websites/sites/{account_id}/dns/disable");
  return <section id="dns" className={`${panel} scroll-mt-20`} aria-labelledby="dns-heading" data-testid="dns-section" data-hosted={String(zone.hosted)}>
    {header}
    {(notice || d.problem || !zone.available || !zone.hosted || d.failed("enable")) && <div className={body}>
      {notice && <div className="wrap-anywhere"><Outcome text={said} testId="dns-notice" /></div>}
      {d.problem && <ProblemAlert problem={{ ...d.problem, next: `${d.problem.next} The zone below is from the last successful read.` }} onRetry={d.reload} testId="dns-problem" />}
      {!zone.available && <p className="text-sm text-muted-foreground" data-testid="dns-not-installed">
        This server does not host DNS. To host it here, run the installer again on the server with <code translate="no">--dns</code>.
      </p>}
      {zone.available && !zone.hosted && <NotHosted zone={zone} live={live} busy={d.busy === "enable"} onEnable={() => void d.enable().then(back)} />}
      {d.failed("enable") && <ProblemAlert problem={d.failed("enable")!} testId="dns-enable-problem" />}
    </div>}
    {zone.hosted && <>
      <AtRegistrar key={next.round} zone={zone} canCheck={canCheck} admin={!customer} hostName={hostName} busy={Boolean(d.busy)}
        onSign={live && viewer.can("POST /api/v1/websites/sites/{account_id}/dns/sign") ? () => { d.reset(); setSigning("sign"); } : undefined}
        onStop={live && viewer.can("POST /api/v1/websites/sites/{account_id}/dns/unsign") ? () => { d.reset(); setSigning("stop"); } : undefined}>
        <NameserverRepair zone={zone} busy={d.busy === "nameservers"} disabled={Boolean(d.busy)} onRepair={() => { d.reset(); void d.repair().then(back); }} />
        {d.failed("nameservers") && <ProblemAlert problem={d.failed("nameservers")!} testId="dns-nameservers-problem" />}
      </AtRegistrar>
      <div className="flex flex-col gap-2 border-t border-border px-4 py-3 md:px-6">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <h3>Records</h3>
          {canChange && <div className="flex flex-wrap gap-2">
            {zone.old_records && <Button variant="outline" size="sm" disabled={Boolean(d.busy)} onClick={() => { d.reset(); d.forgetImport(); setImporting("old"); void d.previewOld(); }} data-testid="open-old-records"><History aria-hidden="true" />Records from the old server</Button>}
            <Button variant="outline" size="sm" disabled={Boolean(d.busy)} onClick={() => { d.reset(); d.forgetImport(); setImporting("file"); }} data-testid="open-import-records"><FileDown aria-hidden="true" />Import records</Button>
            <Button variant="outline" size="sm" disabled={Boolean(d.busy)} onClick={() => { d.reset(); setEditing("new"); }} data-testid="open-add-record"><Plus aria-hidden="true" />Add record</Button>
          </div>}
        </div>
        {customer && <p className="text-sm text-muted-foreground" data-testid="dns-customer-intro">{customerIntro(hostName)}</p>}
      </div>
      <RecordList zone={zone} canChange={canChange} hostName={hostName} busy={Boolean(d.busy)} onEdit={(set) => { d.reset(); setEditing(set); }} onRemove={(set) => { d.reset(); setRemoving(set); }} />
    </>}
    {(zone.recent.length > 0 || canDisable) && <div className="flex flex-wrap items-start justify-between gap-3 border-t border-border px-4 py-3 md:px-6">
      {zone.recent.length > 0 && <div className="min-w-0 grow basis-64"><Recent zone={zone} customer={customer} hostName={hostName} /></div>}
      {zone.hosted && live && viewer.can("POST /api/v1/websites/sites/{account_id}/dns/disable") && <div><Button variant="ghost" size="sm" className="text-destructive" disabled={Boolean(d.busy)} onClick={() => { d.reset(); setTurningOff(true); }} data-testid="open-disable-dns">Turn off DNS hosting</Button></div>}
    </div>}

    {zone.hosted && <RecordDialog zone={zone} editing={editing} busy={d.busy === "save"} problem={d.failed("save")}
      onClose={() => { if (!d.busy) setEditing(undefined); }} onSave={(name, type, ttl, values) => void d.save(name, type, ttl, values).then(back)} />}

    {zone.hosted && <ImportRecordsDialog open={importing !== false} moved={importing === "old"} old={d.old} domain={zone.domain} preview={d.importing?.preview} look={d.importing?.look ?? 0}
      reading={d.busy === "preview"} writing={d.busy === "import"} readProblem={d.failed("preview")} writeProblem={d.failed("import")}
      onClose={() => { if (d.busy !== "import") { setImporting(false); d.forgetImport(); } }} onBack={() => { d.reset(); d.backToFile(); }}
      onRead={(text) => void d.preview(text)} onTake={(records) => void d.take(records).then(back)} />}

    <Dialog open={removing !== undefined} onOpenChange={(next) => { if (!next && !d.busy) setRemoving(undefined); }}>
      <DialogContent className="sm:max-w-md" showCloseButton={false} data-testid="remove-record-dialog">
        <DialogHeader>
          <DialogTitle className="wrap-anywhere leading-snug">Remove the {removing?.type} record of <bdi translate="no">{removing ? displayName(removing.name, zone.domain) : ""}</bdi>?</DialogTitle>
          <DialogDescription>This server stops answering with its values. Other places can keep the old answer until its time to live has passed.</DialogDescription>
        </DialogHeader>
        {removing && d.failed(removeKey(removing)) && <ProblemAlert problem={d.failed(removeKey(removing))!} testId="remove-record-problem" />}
        <DialogFooter>
          <DialogClose render={<Button type="button" variant="outline" />} disabled={Boolean(d.busy)} data-testid="cancel-remove-record">Keep the record</DialogClose>
          <BusyButton type="button" variant="destructive" busy={removing !== undefined && d.busy === removeKey(removing)} busyLabel="Removing…" onClick={() => { if (removing) void d.remove(removing).then(back); }} data-testid="confirm-remove-record">Remove record</BusyButton>
        </DialogFooter>
      </DialogContent>
    </Dialog>
    <SignDialog open={signing === "sign"} domain={zone.domain} busy={d.busy === "sign"} problem={d.failed("sign")} onClose={() => setSigning(false)} onSign={() => void d.sign().then(back)} />
    <StopSigningDialog open={signing === "stop"} domain={zone.domain} busy={d.busy === "unsign"} problem={d.failed("unsign")} typeDomain={d.typeDomain} onClose={() => setSigning(false)} onStop={(typed) => void d.unsign(typed).then(back)} />
    <Dialog open={turningOff} onOpenChange={(next) => { if (!next && !d.busy) setTurningOff(false); }}>
      <DialogContent className="sm:max-w-md" showCloseButton={false} data-testid="disable-dns-dialog">
        <DialogHeader>
          <DialogTitle className="wrap-anywhere leading-snug">Turn off DNS hosting for <bdi translate="no">{zone.domain}</bdi>?</DialogTitle>
          <DialogDescription>The zone and its records are removed, and no backup holds them: copy what you need first. If the name servers still point here, the domain stops working until they point somewhere else.</DialogDescription>
        </DialogHeader>
        {zone.signed && !d.typeDomain && <div data-testid="disable-dns-signed"><Effects items={turnOffSignedEffects} /></div>}
        {d.failed("disable") && <ProblemAlert problem={d.failed("disable")!} testId="disable-dns-problem" />}
        <StopForm id="disable-dns-confirm" domain={zone.domain} busy={d.busy === "disable"} typeDomain={d.typeDomain} keep="Keep hosting it" go="Turn off DNS hosting" going="Turning off…" testId="disable-dns" onGo={(typed) => void d.disable(typed).then(back)} />
      </DialogContent>
    </Dialog>
    {region}
  </section>;
}

function NotHosted({ zone, live, busy, onEnable }: { zone: WebsiteDns; live: boolean; busy: boolean; onEnable: () => void }) {
  return <div className="flex flex-col items-start gap-3 text-sm" data-testid="dns-not-hosted">
    <p className="text-foreground">The DNS for <bdi translate="no" className="wrap-anywhere">{zone.domain}</bdi> is not hosted here.</p>
    <p className="text-muted-foreground">Mail and other records are not copied: import or add them before you change the domain's name servers.</p>
    <Disclosure label="What hosting it here does" className="w-full">
      <p>The new zone has this server's name servers. It points <bdi translate="no">{zone.domain}</bdi>, its www and every other name in it that already works here at <span translate="no" className="font-mono">{zone.address || "the server"}</span>.</p>
    </Disclosure>
    {zone.old_records && <p className="text-foreground" data-testid="dns-old-kept">The old server's records were kept when this website moved here. Once the zone is made, take over the ones you need with “Records from the old server”.</p>}
    {!zone.ready && <p className="text-foreground" data-testid="dns-not-ready">{zone.not_ready}</p>}
    {!live && <p className="text-foreground" data-testid="dns-not-live">The website must be live to turn DNS hosting on.</p>}
    <BusyButton variant="outline" busy={busy} busyLabel="Turning on…" disabled={!zone.ready || !live} onClick={onEnable} data-testid="enable-dns">Host DNS here</BusyButton>
  </div>;
}

// What the domain's registrar needs of this zone: its name servers, and the
// DS record of a signed one. One check answers for both. The key above: the
// answer stays when the zone is signed and goes when its keys do. A signed
// zone without a key to show has nothing to compare the registrar's DS
// record with.
function AtRegistrar({ zone, canCheck, admin, hostName, busy, onSign, onStop, children }: { zone: WebsiteDns; canCheck: boolean; admin: boolean; hostName?: string; busy: boolean; onSign?: () => void; onStop?: () => void; children: ReactNode }) {
  const dns = useDnsCheck(canCheck ? zone.account_id : undefined, admin, hostName);
  const servers = dns.check?.name_servers;
  const own = zoneNameservers(zone);
  const signed = signedAt(zone);
  const signedOn = signed && formatDateTime(signed);
  const changed = servers !== undefined && (servers.expected.length !== own.length || !servers.expected.every((ns) => own.includes(ns)));
  const ds = dns.check?.ds && servers && !changed && (!zone.signed || zone.keys.length > 0) ? dsResult(dns.check.ds, servers, zone.signed, signedOn) : undefined;
  return <div className="divide-y divide-border border-t border-border px-4 md:px-6">
    <Nameservers zone={zone} canCheck={canCheck} admin={admin} hostName={hostName} dns={dns} changed={changed} ds={ds}>{children}</Nameservers>
    <DnssecBox zone={zone} ds={ds} signedOn={signedOn} admin={admin} canCheck={canCheck} busy={busy} onSign={onSign} onStop={onStop} />
  </div>;
}

// The zone's own name servers, not the panel's options: a zone keeps the
// ones it was made with, and the registrar must name those. The button asks
// DNS whether it does; nothing is looked up before it is pressed.
function Nameservers({ zone, canCheck, admin, hostName, dns, changed, ds, children }: { zone: WebsiteDns; canCheck: boolean; admin: boolean; hostName?: string; dns: ReturnType<typeof useDnsCheck>; changed: boolean; ds?: DsResult; children: ReactNode }) {
  const servers = dns.check?.name_servers;
  const found = dns.check?.ds;
  const dsFirstOfAll = Boolean(found && servers && ds && dsGoesFirst(found, servers));
  const result = dns.check && servers && !changed ? nameServersResult(servers, zone.domain, dns.check.point_to, admin, hostName, dsFirstOfAll) : undefined;
  // An alert speaks for itself; any other answer is said with the rest.
  const said = result && [nameServersSummary(result), ds && ds.tone !== "danger" ? `${ds.label}.` : ""].filter(Boolean).join(" ");
  return <SettingRow title="Name servers" testId="dns-nameservers"
    state={<>
      <span>At the domain's registrar, set its name servers to:</span>
      <ul role="list" className="mt-1 flex flex-col gap-1">{zoneNameservers(zone).map((ns) => <li key={ns}><CopyValue value={ns.replace(/\.$/, "")} label="name server" testId="zone-nameserver" /></li>)}</ul>
    </>}
    below={<div className="flex min-w-0 flex-col gap-3 text-sm">
      {/* The warning stays where the name servers are set: the wrong order takes the domain offline. */}
      {dsFirstStands(ds && found) && <span className="font-medium text-foreground" data-testid="ds-first">{dsFirst(zone)}</span>}
      {canCheck && <>
        {dns.check && !servers && <p className="text-foreground" data-testid="nameservers-not-read">{nameServersNotRead}</p>}
        {changed && <p className="text-foreground" data-testid="nameservers-changed">{nameServersChanged}</p>}
        {ds?.tone === "danger" && <ProblemAlert problem={{ what: ds.label, why: ds.why, next: ds.next, technical: ds.technical ?? "", status: 0 }} testId="ds-problem" />}
        {result && <div className="flex min-w-0 flex-col gap-1" data-testid="nameservers-result" data-state={servers?.state}>
          <StatusLight tone={result.tone} label={result.label} />
          {result.found.length > 0 && <p className="text-muted-foreground" data-testid="nameservers-found">{result.foundLead} <code className="font-mono text-xs wrap-anywhere text-foreground" dir="ltr" translate="no">{result.found.join(", ")}</code></p>}
          {result.why && <p className="text-foreground" data-testid="nameservers-why">{result.why}</p>}
          {result.next && <p className="text-muted-foreground" data-testid="nameservers-next">{result.next}</p>}
          {result.astray.map((name) => <div key={name.name} className="mt-1 flex flex-col gap-1 wrap-anywhere" data-testid="nameserver-astray" data-name={name.name}>
            <p className="text-foreground"><DnsWords words={name.what} /></p>
            <p className="text-muted-foreground">{name.next}</p>
          </div>)}
          {ds && ds.tone !== "danger" && <div className="mt-1 flex flex-col gap-1" data-testid="ds-result" data-state={found?.state}>
            <StatusLight tone={ds.tone} label={ds.label} />
            {ds.why && <p className="text-foreground" data-testid="ds-why">{ds.why}</p>}
            {ds.next && <p className="text-muted-foreground" data-testid="ds-next">{ds.next}</p>}
          </div>}
          {(result.technical || (ds?.tone !== "danger" && ds?.technical) || result.astray.some((name) => name.technical)) && <Disclosure label="Technical details" technical testId="nameservers-technical">
            {[result.technical, ds?.tone !== "danger" && ds?.technical, ...result.astray.map((name) => name.technical)].filter(Boolean).join("\n")}
          </Disclosure>}
          <p className="mt-1 text-muted-foreground" data-testid="nameservers-timing">{dns.check && checkedWhen(formatDateTime(dns.check.checked_at, "auto"))} {nameServersTiming}</p>
        </div>}
        {dns.problem && <ProblemAlert problem={dns.problem} testId="nameservers-check-problem" />}
        <div role="status" className="sr-only" data-testid="nameservers-announcer">{dns.busy || !dns.said ? dns.said : said ? said : changed ? nameServersChanged : nameServersNotRead}</div>
      </>}
      {children}
    </div>}>
    {canCheck && <>
      <BusyButton type="button" variant="outline" size="sm" busy={dns.busy} busyLabel={checkingLabel} onClick={() => void dns.run()} aria-describedby="dns-nameservers-check-intro" className="pointer-coarse:min-h-11" data-testid="check-nameservers">
        <RefreshCw aria-hidden="true" />{nameServersCheckLabel}
      </BusyButton>
      <span id="dns-nameservers-check-intro" className="sr-only">{nameServersCheckIntro}</span>
    </>}
  </SettingRow>;
}

// For an admin, when the zone and the panel's options name different name
// servers, or one inside the zone has no address: what is wrong, and one
// button that rewrites only those records. One whose address is not this
// server's is said too, and left to the admin: it may be another DNS server.
function NameserverRepair({ zone, busy, disabled, onRepair }: { zone: WebsiteDns; busy: boolean; disabled: boolean; onRepair: () => void }) {
  const wrong = nameserverRepair(zone);
  if (!wrong) return null;
  const names = <span translate="no" className="font-mono wrap-anywhere">{zone.nameservers.join(" and ")}</span>;
  const elsewhere = wrong.elsewhere.map((ns) => <p key={ns.name} className="text-foreground wrap-anywhere" data-testid="nameserver-elsewhere" data-name={ns.name}>
    <span translate="no" className="font-mono">{ns.name}</span> leads to <span translate="no" className="font-mono">{ns.values.join(", ")}</span>, not to {zone.second?.name === ns.name ? "the second name server" : "this server"} (<span translate="no" className="font-mono">{nameserverAddress(zone, ns.name)}</span>). Unless that is another DNS server of yours, change its A record below: whoever runs that address answers for every domain that uses this name server.
  </p>);
  if (!wrong.other && wrong.noAddress.length === 0) return <div className="flex flex-col gap-2" data-testid="dns-nameservers-elsewhere">{elsewhere}</div>;
  return <div className="flex flex-col items-start gap-2" data-testid="dns-nameservers-differ">
    {elsewhere}
    {wrong.other
      ? <p className="text-foreground">This panel now uses other name servers: {names}. Change the zone to them only when both already lead {zone.second ? "to their servers" : "to this server"}, then set them at the registrar.</p>
      : <p className="text-foreground"><span translate="no" className="font-mono wrap-anywhere">{wrong.noAddress.join(" and ")}</span> {wrong.noAddress.length === 1 ? "is a name in this zone with no address" : "are names in this zone with no address"}, so nobody can look this domain up. Adding it points {wrong.noAddress.length === 1 ? "the name" : "both names"} at <span translate="no" className="font-mono">{[...new Set(wrong.noAddress.map((name) => nameserverAddress(zone, name)))].join(" and ")}</span>.</p>}
    <p className="text-muted-foreground">Every other record stays as it is.</p>
    {!zone.ready && <p className="text-foreground" data-testid="dns-repair-not-ready">{zone.not_ready}</p>}
    <BusyButton variant="outline" size="sm" className="pointer-coarse:min-h-11" busy={busy} busyLabel="Changing…" disabled={!zone.ready || disabled} onClick={onRepair} data-testid="repair-nameservers">{wrong.other ? "Use this panel's name servers" : "Add the missing address"}</BusyButton>
  </div>;
}

// A plain table: type, name, value and what can be done. Where the card is
// narrow a record is two or three lines. The TTL shows only when it is not
// the one a new record gets; the edit dialog always has it.
function RecordList({ zone, canChange, hostName, busy, onEdit, onRemove }: { zone: WebsiteDns; canChange: boolean; hostName?: string; busy: boolean; onEdit: (set: DnsRecordSet) => void; onRemove: (set: DnsRecordSet) => void }) {
  const cell = "align-top @max-xl:p-0";
  return <div className="@container border-t border-border">
    <Table className="table-fixed @max-xl:block" data-testid="zone-records">
      <TableHeader className="@max-xl:sr-only">
        <TableRow>
          <TableHead scope="col" className="w-24 ps-4 md:ps-6">Type</TableHead>
          <TableHead scope="col" className="w-1/4">Name</TableHead>
          <TableHead scope="col">Value</TableHead>
          <TableHead scope="col" className="w-28 pe-4 md:pe-6"><span className="sr-only">Actions</span></TableHead>
        </TableRow>
      </TableHeader>
      <TableBody className="@max-xl:block">
        {zone.record_sets.map((set) => {
          const name = displayName(set.name, zone.domain);
          return <TableRow key={`${set.type} ${set.name}`} className="@max-xl:grid @max-xl:grid-cols-[auto_minmax(0,1fr)_auto] @max-xl:gap-x-3 @max-xl:gap-y-1 @max-xl:px-4 @max-xl:py-3" data-testid="zone-record" data-name={set.name} data-type={set.type} data-kept={set.kept}>
            <TableCell className={`${cell} ps-4 font-medium text-foreground md:ps-6`} translate="no">{set.type}</TableCell>
            <TableCell className={`${cell} wrap-anywhere text-foreground`}><bdi translate="no">{set.name === "@" ? zone.domain : set.name}</bdi></TableCell>
            <TableCell className={`${cell} @max-xl:col-span-2 @max-xl:row-start-2`}>
              <ul role="list" className="flex min-w-0 flex-col gap-1 font-mono text-foreground" translate="no">
                {set.values.map((v) => <li key={v} className="min-w-0 wrap-anywhere">{v.length > longValue
                  ? <Disclosure label={<bdi className="font-mono text-foreground">{v.slice(0, longValue - 8)}…</bdi>} bodyClassName="ps-4"><CopyValue value={v} label="value" testId="record-value" /></Disclosure>
                  : <bdi>{v}</bdi>}</li>)}
              </ul>
              {set.ttl !== defaultTtl && <p className="text-xs text-muted-foreground tabular-nums">TTL {set.ttl} seconds</p>}
              {set.kept && <p className="text-xs wrap-anywhere text-muted-foreground" data-testid="record-kept">{keptWords(set, hostName)}</p>}
            </TableCell>
            <TableCell className={`${cell} pe-4 text-end whitespace-nowrap md:pe-6 @max-xl:col-start-3 @max-xl:row-span-2 @max-xl:row-start-1`}>
              {canChange && canEdit(set) && <span className="inline-flex gap-1">
                <Button type="button" variant="ghost" size="icon-sm" disabled={busy} onClick={() => onEdit(set)} data-testid="edit-record"><Pencil aria-hidden="true" /><span className="sr-only">Edit the {set.type} record of {name}</span></Button>
                <Button type="button" variant="ghost" size="icon-sm" disabled={busy} onClick={() => onRemove(set)} data-testid="remove-record"><Trash2 aria-hidden="true" /><span className="sr-only">Remove the {set.type} record of {name}</span></Button>
              </span>}
            </TableCell>
          </TableRow>;
        })}
      </TableBody>
    </Table>
  </div>;
}

function Recent({ zone, customer, hostName }: { zone: WebsiteDns; customer: boolean; hostName?: string }) {
  return <Disclosure label="Recent changes" testId="dns-recent" bodyClassName="max-w-none">
    <ul role="list" className="flex flex-col gap-1">
      {[...zone.recent].reverse().map((e) => <li key={e.sequence} className="flex flex-wrap gap-x-2 wrap-anywhere" data-testid="dns-event" data-action={e.action}>
        <span className="text-foreground">{eventWords(e)}</span>
        <span className="text-muted-foreground">{dayLabel(e.recorded_at)} · {actorWords(e.actor, customer, hostName)}</span>
      </li>)}
    </ul>
  </Disclosure>;
}

// Adding a record, or editing one: the whole set of a name and type is
// replaced with the values typed, one per line.
function RecordDialog({ zone, editing, busy, problem, onClose, onSave }: {
  zone: WebsiteDns; editing: DnsRecordSet | "new" | undefined; busy: boolean; problem?: ReturnType<ReturnType<typeof useWebsiteDns>["failed"]>;
  onClose: () => void; onSave: (name: string, type: DnsRecordType, ttl: number, values: string[]) => void;
}) {
  const existing = editing && editing !== "new" ? editing : undefined;
  const [name, setName] = useState("");
  const [type, setType] = useState<DnsRecordType>("A");
  const [ttl, setTtl] = useState(String(defaultTtl));
  const [values, setValues] = useState("");
  const [errors, setErrors] = useState<{ name?: string; ttl?: string; values?: string }>({});
  const first = useRef<HTMLInputElement>(null);
  const valuesRef = useRef<HTMLTextAreaElement>(null);
  useEffect(() => {
    if (!editing) return;
    setName(existing ? existing.name : "");
    setType(existing ? (existing.type as DnsRecordType) : "A");
    setTtl(String(existing ? existing.ttl : defaultTtl));
    setValues(existing ? existing.values.join("\n") : "");
    setErrors({});
  }, [editing, existing]);
  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (busy) return;
    const checked = checkValues(type, values);
    const next = { name: checkName(name, zone.domain), ttl: checkTtl(ttl), values: "problem" in checked ? checked.problem : undefined };
    setErrors(next);
    if (next.name || next.ttl || "problem" in checked) return;
    onSave(name, type, Number(ttl.trim()), checked.values);
  };
  const shown = relativeName(name, zone.domain);
  return <Dialog open={editing !== undefined} onOpenChange={(next) => { if (!next) onClose(); }}>
    <DialogContent className="sm:max-w-lg" initialFocus={existing ? valuesRef : first} data-testid="record-dialog">
      <form method="post" className="contents" onSubmit={submit} noValidate data-testid="record-form">
        <DialogHeader>
          <DialogTitle>{existing ? `Edit the ${existing.type} record` : "Add a record"}</DialogTitle>
          <DialogDescription>{existing ? "Its values are replaced with the ones below." : "It replaces a record with the same name and type."}</DialogDescription>
        </DialogHeader>
        <Field data-invalid={errors.name ? true : undefined}>
          <FieldLabel htmlFor="record-name">Name</FieldLabel>
          <Input id="record-name" ref={first} value={name} readOnly={Boolean(existing)} autoComplete="off" spellCheck={false} autoCapitalize="none" maxLength={253} className="font-mono"
            aria-describedby="record-name-hint" aria-invalid={errors.name ? true : undefined} onChange={(e) => setName(e.target.value)} data-testid="record-name" />
          <FieldDescription id="record-name-hint">
            {name.trim() === "" ? <>Empty means <bdi translate="no">{zone.domain}</bdi> itself. Or a name such as <code>www</code>.</> : <>The record is for <bdi translate="no" className="wrap-anywhere">{displayName(shown, zone.domain)}</bdi></>}
          </FieldDescription>
          {errors.name && <FieldError data-testid="record-name-error">{errors.name}</FieldError>}
        </Field>
        <div className="flex flex-wrap items-end gap-4">
          <Field className="w-auto">
            <FieldLabel htmlFor="record-type">Type</FieldLabel>
            <NativeSelect id="record-type" value={type} disabled={Boolean(existing)} onChange={(e) => setType(e.target.value as DnsRecordType)} data-testid="record-type">
              {editableTypes.map((t) => <NativeSelectOption key={t} value={t}>{t}</NativeSelectOption>)}
            </NativeSelect>
          </Field>
          <Field className="w-48" data-invalid={errors.ttl ? true : undefined}>
            <FieldLabel htmlFor="record-ttl">Time to live (seconds)</FieldLabel>
            <Input id="record-ttl" value={ttl} inputMode="numeric" autoComplete="off" aria-invalid={errors.ttl ? true : undefined} onChange={(e) => setTtl(e.target.value)} data-testid="record-ttl" />
          </Field>
        </div>
        {errors.ttl && <FieldError data-testid="record-ttl-error">{errors.ttl}</FieldError>}
        <Field data-invalid={errors.values ? true : undefined}>
          <FieldLabel htmlFor="record-values">Values</FieldLabel>
          <Textarea id="record-values" dir="ltr" translate="no" ref={valuesRef} value={values} rows={type === "TXT" ? 4 : 3} spellCheck={false} autoCapitalize="none" className="font-mono"
            aria-describedby="record-values-hint" aria-invalid={errors.values ? true : undefined} onChange={(e) => setValues(e.target.value)} data-testid="record-values" />
          <FieldDescription id="record-values-hint">{valueHints[type]}</FieldDescription>
          {errors.values && <FieldError data-testid="record-values-error">{errors.values}</FieldError>}
        </Field>
        {problem && <ProblemAlert problem={problem} testId="record-problem" />}
        <DialogFooter>
          <DialogClose render={<Button type="button" variant="outline" />} disabled={busy} data-testid="cancel-record">Cancel</DialogClose>
          <BusyButton type="submit" busy={busy} busyLabel="Saving…" data-testid="save-record">Save record</BusyButton>
        </DialogFooter>
      </form>
    </DialogContent>
  </Dialog>;
}
