// Client for the Customers page: an admin gives a customer (a site owner) a
// login for some of the server's websites, sends it the one-time setup link,
// changes its websites or its name and email, turns it off or on, makes a
// new link, or removes it. The setup link is held in memory until the admin
// hides it: never in storage, the URL, a log or an error message. The checks
// here mirror the server's so the form can say what is wrong first; the
// server decides. A reseller does the same for its own customers, with its
// own routes (ownCustomers).

// Someone who signs in for a customer beside its own login: bakery.ali for
// bakery (customer-people.ts).
export interface CustomerPerson {
  username: string;
  name: string;
  disabled: boolean;
  setup: "done" | "pending" | "expired";
  setup_expires_at: string | null;
  created_at: string;
}

export interface CustomerLogin {
  username: string;
  // The admin's record of who the login is for: a person or a business,
  // and an address to reach them. "" when not set. The customer never sees
  // them, and the panel writes to that address only when an admin emails a
  // setup link or that a request is answered, and for the emails to customers
  // that are turned on in Settings.
  name: string;
  email: string;
  websites: string[];
  disabled: boolean;
  // done: the customer chose a password and connected its app; pending: the
  // setup link works; expired: the link is more than a day old.
  setup: "done" | "pending" | "expired";
  setup_expires_at: string | null;
  created_at: string;
  // Who else signs in for this customer, by username.
  people: CustomerPerson[];
  // For the login of one of those people, the customer's username; "" for a
  // customer's own login, the only kind the list holds.
  of: string;
  // What an admin lets a reseller have; null for a login that is no reseller.
  // under: for a customer of a reseller, that reseller's username, or "".
  reseller: ResellerGrant | null;
  under: string;
}
// customers: how many customers of its own the reseller may have. websites:
// how many websites it may have in all, given or made, before it can make no
// more; 0 when it makes none. plans: the IDs of the plans it may put one on.
export interface ResellerGrant { customers: number; websites: number; plans: string[] }
export interface CustomerList { items: CustomerLogin[]; capacity: number }
export interface CustomerSetupLink extends CustomerLogin { setup_link: string }

export const maxWebsites = 64;
// The most customers an admin can let one reseller have.
export const maxResellerCustomers = 100;
export const maxResellerPlans = 50;
// In characters (code points), as the server counts them.
export const maxName = 100;
export const maxEmail = 254;
export const readTimeoutMs = 10000;
// Giving websites asks the account service whether they exist.
export const writeTimeoutMs = 30000;

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const text = (v: unknown): v is string => typeof v === "string";
const exact = (v: ObjectValue, fields: readonly string[]) => Object.keys(v).length === fields.length && fields.every((field) => Object.hasOwn(v, field));
const timestamp = (v: unknown): v is string => text(v) && /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})$/.test(v) && Number.isFinite(Date.parse(v));
export const validUsername = (v: unknown): v is string => text(v) && /^[a-z][a-z0-9._-]{2,31}$/.test(v);
export const validAccountId = (v: unknown): v is string => text(v) && /^[a-f0-9]{32}$/.test(v);
// The secret after # in a setup link: 43 base64url characters.
export const validLinkSecret = (v: unknown): v is string => text(v) && /^[A-Za-z0-9_-]{43}$/.test(v);

// ---- Checks that mirror the server ----------------------------------------

export function checkUsername(value: string): string | undefined {
  return validUsername(value) ? undefined : "Use 3 to 32 lowercase letters, digits, dots, dashes or underscores, starting with a letter.";
}

// Usernames that an admin may give a customer and a reseller may not
// (internal/operator/customer_resellers.go resellersUsername).
export function keptUsername(value: string): string | undefined {
  if (value.includes(".")) return "A dot is for the people whom a customer adds. Choose a username without one, for example with a dash.";
  if (value.startsWith("whmcs-")) return "Usernames that start with whmcs- are kept for your host's billing system. Choose another.";
  return undefined;
}

export function checkWebsites(ids: readonly string[]): string | undefined {
  if (ids.length === 0) return "Choose at least one website for this login.";
  if (ids.length > maxWebsites) return `Choose at most ${maxWebsites} websites.`;
  return ids.every(validAccountId) ? undefined : "Choose the websites from the list.";
}

const characters = (value: string) => [...value].length;
const control = /\p{Cc}/u;

// A name: optional, trimmed, at most 100 characters on one line.
export function checkName(value: string): string | undefined {
  const name = value.trim();
  if (control.test(name)) return "Keep the name on one line, without tabs.";
  if (characters(name) > maxName) return `Use at most ${maxName} characters. This name has ${characters(name)}.`;
  return undefined;
}

// A contact email: optional, trimmed, one address of the form local@domain
// with no spaces, at most 254 characters. Whether it receives mail is the
// admin's to know: the panel does not check.
export function checkEmail(value: string): string | undefined {
  const email = value.trim();
  if (!email) return undefined;
  const at = email.indexOf("@");
  if (/\s/u.test(email) || control.test(email)) return "Remove the spaces: enter one email address, such as name@example.com.";
  if (at <= 0 || at === email.length - 1 || email.indexOf("@", at + 1) !== -1) return "Enter one email address, such as name@example.com.";
  if (characters(email) > maxEmail) return `Use at most ${maxEmail} characters.`;
  return undefined;
}

// The name and email as they are sent and kept: trimmed.
export function profileOf(name: string, email: string): { name: string; email: string } {
  return { name: name.trim(), email: email.trim() };
}

// Which field a refused change names, from its technical details: the
// server's invalid_name and invalid_email.
export function profileFieldFor(status: number, technical: string): "name" | "email" | undefined {
  if (status !== 422) return undefined;
  if (technical.includes("(invalid_name)")) return "name";
  if (technical.includes("(invalid_email)")) return "email";
  return undefined;
}

// The field of the reseller dialog the server's code is about, if any.
export function resellerFieldFor(status: number, technical: string): "websites" | "plans" | undefined {
  if (status !== 422) return undefined;
  if (technical.includes("(invalid_websites)")) return "websites";
  if (technical.includes("(invalid_plans)")) return "plans";
  return undefined;
}

// The secret in a setup link's fragment (#...), or undefined.
export function linkSecret(hash: string): string | undefined {
  const value = hash.startsWith("#") ? hash.slice(1) : hash;
  return validLinkSecret(value) ? value : undefined;
}

// The link to send: the server's absolute link, or its path on this panel's
// own address when the server does not know its public one.
export function setupLinkURL(link: string, origin: string): string {
  return new URL(link, origin).href;
}

export type LoginTone = "ready" | "waiting" | "attention" | "off";

// The login's sign-in state in words that stand on their own, since a phone
// shows them without the column's heading. "Turned off" alone reads like a
// suspended website; turning sign-in off leaves the websites running.
export function loginState(login: Pick<CustomerLogin, "disabled" | "setup">): { label: string; tone: LoginTone } {
  if (login.disabled) return { label: "Sign-in turned off", tone: "off" };
  if (login.setup === "done") return { label: "Can sign in", tone: "ready" };
  if (login.setup === "pending") return { label: "Waiting for setup", tone: "waiting" };
  return { label: "Setup link expired", tone: "attention" };
}

// ---- Reading the server's answers -------------------------------------------

const loginFields = ["username", "websites", "disabled", "setup", "setup_expires_at", "created_at"] as const;
// A server from before names and emails answers without both, and one from
// before people without both of those, and one from before resellers without
// theirs; one after, with them.
const profileFields = ["name", "email"] as const;
const peopleFields = ["people", "of"] as const;
const resellerFields = ["reseller", "under"] as const;
const fieldsOf = (v: ObjectValue, extra: readonly string[] = []) => [[], profileFields, [...profileFields, ...peopleFields], [...profileFields, ...peopleFields, ...resellerFields]].some((more) => exact(v, [...loginFields, ...more, ...extra]));
const profileText = (v: unknown, max: number) => v === undefined || (text(v) && characters(v) <= max && !control.test(v));

const personFields = ["username", "name", "disabled", "setup", "setup_expires_at", "created_at"] as const;
export function validPerson(v: unknown, extra: readonly string[] = []): v is CustomerPerson {
  return object(v) && exact(v, [...personFields, ...extra]) && validUsername(v.username) && v.username.includes(".") && text(v.name) && profileText(v.name, maxName) && typeof v.disabled === "boolean"
    && (v.setup === "done" ? v.setup_expires_at === null : (v.setup === "pending" || v.setup === "expired") && timestamp(v.setup_expires_at)) && timestamp(v.created_at);
}

const between = (v: unknown, min: number, max: number) => Number.isSafeInteger(v) && (v as number) >= min && (v as number) <= max;
// Websites and their plans come together, or not at all while the reseller
// makes none.
const grant = (v: unknown) => object(v) && between(v.customers, 1, maxResellerCustomers)
  && (exact(v, ["customers"]) || (exact(v, ["customers", "websites", "plans"]) && between(v.websites, 1, maxWebsites)
    && Array.isArray(v.plans) && between(v.plans.length, 1, maxResellerPlans) && v.plans.every(validAccountId) && new Set(v.plans).size === v.plans.length));
const grantOf = (v: { customers: number; websites?: number; plans?: string[] }): ResellerGrant => ({ customers: v.customers, websites: v.websites ?? 0, plans: [...(v.plans ?? [])] });
// Nobody is a reseller and a reseller's customer at once.
const resellerShape = (v: ObjectValue) => (v.reseller === undefined || v.reseller === null || (grant(v.reseller) && v.under === "")) && (v.under === undefined || v.under === "" || validUsername(v.under));

function loginShape(v: ObjectValue): boolean {
  return validUsername(v.username) && Array.isArray(v.websites) && v.websites.length <= maxWebsites && v.websites.every(validAccountId)
    && new Set(v.websites).size === v.websites.length && typeof v.disabled === "boolean" && (v.setup === "done" || v.setup === "pending" || v.setup === "expired")
    && (v.setup === "done" ? v.setup_expires_at === null : timestamp(v.setup_expires_at)) && timestamp(v.created_at)
    && profileText(v.name, maxName) && profileText(v.email, maxEmail)
    && (v.people === undefined || (Array.isArray(v.people) && v.people.every((person) => validPerson(person)))) && (v.of === undefined || v.of === "" || validUsername(v.of))
    && resellerShape(v);
}

function login(v: ObjectValue): CustomerLogin {
  return { username: v.username as string, name: (v.name as string | undefined) ?? "", email: (v.email as string | undefined) ?? "", websites: [...(v.websites as string[])], disabled: v.disabled as boolean, setup: v.setup as CustomerLogin["setup"], setup_expires_at: v.setup_expires_at as string | null, created_at: v.created_at as string, people: [...((v.people as CustomerPerson[] | undefined) ?? [])], of: (v.of as string | undefined) ?? "",
    reseller: v.reseller ? grantOf(v.reseller as Parameters<typeof grantOf>[0]) : null, under: (v.under as string | undefined) ?? "" };
}

export function parseCustomer(v: unknown): CustomerLogin | undefined {
  return object(v) && fieldsOf(v) && loginShape(v) ? login(v) : undefined;
}

export function parseSetupLink(v: unknown): CustomerSetupLink | undefined {
  if (!object(v) || !fieldsOf(v, ["setup_link"]) || !loginShape(v) || !text(v.setup_link)) return undefined;
  const [path, secret] = v.setup_link.split("#");
  if (!path.endsWith("/setup") || !validLinkSecret(secret)) return undefined;
  return { ...login(v), setup_link: v.setup_link };
}

export function parseCustomerList(v: unknown): CustomerList | undefined {
  if (!object(v) || !exact(v, ["items", "capacity"]) || !Array.isArray(v.items) || !Number.isSafeInteger(v.capacity) || (v.capacity as number) < 1 || v.items.length > (v.capacity as number)) return undefined;
  const items: CustomerLogin[] = [];
  for (const item of v.items as unknown[]) {
    const parsed = parseCustomer(item);
    if (!parsed) return undefined;
    items.push(parsed);
  }
  if (new Set(items.map((item) => item.username)).size !== items.length) return undefined;
  return { items, capacity: v.capacity as number };
}

// ---- Errors -----------------------------------------------------------------

export type Operation = "list" | "create" | "websites" | "profile" | "state" | "link" | "remove" | "reseller";

export const whatFailed: Record<Operation, string> = {
  list: "The customer logins could not be loaded.",
  create: "The login was not made.",
  websites: "The websites were not changed.",
  profile: "The name and email were not saved.",
  state: "The login was not changed.",
  link: "No new setup link was made.",
  remove: "The login was not removed.",
  reseller: "The reseller was not changed.",
};

// message is what happened; why and next are shown under it; technical goes
// under "Technical details". None of them ever holds a setup link.
export class CustomersApiError extends Error {
  readonly status: number;
  readonly why: string;
  readonly next: string;
  readonly technical: string;
  constructor(status: number, what: string, why: string, next: string, technical: string) {
    super(what);
    this.name = "CustomersApiError";
    this.status = status; this.why = why; this.next = next; this.technical = technical;
  }
}

function serverText(v: unknown, limit = 300): string {
  return text(v) ? v.replace(/\p{Cc}+/gu, " ").trim().slice(0, limit) : "";
}

// Who reads the words: an admin, who runs the server, or a reseller, whose
// host does.
type Reader = "admin" | "reseller";
const serverStep: Record<Reader, string> = { admin: "check the Sifruno service", reseller: "ask your host" };

// The next step after a conflict that no field of the form can settle. The
// server's detail names the login it is about.
const conflictSteps: Readonly<Record<string, string>> = {
  website_with_customer: "Search Customers for the reseller's username: its customers are listed with it.",
  reseller_has_customers: "Search Customers for the reseller's username: its customers are listed with it.",
  not_resellers_website: "On Customers, Change websites in a login's menu gives it a website.",
  resellers_customer: "Reload the page to see the logins as they are now.",
  customers_person: "Reload the page to see the logins as they are now.",
  login_changed: "Reload the page to see the logins as they are now.",
};

// The server's details are written for people, so they are the why when
// there is one; the next step follows from the status.
function explain(operation: Operation, status: number, detail: string, code: string, reader: Reader): { why: string; next: string } {
  switch (status) {
    case 401: return { why: "Your sign-in has ended.", next: "Sign in again, then try again." };
    case 403: return { why: detail || "The panel refused the request because the session or page origin did not match.", next: reader === "admin" ? "Reload the page, sign in as an admin if asked, and try again." : "Reload the page, then try again." };
    case 404: return { why: detail || "That login is not on the list. It may have been removed.", next: "Reload the page." };
    case 409: return { why: detail || "The change conflicts with the logins as they are now.", next: conflictSteps[code] ?? "Change the marked value, then try again." };
    case 413: case 422: return { why: detail || "The server did not accept the values.", next: "Fix the marked value, then try again." };
    case 429: return { why: "Too many requests in a short time.", next: "Wait a minute, then try again." };
    case 503: return { why: detail || "The server could not save or read the logins right now.", next: operation === "list" ? "Try again in a minute." : `Try again in a minute. If it keeps failing, ${serverStep[reader]}.` };
    default: return { why: detail || `The server answered with an error (HTTP ${status}).`, next: reader === "admin" ? "Try again. If it keeps failing, check the Sifruno service log." : "Try again. If it keeps failing, ask your host." };
  }
}

const unexpected = (operation: Operation, where: string) =>
  new CustomersApiError(0, whatFailed[operation], "The server's answer was not in the form the panel expects.", "Reload the page to see the logins as they are now. If it happens again, the panel and the server may be different versions.", `${where}: response did not match the customer logins contract`);

// code: the server's code for the same refusal, so the form marks the same
// field whichever of the two refused.
const notSent = (operation: Operation, why: string, code = "") =>
  new CustomersApiError(422, whatFailed[operation], why, "Fix the marked value, then try again.", `not sent: the value failed the panel's checks${code ? ` (${code})` : ""}`);

// The first problem with a name and email, with the server's code for it.
function profileProblem(name: string, email: string): { why: string; code: "invalid_name" | "invalid_email" } | undefined {
  const nameProblem = checkName(name);
  if (nameProblem) return { why: nameProblem, code: "invalid_name" };
  const emailProblem = checkEmail(email);
  return emailProblem ? { why: emailProblem, code: "invalid_email" } : undefined;
}

// ---- Requests ---------------------------------------------------------------

interface RequestOptions { method?: "GET" | "POST"; body?: unknown; csrf?: string; timeoutMs: number; signal?: AbortSignal; reader: Reader }

async function request(operation: Operation, url: string, options: RequestOptions): Promise<unknown> {
  const method = options.method ?? "GET";
  const where = `${method} ${url}`;
  const controller = new AbortController();
  let timedOut = false;
  const timer = setTimeout(() => { timedOut = true; controller.abort(); }, options.timeoutMs);
  const cancel = () => controller.abort();
  if (options.signal?.aborted) controller.abort();
  options.signal?.addEventListener("abort", cancel, { once: true });
  try {
    let response: Response;
    try {
      response = await fetch(url, {
        method, credentials: "same-origin", cache: "no-store", signal: controller.signal,
        headers: {
          Accept: "application/json",
          ...(method === "POST" ? { "Content-Type": "application/json" } : {}),
          ...(options.csrf ? { "X-CSRF-Token": options.csrf } : {}),
        },
        ...(options.body !== undefined ? { body: JSON.stringify(options.body) } : {}),
      });
    } catch {
      const seconds = Math.round(options.timeoutMs / 1000);
      if (timedOut) {
        const written = method === "POST";
        throw new CustomersApiError(0, written ? "The panel could not confirm the change." : whatFailed[operation], `The server did not answer within ${seconds} seconds.`, written ? "Reload the page to see whether the change was made before you try again." : options.reader === "admin" ? "Try again. If it keeps happening, check the server's load." : "Try again. If it keeps happening, ask your host.", `${where}: no answer within ${seconds} s`);
      }
      const cancelled = Boolean(options.signal?.aborted);
      throw new CustomersApiError(0, whatFailed[operation], cancelled ? "The request was cancelled." : "The panel could not reach its server.", options.reader === "admin" ? "Check that Sifruno is running and this computer is online, then try again." : "Check that this device is online, then try again.", `${where}: ${cancelled ? "cancelled" : "network error"}`);
    }
    const value: unknown = await response.json().catch(() => undefined);
    if (!response.ok) {
      const problem = object(value) ? value : {};
      const code = text(problem.error) && /^[a-z_]+$/.test(problem.error) ? problem.error : "";
      const detail = serverText(problem.detail);
      const { why, next } = explain(operation, response.status, detail, code, options.reader);
      throw new CustomersApiError(response.status, whatFailed[operation], why, next, `${where} returned HTTP ${response.status}${code ? ` (${code})` : ""}`);
    }
    return value;
  } finally {
    clearTimeout(timer);
    options.signal?.removeEventListener("abort", cancel);
  }
}

async function csrfToken(operation: Operation, reader: Reader): Promise<string> {
  const ended = (technical: string) => new CustomersApiError(401, whatFailed[operation], "Your sign-in has ended.", "Sign in again, then try again.", technical);
  let value: unknown;
  try {
    value = await request(operation, "/api/v1/session", { timeoutMs: readTimeoutMs, reader });
  } catch (error) {
    if (error instanceof CustomersApiError && error.status === 401) throw ended("GET /api/v1/session returned HTTP 401");
    throw error;
  }
  if (object(value) && value.authenticated === false) throw ended("GET /api/v1/session: not signed in");
  if (!object(value) || !text(value.csrf_token) || !/^[A-Za-z0-9_-]{43}$/.test(value.csrf_token)) throw unexpected(operation, "GET /api/v1/session");
  return value.csrf_token;
}

async function change<T>(operation: Operation, url: string, body: unknown, reader: Reader, parse: (v: unknown) => T | undefined): Promise<T> {
  const csrf = await csrfToken(operation, reader);
  const value = await request(operation, url, { method: "POST", body, csrf, timeoutMs: writeTimeoutMs, reader });
  const parsed = parse(value);
  if (!parsed) throw unexpected(operation, `POST ${url}`);
  return parsed;
}

// Reading and changing customer logins: every login on the server for an
// admin (allCustomers), or a reseller's own customers (ownCustomers). The
// server has the same routes for both, at base.
export interface CustomersClient {
  base: string;
  list(options?: { signal?: AbortSignal }): Promise<CustomerList>;
  create(username: string, websites: readonly string[], profile?: { name?: string; email?: string }): Promise<CustomerSetupLink>;
  setWebsites(username: string, websites: readonly string[]): Promise<CustomerLogin>;
  setProfile(username: string, name: string, email: string): Promise<CustomerLogin>;
  setDisabled(username: string, disabled: boolean): Promise<CustomerLogin>;
  newLink(username: string): Promise<CustomerSetupLink>;
  remove(username: string): Promise<CustomerLogin>;
}

function clientAt(base: string, reader: Reader): CustomersClient {
  const post = <T>(operation: Operation, username: string, action: string, body: unknown, parse: (v: unknown) => T | undefined) =>
    change(operation, `${base}/${encodeURIComponent(username)}/${action}`, body, reader, parse);
  return {
    base,
    async list(options = {}) {
      const list = parseCustomerList(await request("list", base, { timeoutMs: readTimeoutMs, signal: options.signal, reader }));
      if (!list) throw unexpected("list", `GET ${base}`);
      return list;
    },
    // A name and email are sent only when given, so a login without them is
    // made the same way on a server from before names and emails.
    async create(username, websites, profile = {}) {
      const { name, email } = profileOf(profile.name ?? "", profile.email ?? "");
      const usernameProblem = checkUsername(username);
      if (usernameProblem) throw notSent("create", usernameProblem);
      const refused = profileProblem(name, email);
      if (refused) throw notSent("create", refused.why, refused.code);
      const websitesProblem = checkWebsites(websites);
      if (websitesProblem) throw notSent("create", websitesProblem);
      return change("create", base, { username, ...(name ? { name } : {}), ...(email ? { email } : {}), websites: [...websites] }, reader, parseSetupLink);
    },
    async setWebsites(username, websites) {
      const problem = checkWebsites(websites);
      if (problem) throw notSent("websites", problem);
      return post("websites", username, "websites", { websites: [...websites] }, parseCustomer);
    },
    // Both are sent; an empty one clears it.
    async setProfile(username, name, email) {
      const profile = profileOf(name, email);
      const refused = profileProblem(profile.name, profile.email);
      if (refused) throw notSent("profile", refused.why, refused.code);
      return post("profile", username, "profile", profile, parseCustomer);
    },
    setDisabled: (username, disabled) => post("state", username, "state", { disabled }, parseCustomer),
    newLink: (username) => post("link", username, "setup-link", {}, parseSetupLink),
    remove: (username) => post("remove", username, "delete", {}, parseCustomer),
  };
}

export const allCustomers = clientAt("/api/v1/session/customers", "admin");
export const ownCustomers = clientAt("/api/v1/session/my-customers", "reseller");

// An admin's, for the screens that only an admin has.
export const { list: listCustomers, create: createCustomer, setWebsites: setCustomerWebsites, setProfile: setCustomerProfile, setDisabled: setCustomerDisabled, newLink: newSetupLink, remove: removeCustomer } = allCustomers;

// An admin lets a customer have customers of its own, and make websites; no
// grant ends it.
export async function setReseller(username: string, grant?: ResellerGrant): Promise<CustomerLogin> {
  return change("reseller", `${allCustomers.base}/${encodeURIComponent(username)}/reseller`, grant ?? { customers: 0 }, "admin", parseCustomer);
}
