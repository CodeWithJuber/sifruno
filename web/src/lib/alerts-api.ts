// Alerts (GET and POST /api/v1/alerts, POST /api/v1/alerts/test): what
// needs attention on the server, and one webhook address the panel tells
// when something starts or stops needing attention. Only an admin's own
// session reaches these routes. The webhook address is a secret: the
// server never answers it, only whether one is set and its host name, and
// nothing here keeps or shows it after it is sent. The shape check is the
// server's (internal/alerts), so the form says what is wrong before it
// sends; the server stays the authority. Pure pieces and the three
// requests; no React.

// The kinds of finding the server makes (internal/alerts/alerts.go). A
// finding of a kind this page does not know, from a newer server, is kept
// with its own words (parseFinding), so its kind is any plain word.
export const findingKinds = ["disk", "website-disk", "website-traffic", "certificate", "backup", "recovery", "restore-test", "web-service", "database-service", "broker-service", "dns-service", "mail-service", "second-name-server", "ai-help"] as const;
export type FindingKind = typeof findingKinds[number];
export const knownKind = (kind: string): kind is FindingKind => (findingKinds as readonly string[]).includes(kind);
export interface Finding { key: string; kind: FindingKind | (string & {}); title: string; detail: string; since: string; website?: string }
export interface Delivery { at: string; test: boolean; delivered: boolean; status: number; reason: string }
export interface AlertsState {
  enabled: boolean; webhook_set: boolean; webhook_host: string;
  findings: Finding[]; checked_at: string | null; last_delivery: Delivery | null; revision: number;
  // Alerts are also sent by email (lib/outmail-api.ts sets that up).
  email_on?: boolean;
}

export const alertsURL = "/api/v1/alerts";
export const testURL = "/api/v1/alerts/test";
export const readRoute = "GET /api/v1/alerts";
export const saveRoute = "POST /api/v1/alerts";
export const testRoute = "POST /api/v1/alerts/test";

// ---- What is checked ----------------------------------------------------------

export const diskFullPercent = 85;
// The server's WebsiteDiskNearPercent: the website page's own line
// (usageWarningPercent in site-tools-api.ts, which this module cannot
// import; alerts-api.test.mjs holds the three equal).
export const websiteDiskPercent = 80;
export const websiteTrafficPercent = 80;
export const certificateDays = 14;
export const checkMinutes = 5;

// From which percent on an alert starts. An admin sets them (GET and POST
// /api/v1/alerts/limits); standard is what they are until then.
export interface Limits { disk: number; website_disk: number; website_traffic: number }
export type LimitField = keyof Limits;
export interface SavedLimits extends Limits { standard: Limits; revision: number }
export const standardLimits: Limits = { disk: diskFullPercent, website_disk: websiteDiskPercent, website_traffic: websiteTrafficPercent };
export const minLimit = 50;
export const maxLimit = 99;
export const limitFields: readonly { field: LimitField; label: string }[] = [
  { field: "disk", label: "The server's disk is full to" },
  { field: "website_disk", label: "A website has used, of its disk space" },
  { field: "website_traffic", label: "A website has used, of its plan's traffic for the month" },
];
export const limitsHelp = `From ${minLimit} to ${maxLimit}%. A website that is full, or that used all its traffic, is an alert at any limit. Nothing changes for customers: a website's own page warns at ${websiteDiskPercent}%, and so does the email to its customer, where you turned that on.`;

// What is typed, as a limit; undefined when it is not one.
export function limitOf(typed: string): number | undefined {
  const value = /^\d{1,3}$/.test(typed.trim()) ? Number(typed.trim()) : NaN;
  return value >= minLimit && value <= maxLimit ? value : undefined;
}
export const limitProblem = (typed: string): string => limitOf(typed) === undefined ? `Enter a whole number from ${minLimit} to ${maxLimit}.` : "";

// The list, in the words Settings shows.
export const whatIsChecked = (limits: Limits): readonly string[] => [
  `A disk volume is ${limits.disk}% full or more.`,
  `A website has used ${limits.website_disk}% or more of its disk space.`,
  `A website has used ${limits.website_traffic}% or more of the traffic its plan names for a month.`,
  `A website's certificate ends within ${certificateDays} days, or has ended.`,
  "A website's last backup failed, or the last copy of the server's own settings did.",
  "A hosting account needs a check, which holds up every change to every hosting account.",
  "The last restore test failed.",
  "OpenLiteSpeed, MariaDB, the Panel helper, or the DNS or mail server, where this server has one, has stopped.",
  "A second name server, where this server has one, does not answer or stays behind.",
  "AI help raised a website's PHP limit by itself, where an admin turned that on, or gave up on one.",
];

// The list above, in one line.
export const checkedSummary = `Disk space, websites, certificates, backups and services, every ${checkMinutes} minutes.`;

// What a webhook is, and where one comes from, without naming brands.
export const webhookHelp = "A web address that posts a message where you read it, such as a chat channel.";
export const webhookHow = "Chat tools give one for a channel (look for “incoming webhook” in the channel's settings), and so do automation and on-call tools. The panel sends one message when something starts needing attention and one when it is resolved.";

// How the webhook is set now, in a few words.
export function webhookState(state: Pick<AlertsState, "enabled" | "webhook_set" | "webhook_host">): string {
  if (!state.webhook_set) return state.enabled ? "On, but no address is saved." : "Off";
  return state.enabled ? `On, to ${state.webhook_host}` : `Off. An address at ${state.webhook_host} is saved.`;
}

// ---- Where each finding is fixed ---------------------------------------------

// A website's id, as the server makes it: 32 lowercase hex characters.
const websiteId = /^[a-f0-9]{32}$/;

export type SitePage = "site-domains" | "site-backups" | "site-files" | "site-settings";
export type FixLink =
  | { page: "server" | "storage" | "backups" | "accounts"; label: string }
  | { page: SitePage; accountId: string; label: string };

// The screen that fixes the finding, or undefined when the finding names
// no website it could open, or is of a kind this page does not know.
// A website near or at its disk limit: Settings > Disk space. A
// hosting account that needs a check: a website's Settings page, where Use
// current public_html is, or the Hosting accounts list for another
// account. The restore test and the copy of the server's own settings are
// the server's: Server, Backups.
export function fixLink(f: Pick<Finding, "kind" | "website"> & Partial<Pick<Finding, "key">>): FixLink | undefined {
  switch (f.kind) {
    case "web-service": case "database-service": case "broker-service": case "dns-service": case "mail-service": case "second-name-server": return { page: "server", label: "Open Server health" };
    case "disk": return { page: "storage", label: "Open Server, Storage" };
    case "website-disk": case "website-traffic": return f.website ? { page: "site-settings", accountId: f.website, label: "Open its Settings page" } : undefined;
    case "ai-help": return f.website ? { page: "site-settings", accountId: f.website, label: "Open its Settings page" } : undefined;
    case "certificate": return f.website ? { page: "site-domains", accountId: f.website, label: "Open its Domains and SSL page" } : undefined;
    case "backup":
      if (f.key === "backup:server") return { page: "backups", label: "Open Server, Backups" };
      return f.website ? { page: "site-backups", accountId: f.website, label: "Open its Backups page" } : undefined;
    case "recovery": return f.website ? { page: "site-settings", accountId: f.website, label: "Open its Settings page" } : { page: "accounts", label: "Open Hosting accounts" };
    case "restore-test": return { page: "backups", label: "Open Server, Backups" };
    default: return undefined;
  }
}

const sitePageSegment: Record<SitePage, string> = { "site-domains": "domains", "site-backups": "backups", "site-files": "files", "site-settings": "settings" };

// The address of the screen that fixes it, for a link that takes a string.
export function fixHref(link: FixLink): string {
  switch (link.page) {
    case "server": return "/server";
    case "storage": return "/server/storage";
    case "backups": return "/server/backups";
    case "accounts": return "/customers/accounts";
    default: return `/websites/sites/${link.accountId}/${sitePageSegment[link.page]}`;
  }
}

// ---- A finding on Home -------------------------------------------------------------
//
// Home's "Needs attention" list carries each finding as one item: its title,
// a short detail (the long text stays on Settings, Alerts) and one action.

// Settings at its Alerts section: where the findings, the checks and the
// webhook are. SettingsNav reads the hash.
export const alertSettings = { to: "/settings", hash: "alerts" } as const;

export const homeAlertWords = {
  settingsLink: "Alert settings",
  // When there are findings and no webhook address is saved.
  offerLead: "These are shown in the panel only.",
  offerLink: "Get these as messages",
  // When the read failed: Home still shows its own checks.
  unread: "The server checks (services, disk space, certificates, backups, hosting accounts) could not be read, so this list may be missing something.",
  tryAgain: "Try again",
  trying: "Trying…",
  // A finding that names no screen of its own.
  openAlerts: "Open Alerts",
} as const;

// At most this many letters of a finding's detail on Home.
export const shortDetailLetters = 140;

// The finding's detail, short: its first sentence, cut at a word to at most
// shortDetailLetters letters ("…" marks a cut). One pass over the text; no
// pattern built from it.
export function shortDetail(f: Pick<Finding, "detail">, limit = shortDetailLetters): string {
  const text = f.detail.trim();
  let end = text.length;
  for (let i = 0; i < text.length - 1; i++) {
    const c = text[i];
    if ((c === "." || c === "!" || c === "?") && (text[i + 1] === " " || text[i + 1] === "\n")) { end = i + 1; break; }
  }
  const first = text.slice(0, end);
  const letters = Array.from(first);
  if (letters.length <= limit) return first;
  const cut = letters.slice(0, limit - 1).join("");
  const space = cut.lastIndexOf(" ");
  return `${(space > limit / 2 ? cut.slice(0, space) : cut).replace(/[\s,;:.]+$/u, "")}…`;
}

// What a finding puts at risk, which orders Home's list (home-model.ts
// attentionOrder): an expired certificate stops visitors (a security
// warning or plain http://); a failed backup loses data if the website is
// lost; a website out of disk space cannot save new files; a hosting
// account that needs a check stops every change, its own backups among
// them; a failed restore test leaves the backups unproven; a full disk, a
// website near its disk limit and a certificate that ends soon need a look
// soon, as does a kind this page does not know. The server words an
// expired certificate's title "… has expired" and keys a full website
// "website-disk:<id>:full" (internal/alerts/checks.go); neither finding
// carries its date or its numbers apart from its words.
export type FindingImpact = "visitors" | "data" | "soon";
export function findingImpact(f: Pick<Finding, "kind" | "title"> & { key?: string }): FindingImpact {
  switch (f.kind) {
    case "web-service": case "database-service": case "dns-service": return "visitors";
    case "broker-service": case "mail-service": case "backup": case "recovery": case "restore-test": return "data";
    case "website-disk": return f.key?.endsWith(":full") ? "data" : "soon";
    case "certificate": return f.title.endsWith(" has expired") ? "visitors" : "soon";
    default: return "soon";
  }
}
export const findingTone = (f: Pick<Finding, "kind" | "title"> & { key?: string }): "danger" | "warning" => findingImpact(f) === "soon" ? "warning" : "danger";

// Whether Home offers "Get these as messages": something needs attention
// and it goes nowhere: no webhook address and no email. Nothing when all is
// fine.
export const offerMessages = (state: Pick<AlertsState, "findings" | "webhook_set" | "email_on">): boolean => state.findings.length > 0 && !state.webhook_set && !state.email_on;

// ---- Words for times ------------------------------------------------------------

export function when(iso: string, locale?: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "an unknown time";
  // The panel's one style for a date with its time (formatDateTime in format.ts).
  return (globalThis.panelDate ?? String)(d.toLocaleString(locale ?? globalThis.panelLocale, { dateStyle: "medium", timeStyle: "short" }));
}

// How long ago, in minutes, hours or days; "just now" under a minute.
export function ago(iso: string, now: Date): string {
  const minutes = Math.floor((now.getTime() - new Date(iso).getTime()) / 60000);
  if (!Number.isFinite(minutes)) return "at an unknown time";
  if (minutes < 1) return "just now";
  if (minutes < 60) return `${minutes} ${minutes === 1 ? "minute" : "minutes"} ago`;
  const hours = Math.floor(minutes / 60);
  if (hours < 48) return `${hours} ${hours === 1 ? "hour" : "hours"} ago`;
  const days = Math.floor(hours / 24);
  return `${days} days ago`;
}

// The line under "Needs attention now".
export function statusLine(state: Pick<AlertsState, "findings" | "checked_at">, now: Date): string {
  if (!state.checked_at) return `Not checked yet. The first check runs within a minute of the panel starting, then every ${checkMinutes} minutes.`;
  const n = state.findings.length;
  const last = `Last checked ${ago(state.checked_at, now)}.`;
  if (n === 0) return `Everything checked is fine. ${last}`;
  return `${n} ${n === 1 ? "thing needs" : "things need"} attention. ${last}`;
}

// Whether alerts can reach anyone, in one sentence.
export function sendingLine(state: Pick<AlertsState, "enabled" | "webhook_set" | "webhook_host" | "email_on">): string {
  if (!state.webhook_set) return state.email_on ? "No webhook address is set. Alerts still go by email." : "No address is set, so alerts are shown here only.";
  if (!state.enabled) return `Alerts are off: nothing is sent to ${state.webhook_host}. Turn them on to be told.`;
  return `Alerts are on: the panel tells ${state.webhook_host} when something starts or stops needing attention.`;
}

// The last delivery, as a headline and the panel's reason.
export function deliveryLine(d: Delivery, locale?: string): { headline: string; reason: string; ok: boolean } {
  const what = d.test ? "Test alert" : "Last alert";
  return { headline: `${what}, ${when(d.at, locale)}: ${d.delivered ? "delivered" : "not delivered"}.`, reason: d.reason, ok: d.delivered };
}

// ---- The webhook address ----------------------------------------------------------

export const maxWebhookBytes = 2048;
const byteLength = (s: string) => new TextEncoder().encode(s).length;
// Go's unicode.IsSpace and unicode.IsControl, which the server's check uses.
const spaceOrControl = /[\t\n\v\f\r \u0085\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000\u0000-\u001f\u007f-\u009f]/;

// Why the address cannot be saved, as a sentence, or "" when it can.
// "" (no address) is for Remove, not for this check.
export function webhookProblem(value: string): string {
  const why = "The address must be a whole https:// address, such as https://hooks.example.com/services/…, without a user name or password.";
  if (value === "") return "Enter the webhook address, or choose Cancel.";
  if (spaceOrControl.test(value)) return "The address has a space or a line break. Copy it again from the tool that gave it.";
  if (byteLength(value) > maxWebhookBytes) return `The address is longer than ${maxWebhookBytes} characters.`;
  if (!value.startsWith("https://") || value.includes("\\")) return why;
  // Go reads "https://@host" as having a user and "https:///x" as having
  // no host; the URL parser reads neither so.
  const authority = value.slice("https://".length).split(/[/?#]/)[0];
  if (authority === "" || authority.includes("@")) return why;
  let u: URL;
  try { u = new URL(value); } catch { return why; }
  if (u.protocol !== "https:" || u.username !== "" || u.password !== "" || u.hostname === "") return why;
  return "";
}

// The body a save sends: on/off, the revision it replaces, and the address
// only when it changes (a string; "" removes it). Left out, the saved one
// is kept.
export function saveBody(enabled: boolean, webhook: string | undefined, expectedRevision: number) {
  return webhook === undefined
    ? { enabled, expected_revision: expectedRevision }
    : { enabled, webhook, expected_revision: expectedRevision };
}

// ---- Reading the server's answer ------------------------------------------------

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const text = (v: unknown, max = 4096): v is string => typeof v === "string" && v.length <= max;
const keysWithin = (v: ObjectValue, allowed: readonly string[]) => Object.keys(v).every((key) => allowed.includes(key) || (key === "$schema" && text(v[key])));
// A kind is a plain word, as the server's are: a known one (findingKinds)
// or a newer server's, which is kept with its own title and detail and no
// link, rather than refusing the whole answer and with it every other
// finding and the settings.
const kindForm = /^[a-z][a-z0-9-]{0,39}$/;
const count = (v: unknown) => Number.isSafeInteger(v) && (v as number) >= 0;

function parseFinding(v: unknown): Finding | undefined {
  if (!object(v) || !keysWithin(v, ["key", "kind", "title", "detail", "since", "website"])) return undefined;
  if (!text(v.key, 200) || !text(v.kind) || !kindForm.test(v.kind) || !text(v.title, 500) || !text(v.detail) || !text(v.since, 64)) return undefined;
  if (v.website !== undefined && (!text(v.website) || !websiteId.test(v.website))) return undefined;
  return { key: v.key, kind: v.kind, title: v.title, detail: v.detail, since: v.since, ...(v.website !== undefined ? { website: v.website as string } : {}) };
}

function parseDelivery(v: unknown): Delivery | null | undefined {
  if (v === null) return null;
  if (!object(v) || !keysWithin(v, ["at", "test", "delivered", "status", "reason"])) return undefined;
  if (!text(v.at, 64) || typeof v.test !== "boolean" || typeof v.delivered !== "boolean" || !count(v.status) || !text(v.reason, 1000)) return undefined;
  return { at: v.at, test: v.test, delivered: v.delivered, status: v.status as number, reason: v.reason };
}

export function parseAlerts(v: unknown): AlertsState | undefined {
  if (!object(v) || !keysWithin(v, ["enabled", "webhook_set", "webhook_host", "findings", "checked_at", "last_delivery", "revision", "email_on"])) return undefined;
  if (typeof v.enabled !== "boolean" || typeof v.webhook_set !== "boolean" || !text(v.webhook_host, 255) || !Array.isArray(v.findings) || !count(v.revision)) return undefined;
  if (!(v.checked_at === null || text(v.checked_at, 64))) return undefined;
  if (v.email_on !== undefined && typeof v.email_on !== "boolean") return undefined;
  const findings = v.findings.map(parseFinding);
  if (findings.some((f) => f === undefined)) return undefined;
  const last = parseDelivery(v.last_delivery);
  if (last === undefined) return undefined;
  return { enabled: v.enabled, webhook_set: v.webhook_set, webhook_host: v.webhook_host, findings: findings as Finding[], checked_at: v.checked_at as string | null, last_delivery: last, revision: v.revision as number, ...(v.email_on !== undefined ? { email_on: v.email_on as boolean } : {}) };
}

// ---- Errors -------------------------------------------------------------------

export type Operation = "read" | "save" | "test" | "read-limits" | "save-limits";
export const whatFailed: Record<Operation, string> = {
  read: "Alerts could not be loaded",
  save: "The alert settings were not saved",
  test: "The test alert was not sent",
  "read-limits": "The limits for alerts could not be loaded",
  "save-limits": "The limits were not saved",
};

// message is what happened; why and next are shown under it; technical
// goes under "Technical details". stale: someone saved after the page
// loaded the settings. field: the server refused the webhook address, or the
// limit of that name.
export class AlertsError extends Error {
  readonly status: number;
  readonly why: string;
  readonly next: string;
  readonly technical: string;
  readonly stale: boolean;
  readonly field?: "webhook" | LimitField;
  constructor(status: number, what: string, why: string, next: string, technical: string, field?: "webhook" | LimitField) {
    super(what);
    this.name = "AlertsError";
    this.status = status; this.why = why; this.next = next; this.technical = technical;
    this.stale = status === 409;
    if (field) this.field = field;
  }
}

function serverText(v: unknown, limit: number): string {
  return typeof v === "string" ? v.replace(/\p{Cc}+/gu, " ").trim().slice(0, limit) : "";
}

export function explain(operation: Operation, status: number, code: string, detail: string): { why: string; next: string } {
  const sent = operation !== "read" && operation !== "read-limits";
  switch (status) {
    case 401: return { why: "Your sign-in has ended.", next: sent ? "Sign in again, then try again." : "Sign in again." };
    case 403: return code === "customer_not_allowed" || code === "token_not_allowed"
      ? { why: "Only an admin of this server can see and change alerts.", next: "Sign in as an admin." }
      : { why: detail || "The panel refused the request because the session or page origin did not match.", next: "Reload the page, sign in if asked, and try again." };
    case 409: return { why: "Someone saved the alert settings after this page loaded them, so nothing was changed.", next: "Load what is saved now, check it, then make your change again." };
    case 413: case 422: return { why: detail || "The server did not accept the request.", next: operation === "test" ? "Save a webhook address first, then send a test." : operation === "save-limits" ? "Correct it, then save again." : "Correct the address, then save again." };
    case 429: return { why: "Too many requests in a short time.", next: "Wait a minute, then try again." };
    case 503: return { why: detail || "The panel cannot keep alert settings right now.", next: "Try again in a minute. If it keeps failing, check the Sifruno service log." };
    default: return { why: detail || `The server answered with an error (HTTP ${status}).`, next: "Try again. If it keeps failing, check the Sifruno service log." };
  }
}

// ---- Requests -------------------------------------------------------------------

// A test waits up to 10 seconds for the receiver.
export const timeoutMs = 25000;

async function request<T>(operation: Operation, parse: (v: unknown) => T | undefined, options: { url: string; method: "GET" | "POST"; body?: unknown; csrf?: string; signal?: AbortSignal }): Promise<T> {
  const where = `${options.method} ${options.url}`;
  const controller = new AbortController();
  let timedOut = false;
  const timer = setTimeout(() => { timedOut = true; controller.abort(); }, timeoutMs);
  const cancel = () => controller.abort();
  if (options.signal?.aborted) controller.abort();
  options.signal?.addEventListener("abort", cancel, { once: true });
  try {
    let response: Response;
    try {
      response = await fetch(options.url, {
        method: options.method, credentials: "same-origin", cache: "no-store", signal: controller.signal,
        headers: { Accept: "application/json", ...(options.method === "POST" ? { "Content-Type": "application/json" } : {}), ...(options.csrf ? { "X-CSRF-Token": options.csrf } : {}) },
        ...(options.body !== undefined ? { body: JSON.stringify(options.body) } : {}),
      });
    } catch {
      const seconds = Math.round(timeoutMs / 1000);
      const sent = options.method === "POST";
      const what = operation === "save" ? "The panel could not confirm that the alert settings were saved" : operation === "test" ? "The panel could not confirm whether the test alert was sent" : operation === "save-limits" ? "The panel could not confirm that the limits were saved" : whatFailed[operation];
      const next = sent ? "Reload the page to see what is saved and the last result." : "Check that Sifruno is running and this computer is online, then try again.";
      if (timedOut) throw new AlertsError(0, what, `The server did not answer within ${seconds} seconds.`, next, `${where}: no answer within ${seconds} s`);
      const cancelled = Boolean(options.signal?.aborted);
      throw new AlertsError(0, what, cancelled ? "The request was cancelled." : "The panel could not reach its server.", next, `${where}: ${cancelled ? "cancelled" : "network error"}`);
    }
    const value: unknown = await response.json().catch(() => undefined);
    if (!response.ok) {
      const problem = object(value) ? value : {};
      const code = typeof problem.error === "string" && /^[a-z_]+$/.test(problem.error) ? problem.error : "";
      const first = Array.isArray(problem.errors) && object(problem.errors[0]) ? problem.errors[0] : {};
      const technicalDetail = serverText(first.message, 600);
      const { why, next } = explain(operation, response.status, code, serverText(problem.detail, 900));
      const field = first.location === "body.webhook" ? "webhook" as const : limitFields.find((f) => first.location === `body.${f.field}`)?.field;
      throw new AlertsError(response.status, whatFailed[operation], why, next,
        `${where} returned HTTP ${response.status}${code ? ` (${code})` : ""}${technicalDetail ? `; ${technicalDetail}` : ""}`, field);
    }
    const state = parse(value);
    if (!state) throw new AlertsError(0, whatFailed[operation], "The server's answer was not in the form the panel expects.", "Reload the page. If it happens again, the panel and the server may be different versions.", `${where}: response did not match the alerts contract`);
    return state;
  } finally {
    clearTimeout(timer);
    options.signal?.removeEventListener("abort", cancel);
  }
}

export const getAlerts = (options: { signal?: AbortSignal } = {}) => request("read", parseAlerts, { url: alertsURL, method: "GET", signal: options.signal });

// Saves on/off and, when webhook is a string, the address ("" removes
// it). Nothing is sent when the new address fails the check or there is
// no CSRF value.
export async function saveAlerts(enabled: boolean, webhook: string | undefined, expectedRevision: number, csrf: string, options: { signal?: AbortSignal } = {}): Promise<AlertsState> {
  if (webhook !== undefined && webhook !== "") {
    const why = webhookProblem(webhook);
    if (why) throw new AlertsError(422, whatFailed.save, why, "Correct it, then save again.", "not sent: the address failed the panel's check", "webhook");
  }
  if (!csrf) throw new AlertsError(401, whatFailed.save, "Your sign-in has ended.", "Sign in again, then save again.", "not sent: no session");
  return request("save", parseAlerts, { url: alertsURL, method: "POST", body: saveBody(enabled, webhook, expectedRevision), csrf, signal: options.signal });
}

// Sends a test to the saved address; the answer carries its result as the
// last delivery.
export async function sendTestAlert(csrf: string, options: { signal?: AbortSignal } = {}): Promise<AlertsState> {
  if (!csrf) throw new AlertsError(401, whatFailed.test, "Your sign-in has ended.", "Sign in again, then send a test again.", "not sent: no session");
  return request("test", parseAlerts, { url: testURL, method: "POST", body: {}, csrf, signal: options.signal });
}

export const limitsURL = "/api/v1/alerts/limits";
export const readLimitsRoute = "GET /api/v1/alerts/limits";
export const saveLimitsRoute = "POST /api/v1/alerts/limits";

const limitsKeys = limitFields.map((f) => f.field);
const areLimits = (v: ObjectValue) => limitsKeys.every((key) => Number.isSafeInteger(v[key]) && (v[key] as number) >= 1 && (v[key] as number) <= 100);
const limitsIn = (v: ObjectValue): Limits => ({ disk: v.disk as number, website_disk: v.website_disk as number, website_traffic: v.website_traffic as number });
export function parseLimits(v: unknown): SavedLimits | undefined {
  if (!object(v) || !keysWithin(v, [...limitsKeys, "standard", "revision"]) || !areLimits(v) || !count(v.revision)) return undefined;
  if (!object(v.standard) || !keysWithin(v.standard, limitsKeys) || !areLimits(v.standard)) return undefined;
  return { ...limitsIn(v), standard: limitsIn(v.standard), revision: v.revision as number };
}

export const getLimits = (options: { signal?: AbortSignal } = {}) => request("read-limits", parseLimits, { url: limitsURL, method: "GET", signal: options.signal });

// The next check, within five minutes, goes by them.
export async function saveLimits(limits: Limits, expectedRevision: number, csrf: string, options: { signal?: AbortSignal } = {}): Promise<SavedLimits> {
  if (!csrf) throw new AlertsError(401, whatFailed["save-limits"], "Your sign-in has ended.", "Sign in again, then save again.", "not sent: no session");
  return request("save-limits", parseLimits, { url: limitsURL, method: "POST", body: { ...limits, expected_revision: expectedRevision }, csrf, signal: options.signal });
}
