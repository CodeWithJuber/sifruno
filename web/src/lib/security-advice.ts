// "How safe is this server", the first card on the Security page (GET
// /api/v1/security/advice): what each check says in plain words, why it
// matters, and the one screen that puts it right. The server sends a word
// for each finding (internal/securityadvice), and the sentences are here, so
// they can be translated. A word this panel does not know is never shown as
// good. Setting a check aside and bringing it back are the two changes; both
// answer with the whole list again. Pure pieces and the requests; no React.

import { t, tn } from "@/lib/i18n";

// A sentence kept as data; it is translated where it is drawn.
const msg = <Text extends string>(text: Text): Text => text;

export const adviceURL = "/api/v1/security/advice";
export const adviceRoutes = {
  read: "GET /api/v1/security/advice",
  dismiss: "POST /api/v1/security/advice/dismiss",
  bringBack: "POST /api/v1/security/advice/bring-back",
} as const;

export const checkIds = ["admins", "firewall", "signin_blocking", "malware_found", "php_versions", "web_server", "updates", "web_firewall", "website_certificates", "panel_certificate", "backups", "malware_scanner", "api_tokens", "alerts"] as const;
export type CheckId = (typeof checkIds)[number];
export type CheckState = "good" | "bad" | "unknown";
export interface CheckWebsite { account_id: string; domain: string }
export interface Aside { reason: string; at: string; by: string }
export interface Check {
  id: CheckId; state: CheckState; code: string; count: number; total: number;
  websites: CheckWebsite[]; version?: string; technical?: string; aside: Aside | null;
}
export interface Advice {
  checked_at: string; good: number; counted: number; unknown: number;
  checks: Check[]; revision: number; aside_problem?: string; aside_detail?: string;
}

// ---- Words --------------------------------------------------------------------

// Where a check is put right: a page of the panel, or a part of one.
export interface Place { to: string; hash?: string }

// tab and part: the page of each website the finding names. page: its name,
// as its own heading has it.
interface About { title: string; why: string; page: string; place: Place; tab?: string; part?: string }

const about: Record<CheckId, About> = {
  admins: {
    title: msg("Two-step sign-in for admins"), page: msg("Admins"), place: { to: "/security/admins" },
    why: msg("An admin can do everything on this server. With a second step, a stolen password alone is not enough."),
  },
  firewall: {
    title: msg("Firewall"), page: msg("Firewall"), place: { to: "/security/firewall" },
    why: msg("Without it, every program that listens on this server can be reached from the internet."),
  },
  signin_blocking: {
    title: msg("Blocking after failed sign-ins"), page: msg("Firewall"), place: { to: "/security/firewall" },
    why: msg("Programs try passwords on servers all day. Blocking stops them after a few tries."),
  },
  malware_found: {
    title: msg("Suspicious files on websites"), page: msg("Websites"), place: { to: "/websites" }, tab: "protection", part: "malware-scan",
    why: msg("A bad file can send spam, steal data or harm visitors."),
  },
  php_versions: {
    title: msg("PHP versions of the websites"), page: msg("Websites"), place: { to: "/websites" }, tab: "settings", part: "php-version",
    why: msg("Security holes found in an old PHP version are never closed."),
  },
  web_server: {
    title: msg("Web server version"), page: msg("Server health"), place: { to: "/server" },
    why: msg("Every website runs on it, and its programs start as root. Old versions have holes that are known to everybody."),
  },
  updates: {
    title: msg("Sifruno updates"), page: msg("Updates"), place: { to: "/updates" },
    why: msg("New releases also close security holes."),
  },
  web_firewall: {
    title: msg("Web application firewall"), page: msg("Web application firewall"), place: { to: "/security", hash: "firewall" },
    why: msg("It stops many known attacks on WordPress and other apps before they reach a website."),
  },
  website_certificates: {
    title: msg("SSL certificates of the websites"), page: msg("Websites"), place: { to: "/websites" }, tab: "domains", part: "certificate",
    why: msg("Without a certificate, browsers warn visitors, and what they type can be read on the way."),
  },
  panel_certificate: {
    title: msg("The panel's own SSL certificate"), page: msg("Panel address"), place: { to: "/settings", hash: "panel-address" },
    why: msg("With a trusted certificate you can tell the real panel from a fake one when you sign in."),
  },
  backups: {
    title: msg("Backups away from this server"), page: msg("Backups"), place: { to: "/server/backups" }, tab: "backups",
    why: msg("If this server breaks or is attacked, a backup kept elsewhere is what you go back to."),
  },
  malware_scanner: {
    title: msg("Weekly malware scan"), page: msg("Malware scanning"), place: { to: "/security", hash: "malware-scanner-heading" },
    why: msg("A scan finds bad files that nobody has noticed."),
  },
  api_tokens: {
    title: msg("API tokens"), page: msg("API tokens"), place: { to: "/security/api-tokens" },
    why: msg("Whoever has a token can use the panel with it. Delete the ones nobody needs."),
  },
  alerts: {
    title: msg("Alerts"), page: msg("Alerts"), place: { to: "/settings", hash: "alerts" },
    why: msg("Without them you hear of a full disk or a failed backup only when you look."),
  },
};

export const checkTitle = (id: CheckId): string => t(about[id].title);
export const checkWhy = (id: CheckId): string => t(about[id].why);

const noWebsites = () => t("There are no websites yet.");
// A website in the state the Websites page calls "Needs a check": what is on
// record about it may not be what is there.
const needsCheck = { state: "unknown" as const, say: (c: Check) => tn(c.count, "1 website needs a check first, so this is not known for it.", "{n} websites need a check first, so this is not known for them.") };

// What each finding says. Each belongs to one state, as the server has it:
// an answer that pairs them otherwise is refused (parseAdvice), so a word
// for something bad can never stand under "Good".
const findings: Record<CheckId, Record<string, { state: CheckState; say: (c: Check) => string }>> = {
  admins: {
    second_step: { state: "good", say: (c) => tn(c.count, "The admin signs in with a second step.", "All {n} admins sign in with a second step.") },
    no_second_step: { state: "bad", say: (c) => tn(c.count, "1 admin signs in without a second step.", "{n} admins sign in without a second step.") },
    link_open: { state: "bad", say: (c) => tn(c.count, "1 admin has not finished setting up. Whoever gets the setup link can become that admin.", "{n} admins have not finished setting up. Whoever gets a setup link can become that admin.") },
    no_admin: { state: "bad", say: () => t("No admin has a sign-in of their own yet, so the panel opens with its access key alone.") },
  },
  firewall: {
    on: { state: "good", say: () => t("The firewall is on.") },
    not_installed: { state: "bad", say: () => t("No firewall is installed.") },
    off: { state: "bad", say: () => t("The firewall is off.") },
  },
  signin_blocking: {
    on: { state: "good", say: () => t("An address that fails to sign in too often is blocked for a while.") },
    not_installed: { state: "bad", say: () => t("fail2ban is not installed, so nobody is blocked after failed sign-ins.") },
    off: { state: "bad", say: () => t("Sign-in blocking is off.") },
    stopped: { state: "bad", say: () => t("Sign-in blocking is turned on, but it is not running.") },
  },
  malware_found: {
    nothing_found: { state: "good", say: () => t("Every website was scanned, and no suspicious file is left.") },
    no_websites: { state: "good", say: noWebsites },
    found: { state: "bad", say: (c) => tn(c.count, "1 website has suspicious files that nobody has dealt with.", "{n} websites have suspicious files that nobody has dealt with.") },
    some_unread: { state: "unknown", say: (c) => tn(c.count, "The last scan of 1 website could not be read.", "The last scans of {n} websites could not be read.") },
    not_scanned: { state: "unknown", say: (c) => tn(c.count, "1 website has no full scan from the last two weeks, or its newest scan has not finished.", "{n} websites have no full scan from the last two weeks, or their newest scan has not finished.") },
  },
  php_versions: {
    supported: { state: "good", say: () => t("Every website runs a PHP version that still gets security fixes.") },
    no_websites: { state: "good", say: noWebsites },
    ended: { state: "bad", say: (c) => tn(c.count, "1 website runs a PHP version that gets no more security fixes ({versions}).", "{n} websites run a PHP version that gets no more security fixes ({versions}).", { versions: c.version ?? "" }) },
    not_known: { state: "unknown", say: (c) => tn(c.count, "1 website runs a PHP version this panel knows no end date for.", "{n} websites run a PHP version this panel knows no end date for.") },
    needs_check: needsCheck,
  },
  web_server: {
    fixed: { state: "good", say: (c) => t("OpenLiteSpeed {version} has the security fixes this panel knows of.", { version: c.version ?? "" }) },
    old: { state: "bad", say: (c) => t("OpenLiteSpeed {version} has known security holes. As root on this server, run dnf upgrade openlitespeed. The websites may pause for a moment.", { version: c.version ?? "" }) },
  },
  updates: {
    newest: { state: "good", say: () => t("No newer release of Sifruno is known.") },
    newer: { state: "bad", say: (c) => t("Sifruno {version} is out, and this server runs an older release.", { version: c.version ?? "" }) },
    not_asked: { state: "unknown", say: () => t("The panel has not looked for a new release since it started. Open Updates to look now.") },
    asked_long_ago: { state: "unknown", say: () => t("The panel last looked for a new release more than a week ago. Open Updates to look now.") },
    not_a_release: { state: "unknown", say: () => t("This server runs a build that is not a release, so the two cannot be compared.") },
  },
  web_firewall: {
    blocks: { state: "good", say: () => t("It is on, and it refuses requests that look like an attack.") },
    not_set_up: { state: "bad", say: () => t("It is not set up on this server.") },
    files_missing: { state: "bad", say: () => t("It cannot run, because its files are missing or were changed.") },
    off: { state: "bad", say: () => t("It is off.") },
    detects_only: { state: "bad", say: () => t("It only writes attacks down. It does not stop them yet.") },
  },
  website_certificates: {
    in_place: { state: "good", say: () => t("Every website has a valid certificate.") },
    no_websites: { state: "good", say: noWebsites },
    ended: { state: "bad", say: (c) => tn(c.count, "The certificate of 1 website has expired.", "The certificates of {n} websites have expired.") },
    missing: { state: "bad", say: (c) => tn(c.count, "1 website has no certificate that browsers trust.", "{n} websites have no certificate that browsers trust.") },
    ended_or_missing: { state: "bad", say: (c) => t("The certificates of {n} websites have expired or are missing.", { n: c.count }) },
    needs_check: needsCheck,
  },
  panel_certificate: {
    trusted: { state: "good", say: () => t("The panel has a certificate that browsers trust.") },
    own: { state: "good", say: () => t("The panel uses your own certificate, and it has not expired.") },
    this_server_only: { state: "good", say: () => t("The panel opens on this server only, so it needs no certificate.") },
    self_signed: { state: "bad", say: () => t("The panel made its certificate itself, so browsers show a warning.") },
    ended: { state: "bad", say: () => t("The panel's certificate has expired, so browsers show a warning.") },
  },
  backups: {
    recent: { state: "good", say: () => t("The last backup of every website worked and is less than two days old.") },
    recent_some_new: { state: "good", say: () => t("The last backups worked. New websites get their first one at night.") },
    no_websites: { state: "good", say: () => t("Storage is set up. There are no websites to back up yet.") },
    no_storage: { state: "bad", say: () => t("No storage away from this server is set up, so no backups are made.") },
    not_locked: { state: "bad", say: () => t("This server can delete its own backups, though their storage was set up so that it cannot. So can anyone who breaks in.") },
    failed: { state: "bad", say: (c) => tn(c.count, "The last backup of 1 website failed.", "The last backups of {n} websites failed.") },
    old: { state: "bad", say: (c) => tn(c.count, "1 website has no backup from the last two days.", "{n} websites have no backup from the last two days.") },
    first_night_to_come: { state: "unknown", say: () => t("Storage is set up. The first nightly backup is still to come.") },
    needs_check: needsCheck,
  },
  malware_scanner: {
    weekly: { state: "good", say: () => t("Every website is scanned once a week.") },
    not_installed: { state: "bad", say: () => t("No malware scanner is installed.") },
    no_signatures: { state: "bad", say: () => t("The scanner has no list of known malware yet, so it cannot scan.") },
    old_signatures: { state: "bad", say: () => t("The list of known malware has not changed for more than a week, so a scan misses newer malware.") },
    not_weekly: { state: "bad", say: () => t("The weekly scan is off.") },
  },
  api_tokens: {
    none: { state: "good", say: () => t("There are no API tokens.") },
    in_use: { state: "good", say: () => t("No API token has been left unused for more than 90 days.") },
    idle: { state: "bad", say: (c) => tn(c.count, "1 API token has not been used for more than 90 days.", "{n} API tokens have not been used for more than 90 days.") },
  },
  alerts: {
    email: { state: "good", say: () => t("The panel emails you when something goes wrong.") },
    webhook: { state: "good", say: () => t("The panel tells your webhook when something goes wrong.") },
    not_confirmed: { state: "unknown", say: () => t("Alerts are set up, but nobody confirmed that the last one arrived.") },
    not_delivered: { state: "bad", say: () => t("Alerts are set up, but the last one could not be delivered.") },
    off: { state: "bad", say: () => t("No alert email or webhook is set up.") },
  },
};

// A source that did not answer, which any check can have.
const unread = { state: "unknown" as const, say: () => t("This could not be read just now.") };
const findingOf = (id: CheckId, code: string) => code === "unread" ? unread : Object.hasOwn(findings[id], code) ? findings[id][code] : undefined;

export const checkFound = (c: Check): string => (findingOf(c.id, c.code) ?? unread).say(c);

// Every check with every word it has, for the tests.
export const findingCodes = (id: CheckId): { code: string; state: CheckState }[] => [...Object.entries(findings[id]).map(([code, f]) => ({ code, state: f.state })), { code: "unread", state: "unknown" }];

export const stateWords: Record<CheckState, string> = { good: msg("Good"), bad: msg("Needs work"), unknown: msg("Not known") };

// A website's own page for a check, where the finding is put right.
export const websitePlace = (id: CheckId, accountId: string): Place => ({ to: `/websites/sites/${accountId}/${about[id].tab ?? ""}`, ...(about[id].part ? { hash: about[id].part } : {}) });

// The one button of a check: the first website it names, else its page.
export function checkAction(c: Check): Place & { label: string } {
  const first = about[c.id].tab ? c.websites[0] : undefined;
  return first
    ? { ...websitePlace(c.id, first.account_id), label: t("Open {page}", { page: first.domain }) }
    : { ...about[c.id].place, label: t("Open {page}", { page: t(about[c.id].page) }) };
}

// The other websites it names, and how many more there are.
export const otherWebsites = (c: Check): { named: CheckWebsite[]; more: number } => ({ named: c.websites.slice(1), more: Math.max(0, c.count - c.websites.length) });

// "7 of 10 checks are good". Nothing to count is said, never "0 of 0".
export function scoreWords(a: Pick<Advice, "good" | "counted">): string {
  return a.counted === 0 ? t("No check counts right now") : tn(a.counted, "{good} of 1 check is good", "{good} of {n} checks are good", { good: a.good });
}

export function unknownWords(n: number): string {
  return n === 0 ? "" : tn(n, "1 check has no answer yet. It counts neither way.", "{n} checks have no answer yet. They count neither way.");
}

// The lists, each in the server's order (what lets somebody in first).
export function groups(a: Advice): { work: Check[]; unknown: Check[]; good: Check[]; aside: Check[] } {
  const counted = a.checks.filter((c) => !c.aside);
  return { work: counted.filter((c) => c.state === "bad"), unknown: counted.filter((c) => c.state === "unknown"), good: counted.filter((c) => c.state === "good"), aside: a.checks.filter((c) => c.aside) };
}

// ---- The reason ------------------------------------------------------------------

// As the server has it (securityadvice.CleanReason): one line, 300 letters.
export const reasonLimit = 300;
export const cleanReason = (raw: string): string => raw.trim().replace(/\s+/g, " ");
const letters = (text: string) => [...text].length;

export function reasonProblem(raw: string): string {
  const reason = cleanReason(raw);
  if (!reason) return t("Write a reason first, so the next admin knows why.");
  return letters(reason) > reasonLimit ? t("The reason is {n} letters long, and {limit} is the most. Shorten it.", { n: letters(reason), limit: reasonLimit }) : "";
}

// ---- Reading the server's answer ---------------------------------------------------

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const text = (v: unknown, limit: number): v is string => typeof v === "string" && v.length <= limit;
const time = (v: unknown): v is string => text(v, 40) && !Number.isNaN(Date.parse(v));
const count = (v: unknown): v is number => Number.isSafeInteger(v) && (v as number) >= 0;
const accountId = /^[a-f0-9]{32}$/;

function parseCheck(v: unknown): Check | undefined {
  if (!object(v) || !checkIds.includes(v.id as CheckId) || !text(v.code, 40) || !count(v.count) || !count(v.total) || !Array.isArray(v.websites) || v.websites.length > 20) return undefined;
  const id = v.id as CheckId;
  if (findingOf(id, v.code)?.state !== v.state) return undefined;
  const websites: CheckWebsite[] = [];
  for (const site of v.websites as unknown[]) {
    if (!object(site) || !text(site.account_id, 32) || !accountId.test(site.account_id) || !text(site.domain, 300) || !site.domain) return undefined;
    websites.push({ account_id: site.account_id, domain: site.domain });
  }
  if (v.version !== undefined && !text(v.version, 100) || v.technical !== undefined && !text(v.technical, 5000)) return undefined;
  let aside: Aside | null = null;
  if (v.aside !== null) {
    if (!object(v.aside) || !text(v.aside.reason, reasonLimit * 2) || !time(v.aside.at) || !text(v.aside.by, 200)) return undefined;
    aside = { reason: v.aside.reason, at: v.aside.at, by: v.aside.by };
  }
  return { id, state: v.state as CheckState, code: v.code, count: v.count, total: v.total, websites, aside, ...(v.version ? { version: v.version } : {}), ...(v.technical ? { technical: v.technical } : {}) };
}

// The score is the server's; one its own list does not add up to is refused.
export function parseAdvice(v: unknown): Advice | undefined {
  if (!object(v) || !time(v.checked_at) || !count(v.good) || !count(v.counted) || !count(v.unknown) || !count(v.revision) || !Array.isArray(v.checks)) return undefined;
  const checks = v.checks.map(parseCheck);
  if (checks.some((c) => !c) || new Set(checks.map((c) => c!.id)).size !== checks.length) return undefined;
  if (v.aside_problem !== undefined && !text(v.aside_problem, 2000) || v.aside_detail !== undefined && !text(v.aside_detail, 5000)) return undefined;
  const advice: Advice = { checked_at: v.checked_at, good: v.good, counted: v.counted, unknown: v.unknown, checks: checks as Check[], revision: v.revision, ...(v.aside_problem ? { aside_problem: v.aside_problem } : {}), ...(v.aside_detail ? { aside_detail: v.aside_detail } : {}) };
  const { work, unknown, good } = groups(advice);
  return good.length === advice.good && good.length + work.length === advice.counted && unknown.length === advice.unknown ? advice : undefined;
}

// ---- Errors ---------------------------------------------------------------------

export type Operation = "read" | "dismiss" | "bringBack";
export const whatFailed: Record<Operation, string> = {
  read: msg("The security checks could not be loaded."),
  dismiss: msg("The check was not set aside."),
  bringBack: msg("The check was not brought back."),
};

// message is what happened; why and next are shown under it; technical goes
// under "Technical details". stale: another admin changed the list since.
export class SecurityAdviceError extends Error {
  readonly status: number;
  readonly why: string;
  readonly next: string;
  readonly technical: string;
  readonly stale: boolean;
  constructor(status: number, what: string, why: string, next: string, technical: string) {
    super(what);
    this.name = "SecurityAdviceError";
    this.status = status; this.why = why; this.next = next; this.technical = technical;
    this.stale = status === 409;
  }
}

const serverText = (v: unknown, limit: number): string => typeof v === "string" ? v.replace(/\p{Cc}+/gu, " ").trim().slice(0, limit) : "";

// The server's own sentence for a refused change says what to do as well.
function explain(status: number, detail: string): { why: string; next: string } {
  switch (status) {
    case 401: return { why: "Your sign-in has ended.", next: "Sign in again, then try again." };
    case 403: return { why: "Only an admin of this server can see and change its security checks.", next: "Reload the page, sign in as an admin if asked, and try again." };
    case 409: return { why: "Another admin changed which checks are set aside after this page loaded them.", next: "Load them again, then make your change again." };
    case 429: return { why: "Too many requests in a short time.", next: "Wait a minute, then try again." };
    case 404: case 413: case 422: case 503: if (detail) return { why: detail, next: "" };
  }
  return { why: detail || `The server answered with an error (HTTP ${status}).`, next: "Try again. If it keeps failing, check the Sifruno service log." };
}

// ---- Requests ---------------------------------------------------------------------

// Longer than the server waits for the slowest check.
export const timeoutMs = 20000;

async function request(operation: Operation, options: { body?: unknown; csrf?: string; signal?: AbortSignal }): Promise<Advice> {
  const sent = operation !== "read";
  const [method, url] = adviceRoutes[operation].split(" ");
  const where = adviceRoutes[operation];
  const controller = new AbortController();
  let timedOut = false;
  const timer = setTimeout(() => { timedOut = true; controller.abort(); }, timeoutMs);
  const cancel = () => controller.abort();
  if (options.signal?.aborted) controller.abort();
  options.signal?.addEventListener("abort", cancel, { once: true });
  const unsure = sent ? "The panel could not confirm the change." : whatFailed.read;
  try {
    let response: Response;
    try {
      response = await fetch(url, {
        method, credentials: "same-origin", cache: "no-store", signal: controller.signal,
        headers: { Accept: "application/json", ...(sent ? { "Content-Type": "application/json", "X-CSRF-Token": options.csrf ?? "" } : {}) },
        ...(sent ? { body: JSON.stringify(options.body) } : {}),
      });
    } catch {
      const next = sent ? "Reload the page to see which checks are set aside now." : "Check that Sifruno is running and this computer is online, then try again.";
      const seconds = Math.round(timeoutMs / 1000);
      if (timedOut) throw new SecurityAdviceError(0, unsure, `The server did not answer within ${seconds} seconds.`, next, `${where}: no answer within ${seconds} s`);
      const cancelled = Boolean(options.signal?.aborted);
      throw new SecurityAdviceError(0, unsure, cancelled ? "The request was cancelled." : "The panel could not reach its server.", next, `${where}: ${cancelled ? "cancelled" : "network error"}`);
    }
    const value: unknown = await response.json().catch(() => undefined);
    if (!response.ok) {
      const problem = object(value) ? value : {};
      const first = Array.isArray(problem.errors) && object(problem.errors[0]) ? problem.errors[0] : {};
      const technical = serverText(first.message, 600);
      const { why, next } = explain(response.status, serverText(problem.detail, 900));
      throw new SecurityAdviceError(response.status, whatFailed[operation], why, next, `${where} returned HTTP ${response.status}${technical ? `; ${technical}` : ""}`);
    }
    const advice = parseAdvice(value);
    if (!advice) throw new SecurityAdviceError(0, unsure, "The server's answer was not in the form the panel expects.", "Reload the page. If it happens again, the panel and the server may be different versions.", `${where}: response did not match the security advice contract`);
    return advice;
  } finally {
    clearTimeout(timer);
    options.signal?.removeEventListener("abort", cancel);
  }
}

export const getSecurityAdvice = (options: { signal?: AbortSignal } = {}) => request("read", options);

const noSession = (operation: Operation) => new SecurityAdviceError(401, whatFailed[operation], "Your sign-in has ended.", "Sign in again, then try again.", "not sent: no session");

// Sets a check aside over expectedRevision. Nothing is sent without a reason
// or a CSRF value.
export async function dismissCheck(check: CheckId, reason: string, expectedRevision: number, csrf: string): Promise<Advice> {
  const wrong = reasonProblem(reason);
  if (wrong) throw new SecurityAdviceError(422, whatFailed.dismiss, wrong, "", "not sent: the reason failed the panel's check");
  if (!csrf) throw noSession("dismiss");
  return request("dismiss", { body: { check, reason: cleanReason(reason), expected_revision: expectedRevision }, csrf });
}

export async function bringCheckBack(check: CheckId, expectedRevision: number, csrf: string): Promise<Advice> {
  if (!csrf) throw noSession("bringBack");
  return request("bringBack", { body: { check, expected_revision: expectedRevision }, csrf });
}
