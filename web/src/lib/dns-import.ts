// What the import dialog shows of a zone file's preview: which rows need a
// decision, what a row would do in words, and what to say about mail. The
// server decides what may be taken and why not (dns_import_plan.go in
// internal/api); this only sorts and words it. No request is made here.

import type { DnsImportPreview, DnsImportRecord } from "./website-dns-api";

export const importKey = (r: Pick<DnsImportRecord, "name" | "type">) => `${r.type} ${r.name}`;
export const canTake = (r: Pick<DnsImportRecord, "after">) => r.after.length > 0;

// ready are ticked at first, ask are not and say why, same are in the zone
// already, and leftOut cannot be taken. A row stays in its group while the
// person ticks and unticks.
export interface ImportGroups { ready: DnsImportRecord[]; ask: DnsImportRecord[]; same: DnsImportRecord[]; leftOut: DnsImportRecord[] }
export function importGroups(records: DnsImportRecord[]): ImportGroups {
  return {
    ready: records.filter((r) => canTake(r) && r.take),
    ask: records.filter((r) => canTake(r) && !r.take),
    same: records.filter((r) => r.state === "same"),
    leftOut: records.filter((r) => r.state === "left_out"),
  };
}
// Rows that need a decision for the same reason, together in the order of
// the file, so that the reason is read once: cPanel's own names alone are ten.
export function byReason(records: DnsImportRecord[]): { note: string; records: DnsImportRecord[] }[] {
  const groups = new Map<string, DnsImportRecord[]>();
  for (const r of records) groups.set(r.note, [...(groups.get(r.note) ?? []), r]);
  return [...groups].map(([note, list]) => ({ note, records: list }));
}
// A file being imported and what the server made of it. look counts the
// previews of it: each starts with its own ticks (ImportRecordsDialog), also
// when neither the zone nor the number of rows changed since the last.
export interface DnsImporting { text: string; preview: DnsImportPreview; look: number }
export const lookedAt = (before: DnsImporting | undefined, text: string, preview: DnsImportPreview): DnsImporting => ({ text, preview, look: (before?.look ?? 0) + 1 });

export const firstTicks = (records: DnsImportRecord[]): Set<string> => new Set(records.filter((r) => canTake(r) && r.take).map(importKey));

// The lines under a row: what is there now, what it becomes, and the file's
// own words where the record is written in another way.
export interface ImportLine { label: string; values: string[] }
export function importLines(r: DnsImportRecord): ImportLine[] {
  if (r.state === "left_out") return [{ label: "", values: r.file }];
  // One that is there already has a note when the server left a value out.
  if (r.state === "same") return r.note ? [{ label: "In the file", values: r.file }, { label: "In the zone now", values: r.current }] : [{ label: "", values: r.current }];
  const rewritten = r.file.length > 0 && r.file.some((v) => !r.after.includes(v));
  return [
    ...(rewritten ? [{ label: "In the file", values: r.file }] : []),
    ...(r.current.length > 0 ? [{ label: "In the zone now", values: r.current }] : []),
    { label: rewritten || r.current.length > 0 ? "After the import" : "", values: r.after },
  ];
}
export function importStateWords(r: Pick<DnsImportRecord, "state">): string {
  switch (r.state) {
    case "adds": return "Adds to what is there";
    case "replaces": return "Replaces what is there";
    default: return "";
  }
}

// A value too long to read whole is a key or a mistake: its two ends say
// which.
export const shortValue = (v: string, most = 400) => (v.length > most ? `${v.slice(0, most - 60)} … ${v.slice(-40)}` : v);

export const recordCount = (n: number) => (n === 1 ? "1 record" : `${n} records`);

// Without an MX record a domain's mail goes to the address of its website
// (RFC 5321), where nothing takes it.
export function mailWarning(preview: Pick<DnsImportPreview, "has_mx" | "domain" | "records">, ticked: ReadonlySet<string>): string {
  if (preview.has_mx || ticked.has("MX @")) return "";
  const offered = preview.records.some((r) => r.name === "@" && r.type === "MX" && canTake(r));
  return `Without an MX record in this zone, mail to ${preview.domain} goes to this server once the domain's name servers point here, and this server does not take it. ${offered ? "Tick the MX record below" : "Add an MX record that names the domain's mail server"} before that.`;
}

// The zone file a move kept is what the old server's own DNS held on that
// day. The world may have asked another host, whose records these are not.
export const oldZoneWords = (day: string) => `These are the records the old server's own DNS had on ${day}, when this website was moved here. If the domain used another DNS host, such as Cloudflare, they can be out of date: use Import records with that host's zone file instead.`;

// What is wrong with a text before it is sent, or undefined.
export function zoneTextProblem(input: string, maxBytes: number): string | undefined {
  if (input.trim() === "") return "Choose the zone file or paste its text.";
  if (new TextEncoder().encode(input).length > maxBytes) return `This is larger than ${Math.round(maxBytes / 1024)} KiB. Paste only the records you need, in parts.`;
  return undefined;
}
