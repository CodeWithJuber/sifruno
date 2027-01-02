// The Servers page (GET /api/v1/servers, its readings, and the changes to the
// list). An admin's own session only. A token is sent once and never read
// back. The server asks the other servers, checks what they answer and words
// each problem; here it is shown. Addresses of the other servers' pages are
// built from the saved address only. With a second token an admin changes
// websites there (Managing websites there, below): this panel's server sends
// each change once, and a lost answer is never sent again. Pure pieces and the
// requests; no React.

export interface Space { used_bytes: number; total_bytes: number }
export interface Site { id: string; domain: string; state: string; attention: string[] }
export type Offer = "on" | "stopped" | "off" | "unknown";
// Left out by a server whose Sifruno is from before it.
export interface Offers { websites: Offer; email: Offer; dns: Offer }
export interface Reading {
  name: string; version: string; update: "available" | "none" | "unknown"; disk?: Space; memory?: Space; offers?: Offers;
  websites_known: boolean; website_count: number; websites: Site[];
}
export interface ServerProblem { what: string; why: string; next: string; technical: string }
// manage: a token for managing websites there is saved.
export interface Entry { id: string; name: string; address: string; manage: boolean }
// What this panel asked that server for and is not known to be done. going:
// without a job_id its answer is waited for. detail says why it failed, or what
// is not known.
export interface Change { id: string; kind: "create" | "suspend" | "resume"; domain: string; website_id?: string; state: "going" | "failed" | "unknown"; job_id?: string; detail: string }
export interface Other extends Entry { asked_at: string; reading?: Reading; problem?: ServerProblem; changes: Change[] }
export interface ServerList { servers: Entry[]; revision: number; max: number }
// manage_problem: the file of the second tokens, when it cannot be read.
export interface Readings { this: Reading; others: Other[]; revision: number; manage_problem?: string }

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

// What a server offers, in words: the parts that run, those that are installed
// and do not, and whether it could not be told.
const parts: readonly (readonly [keyof Offers, string])[] = [["websites", "Websites"], ["email", "Email"], ["dns", "DNS"]];
export interface OfferWords { on: string[]; stopped: string[]; unknown: string }
export function offerWords(r: Reading): OfferWords {
  const o = r.offers;
  if (!o) return { on: [], stopped: [], unknown: "Not known: its Sifruno is older and does not say" };
  const those = (state: Offer) => parts.filter(([key]) => o[key] === state).map(([, label]) => label);
  const unsure = those("unknown");
  return { on: those("on"), stopped: those("stopped"), unknown: unsure.length ? `Not known now: ${unsure.join(", ")}` : "" };
}

// Used space as whole percent.
export const percent = (s: Space) => Math.min(100, Math.round((s.used_bytes / s.total_bytes) * 100));

// One row of the list of all the servers' websites. href is a path of this
// panel for its own websites (local), and another panel's page otherwise.
// manage names the website for a change from here, where this panel has a
// token for it and the website is in a state to change.
export interface Managed { server: string; serverName: string; address: string; id: string; domain: string }
export interface Row { key: string; domain: string; server: string; href: string; local: boolean; state: string; attention: string[]; manage?: Managed }

export function hostOf(address: string): string {
  try { return new URL(address).host; } catch { return address; }
}

// What a server is called: the admin's word, else its own, else its address.
export const serverName = (o: Other) => o.name || o.reading?.name || hostOf(o.address);
export const thisName = (r: Reading) => r.name || "This server";

export function websiteRows(readings: Readings): Row[] {
  const rows = (reading: Reading, server: string, base: string, key: string, manage = false): Row[] => reading.websites.map((s) => ({
    key: `${key}/${s.id}`, domain: s.domain, server, href: `${base}/websites/sites/${encodeURIComponent(s.id)}`, local: base === "", state: s.state, attention: s.attention,
    ...(manage && (s.state === "active" || s.state === "suspended") ? { manage: { server: key, serverName: server, address: base, id: s.id, domain: s.domain } } : {}),
  }));
  return [
    ...rows(readings.this, thisName(readings.this), "", "this"),
    ...readings.others.flatMap((o) => o.reading ? rows(o.reading, serverName(o), o.address, o.id, o.manage) : []),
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

const validId = (v: unknown): v is string => typeof v === "string" && /^[a-f0-9]{32}$/.test(v);

const space = (v: unknown): Space | undefined =>
  object(v) && count(v.used_bytes) && count(v.total_bytes) && v.total_bytes > 0 ? { used_bytes: v.used_bytes, total_bytes: v.total_bytes } : undefined;

const offer = (v: unknown): Offer => v === "on" || v === "stopped" || v === "off" ? v : "unknown";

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
  const offers = object(v.offers) ? { websites: offer(v.offers.websites), email: offer(v.offers.email), dns: offer(v.offers.dns) } : undefined;
  return { name: v.name, version: v.version, update: v.update, ...(disk ? { disk } : {}), ...(memory ? { memory } : {}), ...(offers ? { offers } : {}), websites_known: v.websites_known, website_count: v.website_count, websites: websites as Site[] };
}

// Only an https address with a host is ever linked to.
function parseEntry(v: unknown): Entry | undefined {
  if (!object(v) || !text(v.id, 32) || !/^[a-f0-9]{32}$/.test(v.id) || !text(v.name, 200) || !text(v.address, 300) || !/^https:\/\/[^/?#@\\\s]+$/.test(v.address)) return undefined;
  return { id: v.id, name: v.name, address: v.address, manage: v.manage === true };
}

export function parseList(v: unknown): ServerList | undefined {
  if (!object(v) || !Array.isArray(v.servers) || !count(v.revision) || !count(v.max)) return undefined;
  const servers = v.servers.map(parseEntry);
  return servers.some((s) => s === undefined) ? undefined : { servers: servers as Entry[], revision: v.revision, max: v.max };
}

const parseChange = (v: unknown): Change[] => object(v) && text(v.id, 64) && text(v.domain, 253) && (v.kind === "create" || v.kind === "suspend" || v.kind === "resume") && (v.state === "going" || v.state === "failed" || v.state === "unknown")
  ? [{ id: v.id, kind: v.kind, domain: v.domain, state: v.state, detail: words(v.detail), ...(validId(v.website_id) ? { website_id: v.website_id } : {}), ...(validId(v.job_id) ? { job_id: v.job_id } : {}) }] : [];

function parseOther(v: unknown): Other | undefined {
  const entry = parseEntry(v);
  if (!entry || !object(v) || !text(v.asked_at, 40)) return undefined;
  const changes = Array.isArray(v.changes) ? v.changes.flatMap(parseChange) : [];
  if (object(v.problem)) {
    const p = v.problem;
    if (!text(p.what) || !text(p.why) || !text(p.next) || !text(p.technical)) return undefined;
    return { ...entry, changes, asked_at: v.asked_at, problem: { what: p.what, why: p.why, next: p.next, technical: p.technical } };
  }
  const reading = parseReading(v.reading);
  return reading && { ...entry, changes, asked_at: v.asked_at, reading };
}

export function parseReadings(v: unknown): Readings | undefined {
  if (!object(v) || !Array.isArray(v.others) || !count(v.revision)) return undefined;
  const mine = parseReading(v.this), others = v.others.map(parseOther);
  return !mine || others.some((o) => o === undefined) ? undefined
    : { this: mine, others: others as Other[], revision: v.revision, ...(text(v.manage_problem, 1000) && v.manage_problem ? { manage_problem: v.manage_problem } : {}) };
}

// ---- Errors and requests --------------------------------------------------------

export const whatFailed = {
  read: "The servers could not be loaded",
  add: "The server was not added",
  change: "The server was not changed",
  remove: "The server was not removed",
  manage: "The token was not saved",
  unmanage: "The token was not removed",
  website: "The website could not be read on that server",
  suspend: "The website was not suspended",
  resume: "The website was not resumed",
  create: "The website was not made",
  job: "That server could not be asked how far it is",
  find: "That server could not be asked for the website",
  dismiss: "The note was not dismissed",
} as const;
export type Operation = keyof typeof whatFailed;

// What to say instead when a change was sent and its answer did not come.
const notKnown: Partial<Record<Operation, string>> = {
  suspend: "It is not known whether the website was suspended",
  resume: "It is not known whether the website was resumed",
  create: "It is not known whether the website is being made",
};

// message is what happened; why and next are shown under it (the server's own
// sentences carry both); technical goes under "Technical details".
export class ServersError extends Error {
  readonly status: number;
  readonly why: string;
  readonly next: string;
  readonly technical: string;
  readonly field?: string;
  // The change was sent and may have been done. It is not sent again: the page
  // reads the website there instead.
  readonly unknown: boolean;
  // Asking the same again soon may work: no answer in time, not reached, or
  // asked to wait. Of a read only.
  readonly later: boolean;
  constructor(status: number, what: string, why: string, next: string, technical: string, field?: string, unknown = false, later = false) {
    super(what);
    this.name = "ServersError";
    this.status = status; this.why = why; this.next = next; this.technical = technical;
    this.unknown = unknown;
    this.later = later;
    if (field) this.field = field;
  }
}

const lookFirst = "Look at the website there before you try again.";
// The server's own sentences about a change that is not known to be done: what
// that server said, when it said something. What the title and the next step
// say already is left out.
export const unknownWhy = (detail: string) => detail.replace(/^It is not known whether .+?\. /, "").replace(lookFirst, "").trim();

const serverText = (v: unknown, limit: number): string => typeof v === "string" ? v.replace(/\p{Cc}+/gu, " ").trim().slice(0, limit) : "";

async function request<T>(operation: Operation, parse: (v: unknown) => T | undefined, options: { url: string; body?: unknown; csrf?: string; signal?: AbortSignal; timeoutMs?: number }): Promise<T> {
  const method = options.body === undefined ? "GET" : "POST";
  const where = `${method} ${options.url}`;
  const what = whatFailed[operation];
  if (method === "POST" && !options.csrf) throw new ServersError(401, what, "Your sign-in has ended.", "Sign in again, then try again.", "not sent: no session");
  const unsure = notKnown[operation];
  const lost = (why: string, technical: string, later = true) => new ServersError(0, unsure ?? what, why,
    unsure ? lookFirst : method === "POST" ? "Reload the page to see what is saved." : "Check that Sifruno is running and this computer is online, then try again.", `${where}: ${technical}`, undefined, Boolean(unsure), later && !unsure);
  const signals = [AbortSignal.timeout(options.timeoutMs ?? 30000), ...(options.signal ? [options.signal] : [])];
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
    const technical = serverText(first.message, 900);
    // Something in front of the panel gave up waiting; the panel goes on.
    if (unsure && response.status >= 500 && !code && !detail) throw lost("The panel's own answer did not arrive.", `HTTP ${response.status}`);
    const unknown = Boolean(unsure) && code === "outcome_unknown";
    if (unknown) throw new ServersError(response.status, unsure!, unknownWhy(detail), lookFirst, `${where} returned HTTP ${response.status} (${code})${technical ? `; ${technical}` : ""}`, undefined, true);
    throw new ServersError(response.status, what,
      signedOut ? "Your sign-in has ended." : detail || `The server answered with an error (HTTP ${response.status}).`,
      signedOut ? "Sign in again, then try again." : detail ? "" : "Try again. If it keeps failing, check the Sifruno service log.",
      `${where} returned HTTP ${response.status}${code ? ` (${code})` : ""}${technical ? `; ${technical}` : ""}`,
      location.startsWith("body.") ? location.slice(5) : undefined, false, code === "server_later" || response.status >= 500 && !code && !detail);
  }
  const state = parse(value);
  if (state === undefined) throw lost("The server's answer was not in the form the panel expects.", "response did not match the contract", false);
  return state;
}

export const listServers = (options: { signal?: AbortSignal } = {}) => request("read", parseList, { url: listURL, signal: options.signal });
export const readServers = (options: { signal?: AbortSignal } = {}) => request("read", parseReadings, { url: readingsURL, signal: options.signal });
export const addServer = (v: Values, revision: number, csrf: string) => request("add", parseList, { url: listURL, body: saveBody(v, revision), csrf });
export const changeServer = (id: string, v: Values, revision: number, csrf: string) => request("change", parseList, { url: serverURL(id), body: saveBody(v, revision), csrf });
export const removeServer = (id: string, revision: number, csrf: string) => request("remove", parseList, { url: removeURL(id), body: { expected_revision: revision }, csrf });

// ---- Managing websites there ----------------------------------------------------

export const manageURL = (id: string) => `${serverURL(id)}/manage`;
export const websitesURL = (id: string) => `${serverURL(id)}/websites`;
export const websiteURL = (id: string, website: string) => `${websitesURL(id)}/${encodeURIComponent(website)}`;
export const jobURL = (id: string, job: string) => `${serverURL(id)}/jobs/${encodeURIComponent(job)}`;

// The panel gives a website's change 11 minutes, asks for it with that server's
// state read first (30 seconds), and gives a new website 90 seconds to start.
export const changeTimeoutMs = 12.5 * 60 * 1000;
export const createTimeoutMs = 120000;
export const askTimeoutMs = 60000;

export interface Website { id: string; domain: string; state: string; revision: number; reason: string; warning: string }
export type StepState = "pending" | "running" | "done" | "skipped" | "failed" | "undone";
export interface JobStep { title: string; state: StepState; message: string }
export interface JobFailure { what: string; why: string; next: string; technical: string }
export interface Job { id: string; domain: string; state: "running" | "succeeded" | "failed"; steps: JobStep[]; failure?: JobFailure; https: boolean }
export interface NewWebsite { domain: string; title: string; admin_user: string; admin_email: string; admin_password: string; php_version: string }

// The server already bounded these words; they are shown as text.
const words = (v: unknown, max = 4000) => text(v, max) ? v : "";
const stepStates: readonly string[] = ["pending", "running", "done", "skipped", "failed", "undone"];

export function parseWebsite(v: unknown): Website | undefined {
  if (!object(v) || !validId(v.id) || !text(v.domain, 253) || !text(v.state, 40) || !count(v.revision)) return undefined;
  return { id: v.id, domain: v.domain, state: v.state, revision: v.revision, reason: words(v.reason), warning: words(v.warning) };
}

export function parseFound(v: unknown): { website?: Website } | undefined {
  if (!object(v)) return undefined;
  if (v.website === undefined) return {};
  const website = parseWebsite(v.website);
  return website && { website };
}

export function parseJob(v: unknown): Job | undefined {
  if (!object(v) || !validId(v.id) || !text(v.domain, 253) || v.state !== "running" && v.state !== "succeeded" && v.state !== "failed" || !Array.isArray(v.steps)) return undefined;
  const steps = v.steps.filter(object).map((s) => ({ title: words(s.title), state: (stepStates.includes(s.state as string) ? s.state : "pending") as StepState, message: words(s.message) }));
  const f = v.failure;
  return { id: v.id, domain: v.domain, state: v.state, steps, https: v.https === true, ...(object(f) ? { failure: { what: words(f.what), why: words(f.why), next: words(f.next), technical: words(f.technical, 8000) } } : {}) };
}

// The public address of a website that was made there, from its domain only.
export const siteAddress = (job: Job) => `${job.https ? "https" : "http"}://${job.domain}/`;

// A note the page shows after a dialog has closed. Only what is known to be
// done is told as a success.
export interface Said { tone?: "failed" | "unsure"; done: string; more?: string }

export function jobSaid(job: Job, server: string): Said {
  return job.state === "succeeded" ? { done: `${job.domain} was made on ${server}.` }
    : { tone: "failed", done: `${job.domain} was not made on ${server}.`, more: "Its panel has the whole story, under New website." };
}

// What is said on Close after a suspend or resume whose answer was lost. now
// is a look from after the change, and is left out when that look failed or is
// not over.
export function lostSaid(domain: string, server: string, wanted: "suspended" | "active", now?: Website): Said {
  if (now && now.state === wanted) return { done: `${domain} is ${wanted} on ${server} now.` };
  const done = `It is not known whether ${domain} was ${wanted === "suspended" ? "suspended" : "resumed"} on ${server}.`;
  return { tone: "unsure", done, more: now && foundState(now, wanted).text };
}

// The website's password is not kept in the page once its request was sent.
export const withoutPassword = (v: NewWebsite): NewWebsite => ({ ...v, admin_password: "" });

// How long to wait before a read is asked again that may work later: 5 seconds,
// then twice as long each time, up to 2 minutes. tries counts from 0.
export const retryPause = (tries: number) => Math.min(120000, 5000 * 2 ** tries);

// A change in words: what happened, before the domain, and whether its answer
// is still waited for.
const changeLeads: Record<Change["kind"], Record<Change["state"], string>> = {
  create: { going: "Asked to make there:", failed: "Not made there:", unknown: "Not known whether it is being made there:" },
  suspend: { going: "Being suspended there:", failed: "Not suspended there:", unknown: "Not known whether it was suspended there:" },
  resume: { going: "Being resumed there:", failed: "Not resumed there:", unknown: "Not known whether it was resumed there:" },
};
export const changeLead = (c: Change) => changeLeads[c.kind][c.state];
export const waiting = (c: Change) => c.state === "going" && !c.job_id;

// What a second look found, after a suspend or resume whose answer was lost.
export function foundState(now: Website, wanted: "suspended" | "active"): { done: boolean; text: string } {
  const is = now.state === "suspended" ? "suspended" : now.state === "active" ? "active" : "in need of a repair";
  return now.state === wanted
    ? { done: true, text: `That server says: ${now.domain} is ${is} now.` }
    : { done: false, text: `That server says: ${now.domain} is ${is} now. The change may still finish there, so look again in a minute before you decide.` };
}

export const saveManage = (id: string, token: string, revision: number, csrf: string) => request("manage", parseList, { url: manageURL(id), body: { token: token.trim(), expected_revision: revision }, csrf });
export const removeManage = (id: string, revision: number, csrf: string) => request("unmanage", parseList, { url: `${manageURL(id)}/remove`, body: { expected_revision: revision }, csrf });
export const readWebsite = (id: string, website: string, options: { signal?: AbortSignal } = {}) => request("website", parseWebsite, { url: websiteURL(id, website), timeoutMs: askTimeoutMs, signal: options.signal });
export const findWebsite = (id: string, domain: string, options: { signal?: AbortSignal } = {}) => request("find", parseFound, { url: `${websitesURL(id)}?domain=${encodeURIComponent(domain)}`, timeoutMs: askTimeoutMs, signal: options.signal });
export const setWebsiteState = (id: string, website: Website, state: "suspended" | "active", reason: string, csrf: string) =>
  request(state === "suspended" ? "suspend" : "resume", parseWebsite, { url: `${websiteURL(id, website.id)}/state`, timeoutMs: changeTimeoutMs, csrf,
    body: { state, domain: website.domain, expected_revision: website.revision, ...(state === "suspended" && reason ? { reason } : {}) } });
export const createWebsite = (id: string, v: NewWebsite, csrf: string) => request("create", parseJob, { url: websitesURL(id), timeoutMs: createTimeoutMs, body: v, csrf });
export const readJob = (id: string, job: string, options: { signal?: AbortSignal } = {}) => request("job", parseJob, { url: jobURL(id, job), timeoutMs: askTimeoutMs, signal: options.signal });
// Answers nothing. The note is this panel's own; that server is not asked. A
// note that is gone already (404) is as good: the page reads the list again.
export const dismissChange = (id: string, change: string, csrf: string) => request("dismiss", () => true, { url: `${serverURL(id)}/changes/${encodeURIComponent(change)}/dismiss`, body: {}, csrf })
  .catch((error: unknown) => { if (error instanceof ServersError && error.status === 404) return true; throw error; });
