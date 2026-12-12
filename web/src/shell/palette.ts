import type { MenuSection, Page } from "./pages";
import { customerTools, settingsSections, toolExternal, toolHref, toolSearchText } from "./tools";
import type { Tool } from "./tools";
import type { SiteTabId } from "../lib/site-page";

// Search, in two places: Ctrl+K's lists (the actions people come to do,
// each website by its domain, for the admin each customer login by its
// username, name, email and its websites' domains, a customer's tools,
// every page under its sidebar heading, for the admin each part of
// Settings, the server's services) and the filter at the top of the
// sidebar. Pure, so the lists and their search words are tested without a
// browser (home-model.test.mjs, admin-nav.test.mjs, website-rows.test.mjs,
// customer-search.test.mjs). Both match what is typed against `search` with
// paletteMatch. Customers' own filter shares the customer rule here
// (filterCustomers).

export interface PaletteCommand {
  id: string;
  label: string;
  hint: string;
  search: string;
  // Where it goes in the panel, an address outside it (a website itself,
  // WordPress's admin: opened in a new tab), or a verb the shell runs.
  to?: string;
  // The search part of to's address (Customers filtered: { q: "alice" }).
  toSearch?: Record<string, string>;
  // A part of the page to land on (/settings#alerts).
  toHash?: string;
  href?: string;
  run?: "theme" | "refresh" | "sign-out";
}
export interface PaletteGroup { value: string; items: PaletteCommand[] }

// The website fields a tool needs to know where it goes; the admin's
// search reads only the domain and aliases.
export interface PaletteWebsite {
  account_id: string;
  domain: string;
  aliases?: readonly { name: string }[];
  kind?: string;
  state?: string;
  url?: string;
  admin_url?: string;
}

// A customer login as the admin's search knows it: its username, the
// admin's record of who it is for (name and email, "" or left out when not
// set), and the websites it can open, by account ID (their domains come from
// websites).
export interface PaletteCustomer {
  username: string;
  name?: string;
  email?: string;
  websites: readonly string[];
}

// For a restricted session (a customer, or an admin viewing as one): how a
// tool's tab is addressed (site-page.ts) and whether this login may open
// the tool at all (its tab's API routes, as the session's route list says).
export interface ToolAccess {
  segment: (tab: SiteTabId) => string;
  opens: (tool: Tool) => boolean;
}

export interface PaletteInput {
  pages: readonly Page[];
  // Where a page sits in the sidebar, for "Server › Backups" (pagePlace).
  placeLabel: (page: Page) => string | undefined;
  admin: boolean;
  signedIn: boolean;
  theme: "light" | "dark";
  websites: readonly PaletteWebsite[];
  services: readonly { id: string; name: string; display_name: string }[];
  // What is typed. Websites show once something is typed, at most siteLimit
  // of them, so search stays quick on a server with 2000 websites.
  query?: string;
  // A restricted session's tools; left out for an admin.
  tools?: ToolAccess;
  // The customer logins, for an admin who may list them; left out
  // otherwise, and while they are not read (search works without them).
  customers?: readonly PaletteCustomer[];
}

export const siteLimit = 8;
export const customerLimit = 8;

// The words that name what is looked for rather than who: "alice customer"
// finds alice.
const customerWords = new Set(["customer", "customers", "login", "logins"]);

// A name the panel did not write, isolated for plain text as <bdi> isolates
// it on a page (U+2068 FIRST STRONG ISOLATE ... U+2069 POP DIRECTIONAL
// ISOLATE), so a right-to-left name keeps the label's order.
export const isolate = (text: string) => `\u2068${text}\u2069`;

// The entry's name: the username, the customer's name when the admin keeps
// one, and the websites it can open, so the admin sees who it is and why it
// matched ("alice (Alice Baker) · bakery.example.com and 2 more").
export function customerCommandLabel(username: string, domains: readonly string[], name = ""): string {
  const who = name ? `${username} (${isolate(name)})` : username;
  if (domains.length === 0) return who;
  if (domains.length === 1) return `${who} · ${domains[0]}`;
  return `${who} · ${domains[0]} and ${domains.length - 1} more`;
}

// The texts a customer login is found by, in lower case: its username, the
// admin's name and email for it, and the names of its websites (domains,
// and in Ctrl+K their aliases). Customers' own filter and Ctrl+K share it.
export function customerSearchFields(login: PaletteCustomer, websiteNames: readonly string[]): string[] {
  return [login.username, login.name ?? "", login.email ?? "", ...websiteNames].filter(Boolean).map((value) => value.toLowerCase());
}

// The rule both use: every typed word is in one of those texts.
export function customerMatches(fields: readonly string[], words: readonly string[]): boolean {
  return words.every((word) => fields.some((field) => field.includes(word)));
}

// Customers' own filter: the logins whose username, name, email or website
// domains hold every word typed; all of them with nothing typed.
export function filterCustomers<T extends PaletteCustomer>(logins: readonly T[], query: string, domainOf: (id: string) => string | undefined): T[] {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean);
  if (words.length === 0) return [...logins];
  return logins.filter((login) => customerMatches(customerSearchFields(login, login.websites.map((id) => domainOf(id) ?? "")), words));
}

// The admin's search finds a customer login by its username, by the name
// and email the admin keeps for it, and by the domains (and aliases) of the
// websites it can open, as Customers' own search does, once something is
// typed: every typed word is in one of those. At most customerLimit, by
// username. Choosing one opens Customers filtered on that login.
export function customerCommands(customers: readonly PaletteCustomer[], websites: readonly PaletteWebsite[], query: string): PaletteCommand[] {
  const words = query.trim().toLowerCase().split(/\s+/).filter((word) => word && !customerWords.has(word));
  if (words.length === 0) return [];
  const byId = new Map(websites.map((site) => [site.account_id, site]));
  const sitesOf = (login: PaletteCustomer) => login.websites.flatMap((id) => byId.get(id) ?? []).sort((a, b) => a.domain.localeCompare(b.domain));
  const namesOf = (login: PaletteCustomer) => sitesOf(login).flatMap((site) => [site.domain, ...(site.aliases ?? []).map((a) => a.name)]);
  return customers
    .filter((login) => customerMatches(customerSearchFields(login, namesOf(login)), words))
    .sort((a, b) => a.username.localeCompare(b.username))
    .slice(0, customerLimit)
    .map((login) => ({
      id: `customer-${login.username}`,
      label: customerCommandLabel(login.username, sitesOf(login).map((site) => site.domain), login.name ?? ""),
      hint: "Customer",
      // The list filters again on these words (paletteMatch), so they hold
      // everything the login was found by.
      search: [login.username, login.name ?? "", login.email ?? "", ...namesOf(login), "customer login"].filter(Boolean).join(" "),
      to: "/customers",
      toSearch: { q: login.username },
    }));
}

// Whether a command matches what is typed: every typed word appears in its
// search words, a plural also as its singular ("logins" finds "login"), in
// any order ("disk usage" finds "disk space usage").
export function paletteMatch(search: string, query: string): boolean {
  const text = search.toLowerCase();
  return query.toLowerCase().split(/\s+/).filter(Boolean).every((word) => text.includes(word) || (word.length > 3 && word.endsWith("s") && text.includes(word.slice(0, -1))));
}

// A customer's tools (shell/tools.ts), each opening its place for the
// customer's website. With one website (the usual case) a tool goes straight
// there. With several, File manager opens the website picker that Files
// already is, and every other tool opens its tab of the first website by
// domain, whose name the entry carries ("bakery.example.com › Databases");
// typing another website's domain lists that one's own Files and Backups.
// A tool this login may not open, or one with no place for the website
// (WordPress admin on a PHP website), is left out. Password and security
// is the login's own and needs no website.
export function toolCommands(websites: readonly PaletteWebsite[], access: ToolAccess): PaletteCommand[] {
  const usable = websites.filter((site) => site.state !== "partly_deleted").sort((a, b) => a.domain.localeCompare(b.domain));
  const first = usable[0];
  const several = usable.length > 1;
  return customerTools.flatMap((tool): PaletteCommand[] => {
    if (!access.opens(tool)) return [];
    const base = { id: `tool-${tool.id}`, label: tool.label, hint: "Tool", search: toolSearchText(tool) };
    if (tool.target.kind === "account") return [{ ...base, to: "/account" }];
    if (!first) return [];
    if (several && tool.target.kind === "tab" && tool.target.tab === "files") return [{ ...base, to: "/websites/files" }];
    const to = toolHref(tool, { account_id: first.account_id, kind: first.kind ?? "", url: first.url ?? "", admin_url: first.admin_url ?? "" }, access.segment);
    if (!to) return [];
    const named = several ? { label: `${first.domain} › ${tool.label}`, search: `${base.search} ${first.domain}` } : {};
    return [{ ...base, ...named, ...(toolExternal(tool) ? { href: to } : { to }) }];
  });
}

// The admin's Settings by its parts, one entry each: "Settings › Alerts".
// The shell opens to with toHash as the address's hash (/settings#alerts);
// Settings lands on that part (SettingsNav.tsx).
export function settingsCommands(): PaletteCommand[] {
  return settingsSections.map((section) => ({
    id: `settings-${section.id}`,
    label: `Settings › ${section.label}`,
    hint: "Settings",
    search: `${section.label} settings ${section.keywords}`,
    to: "/settings",
    toHash: section.id,
  }));
}

export function paletteGroups(input: PaletteInput): PaletteGroup[] {
  const can = (page: string) => input.pages.some((p) => p.id === page);
  const actions: PaletteCommand[] = [
    ...(can("new-website") ? [{ id: "new-website", label: "New website", hint: "Action", search: "new website create add site wordpress php", to: "/websites/new" }] : []),
    ...(can("move-website") ? [{ id: "move-website", label: "Move a website here", hint: "Action", search: "move a website here cpanel copy migrate bring", to: "/websites/move" }] : []),
    ...(input.admin && can("customers") ? [{ id: "customer-login", label: "Give a customer a login", hint: "Action", search: "give a customer a login customer login setup link new customer", to: "/customers" }] : []),
    ...(input.admin && can("customers") ? [{ id: "customer-websites", label: "Suspend or resume a customer's websites", hint: "Action", search: "suspend or resume a customer's websites pause unpaid take offline bring online customer", to: "/customers" }] : []),
    ...(input.admin && can("api-tokens") ? [{ id: "api-token", label: "Create an API token", hint: "Action", search: "create an api token whmcs billing key", to: "/security/api-tokens" }] : []),
    ...(input.admin && can("backup-storage") ? [{ id: "backups", label: "Set up or check backups", hint: "Action", search: "backups backup storage restore test", to: "/server/backups" }] : []),
    { id: "theme", label: input.theme === "light" ? "Switch to dark theme" : "Switch to light theme", hint: "Action", search: "theme dark light appearance", run: "theme" },
    { id: "refresh", label: "Refresh data", hint: "Action", search: "refresh reload update data", run: "refresh" },
    ...(input.signedIn ? [{ id: "sign-out", label: "Sign out", hint: "Action", search: "sign out log out logout", run: "sign-out" as const }] : []),
  ];
  const word = (input.query ?? "").trim().toLowerCase().split(/\s+/)[0] ?? "";
  const names = (site: PaletteWebsite) => [site.domain, ...(site.aliases ?? []).map((a) => a.name)];
  const matching = word ? input.websites.filter((site) => names(site).some((name) => name.toLowerCase().includes(word))) : [];
  const sites = [...matching].sort((a, b) => a.domain.localeCompare(b.domain)).slice(0, siteLimit).flatMap((site) => {
    const words = names(site).join(" ");
    const base = `/websites/sites/${site.account_id}`;
    return [
      { id: `site-${site.account_id}`, label: site.domain, hint: "Website", search: `${words} website site`, to: base },
      { id: `site-${site.account_id}-files`, label: `${site.domain} › Files`, hint: "Website", search: `${words} files file manager`, to: `${base}/files` },
      { id: `site-${site.account_id}-backups`, label: `${site.domain} › Backups`, hint: "Website", search: `${words} backups restore`, to: `${base}/backups` },
    ];
  });
  const tools = input.tools ? toolCommands(input.websites, input.tools) : [];
  // The admin's Settings by its parts ("webhook" finds Settings › Alerts),
  // only those that match what is typed, ahead of the pages so Enter opens
  // the part.
  const typed = input.query ?? "";
  const settings = input.admin && can("settings") && word ? settingsCommands().filter((c) => paletteMatch(c.search, typed)) : [];
  const customers = input.admin && input.customers ? customerCommands(input.customers, input.websites, input.query ?? "") : [];
  const pageCommands = input.pages.map((p) => {
    const place = input.placeLabel(p);
    const label = place ? `${place} › ${p.label}` : p.label;
    return { id: `page-${p.id}`, label, hint: "Page", search: `${label} ${p.keywords ?? ""}`.trim(), to: p.path };
  });
  const services = input.services.map((s) => ({ id: `service-${s.id}`, label: s.display_name || s.name, hint: "Service", search: `${s.name} ${s.display_name} service`, to: "/server" }));
  // A customer comes to use a tool, so its tools lead.
  return [
    ...(tools.length ? [{ value: "Tools", items: tools }] : []),
    { value: "Actions", items: actions },
    ...(sites.length ? [{ value: "Websites", items: sites }] : []),
    ...(customers.length ? [{ value: "Customers", items: customers }] : []),
    ...(settings.length ? [{ value: "Settings", items: settings }] : []),
    { value: "Pages", items: pageCommands },
    ...(services.length ? [{ value: "Services", items: services }] : []),
  ];
}

// ---- The sidebar's own filter ---------------------------------------------------

// What the field at the top of the sidebar leaves in the menu, as WHM's
// sidebar filter does. A page stays when what is typed matches its name or
// its search words (not its heading: "customer" would keep every page under
// "Websites and customers"); a page with jobs under it (Websites, with New
// website and Move a website here) stays as their place when one of them
// matches, so "cpanel" shows Websites › Move a website here. A heading stays
// while one of its pages does. More's older screens are listed unfolded.
// With nothing typed, the menu is whole.
export interface MenuEntry { page: Page; actions: Page[]; matched: boolean }
export interface MenuView {
  sections: { id: string; label: string; entries: MenuEntry[] }[];
  more: Page[];
  // How many entries matched what is typed (a place kept only for a job
  // under it does not count).
  count: number;
}

export function menuView(sections: readonly MenuSection[], more: readonly Page[], actionsOf: (page: Page) => readonly Page[], query: string): MenuView {
  const typed = query.trim();
  const matches = (page: Page) => paletteMatch(`${page.label} ${page.keywords ?? ""}`, typed);
  let count = 0;
  const shown = sections.map((section) => ({ id: section.id, label: section.label, entries: section.pages.flatMap((page): MenuEntry[] => {
    const all = [...actionsOf(page)];
    if (!typed) return [{ page, actions: all, matched: false }];
    const matched = matches(page);
    const actions = all.filter(matches);
    count += (matched ? 1 : 0) + actions.length;
    return matched || actions.length ? [{ page, actions, matched }] : [];
  }) })).filter((section) => section.entries.length > 0);
  const olderShown = typed ? more.filter(matches) : [...more];
  if (typed) count += olderShown.length;
  return { sections: shown, more: olderShown, count };
}
