import type { Problem } from "@/components/problem-alert";
import type { Confirmation } from "./admins-api";
import { AuthError, request } from "./auth-api";
import { parseCustomer, validLinkSecret, validPerson, validUsername } from "./customers-api";
import type { CustomerPerson } from "./customers-api";

// The people who sign in for one customer beside its own login, such as the
// staff of an agency. The customer's own login changes them on Account, with
// its password and code or its passkey; an admin does it for any customer on
// Customers, without. The setup link is in the answer that made it and
// nowhere else: the page holds it in memory until the person closes it.

export interface CustomerPeople { items: CustomerPerson[]; capacity: number }
export interface PersonSetupLink extends CustomerPerson { setup_link: string }

export const maxPeople = 10;
export const peopleRoute = "GET /api/v1/session/people";

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const exact = (v: ObjectValue, fields: readonly string[]) => Object.keys(v).length === fields.length && fields.every((field) => Object.hasOwn(v, field));

// Whose person a login is: bakery for bakery.ali. A person's own part of the
// name holds no dot.
export const customerOf = (username: string) => username.slice(0, username.lastIndexOf("."));

const ownPart = /^[a-z0-9][a-z0-9_-]+$/;

// The server's rule for the part after "bakery.", for the form to say before
// it is sent.
export function checkPersonName(customer: string, short: string, taken: readonly string[], admin = false): string | undefined {
  if (!short) return "Enter a name for them to sign in with.";
  if (!ownPart.test(short)) return "Use at least 2 lowercase letters, digits, dashes or underscores, starting with a letter or a digit.";
  const room = 31 - customer.length;
  if (short.length > room) return room < 2 ? admin ? "This customer's username is too long to add a name to it: the whole name has at most 32 characters." : "Your own username is too long to add a name to it. Ask your host." : `Use at most ${room} characters, so the whole name has at most 32.`;
  return taken.includes(`${customer}.${short}`) ? "Someone already signs in with this name. Choose another one." : undefined;
}

// ---- Reading the server's answers ---------------------------------------------

export const validPeople = (v: unknown): v is CustomerPeople => object(v) && exact(v, ["items", "capacity"]) && Array.isArray(v.items) && Number.isSafeInteger(v.capacity)
  && v.items.length <= (v.capacity as number) && v.items.every((item) => validPerson(item)) && new Set(v.items.map((item: CustomerPerson) => item.username)).size === v.items.length;
const linkOf = (v: unknown): v is string => typeof v === "string" && /^(https?:\/\/[^\s/?#@]+)?\/setup#/.test(v) && validLinkSecret(v.split("#")[1]);
export const validPersonLink = (v: unknown): v is PersonSetupLink => object(v) && validPerson(v, ["setup_link"]) && v.setup === "pending" && linkOf(v.setup_link);

// ---- Requests -------------------------------------------------------------------

// Who makes the change: the customer itself, which confirms each one, or an
// admin for a customer.
export interface Acting { csrf: string; customer: string; admin: boolean }
export type PersonAction = "add" | "setup-link" | "reset" | "remove" | "off" | "on";

const own = "/api/v1/session/people";
const customers = "/api/v1/session/customers";
export const listPeople = () => request(own, validPeople);

const refuse = () => Promise.reject(new AuthError(422, "invalid_username", "That is not the name of one of this customer's people."));
const owned = (who: Acting, username: string) => validUsername(username) && customerOf(username) === who.customer && ownPart.test(username.slice(who.customer.length + 1));

export function addPerson(who: Acting, username: string, name: string, confirmation?: Confirmation): Promise<PersonSetupLink> {
  if (!owned(who, username)) return refuse();
  const valid = (v: unknown): v is PersonSetupLink => validPersonLink(v) && v.username === username;
  const given = name.trim() ? { name: name.trim() } : {};
  return who.admin
    ? request(`${customers}/${who.customer}/people`, valid, { method: "POST", body: { username, ...given }, csrf: who.csrf })
    : request(`${own}/${username}/add`, valid, { method: "POST", body: { ...given, ...confirmation }, csrf: who.csrf });
}

export function newPersonLink(who: Acting, username: string, confirmation?: Confirmation): Promise<{ username: string; setup_link: string; setup_expires_at: string | null }> {
  if (!owned(who, username)) return refuse();
  return who.admin
    // The admin's answer is a customer login's, which a person's is too.
    ? request(`${customers}/${username}/setup-link`, (v): v is PersonSetupLink => object(v) && linkOf(v.setup_link) && isPerson(who, username, without(v)) && v.setup === "pending", { method: "POST", body: {}, csrf: who.csrf })
    : request(`${own}/${username}/setup-link`, (v): v is PersonSetupLink => validPersonLink(v) && v.username === username, { method: "POST", body: confirmation, csrf: who.csrf });
}
const without = ({ setup_link: _, ...rest }: ObjectValue) => rest;
const isPerson = (who: Acting, username: string, v: unknown) => { const read = parseCustomer(v); return read !== undefined && read.username === username && read.of === who.customer; };

export async function removePerson(who: Acting, username: string, confirmation?: Confirmation): Promise<void> {
  if (!owned(who, username)) return refuse();
  await (who.admin
    ? request(`${customers}/${username}/delete`, (v): v is unknown => isPerson(who, username, v), { method: "POST", body: {}, csrf: who.csrf })
    : request(`${own}/${username}/remove`, (v): v is CustomerPerson => validPerson(v) && v.username === username, { method: "POST", body: confirmation, csrf: who.csrf }));
}

// An admin's only: a customer that wants someone out removes them.
export async function setPersonDisabled(who: Acting, username: string, disabled: boolean): Promise<void> {
  if (!owned(who, username)) return refuse();
  await request(`${customers}/${username}/state`, (v): v is unknown => isPerson(who, username, v), { method: "POST", body: { disabled }, csrf: who.csrf });
}

// ---- When it does not work --------------------------------------------------------

export const personNotDone: Readonly<Record<PersonAction, string>> = {
  add: "They were not added",
  "setup-link": "No new link was made",
  reset: "The sign-in was not reset",
  remove: "They were not removed",
  off: "Their sign-in was not turned off",
  on: "Their sign-in was not turned on",
};

// What to do when no answer came: the change may have been made, and its
// link is lost with the answer.
const lostNext: Readonly<Record<PersonAction, (username: string) => string>> = {
  add: (u) => `Close this and look at the list. If ${u} is on it, make a new setup link for them; if not, add them again.`,
  "setup-link": (u) => `Make another link for ${u}. Any link sent before may have stopped working.`,
  reset: (u) => `Close this and look at the list. If ${u} is waiting for setup, their sign-in was reset: make a new setup link for them.`,
  remove: (u) => `Close this and see whether ${u} is still on the list.`,
  off: (u) => `Close this and see what the list says about ${u}.`,
  on: (u) => `See what the list says about ${u}.`,
};

// The next step for each refusal. The server's sentence is the why.
const steps: Readonly<Record<string, { why?: string; next: string }>> = {
  invalid_credentials: { next: "Enter your own password and the newest code from your app, then try again." },
  rate_limited: { why: "Too many tries for your login.", next: "Wait a minute, then try again with a new code." },
  passkey_expired: { next: "Try again with your passkey, or use your password and code." },
  passkey_blocked: { next: "Use your password and code." },
  passkeys_unavailable: { next: "Use your password and code." },
  username_taken: { next: "Enter another name, then try again." },
  people_limit: { next: "Close this and remove one." },
  customer_limit: { next: "Ask your host to make room, then try again." },
  person_not_found: { next: "Reload the page." },
  customer_not_found: { why: "They are not on the list any more.", next: "Reload the page." },
  login_changed: { why: "Your own login changed while this was being checked, so nothing was saved.", next: "Reload the page, then try again." },
  unauthorized: { why: "Your session has ended.", next: "Reload the page and sign in again." },
  operator_unavailable: { why: "The change could not be saved on the server, so nothing changed.", next: "Try again in a minute. If it keeps failing, tell whoever looks after the server." },
};

export function personProblem(error: unknown, action: PersonAction, username: string, admin = false): Problem {
  const known = error instanceof AuthError ? error : undefined;
  const technical = known ? `HTTP ${known.status || "none"} (${known.code})` : error instanceof Error ? error.name : "unknown error";
  if (!known || known.status === 0 || (known.status >= 500 && known.code === "request_failed"))
    return { what: "It is not known whether the change was made", why: "The panel's answer did not arrive.", next: lostNext[action](username || "this person"), technical, status: 0 };
  const step = admin && known.code === "customer_limit" ? { why: undefined, next: "Remove a login that is no longer used, then try again." } : Object.hasOwn(steps, known.code) ? steps[known.code] : undefined;
  return { what: personNotDone[action], why: step?.why ?? known.message, next: step?.next ?? "Reload the page and try again. If it keeps failing, tell whoever looks after the server.", technical, status: known.status };
}

export function peopleListProblem(error: unknown): Problem {
  const known = error instanceof AuthError ? error : undefined;
  return { what: "The people who can sign in could not be loaded", why: known?.message ?? "Something unexpected went wrong in the panel.", next: known?.status === 401 ? "Sign in again." : "Try again in a minute.",
    technical: known ? `HTTP ${known.status || "none"} (${known.code})` : error instanceof Error ? error.name : "unknown error", status: known?.status ?? 0 };
}

// ---- Words ------------------------------------------------------------------------

// "2 people also sign in", for a customer's row and its dialogs.
export const peopleCount = (n: number) => n === 1 ? "1 more person signs in" : `${n} more people sign in`;

// What a change to the customer's own login means for them; "" when it has
// nobody.
export function peopleLine(kind: "off" | "remove" | "link", people: readonly { username: string }[]): string {
  const n = people.length;
  if (n === 0) return "";
  const who = n === 1 ? `${people[0].username}, who signs in for this customer too,` : `The ${n} people who sign in for this customer too`;
  switch (kind) {
    case "off": return `${who} ${n === 1 ? "is" : "are"} signed out as well, and cannot sign in until you turn sign-in on again.`;
    case "remove": return `${who} ${n === 1 ? "is" : "are"} removed as well, and cannot sign in again.`;
    case "link": return `${who} ${n === 1 ? "keeps their login" : "keep their logins"}.`;
  }
}
