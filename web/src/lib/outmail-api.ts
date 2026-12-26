// Outgoing email (GET and POST /api/v1/outgoing-email, and its test) and
// alerts by email (GET and POST /api/v1/alerts/email). An admin's own
// session only. The password is sent once and never read back: the server
// answers only whether one is saved, and nothing here keeps it. The server
// checks every field and stays the authority; the checks here only say what
// is missing before anything is sent. Pure pieces and the requests; no React.

export interface Account {
  set: boolean; server: string; port: number; security: string; username: string;
  password_saved: boolean; from_name: string; from_address: string; revision: number;
}
export interface EmailDelivery { at: string; delivered: boolean; reason: string; technical: string }
export interface AlertEmail { enabled: boolean; recipients: string[]; last_delivery: EmailDelivery | null; account_set: boolean; revision: number }
// unknown: the message was handed over and the mail server never answered.
export interface TestResult { at: string; delivered: boolean; unknown: boolean; reason: string; technical: string }

export const accountURL = "/api/v1/outgoing-email";
export const testURL = "/api/v1/outgoing-email/test";
export const alertEmailURL = "/api/v1/alerts/email";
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

// What a test came to, in one line; its reason follows.
export function testHeadline(r: Pick<TestResult, "delivered" | "unknown">): string {
  if (r.delivered) return "Test email sent.";
  return r.unknown ? "It is not known whether the test email was sent. Look in the inbox before sending another." : "The test email was not sent.";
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

function parseResult(v: unknown): EmailDelivery | undefined {
  if (!object(v) || !keysWithin(v, ["at", "delivered", "reason", "technical"])) return undefined;
  if (!text(v.at, 64) || typeof v.delivered !== "boolean" || !text(v.reason) || !text(v.technical)) return undefined;
  return { at: v.at, delivered: v.delivered, reason: v.reason, technical: v.technical };
}
export function parseTest(v: unknown): TestResult | undefined {
  if (!object(v) || typeof v.unknown !== "boolean") return undefined;
  const { unknown, ...rest } = v;
  const result = parseResult(rest);
  return result && { ...result, unknown };
}

export function parseAlertEmail(v: unknown): AlertEmail | undefined {
  if (!object(v) || !keysWithin(v, ["enabled", "recipients", "last_delivery", "account_set", "revision"])) return undefined;
  if (typeof v.enabled !== "boolean" || typeof v.account_set !== "boolean" || !count(v.revision)) return undefined;
  if (!Array.isArray(v.recipients) || v.recipients.length > maxRecipients || !v.recipients.every((a) => text(a, 254))) return undefined;
  const last = v.last_delivery === null ? null : parseResult(v.last_delivery);
  if (last === undefined) return undefined;
  return { enabled: v.enabled, recipients: v.recipients as string[], last_delivery: last, account_set: v.account_set, revision: v.revision as number };
}

// ---- Errors and requests --------------------------------------------------------

export const whatFailed = {
  read: "Outgoing email could not be loaded",
  save: "The email account was not saved",
  remove: "The email account was not removed",
  test: "The test email was not sent",
  recipients: "Who gets alerts was not saved",
} as const;
export type Operation = keyof typeof whatFailed;

const unconfirmed: Record<Operation, string> = {
  read: whatFailed.read,
  save: "The panel could not confirm that the email account was saved",
  remove: "The panel could not confirm that the email account was removed",
  test: "It is not known whether the test email was sent",
  recipients: "The panel could not confirm that the addresses were saved",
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

export function explain(status: number, code: string, detail: string): { why: string; next: string } {
  switch (status) {
    case 401: return { why: "Your sign-in has ended.", next: "Sign in again, then try again." };
    case 403: return code === "customer_not_allowed" || code === "token_not_allowed"
      ? { why: "Only an admin of this server can see and change outgoing email.", next: "Sign in as an admin." }
      : { why: detail || "The panel refused the request because the session or page origin did not match.", next: "Reload the page, sign in if asked, and try again." };
    case 409: return { why: "Someone saved these settings after this page loaded them, so nothing was changed.", next: "Load what is saved now, check it, then make your change again." };
    case 413: case 422: return { why: detail || "The server did not accept the request.", next: "Correct it, then try again." };
    case 429: return { why: "Too many requests in a short time.", next: "Wait a minute, then try again." };
    case 503: return { why: detail || "The panel cannot keep these settings right now.", next: "Try again in a minute. If it keeps failing, check the Sifruno service log." };
    default: return { why: detail || `The server answered with an error (HTTP ${status}).`, next: "Try again. If it keeps failing, check the Sifruno service log." };
  }
}

// A test waits up to 30 seconds for the mail server.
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
      : operation === "test" ? "Look in the inbox before sending another." : "Reload the page to see what is saved.", `${where}: ${technical}`);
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
      const { why, next } = explain(response.status, code, serverText(problem.detail, 900));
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
export const saveAlertEmail = (enabled: boolean, recipients: readonly string[], revision: number, csrf: string) =>
  request("recipients", parseAlertEmail, { url: alertEmailURL, body: { enabled, recipients: recipients.map((address) => ({ address })), expected_revision: revision }, csrf });
