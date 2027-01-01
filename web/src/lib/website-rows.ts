import type { Say } from "@/lib/i18n";

// A sentence kept as data; it is translated where it is drawn (lib/i18n.ts).
const msg = <Text extends string>(text: Text): Text => text;
// What the admin can do to a website from its row in the Websites list, as
// WHM's List Accounts acts on an account from its row: view the panel as
// the website's customer, give it a customer login, suspend or resume it in
// place. Pure pieces, so node tests check the entries, their words and what
// a change does to the list without a browser. WebsitesPage.tsx draws them.

// The fields of a website a row's entries read.
export interface RowWebsite {
  account_id: string;
  domain: string;
  kind: string;
  state: string;
  url: string;
  admin_url: string;
  note?: unknown;
  plan?: { tools_off?: readonly string[] };
}

// What the viewer may do, each from the route it needs (the shell's
// viewer.can). restricted: a customer's session, or an admin viewing as a
// customer; it gets none of the admin's entries, whatever the routes say.
export interface RowAccess {
  restricted: boolean;
  viewAs: boolean;
  giveLogin: boolean;
  changeState: boolean;
  note: boolean;
}

// The customer logins that can open each website: known (website ID to
// usernames), or not known (still being read, could not be read, or not
// read for this viewer).
export type RowCustomers = ReadonlyMap<string, readonly string[]> | undefined;

// One entry of the row's menu. to/search: a page of the panel; href: an
// address opened in a new tab; viewAs: start viewing as that login; state:
// the change it makes; note: write the admin's note. group: where the entry
// sits in the menu.
export type RowGroup = "Open" | "Customer" | "Change";
export interface RowEntry {
  id: string;
  label: string;
  group: RowGroup;
  testId?: string;
  to?: string;
  params?: Record<string, string>;
  // A number stays a number in the address: the router writes the string
  // "1" as new=%221%22, and 1 as new=1.
  search?: Record<string, string | number>;
  href?: string;
  viewAs?: string;
  state?: "suspended" | "active";
  note?: true;
}

// Who the admin would view the panel as: the one login, several to choose
// from on Customers, none (so the entry gives one), or not known yet.
export type ViewAsChoice =
  | { kind: "one"; username: string }
  | { kind: "several"; count: number }
  | { kind: "none" }
  | { kind: "unknown" };

export function viewAsChoice(site: Pick<RowWebsite, "account_id">, customers: RowCustomers): ViewAsChoice {
  if (!customers) return { kind: "unknown" };
  const names = customers.get(site.account_id) ?? [];
  if (names.length === 1) return { kind: "one", username: names[0] };
  if (names.length > 1) return { kind: "several", count: names.length };
  return { kind: "none" };
}

// Suspend asks first (the same question the website's Settings asks);
// Resume does not. A website being checked, or partly deleted, has neither.
export function rowStateChange(state: string): "suspend" | "resume" | undefined {
  if (state === "active") return "suspend";
  if (state === "suspended") return "resume";
  return undefined;
}

// The entries of one row's menu, in their groups: Open (the website itself
// and two of its pages), Customer, Change. Its panel is the button beside
// the menu, so the menu does not repeat it: a partly deleted website's menu
// can be empty, and is then left out. A note can be written whatever the
// website's state is.
// Without a translator the words are the English as written, with each
// {name} filled in.
const english: Say = (text, params) => text.replace(/\{(\w+)\}/g, (whole, name: string) => params && name in params ? String(params[name]) : whole);

export function rowEntries(site: RowWebsite, access: RowAccess, customers: RowCustomers): RowEntry[] {
  const params = { accountId: site.account_id };
  const gone = site.state === "partly_deleted";
  // What its plan leaves out for its customers.
  const off = access.restricted ? site.plan?.tools_off ?? [] : [];
  const entries: RowEntry[] = [
    ...(!gone ? [{ id: "open-site", label: msg("Open website"), group: "Open" as const, href: site.url, testId: "open-site" }] : []),
    ...(!gone && site.kind !== "php" ? [{ id: "open-admin", label: site.kind === "app" ? msg("Open admin") : msg("WordPress admin"), group: "Open" as const, href: site.admin_url, testId: "open-admin" }] : []),
    ...(!gone ? [
      { id: "files", label: msg("Files"), group: "Open" as const, to: "/websites/sites/$accountId/files", params },
      { id: "backups", label: msg("Backups"), group: "Open" as const, to: "/websites/sites/$accountId/backups", params },
    ].filter((entry) => !off.includes(entry.id)) : []),
  ];
  if (access.restricted) return entries;
  const customer = customerEntry(site, access, customers);
  if (customer) entries.push(customer);
  if (access.note) entries.push({ id: "note", label: site.note ? msg("Change the note…") : msg("Add a note…"), group: "Change", note: true, testId: "row-note" });
  const change = access.changeState ? rowStateChange(site.state) : undefined;
  if (change === "suspend") entries.push({ id: "suspend", label: msg("Suspend…"), group: "Change", state: "suspended", testId: "row-suspend" });
  if (change === "resume") entries.push({ id: "resume", label: msg("Resume"), group: "Change", state: "active", testId: "row-resume" });
  return entries;
}

// View as customer: straight in with one login; Customers filtered on the
// website to pick one with several (or while they are not known); with
// none, the New customer job with this website picked.
function customerEntry(site: RowWebsite, access: RowAccess, customers: RowCustomers): RowEntry | undefined {
  const choice = viewAsChoice(site, customers);
  const pick: RowEntry = { id: "view-as", label: msg("View as customer…"), group: "Customer", to: "/customers", search: { q: site.domain }, testId: "row-view-as" };
  switch (choice.kind) {
    case "one": return access.viewAs ? { id: "view-as", label: msg("View as customer"), group: "Customer", viewAs: choice.username, testId: "row-view-as" } : undefined;
    case "several": return access.viewAs ? pick : undefined;
    case "unknown": return access.viewAs ? pick : undefined;
    // A partly deleted website no longer serves (its hosting account is
    // gone), so a new customer would have nothing to open.
    case "none": return access.giveLogin && site.state !== "partly_deleted"
      ? { id: "give-login", label: msg("Give a customer a login"), group: "Customer", to: "/customers", search: { new: 1, website: site.account_id }, testId: "row-give-login" }
      : undefined;
  }
}

// The entries as the menu draws them: consecutive entries of a group
// together. A menu of one group (a customer's) has no labels.
export function rowGroups(entries: readonly RowEntry[]): { label: RowGroup; entries: RowEntry[] }[] {
  const out: { label: RowGroup; entries: RowEntry[] }[] = [];
  for (const entry of entries) {
    const last = out[out.length - 1];
    if (last && last.label === entry.group) last.entries.push(entry); else out.push({ label: entry.group, entries: [entry] });
  }
  return out;
}

// What the row says once the change worked, and what it says when it did
// not. reason: the one the server kept with the suspension, if any.
export function stateDone(domain: string, state: string, reason = "", say: Say = english): string {
  if (state !== "suspended") return say("{domain} is live again.", { domain });
  return reason ? say("{domain} is suspended. Visitors see an error page; its customer sees your reason.", { domain }) : say("{domain} is suspended. Visitors see an error page.", { domain });
}
export function stateFailed(change: "suspended" | "active", say: Say = english): string {
  return change === "suspended" ? say("The website was not suspended.") : say("The website was not resumed.");
}

// A refusal's title names the website: "shop.example.com was not
// suspended." The panel's own titles for an unknown outcome ("could not
// confirm the change") are kept as they are, since they say something else.
export function rowProblemWhat(what: string, domain: string, change: "suspended" | "active", say: Say = english): string {
  if (what !== stateFailed(change, say)) return what;
  return change === "suspended" ? say("{domain} was not suspended.", { domain }) : say("{domain} was not resumed.", { domain });
}

// The server's answer to a change becomes the row: its state and revision,
// and every other field it reports. The list's own usage stays, since a
// website's page does not carry it. What the answer leaves out is gone: the
// suspension once resumed, the plan once it is on none, the note another
// admin removed. The answer's one-time warning is not part of a row.
const leavesWithTheAnswer = ["suspension", "plan", "plan_unknown", "note", "note_unknown"] as const;
export function replaceRow<T extends { account_id: string; usage?: unknown; suspension?: unknown; plan?: unknown; plan_unknown?: unknown; note?: unknown; note_unknown?: unknown }>(sites: readonly T[], next: Omit<T, "usage"> & { usage?: unknown; suspension_warning?: unknown }): T[] {
  return sites.map((site) => {
    if (site.account_id !== next.account_id) return site;
    const row: Record<string, unknown> = { ...site, ...next, usage: next.usage ?? site.usage };
    for (const field of leavesWithTheAnswer) if (next[field] === undefined) delete row[field];
    delete row.suspension_warning;
    return row as T;
  });
}

// The view-as problem's words, from the login's name.
export function viewAsFailed(username: string, say: Say = english): string {
  return say("The panel could not open {name}'s view.", { name: username });
}
