import { disableDns, enableDns, getWebsiteDns, removeRecords, saveRecords } from "@/lib/website-dns-api";
import type { DnsRecordSet, DnsRecordType, WebsiteDns } from "@/lib/website-dns-api";
import { useAnnouncer, useChange, useRead } from "./state";

// A website's DNS zone on its Domains and SSL tab: one read, and the four
// changes, each answering with the zone as it is now, which becomes the
// section's read.

export type DnsChange = "enable" | "disable" | "save" | `remove:${string}`;
export const removeKey = (set: Pick<DnsRecordSet, "name" | "type">) => `remove:${set.type} ${set.name}` as const;

export function useWebsiteDns(accountId: string) {
  const read = useRead<WebsiteDns>(undefined, (signal) => getWebsiteDns(accountId, { signal }), "This website's DNS zone could not be loaded.");
  const { text: announcement, announcer } = useAnnouncer();
  const change = useChange<DnsChange>(announcer);
  const zone = read.data;
  const apply = (name: DnsChange, failed: string, work: (current: WebsiteDns) => Promise<WebsiteDns>, done: string) => {
    if (!zone) return Promise.resolve(false);
    return change.run(name, failed, () => work(zone), (next) => { read.replace(next); return done; });
  };
  return {
    zone, problem: read.problem, loading: read.loading, reload: read.retry, announcement, ...change,
    enable: () => apply("enable", "DNS hosting was not turned on.", (z) => enableDns(z), "DNS hosting is on. Set the domain's name servers at its registrar next."),
    disable: () => apply("disable", "DNS hosting was not turned off.", (z) => disableDns(z), "DNS hosting is off. This server no longer answers for the domain."),
    save: (name: string, type: DnsRecordType, ttl: number, values: string[]) =>
      apply("save", "The record was not saved.", (z) => saveRecords(z, name, type, ttl, values), `Saved the ${type} record.`),
    remove: (set: DnsRecordSet) => apply(removeKey(set), "The record was not removed.", (z) => removeRecords(z, set), `Removed the ${set.type} record.`),
  };
}
