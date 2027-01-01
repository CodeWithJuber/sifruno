// Client for the server panel's DNS page: GET /api/v1/websites/dns-zones
// (internal/api/dns_zones.go), every website's zone in one list. It only
// reads; a change is made on the website's own Domains and SSL page. This
// module reads the answer strictly, filters the list and has its words.

export const dnsZonesURL = "/api/v1/websites/dns-zones";
export const dnsZonesRoute = "GET /api/v1/websites/dns-zones";

// hosted: this server answers for the domain. none: it does not. not_read:
// the DNS server or the Panel helper did not say.
export type ZoneState = "hosted" | "none" | "not_read";
// What does not match this server's two name servers.
export type ZoneNeeds = "name_servers" | "name_server_address";
export interface ZoneLine { account_id: string; domain: string; state: ZoneState; records: number; signed: boolean; needs?: ZoneNeeds }
export interface DnsZones {
  available: boolean;
  nameservers: string[];
  address: string;
  // The second name server's name and address, where the server has one.
  second?: { name: string; address: string };
  ready: boolean;
  not_ready: string;
  zones: ZoneLine[];
}

// ---- Reading the server's answer ----------------------------------------------

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const text = (v: unknown): v is string => typeof v === "string";
const states: readonly unknown[] = ["hosted", "none", "not_read"];
const needs: readonly unknown[] = [undefined, "name_servers", "name_server_address"];

function parseLine(v: unknown): ZoneLine | undefined {
  if (!object(v) || !text(v.account_id) || !/^[a-f0-9]{32}$/.test(v.account_id) || !text(v.domain) || v.domain === "" || v.domain.length > 253) return undefined;
  if (!states.includes(v.state) || !needs.includes(v.needs) || typeof v.signed !== "boolean" || !Number.isSafeInteger(v.records) || (v.records as number) < 0) return undefined;
  // Only a zone that is here holds records, is signed or needs anything.
  if (v.state !== "hosted" && (v.records !== 0 || v.signed || v.needs !== undefined)) return undefined;
  return { account_id: v.account_id, domain: v.domain, state: v.state as ZoneState, records: v.records as number, signed: v.signed, ...(v.needs ? { needs: v.needs as ZoneNeeds } : {}) };
}

export function parseDnsZones(v: unknown): DnsZones | undefined {
  if (!object(v) || typeof v.available !== "boolean" || typeof v.ready !== "boolean" || !text(v.address) || !Array.isArray(v.zones) || !Array.isArray(v.nameservers) || v.nameservers.length > 2 || !v.nameservers.every(text) || (v.not_ready !== undefined && !text(v.not_ready))) return undefined;
  const second = v.second;
  if (second !== undefined && !(object(second) && text(second.name) && text(second.address))) return undefined;
  const zones: ZoneLine[] = [];
  for (const line of v.zones) {
    const zone = parseLine(line);
    if (!zone) return undefined;
    zones.push(zone);
  }
  return { available: v.available, nameservers: [...v.nameservers as string[]], address: v.address, ready: v.ready, not_ready: text(v.not_ready) ? v.not_ready : "", zones,
    ...(object(second) ? { second: { name: second.name as string, address: second.address as string } } : {}) };
}

// ---- Words ----------------------------------------------------------------------

export const zoneStateWords: Record<ZoneState, string> = { hosted: "Hosted here", none: "Not hosted here", not_read: "Could not be read" };
export const zoneNeedsWords: Record<ZoneNeeds, string> = {
  name_servers: "Names other name servers than this server's",
  name_server_address: "The address of a name server in it is missing or wrong",
};

const inside = (name: string, domain: string): boolean => name.endsWith(`.${domain}`);

// The hosted zone of another website that the domain is a part of, such as
// example.com for blog.example.com: its records are in that zone.
export const parentZone = (zone: Pick<ZoneLine, "domain" | "state">, zones: readonly ZoneLine[]): string | undefined =>
  zone.state === "none" ? zones.find((other) => other.state === "hosted" && inside(zone.domain, other.domain))?.domain : undefined;

// What the button of a row does. It opens the DNS part of the website's own
// Domains and SSL page, where every change is made. No zone is offered where
// the server would refuse it: until it is ready, and for a domain inside or
// around another website's.
export function zoneAction(zone: Pick<ZoneLine, "domain" | "state">, ready: boolean, zones: readonly ZoneLine[] = []): string {
  if (zone.state === "hosted") return "Edit records";
  return zone.state === "none" && ready && !parentZone(zone, zones) && !zones.some((other) => inside(other.domain, zone.domain)) ? "Host DNS here" : "Open";
}

// The address a name server's name has to lead to: the second name server's
// name leads to that server, every other one here.
export const leadsTo = (zones: Pick<DnsZones, "address" | "second">, name: string): string => zones.second?.name === name ? zones.second.address : zones.address;

// ---- Search and filter, kept in the address ---------------------------------------

export type ZoneShow = "all" | "hosted" | "none" | "attention";
export interface ZoneFilter { query: string; show: ZoneShow }
export const noZoneFilter: ZoneFilter = { query: "", show: "all" };
export const zoneShowOptions: readonly { value: ZoneShow; label: string }[] = [
  { value: "all", label: "Every website" },
  { value: "hosted", label: "Hosted here" },
  { value: "none", label: "Not hosted here" },
  { value: "attention", label: "Needs attention" },
];

export const needsAttention = (zone: Pick<ZoneLine, "state" | "needs">): boolean => zone.state === "not_read" || zone.needs !== undefined;

export function zoneFilterFrom(search: Readonly<Record<string, unknown>>): ZoneFilter {
  const show = zoneShowOptions.find((o) => o.value === search.show)?.value ?? "all";
  // The router reads ?q=123 as a number.
  const query = typeof search.q === "string" || typeof search.q === "number" ? String(search.q).slice(0, 100) : "";
  return { query, show };
}
export const zoneFilterSearch = (filter: ZoneFilter): Record<string, string | undefined> => ({ q: filter.query.trim() || undefined, show: filter.show === "all" ? undefined : filter.show });
export const zoneFilterActive = (filter: ZoneFilter): boolean => filter.query.trim() !== "" || filter.show !== "all";

export function filterZones(zones: readonly ZoneLine[], filter: ZoneFilter): ZoneLine[] {
  const words = filter.query.trim().toLowerCase();
  return zones.filter((z) => z.domain.toLowerCase().includes(words) && (filter.show === "all" || (filter.show === "attention" ? needsAttention(z) : z.state === filter.show)));
}

// One line over the list: how many are here, and with a search or a filter
// how many of them the list shows.
export function zonesCount(zones: readonly ZoneLine[], shown: number, active: boolean): string {
  const sites = zones.length === 1 ? "1 website" : `${zones.length} websites`;
  if (active) return `${shown} of ${sites}`;
  const here = zones.filter((z) => z.state === "hosted").length;
  const unread = zones.filter((z) => z.state === "not_read").length;
  if (zones.length === 1) return unread ? "The DNS of the only website could not be read." : `The DNS of the only website is ${here ? "" : "not "}hosted here.`;
  if (unread === zones.length) return `The DNS of none of the ${sites} could be read.`;
  return here === zones.length ? `The DNS of all ${sites} is hosted here.` : `The DNS of ${here} of ${sites} is hosted here${unread ? `, and ${unread} could not be read` : ""}.`;
}

// One problem for every zone that was not read: they fail in the same way,
// and the server's log has the reason.
export function unreadProblem(zones: readonly ZoneLine[]): { what: string; why: string; next: string; technical: string; status: number } | undefined {
  const unread = zones.filter((z) => z.state === "not_read");
  if (unread.length === 0) return undefined;
  return {
    what: unread.length === 1 ? `The DNS of ${unread[0].domain} could not be read.` : `The DNS of ${unread.length} websites could not be read.`,
    why: "The DNS server did not answer, or there was no time left to ask it. Nothing changed.",
    next: "Try again. If it keeps failing, check on the server that PowerDNS runs (systemctl status pdns).",
    technical: `GET ${dnsZonesURL}: state not_read. The reason is in the service log (journalctl -u sifruno).`, status: 0,
  };
}

// ---- The request ------------------------------------------------------------------

export const zonesFailed = "The websites' DNS could not be read.";

export class DnsZonesError extends Error {
  readonly status: number;
  readonly why: string;
  readonly next: string;
  readonly technical: string;
  constructor(status: number, why: string, next: string, technical: string) {
    super(zonesFailed);
    this.name = "DnsZonesError";
    this.status = status; this.why = why; this.next = next; this.technical = technical;
  }
}

const serverText = (v: unknown): string => text(v) ? v.replace(/\p{Cc}+/gu, " ").trim().slice(0, 900) : "";

// The server answers within 20 seconds (dnsZonesWait); this leaves room for
// a slow network.
export const zonesTimeoutMs = 30000;

export async function readDnsZones(options: { signal?: AbortSignal } = {}): Promise<DnsZones> {
  const where = `GET ${dnsZonesURL}`;
  const timeout = AbortSignal.timeout(zonesTimeoutMs);
  let response: Response;
  try {
    response = await fetch(dnsZonesURL, { credentials: "same-origin", cache: "no-store", headers: { Accept: "application/json" }, signal: options.signal ? AbortSignal.any([timeout, options.signal]) : timeout });
  } catch {
    throw new DnsZonesError(0, timeout.aborted ? "The server did not answer in time." : "The panel lost its connection to the server before it answered.", "Check that Sifruno is running and this computer is online, then try again.", `${where}: ${timeout.aborted ? "no answer in time" : "network error"}`);
  }
  const value: unknown = await response.json().catch(() => undefined);
  if (!response.ok) {
    const problem = object(value) ? value : {};
    const detail = serverText(problem.detail);
    const first = Array.isArray(problem.errors) && object(problem.errors[0]) ? serverText(problem.errors[0].message) : "";
    const technical = `${where} returned HTTP ${response.status}${first ? `; ${first}` : ""}`;
    if (response.status === 401) throw new DnsZonesError(401, "Your sign-in has ended.", "Sign in again, then try again.", technical);
    throw new DnsZonesError(response.status, detail || `The server answered with an error (HTTP ${response.status}).`, detail ? "" : "Try again. If it keeps failing, check the Sifruno service log.", technical);
  }
  const zones = parseDnsZones(value);
  if (!zones) throw new DnsZonesError(0, "The server's answer was not in the form the panel expects.", "Reload the page. If it happens again, the panel and the server may be different versions.", `${where}: response did not match the DNS list contract`);
  return zones;
}
