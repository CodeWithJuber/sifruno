// Outgoing email (GET and POST /api/v1/outgoing-email, its test, and the
// email that brings a customer its setup link) and
// alerts by email (GET and POST /api/v1/alerts/email). An admin's own
// session only. The password is sent once and never read back: the server
// answers only whether one is saved, and nothing here keeps it. The server
// checks every field and stays the authority; the checks here only say what
// is missing before anything is sent. Pure pieces and the requests; no React.

export interface Account {
  set: boolean; server: string; port: number; security: string; username: string;
  password_saved: boolean; from_name: string; from_address: string; revision: number;
}
// unknown: the message was handed over and the mail server never answered.
export interface TestResult { at: string; delivered: boolean; unknown: boolean; reason: string; technical: string }
// How the last alert to one address went. next is what the panel does by
// itself: again (it tries again), refused (the mail server refused the
// address for good, so it does not), or "" (nothing is left to send).
export type Next = "" | "again" | "refused";
export interface EmailDelivery extends TestResult { address: string; next: Next }
export interface AlertEmail { enabled: boolean; recipients: string[]; deliveries: EmailDelivery[]; account_set: boolean; revision: number }

// Emails to customers whose website runs out of disk space. checked: false
// until the first check after the panel started, when websites and reachable
// say nothing. sent: the last email about one website to one address each.
export interface CustomerEmail extends TestResult { domain: string; address: string; full: boolean; again: boolean }
export interface CustomerEmails { enabled: boolean; account_set: boolean; percent: number; checked: boolean; websites: number; reachable: number; sent: CustomerEmail[]; revision: number }

// Emails to customers whose website's cron job failed. sent: the last email
// about one website to one address each; jobs is how many failed jobs it named.
// unrecorded: the websites the last look left out, because the results of
// their cron jobs are not kept.
export interface CronEmail extends TestResult { domain: string; address: string; jobs: number; again: boolean }
export interface CronEmails { enabled: boolean; account_set: boolean; sent: CronEmail[]; unrecorded: { account_id: string; domain: string }[]; revision: number }

// Links for a customer who forgot the password. sent: the last emails, the
// newest first; changed is one that tells of a password that was changed.
// address_set: whether the panel has an address of its own to put in a link.
export interface PasswordEmail extends TestResult { username: string; address: string; changed: boolean; again: boolean }
export interface PasswordEmails { enabled: boolean; account_set: boolean; address_set: boolean; sent: PasswordEmail[]; revision: number }

export const accountURL = "/api/v1/outgoing-email";
export const testURL = "/api/v1/outgoing-email/test";
export const setupLinkEmailURL = "/api/v1/outgoing-email/setup-link";
export const alertEmailURL = "/api/v1/alerts/email";
export const customerEmailsURL = "/api/v1/alerts/customers";
export const cronEmailsURL = "/api/v1/alerts/customers/cron";
export const passwordEmailsURL = "/api/v1/alerts/customers/password";
export const readAccountRoute = "GET /api/v1/outgoing-email";

export const maxRecipients = 5;
export type Security = "starttls" | "tls";
export const usualPort: Record<Security, number> = { starttls: 587, tls: 465 };
export const securityChoices: readonly { value: Security; label: string }[] = [
  { value: "starttls", label: "STARTTLS (usually port 587)" },
  { value: "tls", label: "TLS from the start (usually port 465)" },
];

export interface AccountValues { server: string; port: string; security: Security; username: string; password: string; fromName: string; fromAddress: string }
export type AccountField = "server" | "port" | "security" | "username" | "password" | "from_name" | "from_address";

export const emptyAccount: AccountValues = { server: "", port: "587", security: "starttls", username: "", password: "", fromName: "", fromAddress: "" };

export function valuesOf(a: Account): AccountValues {
  if (!a.set) return emptyAccount;
  return { server: a.server, port: String(a.port), security: a.security === "tls" ? "tls" : "starttls", username: a.username, password: "", fromName: a.from_name, fromAddress: a.from_address };
}

// Changing the kind of encryption moves the usual port with it, and leaves
// another port as typed.
export function withSecurity(v: AccountValues, security: Security): AccountValues {
  return { ...v, security, port: v.port === String(usualPort[v.security]) ? String(usualPort[security]) : v.port };
}

// The saved password goes only to the server and user name it was saved
// for, so another one asks for it again (the server's rule).
export function passwordNeeded(v: AccountValues, saved: Account): boolean {
  return !saved.password_saved || v.server.trim().toLowerCase() !== saved.server || v.username !== saved.username;
}

export function accountProblems(v: AccountValues, saved: Account): Partial<Record<AccountField, string>> {
  const problems: Partial<Record<AccountField, string>> = {};
  if (!v.server.trim()) problems.server = "Enter the server name your mail service gives, such as smtp.example.com.";
  const port = Number(v.port);
  if (!/^\d{1,5}$/.test(v.port) || port < 1 || port > 65535) problems.port = "Enter a port from 1 to 65535.";
  if (!v.username) problems.username = "Enter the user name, often the whole email address.";
  if (!v.password && passwordNeeded(v, saved)) problems.password = saved.password_saved ? "Enter the password again, because the server name or user name changed." : "Enter the password.";
  if (!v.fromAddress.trim()) problems.from_address = "Enter the address the messages come from.";
  return problems;
}

// The body of a save: the password only when one was typed.
export function accountBody(v: AccountValues, revision: number) {
  return {
    server: v.server.trim(), port: Number(v.port), security: v.security, username: v.username, ...(v.password ? { password: v.password } : {}),
    from_name: v.fromName.trim(), from_address: v.fromAddress.trim(), expected_revision: revision,
  };
}

// The addresses typed, one a line or separated by commas.
export function recipientList(typed: string): string[] {
  return typed.split(/[\n,;]+/).map((a) => a.trim()).filter(Boolean);
}

export function recipientsProblem(list: readonly string[], enabled: boolean): string {
  if (enabled && list.length === 0) return "Add an address, or turn email alerts off.";
  if (list.length > maxRecipients) return `At most ${maxRecipients} addresses.`;
  const wrong = list.find((a) => !/^[^\s@<>]+@[^\s@<>]+$/.test(a));
  if (wrong !== undefined) return `“${wrong}” is not an email address, such as admin@example.com.`;
  if (new Set(list.map((a) => a.toLowerCase())).size !== list.length) return "An address is listed twice.";
  return "";
}

// Whether alerts reach anyone by email, in one sentence.
export function emailLine(state: Pick<AlertEmail, "enabled" | "recipients">, accountSet: boolean): string {
  if (!accountSet) return "No email account is saved, so no alert is emailed. Save one above.";
  if (state.recipients.length === 0) return "No address is listed, so no alert is emailed.";
  if (!state.enabled) return "Email alerts are off: nothing is emailed. Turn them on to be told.";
  const n = state.recipients.length;
  return `Email alerts are on: ${n} ${n === 1 ? "address is" : "addresses are"} told when something starts or stops needing attention.`;
}

// How the account and the addresses are set now, in a few words.
export const accountState = (a: Pick<Account, "set" | "from_address" | "server">) => a.set ? `${a.from_address}, through ${a.server}` : "Not set up";

export function recipientsState(state: Pick<AlertEmail, "enabled" | "recipients">, accountSet: boolean): string {
  const [first, ...more] = state.recipients;
  if (!state.enabled || !first) return "Off";
  if (!accountSet) return "Off: no email account is set up yet.";
  return `On, to ${first}${more.length ? ` and ${more.length} more` : ""}`;
}

// How the emails to customers are set now.
export function customersState(state: Pick<CustomerEmails, "enabled">, accountSet: boolean): string {
  if (!state.enabled) return "Off";
  return accountSet ? "On" : "On, but nothing is sent: no email account is set up yet.";
}

// Whom the emails reach now. on: they are turned on already.
export function customersNow(state: Pick<CustomerEmails, "checked" | "websites" | "reachable" | "percent" | "sent">, on: boolean): string {
  if (!state.checked) return "The panel has not looked at the websites' disk space yet. It looks every 5 minutes.";
  const one = state.websites === 1, missing = state.websites - state.reachable;
  if (state.websites === 0) return `No website has used ${state.percent}% of its disk space now.`;
  const full = `${state.websites} ${one ? "website has" : "websites have"} used ${state.percent}% or more of ${one ? "its" : "their"} disk space now.`;
  if (state.reachable <= 0) return `${full} ${one ? "It has" : "They have"} no customer with an email address, so nobody is told.`;
  const without = missing > 0 ? `${missing} of them ${missing === 1 ? "has" : "have"} no customer with an email address.` : "";
  if (on) return without ? `${full} ${without}` : full;
  // Emails, not customers: a website may be with two, and one may have two.
  const which = one ? "An email about it goes" : missing > 0 ? `Emails about ${state.reachable} of them go` : "Emails about them go";
  return `${full} ${which} out as soon as you turn this on${state.sent.length > 0 ? ", except to those told before" : ""}.${without ? ` ${without}` : ""}`;
}

// The last emails to customers, in words. What was not sent needs a look, so
// it comes first; the rest is for who wants to know.
export function customerEntries(list: readonly CustomerEmail[], when: (at: string) => string): { failed: DeliveryEntry[]; sent: string[] } {
  return emailEntries(list, when, (e) => `${e.domain} ${e.full ? "is full" : "is almost full"}`);
}

export function cronEmailEntries(list: readonly CronEmail[], when: (at: string) => string): { failed: DeliveryEntry[]; sent: string[] } {
  return emailEntries(list, when, (e) => `${e.domain}, ${e.jobs === 1 ? "1 failed cron job" : `${e.jobs} failed cron jobs`}`, "The panel tries this address again the next time a cron job of the website begins to fail, or after you save the email account again.");
}

export function passwordEmailEntries(list: readonly PasswordEmail[], when: (at: string) => string): { failed: DeliveryEntry[]; sent: string[] } {
  return emailEntries(list, when, (e) => `${e.username}, ${e.changed ? "told that the password was changed" : "a link for a new password"}`,
    "The panel does not send it again. Check the customer's email address on its page, or make it a new setup link there.", "The panel tries again by itself for a few minutes.");
}

function emailEntries<E extends TestResult & { address: string; again: boolean }>(list: readonly E[], when: (at: string) => string, about: (e: E) => string, later = "The panel does not try this address again until you save the email account again.", again = "The panel tries again by itself, less often each time, up to once an hour."): { failed: DeliveryEntry[]; sent: string[] } {
  const failed: DeliveryEntry[] = [], sent: string[] = [];
  for (const e of list) {
    const what = `${about(e)}: to ${e.address}, ${when(e.at)}`;
    if (e.delivered) sent.push(`${what}.`);
    else failed.push({ delivered: false, headline: `${what}: ${e.unknown ? "it is not known whether it arrived" : "not sent"}.`, reason: e.reason, technical: e.technical,
      next: e.again ? again : e.unknown ? "The panel does not send it again." : later });
  }
  return { failed, sent };
}

// What a test came to, in one line; its reason follows.
export function testHeadline(r: Pick<TestResult, "delivered" | "unknown">): string {
  if (r.delivered) return "Test email sent.";
  return r.unknown ? "It is not known whether the test email was sent. Look in the inbox before sending another." : "The test email was not sent.";
}

// What sending a setup link came to: the line, and what to do when it is not
// sure to have gone. The link stays on the page, so it can be copied instead.
export function linkOutcome(r: TestResult, to: string): { headline: string; next: string } {
  if (r.delivered) return { headline: `Sent to ${to}.`, next: "" };
  if (r.unknown) return { headline: `It is not known whether the email to ${to} was sent.`, next: "Ask them whether it arrived before you send it again." };
  return { headline: `The email to ${to} was not sent.`, next: "You can still copy the link above and send it yourself." };
}

// The secret of a setup link, which shows the server that this page holds
// it; undefined for a link without the panel's own address, which would open
// nothing on another computer.
// The address as the panel can send to it, which is only in plain letters
// (ASCII): a domain in other letters has such a form (xn--…), and the browser
// knows it. undefined: letters before the @ have none.
export function plainAddress(address: string): string | undefined {
  const at = address.lastIndexOf("@");
  let domain = address.slice(at + 1);
  if (/[^\x21-\x7e]/.test(domain)) {
    // What ends or changes a host name in a URL would send it to another domain.
    if (/[/\\:?#%[\]]/.test(domain)) return undefined;
    try { domain = new URL(`http://${domain}`).hostname; } catch { return undefined; }
  }
  const plain = `${address.slice(0, at)}@${domain}`;
  return /^[\x21-\x7e]+$/.test(plain) ? plain : undefined;
}

export function linkToken(link: string): string | undefined {
  const [address, token] = link.split("#");
  return address?.startsWith("https://") && token ? token : undefined;
}

// The last alerts as the page lists them: addresses it went the same for
// share an entry. when words the time (lib/alerts-api.ts). The reason is
// left out when it was sent: the headline says it.
export interface DeliveryEntry { delivered: boolean; headline: string; reason: string; technical: string; next: string }
export function deliveryEntries(list: readonly EmailDelivery[], when: (at: string) => string): DeliveryEntry[] {
  const groups = new Map<string, EmailDelivery[]>();
  for (const d of list) {
    const { address: _, ...same } = d;
    const key = JSON.stringify(same);
    groups.set(key, [...(groups.get(key) ?? []), d]);
  }
  return [...groups.values()].map((group) => {
    const d = group[0]!;
    const outcome = d.delivered ? "sent" : d.unknown ? "it is not known whether it arrived" : "not sent";
    return {
      delivered: d.delivered, headline: `Last alert to ${group.map((g) => g.address).join(", ")}, ${when(d.at)}: ${outcome}.`,
      reason: d.delivered ? "" : d.reason, technical: d.technical, next: whatNext(d),
    };
  });
}

function whatNext(d: Pick<EmailDelivery, "delivered" | "unknown" | "next">): string {
  if (d.next === "again") {
    return d.unknown ? "The panel sends it once more, so it may arrive twice."
      : "The panel tries again, after 5 minutes at first and then less often, up to once an hour. Saving the account or the addresses tries at the next check.";
  }
  if (d.next === "refused") return "The panel does not send this alert there again. Correct the address, or save the account or the addresses to try once more.";
  return d.unknown ? "The panel does not send it again. Look in the inbox and the spam folder." : "";
}

// ---- Reading the answers ------------------------------------------------------

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const text = (v: unknown, max = 2048): v is string => typeof v === "string" && v.length <= max;
const count = (v: unknown) => Number.isSafeInteger(v) && (v as number) >= 0;
const keysWithin = (v: ObjectValue, allowed: readonly string[]) => Object.keys(v).every((key) => allowed.includes(key) || (key === "$schema" && text(v[key])));

export function parseAccount(v: unknown): Account | undefined {
  if (!object(v) || !keysWithin(v, ["set", "server", "port", "security", "username", "password_saved", "from_name", "from_address", "revision"])) return undefined;
  if (typeof v.set !== "boolean" || typeof v.password_saved !== "boolean" || !count(v.port) || !count(v.revision)) return undefined;
  if (!text(v.server) || !text(v.security) || !text(v.username) || !text(v.from_name) || !text(v.from_address)) return undefined;
  return { set: v.set, server: v.server, port: v.port as number, security: v.security, username: v.username, password_saved: v.password_saved, from_name: v.from_name, from_address: v.from_address, revision: v.revision as number };
}

export function parseTest(v: unknown): TestResult | undefined {
  if (!object(v) || !keysWithin(v, ["at", "delivered", "unknown", "reason", "technical"])) return undefined;
  if (!text(v.at, 64) || typeof v.delivered !== "boolean" || typeof v.unknown !== "boolean" || !text(v.reason) || !text(v.technical)) return undefined;
  return { at: v.at, delivered: v.delivered, unknown: v.unknown, reason: v.reason, technical: v.technical };
}

function parseDelivery(v: unknown): EmailDelivery | undefined {
  if (!object(v)) return undefined;
  const { address, next, ...rest } = v;
  const result = parseTest(rest);
  if (!result || !text(address, 254) || (next !== "" && next !== "again" && next !== "refused")) return undefined;
  return { address, ...result, next };
}

export function parseAlertEmail(v: unknown): AlertEmail | undefined {
  if (!object(v) || !keysWithin(v, ["enabled", "recipients", "deliveries", "account_set", "revision"])) return undefined;
  if (typeof v.enabled !== "boolean" || typeof v.account_set !== "boolean" || !count(v.revision)) return undefined;
  if (!Array.isArray(v.recipients) || v.recipients.length > maxRecipients || !v.recipients.every((a) => text(a, 254))) return undefined;
  if (!Array.isArray(v.deliveries) || v.deliveries.length > maxRecipients) return undefined;
  const deliveries = v.deliveries.map(parseDelivery);
  if (!deliveries.every((d) => d !== undefined)) return undefined;
  return { enabled: v.enabled, recipients: v.recipients as string[], deliveries, account_set: v.account_set, revision: v.revision as number };
}

function parseCustomerEmail(v: unknown): CustomerEmail | undefined {
  if (!object(v)) return undefined;
  const { domain, address, full, again, ...rest } = v;
  const result = parseTest(rest);
  if (!result || !text(domain, 253) || !text(address, 254) || typeof full !== "boolean" || typeof again !== "boolean") return undefined;
  return { domain, address, full, again, ...result };
}

function parseCronEmail(v: unknown): CronEmail | undefined {
  if (!object(v)) return undefined;
  const { domain, address, jobs, again, ...rest } = v;
  const result = parseTest(rest);
  if (!result || !text(domain, 253) || !text(address, 254) || !count(jobs) || typeof again !== "boolean") return undefined;
  return { domain, address, jobs: jobs as number, again, ...result };
}

export function parseCronEmails(v: unknown): CronEmails | undefined {
  if (!object(v) || !keysWithin(v, ["enabled", "account_set", "sent", "unrecorded", "revision"])) return undefined;
  if (typeof v.enabled !== "boolean" || typeof v.account_set !== "boolean" || !count(v.revision)) return undefined;
  if (!Array.isArray(v.sent) || v.sent.length > 200) return undefined;
  const sent = v.sent.map(parseCronEmail);
  if (!sent.every((e) => e !== undefined)) return undefined;
  if (!Array.isArray(v.unrecorded) || v.unrecorded.length > 10_000) return undefined;
  const unrecorded: CronEmails["unrecorded"] = [];
  for (const site of v.unrecorded) {
    if (!object(site) || !keysWithin(site, ["account_id", "domain"]) || !text(site.account_id, 64) || !site.account_id || !text(site.domain, 253)) return undefined;
    unrecorded.push({ account_id: site.account_id as string, domain: site.domain as string });
  }
  return { enabled: v.enabled, account_set: v.account_set, sent, unrecorded, revision: v.revision as number };
}

function parsePasswordEmail(v: unknown): PasswordEmail | undefined {
  if (!object(v)) return undefined;
  const { username, address, changed, again, ...rest } = v;
  const result = parseTest(rest);
  if (!result || !text(username, 32) || !username || !text(address, 254) || typeof changed !== "boolean" || typeof again !== "boolean") return undefined;
  return { username, address, changed, again, ...result };
}

export function parsePasswordEmails(v: unknown): PasswordEmails | undefined {
  if (!object(v) || !keysWithin(v, ["enabled", "account_set", "address_set", "sent", "revision"])) return undefined;
  if (typeof v.enabled !== "boolean" || typeof v.account_set !== "boolean" || typeof v.address_set !== "boolean" || !count(v.revision)) return undefined;
  if (!Array.isArray(v.sent) || v.sent.length > 200) return undefined;
  const sent = v.sent.map(parsePasswordEmail);
  if (!sent.every((e) => e !== undefined)) return undefined;
  return { enabled: v.enabled, account_set: v.account_set, address_set: v.address_set, sent, revision: v.revision as number };
}

export function parseCustomerEmails(v: unknown): CustomerEmails | undefined {
  if (!object(v) || !keysWithin(v, ["enabled", "account_set", "percent", "checked", "websites", "reachable", "sent", "revision"])) return undefined;
  if (typeof v.enabled !== "boolean" || typeof v.account_set !== "boolean" || typeof v.checked !== "boolean" || !count(v.percent) || !count(v.websites) || !count(v.reachable) || !count(v.revision)) return undefined;
  if (!Array.isArray(v.sent) || v.sent.length > 200) return undefined;
  const sent = v.sent.map(parseCustomerEmail);
  if (!sent.every((e) => e !== undefined)) return undefined;
  return { enabled: v.enabled, account_set: v.account_set, percent: v.percent as number, checked: v.checked, websites: v.websites as number, reachable: v.reachable as number, sent, revision: v.revision as number };
}

// ---- Errors and requests --------------------------------------------------------

export const whatFailed = {
  read: "Outgoing email could not be loaded",
  save: "The email account was not saved",
  remove: "The email account was not removed",
  test: "The test email was not sent",
  link: "The setup link was not emailed",
  recipients: "Who gets alerts was not saved",
  customers: "The emails to customers were not changed",
  cron: "The emails about cron jobs were not changed",
  password: "The links for a new password were not changed",
} as const;
export type Operation = keyof typeof whatFailed;

const unconfirmed: Record<Operation, string> = {
  read: whatFailed.read,
  save: "The panel could not confirm that the email account was saved",
  remove: "The panel could not confirm that the email account was removed",
  test: "It is not known whether the test email was sent",
  link: "It is not known whether the setup link was emailed",
  recipients: "The panel could not confirm that the addresses were saved",
  customers: "The panel could not confirm whether the emails to customers were changed",
  cron: "The panel could not confirm whether the emails about cron jobs were changed",
  password: "The panel could not confirm whether the links for a new password were changed",
};

// message is what happened; why and next are shown under it; technical goes
// under "Technical details". field: the server refused that field. stale:
// someone saved after the page loaded.
export class OutmailError extends Error {
  readonly status: number;
  readonly why: string;
  readonly next: string;
  readonly technical: string;
  readonly stale: boolean;
  readonly field?: string;
  constructor(status: number, what: string, why: string, next: string, technical: string, field?: string) {
    super(what);
    this.name = "OutmailError";
    this.status = status; this.why = why; this.next = next; this.technical = technical;
    this.stale = status === 409;
    if (field) this.field = field;
  }
}

function serverText(v: unknown, limit: number): string {
  return typeof v === "string" ? v.replace(/\p{Cc}+/gu, " ").trim().slice(0, limit) : "";
}

export function explain(status: number, code: string, detail: string, operation?: Operation): { why: string; next: string } {
  switch (status) {
    case 401: return { why: "Your sign-in has ended.", next: "Sign in again, then try again." };
    case 403: return code === "customer_not_allowed" || code === "token_not_allowed"
      ? { why: "Only an admin of this server can see and change outgoing email.", next: "Sign in as an admin." }
      : { why: detail || "The panel refused the request because the session or page origin did not match.", next: "Reload the page, sign in if asked, and try again." };
    case 404: if (operation && operation !== "link") return { why: "This panel has no such setting.", next: "Reload the page. If it stays, the panel's page and its program are of different versions: restart Sifruno on the server." };
      return { why: detail || "The link does not work any more.", next: "Close this, then make a new link from their row." };
    case 409: return { why: "Someone saved these settings after this page loaded them, so nothing was changed.", next: "Load what is saved now, check it, then make your change again." };
    case 413: case 422: return { why: detail || "The server did not accept the request.", next: "Correct it, then try again." };
    case 429: return { why: "Too many requests in a short time.", next: "Wait a minute, then try again." };
    case 503: return { why: detail || "The panel cannot keep these settings right now.", next: "Try again in a minute. If it keeps failing, check the Sifruno service log." };
    default: return { why: detail || `The server answered with an error (HTTP ${status}).`, next: "Try again. If it keeps failing, check the Sifruno service log." };
  }
}

// A test and a setup link wait up to 30 seconds for the mail server.
export const timeoutMs = 45000;

async function request<T>(operation: Operation, parse: (v: unknown) => T | undefined, options: { url: string; body?: unknown; csrf?: string; signal?: AbortSignal }): Promise<T> {
  const method = options.body === undefined ? "GET" : "POST";
  const where = `${method} ${options.url}`;
  if (method === "POST" && !options.csrf) throw new OutmailError(401, whatFailed[operation], "Your sign-in has ended.", "Sign in again, then try again.", "not sent: no session");
  const controller = new AbortController();
  let timedOut = false;
  const timer = setTimeout(() => { timedOut = true; controller.abort(); }, timeoutMs);
  const cancel = () => controller.abort();
  if (options.signal?.aborted) controller.abort();
  options.signal?.addEventListener("abort", cancel, { once: true });
  const lost = (why: string, technical: string) => new OutmailError(0, method === "POST" ? unconfirmed[operation] : whatFailed[operation], why,
    method === "GET" ? "Check that Sifruno is running and this computer is online, then try again."
      : operation === "test" ? "Look in the inbox before sending another." : operation === "link" ? "Ask them whether it arrived before you send it again." : "Reload the page to see what is saved.", `${where}: ${technical}`);
  try {
    let response: Response;
    try {
      response = await fetch(options.url, {
        method, credentials: "same-origin", cache: "no-store", signal: controller.signal,
        headers: { Accept: "application/json", ...(method === "POST" ? { "Content-Type": "application/json", "X-CSRF-Token": options.csrf! } : {}) },
        ...(method === "POST" ? { body: JSON.stringify(options.body) } : {}),
      });
    } catch {
      if (timedOut) throw lost(`The server did not answer within ${timeoutMs / 1000} seconds.`, `no answer within ${timeoutMs / 1000} s`);
      throw lost("The panel could not reach its server.", "network error");
    }
    const value: unknown = await response.json().catch(() => undefined);
    if (!response.ok) {
      const problem = object(value) ? value : {};
      const code = typeof problem.error === "string" && /^[a-z_]+$/.test(problem.error) ? problem.error : "";
      const first = Array.isArray(problem.errors) && object(problem.errors[0]) ? problem.errors[0] : {};
      const { why, next } = explain(response.status, code, serverText(problem.detail, 900), operation);
      const location = serverText(first.location, 40);
      const technical = serverText(first.message, 600);
      throw new OutmailError(response.status, whatFailed[operation], why, next,
        `${where} returned HTTP ${response.status}${code ? ` (${code})` : ""}${technical ? `; ${technical}` : ""}`, location.startsWith("body.") ? location.slice(5) : undefined);
    }
    const state = parse(value);
    if (!state) throw lost("The server's answer was not in the form the panel expects.", "response did not match the contract");
    return state;
  } finally {
    clearTimeout(timer);
    options.signal?.removeEventListener("abort", cancel);
  }
}

export const getAccount = (options: { signal?: AbortSignal } = {}) => request("read", parseAccount, { url: accountURL, signal: options.signal });
export const getAlertEmail = (options: { signal?: AbortSignal } = {}) => request("read", parseAlertEmail, { url: alertEmailURL, signal: options.signal });
export const saveAccount = (values: AccountValues, revision: number, csrf: string) => request("save", parseAccount, { url: accountURL, body: accountBody(values, revision), csrf });
export const removeAccount = (revision: number, csrf: string) => request("remove", parseAccount, { url: accountURL, body: { remove: true, expected_revision: revision }, csrf });
export const sendTest = (to: string, csrf: string) => request("test", parseTest, { url: testURL, body: { to: to.trim() }, csrf });
export const emailSetupLink = (username: string, token: string, to: string, csrf: string) => request("link", parseTest, { url: setupLinkEmailURL, body: { username, token, to: to.trim() }, csrf });
export const saveAlertEmail = (enabled: boolean, recipients: readonly string[], revision: number, csrf: string) =>
  request("recipients", parseAlertEmail, { url: alertEmailURL, body: { enabled, recipients: recipients.map((address) => ({ address })), expected_revision: revision }, csrf });
export const getCustomerEmails = (options: { signal?: AbortSignal } = {}) => request("read", parseCustomerEmails, { url: customerEmailsURL, signal: options.signal });
export const saveCustomerEmails = (enabled: boolean, revision: number, csrf: string) => request("customers", parseCustomerEmails, { url: customerEmailsURL, body: { enabled, expected_revision: revision }, csrf });
export const getCronEmails = (options: { signal?: AbortSignal } = {}) => request("read", parseCronEmails, { url: cronEmailsURL, signal: options.signal });
export const saveCronEmails = (enabled: boolean, revision: number, csrf: string) => request("cron", parseCronEmails, { url: cronEmailsURL, body: { enabled, expected_revision: revision }, csrf });
export const getPasswordEmails = (options: { signal?: AbortSignal } = {}) => request("read", parsePasswordEmails, { url: passwordEmailsURL, signal: options.signal });
export const savePasswordEmails = (enabled: boolean, revision: number, csrf: string) => request("password", parsePasswordEmails, { url: passwordEmailsURL, body: { enabled, expected_revision: revision }, csrf });
