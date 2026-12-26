// Resellers on the admin's Customers page: a customer that has customers of
// its own. Which login is whose, what a row says, the number an admin types,
// and every sentence the dialogs say about them. Pure pieces, so node tests
// check them without a browser; customers/Resellers.tsx draws them. What a
// reseller may do is decided by the server
// (internal/operator/customer_resellers.go).

interface LoginLike { username: string; reseller: { customers: number } | null; under: string }

// The usernames of a reseller's customers, in name order.
export function customersUnder(reseller: string, logins: readonly LoginLike[]): string[] {
  return logins.filter((login) => login.under === reseller).map((login) => login.username).sort((a, b) => a.localeCompare(b));
}

const customers = (n: number) => n === 1 ? "1 customer" : `${n} customers`;

// What the row says under the name: "Reseller, 3 of 10 customers", "Under
// agency", or nothing.
export function resellerLine(login: LoginLike, logins: readonly LoginLike[]): string {
  if (login.under) return `Under ${login.under}`;
  return login.reseller ? `Reseller, ${customersUnder(login.username, logins).length} of ${customers(login.reseller.customers)}` : "";
}

// "bakery", "bakery and cafe", "bakery, cafe and 3 more".
export function nameList(names: readonly string[]): string {
  if (names.length <= 2) return names.join(" and ");
  if (names.length === 3) return `${names[0]}, ${names[1]} and ${names[2]}`;
  return `${names[0]}, ${names[1]} and ${names.length - 2} more`;
}

export const resellerMenuLabel = (login: Pick<LoginLike, "reseller">) => login.reseller ? "Change reseller limit" : "Make a reseller";

// What a reseller is, in the dialog that makes one: two sentences.
export const aboutResellers = "A reseller gives logins to its own customers, each for some of its own websites, and looks after those logins. It cannot make, suspend or delete websites, and it never sees your other customers.";

// The number an admin types: a whole number from 1 to max, and not below the
// customers the reseller has.
export function checkCustomers(value: string, has: number, max: number): string | undefined {
  const text = value.trim();
  if (!/^\d{1,9}$/.test(text) || Number(text) < 1 || Number(text) > max) return `Enter a whole number from 1 to ${max}.`;
  if (Number(text) < has) return `It has ${customers(has)} already. Enter at least ${has}, or remove some of those logins first.`;
  return undefined;
}

export const savedLine = (username: string, limit: number) => `${username} is a reseller and can have up to ${customers(limit)}.`;
export const endedLine = (username: string) => `${username} is no longer a reseller. Its login and websites are not changed.`;

// Beside Change reseller limit: how the login stops being one.
export function endWords(username: string, has: number): string {
  return has === 0
    ? `${username} has no customers now, so it can go back to being an ordinary customer. Its login and websites stay.`
    : `To make ${username} an ordinary customer again, first remove the ${has === 1 ? "login of its customer" : `logins of its ${customers(has)}`}.`;
}

// Turning a reseller's sign-in off, or resetting it, leaves its customers as
// they are. Said in the dialog, before it is done.
export function customersStay(kind: "off" | "link", username: string, names: readonly string[]): { title: string; text: string } | undefined {
  if (names.length === 0) return undefined;
  const one = names.length === 1;
  return {
    title: one ? `${names[0]}, its customer, can still sign in` : `Its ${customers(names.length)} can still sign in`,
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
    text: `${username} is a reseller, and ${nameList(names)} ${one ? "is its customer" : "are its customers"}. ${one ? "That customer" : "Those customers"} would have nobody to look after ${one ? "its login" : "their logins"}, so ${username} stays until they are gone.`,
    next: `Remove the ${one ? "login" : "logins"} of ${nameList(names)} first, then ${username}. Their websites stay on the server.`,
  };
}

// Change websites for a reseller's customer lists the reseller's websites only.
export const onlyResellersWebsites = (username: string, reseller: string) => `${username} is a customer of the reseller ${reseller}, so only ${reseller}'s websites are listed.`;

// Beside a reseller's website that one of its customers has: it stays until
// that customer gives it up.
export function withCustomer(id: string, reseller: string, logins: readonly (LoginLike & { websites: readonly string[] })[]): string {
  const names = logins.filter((login) => login.under === reseller && login.websites.includes(id)).map((login) => login.username).sort((a, b) => a.localeCompare(b));
  return names.length === 0 ? "" : `With its ${names.length === 1 ? "customer" : "customers"} ${nameList(names)}`;
}
