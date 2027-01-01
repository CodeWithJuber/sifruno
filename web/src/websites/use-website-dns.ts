import { useEffect, useState } from "react";
import { disableDns, DnsApiError, enableDns, getWebsiteDns, importDnsRecords, nameserverRepair, previewDnsImport, readOldZone, removeRecords, repairNameservers, saveRecords, signDns, unsignDns, zoneBehind } from "@/lib/website-dns-api";
import { lookedAt, recordCount } from "@/lib/dns-import";
import type { DnsImporting } from "@/lib/dns-import";
import type { DnsImportRecord, DnsOldZone, DnsRecordSet, DnsRecordType, WebsiteDns } from "@/lib/website-dns-api";
import { useAnnouncer, useChange, useRead } from "./state";

// A website's DNS zone on its Domains and SSL page: one read, and the eight
// changes, each answering with the zone as it is now, which becomes the
// section's read. An import has a preview first, which stays with the text
// it is of; the text can be the zone file the website's move kept (old).
// revision is the website's as the rest of the tab has it:
// when a change there raises it, the zone is read again (zoneBehind).
// typeDomain: the server stops a signed zone only with the domain typed,
// from its refusal until the dialog is opened again (reset).

export type DnsChange = "enable" | "disable" | "nameservers" | "sign" | "unsign" | "save" | "preview" | "import" | `remove:${string}`;
export const removeKey = (set: Pick<DnsRecordSet, "name" | "type">) => `remove:${set.type} ${set.name}` as const;

export function useWebsiteDns(accountId: string, revision: number) {
  const read = useRead<WebsiteDns>(undefined, (signal) => getWebsiteDns(accountId, { signal }), "This website's DNS zone could not be loaded.");
  const { text: announcement, announcer } = useAnnouncer();
  const change = useChange<DnsChange>(announcer);
  const zone = read.data;
  const { retry } = read;
  const [importing, setImporting] = useState<DnsImporting>();
  const [old, setOld] = useState<DnsOldZone>();
  const [typeDomain, setTypeDomain] = useState(false);
  // Once for each pair of revisions, so an answer that is still behind is
  // not asked for in a loop.
  const zoneRevision = zone?.revision;
  useEffect(() => {
    if (zoneBehind(zoneRevision === undefined ? undefined : { revision: zoneRevision }, revision)) retry();
  }, [zoneRevision, revision, retry]);
  const apply = (name: DnsChange, failed: string, work: (current: WebsiteDns) => Promise<WebsiteDns>, done: string | ((next: WebsiteDns) => string)) => {
    if (!zone) return Promise.resolve(false);
    return change.run(name, failed, () => work(zone), (next) => { read.replace(next); return typeof done === "string" ? done : done(next); });
  };
  const stopping = async (work: Promise<WebsiteDns>) => {
    try { return await work; } catch (error) {
      if (error instanceof DnsApiError && error.typeDomain) setTypeDomain(true);
      throw error;
    }
  };
  return {
    zone, problem: read.problem, loading: read.loading, reload: read.retry, announcement, ...change, typeDomain,
    reset: () => { change.reset(); setTypeDomain(false); },
    enable: () => apply("enable", "DNS hosting was not turned on.", (z) => enableDns(z), "DNS hosting is on. Set the domain's name servers at its registrar next."),
    sign: () => apply("sign", "The zone was not signed.", (z) => signDns(z), "The zone is signed. Under DNSSEC is its DS record, and when to enter it at the domain's registrar."),
    unsign: (typed: string) => apply("unsign", "Signing was not stopped.", (z) => stopping(unsignDns(z, typed)), "The zone is no longer signed. Its records are as they were."),
    disable: (typed: string) => apply("disable", "DNS hosting was not turned off.", (z) => stopping(disableDns(z, typed)), "DNS hosting is off. This server no longer answers for the domain."),
    repair: () => apply("nameservers", "The zone's name servers were not changed.", (z) => repairNameservers(z), (next) => nameserverRepair(next)?.elsewhere.length
      ? "The zone names this panel's name servers, but not every one leads to this server. Check the address above first."
      : "The zone has its name servers. Check that the domain's registrar names the same two."),
    save: (name: string, type: DnsRecordType, ttl: number, values: string[]) =>
      apply("save", "The record was not saved.", (z) => saveRecords(z, name, type, ttl, values), `Saved the ${type} record.`),
    importing, old, backToFile: () => setImporting(undefined), forgetImport: () => { setImporting(undefined); setOld(undefined); },
    preview: (text: string) => zone
      ? change.run("preview", "The zone file was not read.", () => previewDnsImport(zone, text), (preview) => { setImporting((before) => lookedAt(before, text, preview)); return ""; })
      : Promise.resolve(false),
    // The old file stays when its preview is refused, so its text can be
    // corrected like a pasted one.
    previewOld: () => zone
      ? change.run("preview", "The old server's records were not read.", async () => {
        const file = await readOldZone(zone.account_id);
        setOld(file);
        return { text: file.text, preview: await previewDnsImport(zone, file.text) };
      }, (next) => { setImporting((before) => lookedAt(before, next.text, next.preview)); return ""; })
      : Promise.resolve(false),
    // A write that stopped half way left the zone changed: it is read again.
    take: (records: Pick<DnsImportRecord, "name" | "type">[]) => importing
      ? apply("import", "The import did not finish.", (z) => importDnsRecords(z, importing.preview, importing.text, records), `Imported ${recordCount(records.length)}.`).then((ok) => { if (!ok) retry(); return ok; })
      : Promise.resolve(false),
    remove: (set: DnsRecordSet) => apply(removeKey(set), "The record was not removed.", (z) => removeRecords(z, set), `Removed the ${set.type} record.`),
  };
}
