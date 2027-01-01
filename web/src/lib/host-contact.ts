// The host's name and support contact (GET and POST /api/v1/host-contact):
// an admin sets it on Settings, under Your business, and every customer sees
// it where the panel says "your host". The checks here are the server's
// (internal/hostcontact), so the form says what is wrong before it sends,
// and a stored value that fails them never becomes a link. The server stays
// the authority. Pure pieces and the two requests; no React.

export interface HostContact { name: string; email: string; phone: string; url: string; revision: number }
export type ContactField = "name" | "email" | "phone" | "url";
export type ContactValues = Record<ContactField, string>;

export const contactFields: readonly ContactField[] = ["name", "email", "phone", "url"];
export const contactURL = "/api/v1/host-contact";
export const readRoute = "GET /api/v1/host-contact";
export const saveRoute = "POST /api/v1/host-contact";

// The longest each field may be, in bytes (UTF-8), as the server counts.
export const maxBytes: Record<ContactField, number> = { name: 80, email: 254, phone: 40, url: 2048 };

// Each field as the form names it, and as an error sentence starts.
export const fieldLabel: Record<ContactField, string> = { name: "Business name", email: "Support email", phone: "Support phone", url: "Support page" };
const sentenceLabel: Record<ContactField, string> = { name: "The business name", email: "The support email", phone: "The support phone", url: "The support page" };

export const emptyValues: ContactValues = { name: "", email: "", phone: "", url: "" };

const byteLength = (s: string) => new TextEncoder().encode(s).length;
// Go's unicode.IsControl: C0, DEL and C1.
const control = /[\u0000-\u001f\u007f-\u009f]/;
// Go's unicode.IsSpace, which the server's checks use; JavaScript's \s
// also takes U+FEFF.
const spaces = "\t\n\v\f\r \u0085\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000";
const space = new RegExp(`[${spaces}]`);
const edges = new RegExp(`^[${spaces}]+|[${spaces}]+$`, "g");
export const trimSpace = (s: string) => s.replace(edges, "");

function emailShape(s: string): string {
  const at = s.indexOf("@");
  if (at <= 0 || at === s.length - 1 || s.indexOf("@", at + 1) !== -1 || space.test(s)) return "must be one email address, such as support@example.com.";
  return "";
}

function phoneShape(s: string): string {
  if (!/^[0-9 +\-().]*$/.test(s)) return "may hold only digits, spaces and + - ( ) .";
  if (!/[0-9]/.test(s)) return "must have at least one digit.";
  return "";
}

const urlWhy = "must be a whole https:// address, such as https://example.com/support, without a user name or password.";
function urlShape(s: string): string {
  if (!s.startsWith("https://") || s.includes("\\") || space.test(s)) return urlWhy;
  // Go reads "https://@host" as having a user and "https:///x" as having
  // no host; the URL parser reads neither so.
  const authority = s.slice("https://".length).split(/[/?#]/)[0];
  if (authority === "" || authority.includes("@")) return urlWhy;
  let u: URL;
  try { u = new URL(s); } catch { return urlWhy; }
  if (u.protocol !== "https:" || u.username !== "" || u.password !== "" || u.hostname === "") return urlWhy;
  return "";
}

const shapes: Record<ContactField, ((s: string) => string) | undefined> = { name: undefined, email: emailShape, phone: phoneShape, url: urlShape };

// Why the field cannot hold value, as a sentence, or "" when it can. An
// empty value clears the field. Values are checked as they will be sent,
// so the form trims first (trimValues).
export function fieldProblem(field: ContactField, value: string): string {
  if (value === "") return "";
  let why = "";
  if (control.test(value)) why = "has a control character, such as a line break or a tab.";
  else if (trimSpace(value) !== value) why = "starts or ends with a space.";
  else if (byteLength(value) > maxBytes[field]) why = `is longer than ${maxBytes[field]} bytes.`;
  else why = shapes[field]?.(value) ?? "";
  return why ? `${sentenceLabel[field]} ${why}` : "";
}

export function trimValues(values: ContactValues): ContactValues {
  return { name: trimSpace(values.name), email: trimSpace(values.email), phone: trimSpace(values.phone), url: trimSpace(values.url) };
}

// Every field's problem; empty when the values can be sent.
export function contactProblems(values: ContactValues): Partial<Record<ContactField, string>> {
  const out: Partial<Record<ContactField, string>> = {};
  for (const field of contactFields) {
    const why = fieldProblem(field, values[field]);
    if (why) out[field] = why;
  }
  return out;
}

export const sameValues = (a: ContactValues, b: ContactValues) => contactFields.every((field) => a[field] === b[field]);
export const valuesOf = (c: HostContact): ContactValues => ({ name: c.name, email: c.email, phone: c.phone, url: c.url });

// ---- What a customer sees ---------------------------------------------------

export interface ContactLink { text: string; href: string }
// Only the parts that pass the server's checks: a stored value that does
// not (an older panel, a file edited by hand) is left out, never shown as a
// broken or unsafe link.
export interface ContactView { name?: string; email?: ContactLink; phone?: ContactLink; url?: ContactLink }

function mailto(email: string): string {
  const at = email.indexOf("@");
  return `mailto:${encodeURIComponent(email.slice(0, at))}@${encodeURIComponent(email.slice(at + 1))}`;
}

// tel: takes the digits and a leading +; the separators are for reading.
const tel = (phone: string) => `tel:${phone.startsWith("+") ? "+" : ""}${phone.replace(/[^0-9]/g, "")}`;

// The support page by its host and path, without https:// and a bare "/".
function pageText(href: string): string {
  const u = new URL(href);
  const path = `${u.pathname === "/" ? "" : u.pathname}${u.search}${u.hash}`;
  return `${u.host}${path}`;
}

export function contactView(c: Pick<HostContact, ContactField> | undefined): ContactView {
  if (!c) return {};
  // A brand's support page (brand.ts) may be http://, which the form for these
  // details does not take.
  const checked = (field: ContactField) => field === "url" ? c.url.replace(/^http:\/\//, "https://") : c[field];
  const ok = (field: ContactField) => typeof c[field] === "string" && c[field] !== "" && fieldProblem(field, checked(field)) === "";
  return {
    ...(ok("name") ? { name: c.name } : {}),
    ...(ok("email") ? { email: { text: c.email, href: mailto(c.email) } } : {}),
    ...(ok("phone") ? { phone: { text: c.phone, href: tel(c.phone) } } : {}),
    ...(ok("url") ? { url: { text: pageText(c.url), href: c.url } } : {}),
  };
}

// Whether there is anything to show: no card for a record with nothing
// that can be shown.
export const hasContact = (view: ContactView) => Boolean(view.name || view.email || view.phone || view.url);
// Whether there is a way to reach the host, beyond its name.
export const hasWayToReach = (view: ContactView) => Boolean(view.email || view.phone || view.url);

// ---- Reading the server's answer --------------------------------------------

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const text = (v: unknown): v is string => typeof v === "string";
const keysWithin = (v: ObjectValue, allowed: readonly string[]) => Object.keys(v).every((key) => allowed.includes(key) || (key === "$schema" && text(v[key])));

// The record's shape. A value's content is checked where it is shown
// (contactView), so one bad value does not hide the rest.
export function parseHostContact(v: unknown): HostContact | undefined {
  if (!object(v) || !keysWithin(v, ["name", "email", "phone", "url", "revision"])) return undefined;
  for (const field of contactFields) if (!text(v[field]) || (v[field] as string).length > 4096) return undefined;
  if (!Number.isSafeInteger(v.revision) || (v.revision as number) < 0) return undefined;
  return { name: v.name as string, email: v.email as string, phone: v.phone as string, url: v.url as string, revision: v.revision as number };
}

// ---- Errors -----------------------------------------------------------------

export type Operation = "read" | "save";
export const whatFailed: Record<Operation, string> = {
  read: "Your business details could not be loaded",
  save: "Your business details were not saved",
};

// message is what happened; why and next are shown under it; technical goes
// under "Technical details". field is the field the server refused, when
// it named one. stale: someone saved after the page loaded the details.
export class HostContactError extends Error {
  readonly status: number;
  readonly why: string;
  readonly next: string;
  readonly technical: string;
  readonly field?: ContactField;
  readonly stale: boolean;
  constructor(status: number, what: string, why: string, next: string, technical: string, field?: ContactField) {
    super(what);
    this.name = "HostContactError";
    this.status = status; this.why = why; this.next = next; this.technical = technical;
    this.stale = status === 409;
    if (field) this.field = field;
  }
}

function serverText(v: unknown, limit: number): string {
  return text(v) ? v.replace(/\p{Cc}+/gu, " ").trim().slice(0, limit) : "";
}

function explain(operation: Operation, status: number, code: string, detail: string): { why: string; next: string } {
  const save = operation === "save";
  switch (status) {
    case 401: return { why: "Your sign-in has ended.", next: save ? "Sign in again, then save again. What you typed is still in the form until you leave the page." : "Sign in again." };
    case 403: return code === "customer_not_allowed" || code === "token_not_allowed"
      ? { why: "Only an admin of this server can change these details.", next: "Sign in as an admin." }
      : { why: detail || "The panel refused the request because the session or page origin did not match.", next: "Reload the page, sign in if asked, and try again." };
    case 409: return { why: "Someone saved these details after this page loaded them, so nothing was changed.", next: "Load what is saved now, check it, then make your change again." };
    case 413: case 422: return { why: detail || "The server did not accept these details.", next: "Correct the field it names, then save again." };
    case 429: return { why: "Too many requests in a short time.", next: "Wait a minute, then try again." };
    case 503: return { why: detail || "The panel cannot keep these details right now.", next: "Try again in a minute. If it keeps failing, check the Sifruno service log." };
    default: return { why: detail || `The server answered with an error (HTTP ${status}).`, next: "Try again. If it keeps failing, check the Sifruno service log." };
  }
}

const fieldFrom = (location: unknown): ContactField | undefined => {
  const f = text(location) ? location.replace(/^body\./, "") : "";
  return (contactFields as readonly string[]).includes(f) ? f as ContactField : undefined;
};

// ---- Requests ---------------------------------------------------------------

export const timeoutMs = 20000;

async function request(operation: Operation, options: { method: "GET" | "POST"; body?: unknown; csrf?: string; signal?: AbortSignal }): Promise<HostContact> {
  const where = `${options.method} ${contactURL}`;
  const controller = new AbortController();
  let timedOut = false;
  const timer = setTimeout(() => { timedOut = true; controller.abort(); }, timeoutMs);
  const cancel = () => controller.abort();
  if (options.signal?.aborted) controller.abort();
  options.signal?.addEventListener("abort", cancel, { once: true });
  try {
    let response: Response;
    try {
      response = await fetch(contactURL, {
        method: options.method, credentials: "same-origin", cache: "no-store", signal: controller.signal,
        headers: { Accept: "application/json", ...(options.method === "POST" ? { "Content-Type": "application/json" } : {}), ...(options.csrf ? { "X-CSRF-Token": options.csrf } : {}) },
        ...(options.body !== undefined ? { body: JSON.stringify(options.body) } : {}),
      });
    } catch {
      const seconds = Math.round(timeoutMs / 1000);
      const sent = options.method === "POST";
      const what = sent ? "The panel could not confirm that your business details were saved" : whatFailed[operation];
      const next = sent ? "Reload the page to see what is saved." : "Check that Sifruno is running and this computer is online, then try again.";
      if (timedOut) throw new HostContactError(0, what, `The server did not answer within ${seconds} seconds.`, next, `${where}: no answer within ${seconds} s`);
      const cancelled = Boolean(options.signal?.aborted);
      throw new HostContactError(0, what, cancelled ? "The request was cancelled." : "The panel could not reach its server.", next, `${where}: ${cancelled ? "cancelled" : "network error"}`);
    }
    const value: unknown = await response.json().catch(() => undefined);
    if (!response.ok) {
      const problem = object(value) ? value : {};
      const code = text(problem.error) && /^[a-z_]+$/.test(problem.error) ? problem.error : "";
      const first = Array.isArray(problem.errors) && object(problem.errors[0]) ? problem.errors[0] : {};
      const technicalDetail = serverText(first.message, 600);
      const { why, next } = explain(operation, response.status, code, serverText(problem.detail, 900));
      throw new HostContactError(response.status, whatFailed[operation], why, next,
        `${where} returned HTTP ${response.status}${code ? ` (${code})` : ""}${technicalDetail ? `; ${technicalDetail}` : ""}`, fieldFrom(first.location));
    }
    const contact = parseHostContact(value);
    if (!contact) throw new HostContactError(0, whatFailed[operation], "The server's answer was not in the form the panel expects.", "Reload the page. If it happens again, the panel and the server may be different versions.", `${where}: response did not match the host contact contract`);
    return contact;
  } finally {
    clearTimeout(timer);
    options.signal?.removeEventListener("abort", cancel);
  }
}

export const getHostContact = (options: { signal?: AbortSignal } = {}) => request("read", { method: "GET", signal: options.signal });

// The body a save sends: the trimmed values and the revision they replace.
export function saveBody(values: ContactValues, expectedRevision: number) {
  const v = trimValues(values);
  return { name: v.name, email: v.email, phone: v.phone, url: v.url, expected_revision: expectedRevision };
}

// Saves the values over expectedRevision. Nothing is sent when a value
// fails the checks or there is no CSRF value.
export async function saveHostContact(values: ContactValues, expectedRevision: number, csrf: string, options: { signal?: AbortSignal } = {}): Promise<HostContact> {
  const body = saveBody(values, expectedRevision);
  const problems = contactProblems(trimValues(values));
  const field = contactFields.find((f) => problems[f]);
  if (field) throw new HostContactError(422, whatFailed.save, problems[field] ?? "", "Correct it, then save again.", "not sent: a field failed the panel's check", field);
  if (!csrf) throw new HostContactError(401, whatFailed.save, "Your sign-in has ended.", "Sign in again, then save again.", "not sent: no session");
  return request("save", { method: "POST", body, csrf, signal: options.signal });
}
