import { Archive, ArchiveRestore, CircleArrowUp, Clock, Database, DatabaseBackup, Folder, Globe, History, Home, Inbox, KeyRound, LayoutGrid, ListChecks, LockKeyhole, Mail, MailWarning, Network, Package, Plus, ScrollText, Server, Settings, Shield, ShieldCheck, ShieldUser, Signpost, SquareTerminal, HardDrive, UserRound, Users, ArrowRightLeft } from "lucide-react";
import type { LucideIcon } from "lucide-react";
import type { SiteTabId } from "../lib/site-page";

// A sentence kept as data; it is translated where it is drawn (lib/i18n.ts).
const msg = <Text extends string>(text: Text): Text => text;

// One list drives the sidebar, the command palette, the breadcrumb and the
// page heading, so a page cannot appear in one place and be missing elsewhere.
//
// The panel is two panels, decided by the address (panelOf):
// - the server panel, an admin's: the list of websites, the customers, the
//   server's tools and the panel's own settings;
// - the website panel, one website's own: everything under
//   /websites/sites/<id>, with that website's tools as its menu
//   (lib/site-page.ts siteTabs). An admin opens it from the list; a customer
//   lives in it.
// The menu here is the server panel's (sidebarSections), and for a customer
// with several websites, or a reseller, the short list above its website
// panels. The older screens are folded under More, and the signed-in
// person's Account is at the foot. testId keeps the ids the browser QA
// scripts click.

export type PageId = "home" | "websites" | "new-website" | "website-job" | "move-website" | "move-job" | "website" | "site-databases" | "site-backups" | "site-domains" | "site-protection" | "site-email" | "site-files" | "site-settings" | "site-cron" | "site-logs" | "site-terminal" | "static-sites" | "static-files" | "files" | "backups" | "activity" | "customers" | "requests" | "customer" | "plans" | "hosting-accounts" | "email" | "mail-queue" | "account" | "setup" | "sign-in" | "new-password" | "server" | "storage" | "network" | "server-logs" | "backup-storage" | "security" | "admins" | "api-tokens" | "firewall" | "settings" | "updates" | "servers" | "dns" | "certificates";

export interface Page {
  id: PageId;
  path: string;
  label: string;
  // The page's heading. Empty for a website panel's pages: its layout draws
  // the heading (WebsiteLayout.tsx).
  title: string;
  // One short line under the heading, or empty when the heading says it.
  subtitle: string;
  icon: LucideIcon;
  testId: string;
  // Where the sidebar shows the page: main, the jobs list; more, folded
  // away (the older screens); account, the sidebar's foot. Without it the
  // page is reached from its parent's screen and from search only.
  menu?: "main" | "more" | "account";
  // For an admin's main-menu page: the heading it sits under in the
  // sidebar (menuGroups), as WHM groups its tools. Home has none: it sits
  // above the groups. A customer's short menu has no headings.
  group?: MenuGroupId;
  // The page this one sits under, for the breadcrumb (and Server's tabs).
  parent?: PageId;
  // Other words people search for this page with (Ctrl+K).
  keywords?: string;
  // A page whose address holds an id (one setup job) is matched by this
  // pattern and is never listed in the sidebar or the palette.
  pattern?: RegExp;
  // For a page in the customer's menu: the API routes it reads to show
  // itself, as the server's customer table names them. Each must be open to
  // customers (customer-routes.test.mjs checks it against the table). A
  // website's tabs name theirs in lib/site-page.ts.
  needs?: readonly string[];
}

const websitesRead = ["GET /api/v1/websites/sites"] as const;

// The admin's sidebar headings, in order.
export type MenuGroupId = "hosting" | "server" | "panel";
export const menuGroups: readonly { id: MenuGroupId; label: string }[] = [
  { id: "hosting", label: msg("Websites and customers") },
  { id: "server", label: msg("Server") },
  // Security, Settings and Updates are about the panel itself (who is signed
  // in to it, what its AI may spend, which Sifruno it runs), so they share one
  // heading rather than each sitting under a heading that repeats its own name.
  { id: "panel", label: msg("This panel") },
];

// The order here is the sidebar's order.
export const pages: readonly Page[] = [
  { id: "home", path: "/", label: msg("Home"), title: msg("Home"), subtitle: "", icon: Home, testId: "nav-overview", menu: "main", needs: websitesRead },
  { id: "websites", path: "/websites", label: msg("Websites"), title: msg("Websites"), subtitle: "", icon: Globe, testId: "nav-websites", menu: "main", group: "hosting", keywords: "sites domains wordpress php list accounts hosting", needs: websitesRead },
  // Files and Email belong to a website, so they are in its panel. These two
  // addresses, which older links and search use, ask which website.
  { id: "files", path: "/websites/files", label: msg("Files"), title: msg("Files"), subtitle: "", icon: Folder, testId: "nav-files", parent: "websites", keywords: "file manager upload edit", needs: websitesRead },
  { id: "new-website", path: "/websites/new", label: msg("New website"), title: msg("New website"), subtitle: "", icon: Plus, testId: "nav-new-website", parent: "websites", keywords: "create add site wordpress php app joomla nextcloud" },
  // The job's own heading says where it stands (creating, ready, failed), so
  // the page's title stays true in every state.
  { id: "website-job", path: "/websites/jobs/$jobId", label: msg("New website"), title: msg("New website"), subtitle: "", icon: ListChecks, testId: "nav-website-job", parent: "websites", pattern: /^\/websites\/jobs\/[^/]+$/ },
  { id: "move-website", path: "/websites/move", label: msg("Move a website here"), title: msg("Move a website here"), subtitle: "", icon: ArrowRightLeft, testId: "nav-move-website", parent: "websites", keywords: "cpanel directadmin cyberpanel plesk copy bring old server" },
  // Its own heading says where the move stands; the glossary's word names it.
  { id: "move-job", path: "/websites/move/$jobId", label: msg("Move"), title: msg("Move"), subtitle: "", icon: ArrowRightLeft, testId: "nav-move-job", parent: "websites", pattern: /^\/websites\/move\/[^/]+$/ },
  // One website's panel: one entry for each of its pages.
  { id: "website", path: "/websites/sites/$accountId", label: msg("Overview"), title: "", subtitle: "", icon: LayoutGrid, testId: "nav-website", parent: "websites", pattern: /^\/websites\/sites\/[^/]+$/ },
  { id: "site-databases", path: "/websites/sites/$accountId/databases", label: msg("Databases"), title: "", subtitle: "", icon: Database, testId: "nav-site-databases", parent: "websites", pattern: /^\/websites\/sites\/[^/]+\/databases$/ },
  { id: "site-backups", path: "/websites/sites/$accountId/backups", label: msg("Backups"), title: "", subtitle: "", icon: ArchiveRestore, testId: "nav-site-backups", parent: "websites", pattern: /^\/websites\/sites\/[^/]+\/backups$/ },
  { id: "site-domains", path: "/websites/sites/$accountId/domains", label: msg("Domains and SSL"), title: "", subtitle: "", icon: Globe, testId: "nav-site-domains", parent: "websites", pattern: /^\/websites\/sites\/[^/]+\/domains$/ },
  { id: "site-protection", path: "/websites/sites/$accountId/protection", label: msg("Protection"), title: "", subtitle: "", icon: Shield, testId: "nav-site-protection", parent: "websites", pattern: /^\/websites\/sites\/[^/]+\/protection$/ },
  { id: "site-email", path: "/websites/sites/$accountId/email", label: msg("Email"), title: "", subtitle: "", icon: Mail, testId: "nav-site-email", parent: "websites", pattern: /^\/websites\/sites\/[^/]+\/email$/ },
  { id: "site-files", path: "/websites/sites/$accountId/files", label: msg("Files"), title: "", subtitle: "", icon: Folder, testId: "nav-site-files", parent: "websites", pattern: /^\/websites\/sites\/[^/]+\/files$/ },
  { id: "site-cron", path: "/websites/sites/$accountId/cron", label: msg("Cron jobs"), title: "", subtitle: "", icon: Clock, testId: "nav-site-cron", parent: "websites", pattern: /^\/websites\/sites\/[^/]+\/cron$/ },
  { id: "site-logs", path: "/websites/sites/$accountId/logs", label: msg("Logs"), title: "", subtitle: "", icon: ScrollText, testId: "nav-site-logs", parent: "websites", pattern: /^\/websites\/sites\/[^/]+\/logs$/ },
  // A shell as the website's user: an admin's own (customerPage leaves it out).
  { id: "site-terminal", path: "/websites/sites/$accountId/terminal", label: msg("Terminal"), title: "", subtitle: "", icon: SquareTerminal, testId: "nav-site-terminal", parent: "websites", pattern: /^\/websites\/sites\/[^/]+\/terminal$/ },
  { id: "site-settings", path: "/websites/sites/$accountId/settings", label: msg("Settings"), title: "", subtitle: "", icon: Settings, testId: "nav-site-settings", parent: "websites", pattern: /^\/websites\/sites\/[^/]+\/settings$/ },
  { id: "customers", path: "/customers", label: msg("Customers"), title: msg("Customers"), subtitle: "", icon: Users, testId: "nav-customers", menu: "main", group: "hosting", keywords: "customer login logins clients setup link", needs: ["GET /api/v1/session/my-customers", ...websitesRead] },
  // One customer's page (customers/CustomerPage.tsx): admins only. Its
  // heading is the customer's username, which the page draws.
  { id: "customer", path: "/customers/logins/$username", label: msg("Customer"), title: msg("Customer"), subtitle: "", icon: UserRound, testId: "nav-customer", parent: "customers", pattern: /^\/customers\/logins\/[^/]+$/ },
  // The host's named plans, under Customers (Plans.tsx): admins only.
  { id: "plans", path: "/customers/plans", label: msg("Plans"), title: msg("Plans"), subtitle: "Limits for websites, and what their customers can use, under one name such as Starter.", icon: Package, testId: "nav-plans", parent: "customers", keywords: "hosting package packages starter" },
  // What customers asked their host for (customers/RequestsPage.tsx): an
  // admin's customers, or a reseller's own.
  { id: "requests", path: "/requests", label: msg("Requests"), title: msg("Requests"), subtitle: "", icon: Inbox, testId: "nav-requests", menu: "main", group: "hosting", keywords: "asked wants support ticket question answer waiting", needs: ["GET /api/v1/my-customer-requests"] },
  // Which website's email: its own page is in the website's panel (site-email).
  { id: "email", path: "/email", label: msg("Email"), title: msg("Email"), subtitle: "", icon: Mail, testId: "nav-email", parent: "websites", keywords: "mail mailbox mailboxes webmail mx forwarder forwarders catch-all autoresponder automatic reply vacation spam filter junk smtp inbox", needs: websitesRead },
  // Backup storage is the job "Backups"; its address stays under /server.
  { id: "backup-storage", path: "/server/backups", label: msg("Backups"), title: msg("Backups"), subtitle: "", icon: DatabaseBackup, testId: "nav-backup-storage", menu: "main", group: "server", keywords: "backup storage restore test nightly sftp" },
  // Every website's DNS zone in one list (DnsZones.tsx). Records are changed
  // on a website's own Domains and SSL page, which each row opens.
  { id: "dns", path: "/server/dns", label: msg("DNS"), title: msg("DNS"), subtitle: "", icon: Signpost, testId: "nav-dns", menu: "main", group: "server", keywords: "dns zones zone records name servers nameservers ns1 dnssec registrar" },
  // Every website's certificate in one list (Certificates.tsx). The word
  // people look for is SSL, so the search finds it by that too.
  { id: "certificates", path: "/server/certificates", label: msg("Certificates"), title: msg("Certificates"), subtitle: "", icon: LockKeyhole, testId: "nav-certificates", menu: "main", group: "server", keywords: "ssl https certificate tls lets let's encrypt autossl renew expired" },
  // What waits to leave the server, and who sends most of it (MailQueue.tsx).
  // A customer's own mail is on its website's Email page.
  { id: "mail-queue", path: "/server/mail-queue", label: msg("Mail queue"), title: msg("Mail queue"), subtitle: "", icon: MailWarning, testId: "nav-mail-queue", menu: "main", group: "server", keywords: "email queue outgoing stuck undelivered waiting spam sending hacked mailbox delivery smtp exim postfix mailq bounce" },
  // The server's health: its readings, services, storage and network. Its
  // entry sits under the Server heading, so it names the job, not the
  // server again, and the page's heading is Server health, so the menu
  // entry, the browser tab and the page agree. Other screens' "the Server
  // page" is the page under the Server heading.
  { id: "server", path: "/server", label: msg("Health"), title: msg("Server health"), subtitle: "", icon: Server, testId: "nav-services", menu: "main", group: "server", keywords: "server services health status cpu memory uptime restart start service" },
  { id: "storage", path: "/server/storage", label: msg("Storage"), title: msg("Server health"), subtitle: "", icon: HardDrive, testId: "nav-storage", parent: "server", keywords: "disk space usage volumes full" },
  { id: "network", path: "/server/network", label: msg("Network"), title: msg("Server health"), subtitle: "", icon: Network, testId: "nav-network", parent: "server", keywords: "traffic bandwidth" },
  // The logs of the services websites run on (ServerLogs.tsx); a website's
  // own logs are in its panel.
  { id: "server-logs", path: "/server/logs", label: msg("Logs"), title: msg("Server health"), subtitle: "", icon: ScrollText, testId: "nav-server-logs", parent: "server", keywords: "server logs log errors journal web server mail database mysql dns ssh problems" },
  // An admin's other Sifruno servers. The sidebar lists it once there is one
  // (sidebarMenu); before that it is reached from Settings and from search.
  { id: "servers", path: "/servers", label: msg("Servers"), title: msg("Servers"), subtitle: "Your other Sifruno servers and their websites. With a second token you can also change websites there.", icon: Network, testId: "nav-servers", menu: "main", group: "server", keywords: "other servers fleet all websites several machines" },
  { id: "security", path: "/security", label: msg("Security"), title: msg("Security"), subtitle: "How safe this server is, who is signed in, the web application firewall and malware scanning.", icon: ShieldCheck, testId: "nav-access", menu: "main", group: "panel", keywords: "security advice advisor checklist score how safe sessions sign out malware virus scan clamav quarantine firewall waf modsecurity owasp attack sql injection" },
  { id: "admins", path: "/security/admins", label: msg("Admins"), title: msg("Admins"), subtitle: "Who can do everything on this server.", icon: ShieldUser, testId: "nav-admins", parent: "security", keywords: "add another admin administrator team invite staff second reset remove" },
  { id: "api-tokens", path: "/security/api-tokens", label: msg("API tokens"), title: msg("API tokens"), subtitle: "Let a program, such as your billing system, use the panel API.", icon: KeyRound, testId: "nav-api-tokens", parent: "security", keywords: "whmcs billing api key" },
  // The firewall and sign-in blocking (Firewall.tsx): admins only.
  { id: "firewall", path: "/security/firewall", label: msg("Firewall"), title: msg("Firewall and sign-in blocking"), subtitle: "What this server lets in from the internet, and addresses blocked after too many failed sign-ins.", icon: Shield, testId: "nav-firewall", parent: "security", keywords: "firewall firewalld fail2ban ban banned blocked ip address brute force ssh ports open unblock whitelist allowlist" },
  { id: "settings", path: "/settings", label: msg("Settings"), title: msg("Settings"), subtitle: "", icon: Settings, testId: "nav-budget", menu: "main", group: "panel", keywords: "ai spending budget limit" },
  // Updating Sifruno itself: admins only (the server refuses customers).
  { id: "updates", path: "/updates", label: msg("Updates"), title: msg("Updates"), subtitle: "", icon: CircleArrowUp, testId: "nav-updates", menu: "main", group: "panel", keywords: "update upgrade version release new sifruno" },
  { id: "activity", path: "/activity", label: msg("Activity"), title: msg("Activity"), subtitle: "", icon: History, testId: "nav-trail", menu: "main", group: "panel", keywords: "audit log who changed signed in sign-ins logins ip address history changes recovery checkpoints" },
  // The older hosting-accounts screen; it keeps the nav id the QA scripts click.
  { id: "hosting-accounts", path: "/customers/accounts", label: msg("Hosting accounts"), title: msg("Hosting accounts"), subtitle: "The Linux accounts websites run as.", icon: Users, testId: "nav-accounts", menu: "more" },
  { id: "static-sites", path: "/websites/static", label: msg("Static sites (old)"), title: msg("Static sites (old)"), subtitle: "", icon: Globe, testId: "nav-static-sites", menu: "more" },
  // The old static sites' file screen, opened from Static sites (old) only.
  { id: "static-files", path: "/websites/static/files", label: msg("Static site files (old)"), title: msg("Static site files (old)"), subtitle: "", icon: Folder, testId: "nav-static-files", parent: "static-sites", pattern: /^\/websites\/static\/files$/ },
  // The old static sites' ZIP backups; each website's own backups are its Backups page.
  { id: "backups", path: "/websites/backups", label: msg("Static site backups (old)"), title: msg("Static site backups (old)"), subtitle: "", icon: Archive, testId: "nav-backups", menu: "more" },
  // The signed-in person's own login: its password and authenticator app,
  // and for a customer the websites it manages. Admins and customers both.
  { id: "account", path: "/account", label: msg("Account"), title: msg("Account"), subtitle: "", icon: UserRound, testId: "nav-account", menu: "account", keywords: "password authenticator passkeys profile", needs: ["GET /api/v1/session", ...websitesRead] },
  // Where a customer lands from its setup link. It needs no session.
  { id: "setup", path: "/setup", label: msg("Set up your login"), title: msg("Set up your login"), subtitle: "Choose a password and connect an authenticator app.", icon: ShieldCheck, testId: "nav-setup", pattern: /^\/setup$/ },
  // Where the hosting control panel sends a customer; the one-time link is in the #.
  { id: "sign-in", path: "/sign-in", label: msg("Signing in"), title: msg("Signing you in"), subtitle: "Opening your website from the control panel.", icon: ShieldCheck, testId: "nav-sign-in", pattern: /^\/sign-in$/ },
  // Where the emailed link for a forgotten password goes; the link's secret is in the #.
  { id: "new-password", path: "/new-password", label: msg("Choose a new password"), title: msg("Choose a new password"), subtitle: "", icon: ShieldCheck, testId: "nav-new-password", pattern: /^\/new-password$/ },
];

export const serverTabs: readonly PageId[] = ["server", "storage", "network", "server-logs"];

export function pageById(id: PageId): Page {
  const page = pages.find((p) => p.id === id);
  if (!page) throw new Error(`Unknown page ${id}`);
  return page;
}

// The shell's page for one of a website's pages.
export const websitePageOf = (tab: SiteTabId): Page => pageById(tab === "overview" ? "website" : `site-${tab}`);

// Which panel a page is in: a website's own, or the one above it.
export function websitePage(page: Page | undefined): boolean {
  return Boolean(page?.path.startsWith("/websites/sites/"));
}

// A customer (a site owner) has its websites' panels (all but Terminal),
// Home and Websites above them when it has several, and Account; so does an
// admin viewing the panel as a customer. The server decides what a customer
// may do; this only shapes the menu and keeps admin pages out of the way.
// Admins see Account too. A reseller is a customer with customers of its own
// (the session says so), and has Customers and Requests as well.
export type MenuRole = "admin" | "customer" | "reseller";

// The pages an emailed or handed-over link opens: they need no session.
export function linkPage(p: Pick<Page, "id"> | undefined): boolean {
  return p?.id === "setup" || p?.id === "sign-in" || p?.id === "new-password";
}

export function customerPage(p: Page): boolean {
  if (p.id === "site-terminal") return false;
  return p.id === "home" || p.id === "websites" || p.id === "files" || p.id === "email" || p.id === "account" || linkPage(p) || websitePage(p);
}

// Whether this role has the page at all. A reseller has New website and the
// progress of its websites; the pages say so when an admin does not let it
// make any.
export function opensFor(p: Page, role: MenuRole): boolean {
  return role === "admin" || customerPage(p) || (role === "reseller" && (p.id === "customers" || p.id === "requests" || p.id === "new-website" || p.id === "website-job"));
}

// makes: whether the viewer makes websites (makesWebsites in
// lib/auth-api.ts). Without it New website is not offered.
export function visiblePages(role: MenuRole = "admin", makes = role === "admin"): Page[] {
  return pages.filter((p) => !p.pattern && opensFor(p, role) && (p.id !== "new-website" || makes));
}

// The sidebar: the jobs, the older screens folded under More, and the
// Account entry for the foot.
export interface Menu { main: Page[]; more: Page[]; account?: Page }
// otherServers: whether another server is saved.
export function sidebarMenu(role: MenuRole = "admin", otherServers = false): Menu {
  const shown = visiblePages(role).filter((p) => p.id !== "servers" || otherServers);
  return { main: shown.filter((p) => p.menu === "main"), more: shown.filter((p) => p.menu === "more"), account: shown.find((p) => p.menu === "account") };
}

// The admin's sidebar under its headings: each group with its main-menu
// pages, in the pages' order, empty groups left out. Pages with no group
// (Home) come first, under no heading.
export interface MenuSection { id: MenuGroupId | "top"; label: string; pages: Page[] }
export function sidebarSections(role: MenuRole = "admin", otherServers = false): MenuSection[] {
  const main = sidebarMenu(role, otherServers).main;
  if (role !== "admin") return [{ id: "top", label: "", pages: main }];
  const top: MenuSection = { id: "top", label: "", pages: main.filter((p) => !p.group) };
  const grouped = menuGroups.map((g) => ({ id: g.id, label: g.label, pages: main.filter((p) => p.group === g.id) }));
  return [top, ...grouped].filter((section) => section.pages.length > 0);
}

// The sidebar entry a page lights: its own, or the nearest one above it
// (a website's tab lights Websites, Storage lights Health).
export function menuEntry(page: Page | undefined): PageId | undefined {
  for (let p = page; p; p = p.parent ? pageById(p.parent) : undefined) if (p.menu) return p.id;
  return undefined;
}

// Jobs the admin's sidebar lists under the page they belong to, as WHM
// lists "Create a New Account" among its account tools and CyberPanel
// "Create Website" under Websites: the two ways a website gets onto the
// server sit under Websites, and Admins and API tokens under Security, whose
// own page lists only the sessions. They are not main-menu pages, so
// sidebarSections keeps its meaning. A customer's menu has none of them, a
// reseller's New website when it makes websites.
export const menuActions: Partial<Record<PageId, readonly PageId[]>> = { websites: ["new-website", "move-website"], customers: ["plans"], security: ["admins", "api-tokens", "firewall"] };

export function sidebarActions(under: Page, role: MenuRole = "admin", makes = role === "admin"): Page[] {
  const shown = visiblePages(role, makes);
  return (menuActions[under.id] ?? []).flatMap((id) => shown.filter((p) => p.id === id));
}

// The sidebar entry a page lights, counting those jobs: New website lights
// itself, not Websites; API tokens itself, not Security.
export function litEntry(page: Page | undefined): PageId | undefined {
  if (page && Object.values(menuActions).some((ids) => ids?.includes(page.id))) return page.id;
  return menuEntry(page);
}

// Where a page sits in the sidebar, as search shows it ("Server › Backups",
// "Server › Health"): for an admin the heading of the menu entry it is
// under, "More" for the older screens, or else the page above it; for a
// customer, whose menu has no headings, the page above it. Undefined where
// it would only repeat the page's own name or the page is at the top (Home).
export function pagePlace(page: Page, role: MenuRole = "admin"): string | undefined {
  const entry = menuEntry(page);
  const top = entry ? pageById(entry) : undefined;
  const heading = role !== "admin" ? undefined
    : top?.menu === "more" ? "More"
    : top?.group ? menuGroups.find((g) => g.id === top.group)?.label
    : undefined;
  const place = heading ?? (page.parent ? pageById(page.parent).label : undefined);
  return place && place !== page.label ? place : undefined;
}
