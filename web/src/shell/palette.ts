import type { MenuSection, Page } from "./pages";
import { adminWebsiteTools, customerSearchTools, leftOut, settingsSections, tabSegment, toolExternal, toolHref, toolNameWords, toolSearchText, toolSection } from "./tools";
import type { Tool } from "./tools";
import type { SiteTabId } from "../lib/site-page";

// Search, in two places: Ctrl+K's lists (the actions people come to do,
// each website by its domain, for the admin each customer login by its
// username, name, email and its websites' domains, a website's tools,
// every page under its sidebar heading, for the admin each part of
// Settings, the server's services) and the filter at the top of the
// sidebar. Pure, so the lists and their search words are tested without a
// browser (home-model.test.mjs, admin-nav.test.mjs, website-rows.test.mjs,
// customer-search.test.mjs, palette.test.mjs). Both match what is typed
// against `search` with paletteMatch. Customers' own filter shares the
// customer rule here (filterCustomers).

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
  // Listed after the pages though its name says what is typed: the server
  // has that reading of its own (tools.ts serverToo).
  after?: true;
  href?: string;
  // With href, WordPress's admin: the website to open it signed in of
  // (use-wordpress-admin.tsx), where the viewer may.
  signIn?: PaletteWebsite;
  run?: "theme" | "refresh" | "sign-out";
  // A change the shell starts the way the buttons do (PaletteAction.tsx).
  act?: PaletteAct;
}
export type PaletteAct =
  | { verb: "view-as"; username: string }
  | { verb: "suspend" | "resume"; accountId: string };
// A sentence kept as data; it is translated where it is drawn.
const msg = <Text extends string>(text: Text): Text => text;

export interface PaletteGroup { value: string; items: PaletteCommand[] }

// The website fields a tool needs to know where it goes; the admin's
// search finds a website by its domain and aliases.
export interface PaletteWebsite {
  account_id: string;
  domain: string;
  aliases?: readonly { name: string }[];
  kind?: string;
  state?: string;
  url?: string;
  admin_url?: string;
  plan?: { tools_off?: readonly string[] };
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
  people?: readonly { username: string; name: string }[];
  // Set for a reseller, and for a customer of one its username.
  reseller?: object | null;
  under?: string;
}

// For a restricted session (a customer, or an admin viewing as one): how a
// tool's tab is addressed (site-page.ts) and whether this login may open
// the tool at all (its tab's API routes, as the session's route list says).
export interface ToolAccess {
  segment: (tab: SiteTabId) => string;
  opens: (tool: Tool) => boolean;
  // What the website's plan leaves out for this login (toolsOffFor in
  // site-page.ts); nothing for an admin in its own view.
  toolsOff?: (site: PaletteWebsite) => readonly string[];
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
  // A restricted session's tools; left out for an admin, whose search finds
  // each website's tools from websites (adminToolCommands).
  tools?: ToolAccess;
  // The customer logins, for an admin who may list them; left out
  // otherwise, and while they are not read (search works without them).
  customers?: readonly PaletteCustomer[];
  // What this admin's session may do from search; left out for none.
  acts?: { viewAs: boolean; changeState: boolean };
}

export const siteLimit = 8;
export const customerLimit = 8;
// The admin's search lists at most this many of the websites' tools.
export const toolLimit = 8;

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

// Who else signs in for a customer, by username and name.
const peopleTexts = (login: PaletteCustomer) => (login.people ?? []).flatMap((person) => [person.username, person.name]);

// What a login is as a reseller, or as a reseller's customer, in the words of
// its row.
const resellerText = (login: PaletteCustomer) => login.reseller ? "reseller" : login.under ? `under ${login.under}` : "";

// The texts a customer login is found by, in lower case: its username, the
// admin's name and email for it, its people, the names of its websites (domains,
// and in Ctrl+K their aliases), and as a reseller or a reseller's customer
// what its row says, so a reseller's username finds its customers too.
// Customers' own filter and Ctrl+K share it.
export function customerSearchFields(login: PaletteCustomer, websiteNames: readonly string[]): string[] {
  return [login.username, login.name ?? "", login.email ?? "", ...peopleTexts(login), ...websiteNames, resellerText(login)].filter(Boolean).map((value) => value.toLowerCase());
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
// username. Choosing one opens Customers filtered on that login; with
// viewAs, "View as" that login follows it ("view as alice" finds that).
export function customerCommands(customers: readonly PaletteCustomer[], websites: readonly PaletteWebsite[], query: string, viewAs = false): PaletteCommand[] {
  let words = query.trim().toLowerCase().split(/\s+/).filter((word) => word && !customerWords.has(word));
  if (viewAs && words[0] === "view") words = words.slice(words[1] === "as" ? 2 : 1);
  if (words.length === 0) return [];
  const byId = new Map(websites.map((site) => [site.account_id, site]));
  const sitesOf = (login: PaletteCustomer) => login.websites.flatMap((id) => byId.get(id) ?? []).sort((a, b) => a.domain.localeCompare(b.domain));
  const namesOf = (login: PaletteCustomer) => sitesOf(login).flatMap((site) => [site.domain, ...(site.aliases ?? []).map((a) => a.name)]);
  return customers
    .filter((login) => customerMatches(customerSearchFields(login, namesOf(login)), words))
    .sort((a, b) => a.username.localeCompare(b.username))
    .slice(0, customerLimit)
    .flatMap((login): PaletteCommand[] => [{
      id: `customer-${login.username}`,
      label: customerCommandLabel(login.username, sitesOf(login).map((site) => site.domain), login.name ?? ""),
      hint: msg("Customer"),
      // The list filters again on these words (paletteMatch), so they hold
      // everything the login was found by.
      search: [login.username, login.name ?? "", login.email ?? "", ...peopleTexts(login), ...namesOf(login), resellerText(login), "customer login"].filter(Boolean).join(" "),
      to: "/customers",
      toSearch: { q: login.username },
    }, ...(viewAs ? [{
      id: `view-as-${login.username}`,
      label: `View as ${login.username}`,
      hint: msg("Action"),
      search: ["view as", login.username, login.name ?? "", login.email ?? "", ...peopleTexts(login), ...namesOf(login), resellerText(login), "customer login"].filter(Boolean).join(" "),
      act: { verb: "view-as" as const, username: login.username },
    }] : [])]);
}

// Whether a command matches what is typed: every typed word appears in its
// search words, a plural also as its singular ("logins" finds "login"), in
// any order ("disk usage" finds "disk space usage").
export function paletteMatch(search: string, query: string): boolean {
  const text = fold(search);
  return wordsOf(query).every((word) => wordIn(text, word));
}

// Lower case, and for Arabic the letters people leave their marks off when
// they type: a name written with a hamza is found without it, and without
// its vowel signs.
const fold = (text: string): string => text.toLowerCase().replace(/[\u064b-\u0652\u0640]/g, "").replace(/[أإآ]/g, "ا").replace(/ى/g, "ي").replace(/ة/g, "ه").replace(/ؤ/g, "و").replace(/ئ/g, "ي");
// The typed words.
const wordsOf = (query: string): string[] => fold(query).split(/\s+/).filter(Boolean);
// One typed word in a lower-case text, a plural also as its singular.
const wordIn = (text: string, word: string): boolean => text.includes(word) || (word.length > 3 && word.endsWith("s") && text.includes(word.slice(0, -1)));

// Whether an entry's name says what is typed, not only its search words:
// every typed word is a word of its label, its singular, or the start of
// one while it is being typed ("data" names Databases; "logs" names Logs,
// not "login"). A website's tools come first in the admin's search when one
// is named so and no action, website, login, part of Settings or page is
// ("php" opens a website's PHP settings rather than New website, whose
// search words hold "php"; "backup" still opens Set up or check backups).
export function labelNames(label: string, query: string): boolean {
  const words = wordsOf(query);
  if (words.length === 0) return false;
  const own = fold(label).split(/[^\p{L}\p{N}_]+/u).filter(Boolean);
  return words.every((word) => own.some((w) => w.startsWith(word) || (word.length > 3 && word.endsWith("s") && w === word.slice(0, -1))));
}

// The same, with every typed word a whole word of the label, singular or
// plural alike: "php" is a word of PHP settings and only the start of
// phpMyAdmin.
function labelSays(label: string, query: string): boolean {
  const one = (word: string) => word.length > 3 && word.endsWith("s") ? word.slice(0, -1) : word;
  const words = wordsOf(query);
  const own = new Set(label.toLowerCase().split(/[^\p{L}\p{N}_]+/u).filter(Boolean).map(one));
  return words.length > 0 && words.every((word) => own.has(one(word)));
}

// Tools with the ones whose name says what is typed first, whole words
// before the start of one, each keeping its place among its kind: "php"
// lists PHP settings, then phpMyAdmin, then a tool found by its search words
// only. The sidebar's filter shows them in this order too.
export function rankTools<T extends Pick<PaletteCommand, "label">>(tools: readonly T[], query: string): T[] {
  const rank = (tool: T) => labelSays(tool.label, query) ? 0 : labelNames(tool.label, query) ? 1 : 2;
  return [0, 1, 2].flatMap((n) => tools.filter((tool) => rank(tool) === n));
}

// A website's names, its domain and its aliases.
const siteNames = (site: PaletteWebsite): string[] => [site.domain, ...(site.aliases ?? []).map((a) => a.name)];
const byDomain = (a: PaletteWebsite, b: PaletteWebsite) => a.domain.localeCompare(b.domain);

// Where a tool goes for one website, as a command's address: a tab of its
// page (and the part of it, toHash), or the website itself and
// WordPress's admin, which leave the panel (href).
function toolPlace(tool: Tool, site: PaletteWebsite, segment: (tab: SiteTabId) => string): Pick<PaletteCommand, "to" | "toHash" | "href" | "signIn"> | undefined {
  // A part that is there only while the website runs (WordPress updates).
  if (tool.activeOnly && site.state !== "active") return undefined;
  const to = toolHref(tool, { account_id: site.account_id, kind: site.kind ?? "", url: site.url ?? "", admin_url: site.admin_url ?? "" }, segment);
  if (!to) return undefined;
  if (toolExternal(tool)) return tool.target.kind === "wordpress-admin" ? { href: to, signIn: site } : { href: to };
  const section = toolSection(tool);
  return section ? { to, toHash: section } : { to };
}

// A customer's tools (shell/tools.ts), each opening its place for the
// customer's website. With one website (the usual case) a tool goes straight
// there. With several, File manager and SFTP access open the website picker
// that Files already is, and every other tool opens its tab of the first website by
// domain, whose name the entry carries ("bakery.example.com › Databases");
// typing another website's domain lists that one's own Files and Backups.
// A tool this login may not open, or one with no place for the website
// (WordPress admin on a PHP website), is left out. So is one that the plans
// of all its websites leave out; else it opens the first website that has it. Password and security
// is the login's own and needs no website. One that only some websites have
// (WordPress updates: a WordPress website that runs) opens the first that has
// it. A website panel's menu filters
// that one website's tools; tools is then the viewer's own list of them.
export function toolCommands(websites: readonly PaletteWebsite[], access: ToolAccess, tools: readonly Tool[] = customerSearchTools): PaletteCommand[] {
  const usable = websites.filter((site) => site.state !== "partly_deleted").sort(byDomain);
  const several = usable.length > 1;
  return tools.flatMap((tool): PaletteCommand[] => {
    if (!access.opens(tool)) return [];
    const base = { id: `tool-${tool.id}`, label: tool.label, hint: msg("Tool"), search: toolSearchText(tool) };
    if (tool.target.kind === "account") return [{ ...base, to: "/account" }];
    const first = usable.find((site) => !leftOut(tool, access.toolsOff?.(site)) && (!tool.kind || toolPlace(tool, site, access.segment)));
    if (!first) return [];
    if (several && tool.plan === "files") return [{ ...base, to: "/websites/files" }];
    const place = toolPlace(tool, first, access.segment);
    if (!place) return [];
    const named = several ? { label: `${first.domain} › ${tool.label}`, search: `${base.search} ${first.domain}` } : {};
    return [{ ...base, ...named, ...place }];
  });
}

// The admin's search for a website's tools (shell/tools.ts adminWebsiteTools),
// once something is typed: each website's tab or part of its Settings page
// whose name or search words hold a typed word, every other typed word
// naming the website ("shop ssl" finds "shop.example.com › HTTPS certificate";
// "shop" alone is the website, which the Websites group lists). Those whose
// name says the typed words that do not name the website come first
// ("www.shop.example.com limits" opens Limits, not the Overview whose
// search words hold "limits"), then by domain, at most toolLimit. A partly
// deleted website has no hosting account, so no tools.
export function adminToolCommands(websites: readonly PaletteWebsite[], query: string): PaletteCommand[] {
  const words = wordsOf(query);
  if (words.length === 0) return [];
  // Each tool with the typed words its own words hold; a tool that holds
  // none of them is not looked for.
  const tools = adminWebsiteTools.map((tool) => {
    const own = fold(toolNameWords(tool));
    return { tool, own, hits: words.map((word) => wordIn(own, word)) };
  }).filter((t) => t.hits.some(Boolean));
  if (tools.length === 0) return [];
  const found: [PaletteCommand[], PaletteCommand[], PaletteCommand[]] = [[], [], []];
  for (const site of websites.filter((s) => s.state !== "partly_deleted").sort(byDomain)) {
    const names = siteNames(site).join(" ");
    const lower = fold(names);
    const inNames = words.map((word) => wordIn(lower, word));
    const toolWords = words.filter((_, i) => !inNames[i]).join(" ") || query;
    for (const { tool, own, hits } of tools) {
      if (!words.every((_, i) => hits[i] || inNames[i])) continue;
      const place = toolPlace(tool, site, tabSegment);
      if (!place) continue;
      const entry = { id: `tool-${site.account_id}-${tool.id}`, label: `${site.domain} › ${tool.label}`, hint: msg("Tool"), search: `${names} ${own}`, ...place, ...(tool.serverToo ? { after: true as const } : {}) };
      found[labelSays(tool.label, toolWords) ? 0 : labelNames(tool.label, toolWords) ? 1 : 2].push(entry);
    }
  }
  return found.flat().slice(0, toolLimit);
}

// What is typed asks for hosting plans or packages: where nothing matches
// (a customer, whose menu has no Plans page), search says where the plan and
// limits are instead of finding nothing (CommandPalette.tsx).
export function asksForPlans(query: string): boolean {
  return wordsOf(query).some((word) => /^(plans?|packages?)$/.test(word));
}

// Those words, for each reader. hostCan is the customer's sentence about
// its host, "Only Example Hosting (your host) can change them." (lib/your-host.ts).
export function plansHelp(restricted: boolean, hostCan: string): string {
  return restricted
    ? `Your website’s plan and limits are on its Overview. ${hostCan}`
    : "Plans are under Customers, Plans. A website’s own plan and limits are on its Settings page, under Plan and limits. Type the website’s domain and “limits” to open them.";
}

// The admin's Settings by its parts, one entry each: "Settings › Alerts".
// The shell opens to with toHash as the address's hash (/settings#alerts);
// Settings lands on that part (SettingsNav.tsx).
export function settingsCommands(): PaletteCommand[] {
  return settingsSections.map((section) => ({
    id: `settings-${section.id}`,
    label: `${msg("Settings")} › ${section.label}`,
    hint: msg("Settings"),
    search: `${section.label} settings ${section.keywords}`,
    to: "/settings",
    toHash: section.id,
  }));
}

export function paletteGroups(input: PaletteInput): PaletteGroup[] {
  const can = (page: string) => input.pages.some((p) => p.id === page);
  const actions: PaletteCommand[] = [
    ...(can("new-website") ? [{ id: "new-website", label: msg("New website"), hint: msg("Action"), search: "new website create add site wordpress php", to: "/websites/new" }] : []),
    ...(can("move-website") ? [{ id: "move-website", label: msg("Move a website here"), hint: msg("Action"), search: "move a website here cpanel copy migrate bring", to: "/websites/move" }] : []),
    ...(input.admin && can("customers") ? [{ id: "customer-login", label: msg("Give a customer a login"), hint: msg("Action"), search: "give a customer a login customer login setup link new customer", to: "/customers" }] : []),
    ...(input.admin && can("customers") ? [{ id: "customer-websites", label: msg("Suspend or resume a customer's websites"), hint: msg("Action"), search: "suspend or resume a customer's websites pause unpaid take offline bring online customer", to: "/customers" }] : []),
    ...(input.admin && can("admins") ? [{ id: "add-admin", label: msg("Add an admin"), hint: msg("Action"), search: "add an admin administrator team second invite", to: "/security/admins" }] : []),
    ...(input.admin && can("api-tokens") ? [{ id: "api-token", label: msg("Create an API token"), hint: msg("Action"), search: "create an api token whmcs billing key", to: "/security/api-tokens" }] : []),
    ...(input.admin && can("backup-storage") ? [{ id: "backups", label: msg("Set up or check backups"), hint: msg("Action"), search: "backups backup storage restore test", to: "/server/backups" }] : []),
    { id: "theme", label: input.theme === "light" ? msg("Switch to dark theme") : msg("Switch to light theme"), hint: msg("Action"), search: "theme dark light appearance", run: "theme" },
    { id: "refresh", label: msg("Refresh data"), hint: msg("Action"), search: "refresh reload update data", run: "refresh" },
    ...(input.signedIn ? [{ id: "sign-out", label: msg("Sign out"), hint: msg("Action"), search: "sign out log out logout", run: "sign-out" as const }] : []),
  ];
  // "suspend shop" looks for the website shop, not one named suspend.
  const typedWords = wordsOf(input.query ?? "");
  const word = (input.acts?.changeState ? typedWords.find((w) => w !== "suspend" && w !== "resume") : typedWords[0]) ?? "";
  const matching = word ? input.websites.filter((site) => siteNames(site).some((name) => name.toLowerCase().includes(word))) : [];
  const sites = [...matching].sort(byDomain).slice(0, siteLimit).flatMap((site): PaletteCommand[] => {
    const words = siteNames(site).join(" ");
    const base = `/websites/sites/${site.account_id}`;
    const off = input.tools?.toolsOff?.(site) ?? [];
    return [
      { id: `site-${site.account_id}`, label: site.domain, hint: msg("Website"), search: `${words} website site`, to: base },
      ...(off.includes("files") ? [] : [{ id: `site-${site.account_id}-files`, label: `${site.domain} › ${msg("Files")}`, hint: msg("Website"), search: `${words} files file manager`, to: `${base}/files` }]),
      ...(off.includes("backups") ? [] : [{ id: `site-${site.account_id}-backups`, label: `${site.domain} › ${msg("Backups")}`, hint: msg("Website"), search: `${words} backups restore`, to: `${base}/backups` }]),
      // After the entries that only open something, so typing a domain
      // never leads with one that changes the website.
      ...(input.acts?.changeState && site.state === "active" ? [{ id: `site-${site.account_id}-suspend`, label: `${site.domain} › ${msg("Suspend website…")}`, hint: msg("Action"), search: `${words} suspend take offline`, act: { verb: "suspend" as const, accountId: site.account_id } }] : []),
      ...(input.acts?.changeState && site.state === "suspended" ? [{ id: `site-${site.account_id}-resume`, label: `${site.domain} › ${msg("Resume website")}`, hint: msg("Action"), search: `${words} resume bring online`, act: { verb: "resume" as const, accountId: site.account_id } }] : []),
    ];
  });
  const typed = input.query ?? "";
  // A customer's tools; for the admin, each website's tools once something
  // is typed. Both with the tools whose name says what is typed first.
  const tools = input.tools ? rankTools(toolCommands(input.websites, input.tools), typed) : input.admin ? adminToolCommands(input.websites, typed) : [];
  // The admin's Settings by its parts ("webhook" finds Settings › Alerts),
  // only those that match what is typed, ahead of the pages so Enter opens
  // the part.
  const settings = input.admin && can("settings") && word ? settingsCommands().filter((c) => paletteMatch(c.search, typed)) : [];
  const customers = input.admin && input.customers ? customerCommands(input.customers, input.websites, input.query ?? "", input.acts?.viewAs) : [];
  // Files and Email are one of the websites' own: with the tool on none of
  // their plans there is nothing for a customer to open there.
  const onNoPlan = (tool: string) => input.websites.length > 0 && input.websites.every((site) => input.tools?.toolsOff?.(site).includes(tool));
  const pageCommands = input.pages.filter((p) => !["files", "email"].includes(p.id) || !onNoPlan(p.id)).map((p) => {
    const place = input.placeLabel(p);
    const label = place ? `${place} › ${p.label}` : p.label;
    return { id: `page-${p.id}`, label, hint: msg("Page"), search: `${label} ${p.keywords ?? ""}`.trim(), to: p.path };
  });
  const services = input.services.map((s) => ({ id: `service-${s.id}`, label: s.display_name || s.name, hint: msg("Service"), search: `${s.name} ${s.display_name} service`, to: "/server" }));
  // A customer comes to use a tool, so its tools lead. The admin's lead
  // when one is named by what is typed and nothing else shown is ("ssl",
  // "php", "limits", "cron"), unless the server has the same reading ("disk",
  // "memory"); otherwise they follow the pages, ahead of the
  // server's services, which run the tools rather than open them ("cron"
  // is the website's Cron jobs before the cron service).
  // "logs" means a website's before the server's own Logs, which are found
  // under it, and first by "server logs".
  const shown = (c: PaletteCommand) => paletteMatch(c.search, typed);
  const toolsLead = tools.length > 0 && (Boolean(input.tools)
    || (tools.some((c) => !c.after && labelNames(c.label, typed)) && ![...actions, ...sites, ...customers, ...settings, ...pageCommands.filter((c) => c.id !== "page-server-logs")].some((c) => shown(c) && labelNames(c.label, typed))));
  const toolGroup = tools.length ? [{ value: msg("Tools"), items: tools }] : [];
  const groups: PaletteGroup[] = [
    ...(toolsLead ? toolGroup : []),
    { value: msg("Actions"), items: actions },
    ...(sites.length ? [{ value: msg("Websites"), items: sites }] : []),
    ...(customers.length ? [{ value: msg("Customers"), items: customers }] : []),
    ...(settings.length ? [{ value: msg("Settings"), items: settings }] : []),
    { value: msg("Pages"), items: pageCommands },
    ...(toolsLead ? [] : toolGroup),
    ...(services.length ? [{ value: msg("Services"), items: services }] : []),
  ];
  // A website's Files or Backups is both a tool and one of the website's
  // own entries ("bakery files"): shown once, where it comes first.
  const seen = new Set<string>();
  return groups.map((group) => group.value !== "Tools" && group.value !== "Websites" ? group : {
    ...group,
    items: group.items.filter((c) => {
      if (!c.to || !shown(c)) return true;
      const key = `${c.to}#${c.toHash ?? ""}`;
      if (seen.has(key)) return false;
      seen.add(key);
      return true;
    }),
  }).filter((group) => group.items.length > 0 || group.value === "Actions" || group.value === "Pages");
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
