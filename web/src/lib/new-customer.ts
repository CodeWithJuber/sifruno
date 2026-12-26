// The admin's "New customer" job, as pure pieces the node tests reach: what
// the address may carry into the job, which websites are free to give, what
// changed while the form was open, how a failed create reads, and what the
// last step says about the setup link. No imports, so a test can load this
// file on its own. Nothing here ever holds a setup link.
//
// The job uses the routes that exist (internal/operator/customer_admin.go):
// POST /api/v1/session/customers {username, websites} answers the login and
// its setup link at once; POST .../{username}/setup-link {} makes a new link.

// The same rules as customers-api.ts (validUsername, validAccountId), kept
// here so this module needs no import.
const usernamePattern = /^[a-z][a-z0-9._-]{2,31}$/;
const accountIdPattern = /^[a-f0-9]{32}$/;

// How long a setup link works: setupLinkLifetime in
// internal/operator/customers.go (24 * time.Hour).
export const setupLinkHours = 24;

// ---- The address ------------------------------------------------------------

// The router reads each search value as JSON first, so "new=1" arrives as the
// number 1, and a username such as "null" or "true" arrives as null or true.
// A username is read back from those; a website id is used only as the
// 32-character text it must be.
function addressText(value: unknown): string | undefined {
  if (typeof value === "string") return value;
  if (value === null || typeof value === "boolean") return String(value);
  return undefined;
}

export interface NewCustomerAddress { open: boolean; website?: string; username?: string }

// What /customers?new=1&website=<id>&username=<name> asks for. A value that is
// not a valid website id or username is left out, and the job opens without
// it; without new=1 nothing opens.
export function newCustomerFromAddress(search: Readonly<Record<string, unknown>>): NewCustomerAddress {
  const flag = search.new;
  const open = flag === 1 || flag === "1" || flag === true;
  if (!open) return { open: false };
  const website = typeof search.website === "string" && accountIdPattern.test(search.website) ? search.website : undefined;
  const name = addressText(search.username);
  const username = name !== undefined && usernamePattern.test(name) ? name : undefined;
  return { open, ...(website ? { website } : {}), ...(username ? { username } : {}) };
}

// The search values that open the job, for a link. Invalid values are left
// out, as the reader would ignore them.
export function newCustomerSearch(values: { website?: string; username?: string } = {}): { new: number; website?: string; username?: string } {
  return {
    new: 1,
    ...(values.website && accountIdPattern.test(values.website) ? { website: values.website } : {}),
    ...(values.username && usernamePattern.test(values.username) ? { username: values.username } : {}),
  };
}

// The address once the job has opened: the job's own values removed, the rest
// (such as the list's search, q) kept, so a reload or Back does not open it
// again.
export function withoutNewCustomer(search: Readonly<Record<string, unknown>>): Record<string, unknown> {
  const rest: Record<string, unknown> = { ...search };
  delete rest.new; delete rest.website; delete rest.username;
  return rest;
}

// New website, opened for a customer: /websites/new?customer=<name>. The
// name rides through the setup's progress page and back to the job.
export function customerFromAddress(search: Readonly<Record<string, unknown>>): string | undefined {
  const name = addressText(search.customer);
  return name !== undefined && usernamePattern.test(name) ? name : undefined;
}

// ---- Websites to give ---------------------------------------------------------

interface LoginLike { username: string; websites: readonly string[] }
interface SiteLike { account_id: string; domain: string }

export interface WebsiteChoice { id: string; domain: string; customers: string[] }

// Every website with the logins that already open it (in name order), the
// free ones first, each group in the list's order. A website can be shared;
// it is still offered.
export function websiteChoices(sites: readonly SiteLike[], logins: readonly LoginLike[]): WebsiteChoice[] {
  const choices = sites.map((site) => ({
    id: site.account_id, domain: site.domain,
    customers: logins.filter((login) => login.websites.includes(site.account_id)).map((login) => login.username).sort((a, b) => a.localeCompare(b)),
  }));
  return [...choices.filter((c) => c.customers.length === 0), ...choices.filter((c) => c.customers.length > 0)];
}

// True when there is nothing free to give: no website at all, or every one
// already opens for a customer.
export function noFreeWebsite(choices: readonly WebsiteChoice[]): boolean {
  return choices.every((choice) => choice.customers.length > 0);
}

// What a website's line says under its name.
export function choiceNote(choice: WebsiteChoice): string {
  if (choice.customers.length === 0) return "No customer yet";
  if (choice.customers.length === 1) return `Opens for ${choice.customers[0]}`;
  return `Opens for ${choice.customers[0]} and ${choice.customers.length - 1} more`;
}

// The picked websites that had no customer when the form showed them and
// have one now: another admin gave them meanwhile.
export function givenMeanwhile(picked: readonly string[], shown: readonly WebsiteChoice[], now: readonly LoginLike[]): { id: string; domain: string; customers: string[] }[] {
  const out: { id: string; domain: string; customers: string[] }[] = [];
  for (const id of picked) {
    const before = shown.find((choice) => choice.id === id);
    if (!before || before.customers.length > 0) continue;
    const customers = now.filter((login) => login.websites.includes(id)).map((login) => login.username).sort((a, b) => a.localeCompare(b));
    if (customers.length > 0) out.push({ id, domain: before.domain, customers });
  }
  return out;
}

// ---- When the create fails -----------------------------------------------------

export type CreateFailure = "taken" | "limit" | "reseller-limit" | "website-gone" | "unconfirmed" | "other";

// Which dead end a failed create is, from the error the client gives:
// status and its technical line, which names the server's code
// ("POST /api/v1/session/customers returned HTTP 409 (username_taken)").
// A status of 0 after the request was sent (no answer in time, a lost
// connection, an answer in the wrong form) is "unconfirmed": the login may
// have been made.
export function createFailure(status: number, technical: string): CreateFailure {
  if (status === 409 && technical.includes("(customer_limit)")) return "limit";
  if (status === 409 && technical.includes("(reseller_limit)")) return "reseller-limit";
  if (status === 409 && technical.includes("(login_changed)")) return "other";
  if (status === 409) return "taken";
  if (status === 422 && technical.includes("(unknown_website)")) return "website-gone";
  // Only once the create itself was sent: a failed read of the session
  // before it ("GET /api/v1/session: ...") sent nothing.
  if (status === 0 && /^POST \/api\/v1\/session\/(my-)?customers:/.test(technical)) return "unconfirmed";
  return "other";
}

// After an unconfirmed create: was the login made by this request? Only
// when the username was not on the list before and is on it now with the
// websites that were asked for. Never true for someone else's login.
export function madeByThisRequest(before: readonly LoginLike[], after: readonly LoginLike[], username: string, websites: readonly string[]): boolean {
  if (before.some((login) => login.username === username)) return false;
  const made = after.find((login) => login.username === username);
  if (!made) return false;
  const want = [...new Set(websites)].sort();
  const got = [...made.websites].sort();
  return want.length === got.length && want.every((id, i) => id === got[i]);
}

export interface Words { what: string; why: string; next: string }

// What each dead end says: what happened, why, and the next step. mine: a
// reseller reads it, about its own customers.
export function deadEndWords(kind: Exclude<CreateFailure, "other" | "unconfirmed"> | "made-no-link" | "given-meanwhile", values: { username: string; capacity?: number; domains?: readonly string[]; customers?: readonly string[]; why?: string; mine?: boolean }): Words {
  const { username, mine = false } = values;
  switch (kind) {
    case "taken": return {
      what: "The login was not made.",
      why: mine ? `Someone on this server already signs in with the username ${username}.` : `Someone already signs in with the username ${username}: another customer or an admin.`,
      next: "Choose another username, then press Create login again.",
    };
    case "reseller-limit": return {
      what: "The login was not made.",
      why: values.capacity ? `You have ${values.capacity === 1 ? "1 customer" : `${values.capacity} customers`}, as many as your login may have.` : "You have as many customers as your login may have.",
      next: "Ask your host for more. Or close this, remove a customer who no longer needs to sign in (its row's menu, Remove login), and make this one again.",
    };
    case "limit": return mine ? {
      what: "The login was not made.",
      why: "This server already has the most customer logins it keeps.",
      next: "Ask your host to make room, then try again.",
    } : {
      what: "The login was not made.",
      why: `This panel already has ${values.capacity ?? 500} customer logins, the most it keeps.`,
      next: "Close this, remove a login that is no longer used (its row's menu, Remove login), then make this one again.",
    };
    case "website-gone": return {
      what: "The login was not made.",
      why: "One of the chosen websites is no longer on this server. It was removed while this form was open.",
      next: "The list of websites was read again. Choose again, then press Create login.",
    };
    case "given-meanwhile": {
      const domains = values.domains ?? [];
      const customers = values.customers ?? [];
      return {
        what: domains.length === 1 ? `${domains[0]} was given to another customer a moment ago.` : `${domains.length} of the chosen websites were given to other customers a moment ago.`,
        why: `It now opens for ${customers.join(", ")}. ${mine ? "It was changed on another page" : "Another admin changed it"} while this form was open. A website can open for more than one customer.`,
        next: "Press Create login again to share it, or untick it and choose another website.",
      };
    }
    case "made-no-link": return {
      what: `The login ${username} was made, but its setup link did not reach this page.`,
      why: values.why ? `${values.why} The login is on the list now.` : "The answer was lost on the way. The login is on the list now.",
      next: "Make the link again. Only the new link works; nobody has seen the first one.",
    };
  }
}

// ---- The setup link -----------------------------------------------------------

// What the last step says. The link is never part of these words.
export function setupLinkWords(username: string, expiresAt: string | null, formatTime: (iso: string) => string): { purpose: string; lifetime: string; tell: string[] } {
  return {
    purpose: `${username} opens this link once to choose a password and connect an authenticator app. After that they sign in with ${username} and that password.`,
    lifetime: `It works once, for ${setupLinkHours} hours${expiresAt ? `, until ${formatTime(expiresAt)}` : ""}. If it runs out, make a new one from the customer's row.`,
    tell: [
      "Send it in a private message, not in a group or a public place: whoever opens it first gets the login.",
      `Tell them to open it within ${setupLinkHours} hours and to have an authenticator app on their phone ready.`,
      `Tell them their username is ${username}.`,
    ],
  };
}
