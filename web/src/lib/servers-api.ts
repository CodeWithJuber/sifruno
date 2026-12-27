// The Servers page (GET /api/v1/servers, its readings, and the changes to the
// list). An admin's own session only. A token is sent once and never read
// back. The server asks the other servers, checks what they answer and words
// each problem; here it is shown. Addresses of the other servers' pages are
// built from the saved address only. Pure pieces and the requests; no React.

export interface Space { used_bytes: number; total_bytes: number }
export interface Site { id: string; domain: string; state: string; attention: string[] }
export interface Reading {
  name: string; version: string; update: "available" | "none" | "unknown"; disk?: Space; memory?: Space;
  websites_known: boolean; website_count: number; websites: Site[];
}
export interface ServerProblem { what: string; why: string; next: string; technical: string }
export interface Entry { id: string; name: string; address: string }
export interface Other extends Entry { asked_at: string; reading?: Reading; problem?: ServerProblem }
export interface ServerList { servers: Entry[]; revision: number; max: number }
export interface Readings { this: Reading; others: Other[]; revision: number }

export const listURL = "/api/v1/servers";
export const readingsURL = "/api/v1/servers/readings";
export const serverURL = (id: string) => `${listURL}/${encodeURIComponent(id)}`;
export const removeURL = (id: string) => `${serverURL(id)}/remove`;
export const readRoute = "GET /api/v1/servers";

export interface Values { name: string; address: string; token: string }
export type Field = keyof Values;

// Whether the saved token may stay: only for the address it was saved for
// (the server's rule, which also reads the address).
export function sameAddress(typed: string, saved: string): boolean {
  const plain = (a: string) => a.trim().toLowerCase().replace(/\/+$/, "").replace(/:443$/, "");
  return plain(typed) === plain(saved);
}

// What is missing before anything is sent.
export function problems(v: Values, saved?: Entry): Partial<Record<Field, string>> {
  const out: Partial<Record<Field, string>> = {};
  if (!v.address.trim()) out.address = "Enter the address of that server's panel, such as https://panel.example.com.";
  if (!v.token.trim() && !saved) out.token = "Paste the Look only token you created on that server.";
  if (!v.token.trim() && saved && !sameAddress(v.address, saved.address)) out.token = "Paste the token again: the address changed, and a saved token is not sent to another one.";
  return out;
}

// The token only when one was pasted.
export function saveBody(v: Values, revision: number) {
  return { name: v.name.trim(), address: v.address.trim(), ...(v.token.trim() ? { token: v.token.trim() } : {}), expected_revision: revision };
}

// ---- What the page shows ------------------------------------------------------

const reasons: Record<string, string> = {
  repair: "Needs repair",
  folder_changed: "Site folder changed",
  certificate_expired: "Certificate expired",
  certificate_not_renewed: "Certificate not renewed",
  no_certificate: "No certificate",
  disk: "Disk nearly full",
  backup: "Backup is old or missing",
  other: "Needs a look",
};
export const reasonLabel = (reason: string) => reasons[reason] ?? reasons.other!;

export const needingAttention = (r: Reading) => r.websites.filter((s) => s.attention.length > 0).length;

// Used space as whole percent.
export const percent = (s: Space) => Math.min(100, Math.round((s.used_bytes / s.total_bytes) * 100));

// One row of the list of all the servers' websites. href is a path of this
// panel for its own websites (local), and another panel's page otherwise.
export interface Row { key: string; domain: string; server: string; href: string; local: boolean; state: string; attention: string[] }

export function hostOf(address: string): string {
  try { return new URL(address).host; } catch { return address; }
}

// What a server is called: the admin's word, else its own, else its address.
export const serverName = (o: Other) => o.name || o.reading?.name || hostOf(o.address);
export const thisName = (r: Reading) => r.name || "This server";

export function websiteRows(readings: Readings): Row[] {
  const rows = (reading: Reading, server: string, base: string, key: string): Row[] => reading.websites.map((s) => ({
    key: `${key}/${s.id}`, domain: s.domain, server, href: `${base}/websites/sites/${encodeURIComponent(s.id)}`, local: base === "", state: s.state, attention: s.attention,
  }));
  return [
    ...rows(readings.this, thisName(readings.this), "", "this"),
    ...readings.others.flatMap((o) => o.reading ? rows(o.reading, serverName(o), o.address, o.id) : []),
  ].sort((a, b) => a.domain.localeCompare(b.domain) || a.server.localeCompare(b.server));
}

export function searchRows(rows: readonly Row[], typed: string): Row[] {
  const wanted = typed.trim().toLowerCase().replace(/^https?:\/\//, "").replace(/\/.*$/, "");
  return wanted ? rows.filter((r) => r.domain.includes(wanted)) : [...rows];
}

// The servers whose websites the list does not hold, so that an empty search
// is not read as "no such website".
export function missingFrom(readings: Readings): string[] {
  const short = (r: Reading) => !r.websites_known || r.websites.length < r.website_count;
  return [
    ...(short(readings.this) ? [thisName(readings.this)] : []),
    ...readings.others.filter((o) => !o.reading || short(o.reading)).map(serverName),
  ];
}

// ---- Reading the answers ------------------------------------------------------

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const text = (v: unknown, max = 2048): v is string => typeof v === "string" && v.length <= max;
const count = (v: unknown): v is number => Number.isSafeInteger(v) && (v as number) >= 0;

const space = (v: unknown): Space | undefined =>
  object(v) && count(v.used_bytes) && count(v.total_bytes) && v.total_bytes > 0 ? { used_bytes: v.used_bytes, total_bytes: v.total_bytes } : undefined;

function parseSite(v: unknown): Site | undefined {
  if (!object(v) || !text(v.id, 32) || !/^[a-f0-9]{32}$/.test(v.id) || !text(v.domain, 253) || !text(v.state, 40)) return undefined;
  if (!Array.isArray(v.attention) || !v.attention.every((a) => text(a, 40))) return undefined;
  return { id: v.id, domain: v.domain, state: v.state, attention: v.attention as string[] };
}

function parseReading(v: unknown): Reading | undefined {
  if (!object(v) || !text(v.name, 253) || !text(v.version, 80) || typeof v.websites_known !== "boolean" || !count(v.website_count) || !Array.isArray(v.websites)) return undefined;
  if (v.update !== "available" && v.update !== "none" && v.update !== "unknown") return undefined;
  const websites = v.websites.map(parseSite);
  if (websites.some((s) => s === undefined)) return undefined;
  const disk = space(v.disk), memory = space(v.memory);
  return { name: v.name, version: v.version, update: v.update, ...(disk ? { disk } : {}), ...(memory ? { memory } : {}), websites_known: v.websites_known, website_count: v.website_count, websites: websites as Site[] };
}

// Only an https address with a host is ever linked to.
function parseEntry(v: unknown): Entry | undefined {
  if (!object(v) || !text(v.id, 32) || !/^[a-f0-9]{32}$/.test(v.id) || !text(v.name, 200) || !text(v.address, 300) || !/^https:\/\/[^/?#@\\\s]+$/.test(v.address)) return undefined;
  return { id: v.id, name: v.name, address: v.address };
}

export function parseList(v: unknown): ServerList | undefined {
  if (!object(v) || !Array.isArray(v.servers) || !count(v.revision) || !count(v.max)) return undefined;
  const servers = v.servers.map(parseEntry);
  return servers.some((s) => s === undefined) ? undefined : { servers: servers as Entry[], revision: v.revision, max: v.max };
}

function parseOther(v: unknown): Other | undefined {
  const entry = parseEntry(v);
  if (!entry || !object(v) || !text(v.asked_at, 40)) return undefined;
  if (object(v.problem)) {
    const p = v.problem;
    if (!text(p.what) || !text(p.why) || !text(p.next) || !text(p.technical)) return undefined;
    return { ...entry, asked_at: v.asked_at, problem: { what: p.what, why: p.why, next: p.next, technical: p.technical } };
  }
  const reading = parseReading(v.reading);
  return reading && { ...entry, asked_at: v.asked_at, reading };
}

export function parseReadings(v: unknown): Readings | undefined {
  if (!object(v) || !Array.isArray(v.others) || !count(v.revision)) return undefined;
  const mine = parseReading(v.this), others = v.others.map(parseOther);
  return !mine || others.some((o) => o === undefined) ? undefined : { this: mine, others: others as Other[], revision: v.revision };
}

// ---- Errors and requests --------------------------------------------------------

export const whatFailed = {
  read: "The servers could not be loaded",
  add: "The server was not added",
  change: "The server was not changed",
  remove: "The server was not removed",
} as const;
export type Operation = keyof typeof whatFailed;

// message is what happened; why and next are shown under it (the server's own
// sentences carry both); technical goes under "Technical details".
export class ServersError extends Error {
  readonly status: number;
  readonly why: string;
  readonly next: string;
  readonly technical: string;
  readonly field?: string;
  constructor(status: number, what: string, why: string, next: string, technical: string, field?: string) {
    super(what);
    this.name = "ServersError";
    this.status = status; this.why = why; this.next = next; this.technical = technical;
    if (field) this.field = field;
  }
}

const serverText = (v: unknown, limit: number): string => typeof v === "string" ? v.replace(/\p{Cc}+/gu, " ").trim().slice(0, limit) : "";

async function request<T>(operation: Operation, parse: (v: unknown) => T | undefined, options: { url: string; body?: unknown; csrf?: string; signal?: AbortSignal }): Promise<T> {
  const method = options.body === undefined ? "GET" : "POST";
  const where = `${method} ${options.url}`;
  const what = whatFailed[operation];
  if (method === "POST" && !options.csrf) throw new ServersError(401, what, "Your sign-in has ended.", "Sign in again, then try again.", "not sent: no session");
  const lost = (why: string, technical: string) => new ServersError(0, what, why,
    method === "POST" ? "Reload the page to see what is saved." : "Check that Sifruno is running and this computer is online, then try again.", `${where}: ${technical}`);
  const signals = [AbortSignal.timeout(30000), ...(options.signal ? [options.signal] : [])];
  let response: Response;
  try {
    response = await fetch(options.url, {
      method, credentials: "same-origin", cache: "no-store", signal: AbortSignal.any(signals),
      headers: { Accept: "application/json", ...(method === "POST" ? { "Content-Type": "application/json", "X-CSRF-Token": options.csrf! } : {}) },
      ...(method === "POST" ? { body: JSON.stringify(options.body) } : {}),
    });
  } catch {
    throw lost("The panel could not reach its server, or it did not answer in time.", "network error");
  }
  const value: unknown = await response.json().catch(() => undefined);
  if (!response.ok) {
    const problem = object(value) ? value : {};
    const code = typeof problem.error === "string" && /^[a-z_]+$/.test(problem.error) ? problem.error : "";
    const first = Array.isArray(problem.errors) && object(problem.errors[0]) ? problem.errors[0] : {};
    const detail = serverText(problem.detail, 900);
    const signedOut = response.status === 401;
    const location = serverText(first.location, 40);
    const technical = serverText(first.message, 600);
    throw new ServersError(response.status, what,
      signedOut ? "Your sign-in has ended." : detail || `The server answered with an error (HTTP ${response.status}).`,
      signedOut ? "Sign in again, then try again." : detail ? "" : "Try again. If it keeps failing, check the Sifruno service log.",
      `${where} returned HTTP ${response.status}${code ? ` (${code})` : ""}${technical ? `; ${technical}` : ""}`,
      location.startsWith("body.") ? location.slice(5) : undefined);
  }
  const state = parse(value);
  if (state === undefined) throw lost("The server's answer was not in the form the panel expects.", "response did not match the contract");
  return state;
}

export const listServers = (options: { signal?: AbortSignal } = {}) => request("read", parseList, { url: listURL, signal: options.signal });
export const readServers = (options: { signal?: AbortSignal } = {}) => request("read", parseReadings, { url: readingsURL, signal: options.signal });
export const addServer = (v: Values, revision: number, csrf: string) => request("add", parseList, { url: listURL, body: saveBody(v, revision), csrf });
export const changeServer = (id: string, v: Values, revision: number, csrf: string) => request("change", parseList, { url: serverURL(id), body: saveBody(v, revision), csrf });
export const removeServer = (id: string, revision: number, csrf: string) => request("remove", parseList, { url: removeURL(id), body: { expected_revision: revision }, csrf });
