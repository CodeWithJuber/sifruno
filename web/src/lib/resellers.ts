// Resellers on the admin's Customers page: a customer that has customers of
// its own. Which login is whose, what a row says, the numbers an admin types,
// and every sentence the dialogs say about them. Pure pieces, so node tests
// check them without a browser; customers/Resellers.tsx draws them. What a
// reseller may do is decided by the server
// (internal/operator/customer_resellers.go).

interface Grant { customers: number; websites: number }
interface LoginLike { username: string; reseller: Grant | null; under: string; websites: readonly string[] }

// The usernames of a reseller's customers, in name order.
export function customersUnder(reseller: string, logins: readonly { username: string; under?: string }[]): string[] {
  return logins.filter((login) => login.under === reseller).map((login) => login.username).sort((a, b) => a.localeCompare(b));
}

const customers = (n: number) => n === 1 ? "1 customer" : `${n} customers`;
const websites = (n: number) => n === 1 ? "1 website" : `${n} websites`;

// What the row says under the name: "Reseller, 3 of 10 customers, 4 of 20
// websites", "Under agency", or nothing. The websites are left out for one
// that makes none.
export function resellerLine(login: LoginLike, logins: readonly LoginLike[]): string {
  if (login.under) return `Under ${login.under}`;
  if (!login.reseller) return "";
  const line = `Reseller, ${customersUnder(login.username, logins).length} of ${customers(login.reseller.customers)}`;
  return login.reseller.websites > 0 ? `${line}, ${login.websites.length} of ${websites(login.reseller.websites)}` : line;
}

// "bakery", "bakery and cafe", "bakery, cafe and 3 more".
export function nameList(names: readonly string[]): string {
  if (names.length <= 2) return names.join(" and ");
  if (names.length === 3) return `${names[0]}, ${names[1]} and ${names[2]}`;
  return `${names[0]}, ${names[1]} and ${names.length - 2} more`;
}

export const resellerMenuLabel = (login: Pick<LoginLike, "reseller">) => login.reseller ? "Change reseller limit" : "Make a reseller";

// What a reseller is, in the dialog that makes one: two sentences.
export const aboutResellers = "A reseller gives logins to its own customers, each for some of its own websites, and looks after those logins. It makes websites only if you let it, never suspends or deletes one, and never sees your other customers.";

// Under the number: what counts. The customers a reseller adds, and the people
// those add, are logins of the server like any other, and there are logins of
// those in all. has: the customers of one that is a reseller already.
export function limitHint(has: number | undefined, max: number, logins: number): string {
  return `From 1 to ${max}.${has === undefined ? "" : ` It has ${has} now.`} The people whom those customers add do not count here, but they and the customers all use this server's ${logins} logins.`;
}

// The number an admin types: a whole number from 1 to max, and not below the
// customers the reseller has.
export function checkCustomers(value: string, has: number, max: number): string | undefined {
  const text = value.trim();
  if (!/^\d{1,9}$/.test(text) || Number(text) < 1 || Number(text) > max) return `Enter a whole number from 1 to ${max}.`;
  if (Number(text) < has) return `It has ${customers(has)} already. Enter at least ${has}, or remove some of those logins first.`;
  return undefined;
}

// Under the number of websites: what counts, and what 0 means. has: those of
// one that is a customer already.
export function websitesHint(has: number, max: number): string {
  return `From 0 to ${max}. Every website it has counts, given or made; it has ${has} now. With 0 it makes none, and you can still give it more.`;
}

export function checkWebsitesNumber(value: string, max: number): string | undefined {
  const text = value.trim();
  return /^\d{1,9}$/.test(text) && Number(text) <= max ? undefined : `Enter a whole number from 0 to ${max}.`;
}

// The number as it is typed, when it is one: whether the plans are asked for.
export const websitesTyped = (value: string) => /^\d{1,9}$/.test(value.trim()) ? Number(value.trim()) : 0;

// A number of websites it has reached: allowed, and said before it is saved.
export function atItsNumber(typed: number, has: number): string {
  return typed > 0 && typed <= has ? `It has ${websites(has)} already, so it cannot make one now. It keeps those it has.` : "";
}

export const choosePlan = "Choose at least one plan. Every website it makes gets the limits of one of them.";

export function savedLine(username: string, limit: Grant): string {
  return limit.websites > 0
    ? `${username} is a reseller. It can have up to ${customers(limit.customers)}, and make websites until it has ${limit.websites}.`
    : `${username} is a reseller and can have up to ${customers(limit.customers)}.`;
}
export const endedLine = (username: string) => `${username} is no longer a reseller. Its login and websites are not changed.`;

// Beside Change reseller limit: how the login stops being one.
export function endWords(username: string, has: number): string {
  return has === 0
    ? `${username} has no customers now, so it can go back to being an ordinary customer. Its login and websites stay.`
    : `To make ${username} an ordinary customer again, first remove the ${has === 1 ? "login of its customer" : `logins of its ${customers(has)}`}.`;
}

// Turning off the sign-in of a reseller's customer: the reseller has the same
// switch, so an admin is told that it can turn it on again, and what it cannot
// undo. until ends "cannot sign in until"; certain is "" for a login that no
// reseller can turn on: one under nobody, one whose reseller is off, or, on a
// reseller's own page, its customer.
export function offWords(login: { username: string; under: string; websites: readonly string[] }, logins: readonly { username: string; disabled: boolean }[]): { until: string; certain: string } {
  const reseller = logins.find((other) => other.username === login.under && !other.disabled)?.username;
  if (!reseller) return { until: "you turn sign-in on again", certain: "" };
  return {
    until: `you or its reseller, ${reseller}, turn sign-in on again`,
    certain: `To stop it for certain, turn off sign-in for ${reseller} too, or suspend ${login.username}'s ${login.websites.length === 1 ? "website" : "websites"}.`,
  };
}

// Turning a reseller's sign-in off, or resetting it, leaves its customers as
// they are. Said in the dialog, before it is done.
export function customersStay(kind: "off" | "link", username: string, names: readonly string[]): { title: string; text: string } | undefined {
  if (names.length === 0) return undefined;
  const one = names.length === 1;
  return {
    title: one ? `${names[0]}, its customer, is not changed` : `Its ${customers(names.length)} are not changed`,
    text: kind === "off"
      ? `${username} is a reseller. Turning its sign-in off stops ${username} and the people it added, not ${one ? "its customer" : `its customers: ${nameList(names)}`}. To stop ${one ? "that customer" : "one of them"} too, turn off sign-in on ${one ? "its" : "that customer's"} own row.`
      : `${username} is a reseller. Only its own sign-in is reset: ${one ? "its customer keeps its login" : `${nameList(names)} keep their logins`}.`,
  };
}

// Remove login and Close customer, for a reseller that still has customers:
// the server refuses to remove it, so nothing is started.
export function resellerStays(username: string, names: readonly string[]): { title: string; text: string; next: string } {
  const one = names.length === 1;
  return {
    title: `${username} still has ${customers(names.length)}`,
    text: `${username} is a reseller, and ${nameList(names)} ${one ? "is its customer" : "are its customers"}. ${one ? "That customer" : "Those customers"} would have nobody but you to look after ${one ? "its login" : "their logins"}, so ${username} stays until they are gone.`,
    next: `Remove the ${one ? "login" : "logins"} of ${nameList(names)} first, then ${username}. Their websites stay on the server.`,
  };
}

// Change websites for a reseller's customer lists the reseller's websites only.
export const onlyResellersWebsites = (username: string, reseller: string) => `${username} is a customer of the reseller ${reseller}, so only ${reseller}'s websites are listed.`;

// In place of that list while the reseller has no website on this server, as
// after the old server was lost.
export const resellerFirst = (username: string, reseller: string) => `${reseller} has no website on this server. Give ${reseller} a website first, then ${username}.`;

// Beside a reseller's website that one of its customers has: it stays until
// that customer gives it up.
export function withCustomer(id: string, reseller: string, logins: readonly LoginLike[]): string {
  const names = logins.filter((login) => login.under === reseller && login.websites.includes(id)).map((login) => login.username).sort((a, b) => a.localeCompare(b));
  return names.length === 0 ? "" : `With its ${names.length === 1 ? "customer" : "customers"} ${nameList(names)}`;
}
