import { Archive, ArchiveRestore, CircleArrowUp, Clock, Database, DatabaseBackup, Folder, Globe, History, Home, KeyRound, Layers, ListChecks, Mail, Network, Package, Plus, ScrollText, Server, Settings, ShieldCheck, ShieldUser, SquareTerminal, HardDrive, UserRound, Users, ArrowRightLeft } from "lucide-react";
import type { LucideIcon } from "lucide-react";

// One list drives the sidebar, the command palette, the breadcrumb and the
// page heading, so a page cannot appear in one place and be missing elsewhere.
// The sidebar names jobs: an admin's under three headings (sidebarSections),
// a customer's as a short list (a reseller's with Customers in it), the older screens folded under More, and the
// signed-in person's Account at its foot. testId keeps the ids the browser
// QA scripts click.

export type PageId = "home" | "websites" | "new-website" | "website-job" | "move-website" | "move-job" | "website" | "site-databases" | "site-backups" | "site-domains" | "site-files" | "site-settings" | "site-cron" | "site-logs" | "site-terminal" | "static-sites" | "static-files" | "files" | "backups" | "activity" | "customers" | "plans" | "hosting-accounts" | "email" | "account" | "setup" | "sign-in" | "server" | "storage" | "network" | "backup-storage" | "security" | "admins" | "api-tokens" | "settings" | "updates" | "servers" | "tour";

export interface Page {
  id: PageId;
  path: string;
  label: string;
  // The page's heading. Empty for a website's tabs: the website layout shows
  // the site's own name as the heading instead.
  title: string;
  // One short line under the heading, or empty when the heading says it.
  subtitle: string;
  // The line a customer (or an admin viewing as one) reads instead, where
  // subtitle speaks of the whole server or of what only an admin has.
  customerSubtitle?: string;
  icon: LucideIcon;
  testId: string;
  // private: local panel only. preview: the public demo only. Both: everywhere.
  audience: "private" | "preview" | "both";
  // Where the sidebar shows the page: main, the jobs list; more, folded
  // away (the older screens); account, the sidebar's foot. Without it the
  // page is reached from its parent's screen and from search only.
  menu?: "main" | "more" | "account";
  // For an admin's main-menu page: the heading it sits under in the
  // sidebar (menuGroups), as WHM groups its tools. Home has none: it sits
  // above the groups. A customer's short menu has no headings.
  group?: MenuGroupId;
  // The one role whose sidebar lists the page; both when unset. The page
  // stays open to the other role by its address and in search.
  menuFor?: MenuRole;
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
  { id: "hosting", label: "Websites and customers" },
  { id: "server", label: "Server" },
  // Security, Settings and Updates are about the panel itself (who is signed
  // in to it, what its AI may spend, which Sifruno it runs), so they share one
  // heading rather than each sitting under a heading that repeats its own name.
  { id: "panel", label: "This panel" },
];

// The order here is the sidebar's order.
export const pages: readonly Page[] = [
  { id: "home", path: "/", label: "Home", title: "Home", subtitle: "", icon: Home, testId: "nav-overview", audience: "both", menu: "main", needs: websitesRead },
  { id: "tour", path: "/tour", label: "Panel tour", title: "Panel tour", subtitle: "Websites, Files and Backups with sample content.", icon: Layers, testId: "nav-panel-preview", audience: "preview", menu: "main" },
  { id: "websites", path: "/websites", label: "Websites", title: "Websites", subtitle: "The websites on this server.", customerSubtitle: "Your websites on this server.", icon: Globe, testId: "nav-websites", audience: "private", menu: "main", group: "hosting", keywords: "sites domains wordpress php", needs: websitesRead },
  { id: "files", path: "/websites/files", label: "Files", title: "Files", subtitle: "View and edit your website's files.", icon: Folder, testId: "nav-files", audience: "private", menu: "main", group: "hosting", parent: "websites", keywords: "file manager upload edit", needs: websitesRead },
  { id: "new-website", path: "/websites/new", label: "New website", title: "New website", subtitle: "Create a WordPress, PHP or app website on this server.", customerSubtitle: "Create a WordPress, PHP or app website, for yourself or for one of your customers.", icon: Plus, testId: "nav-new-website", audience: "private", parent: "websites", keywords: "create add site wordpress php app joomla nextcloud" },
  // The job's own heading says where it stands (creating, ready, failed), so
  // the page's title stays true in every state.
  { id: "website-job", path: "/websites/jobs/$jobId", label: "New website", title: "New website", subtitle: "", icon: ListChecks, testId: "nav-website-job", audience: "private", parent: "websites", pattern: /^\/websites\/jobs\/[^/]+$/ },
  { id: "move-website", path: "/websites/move", label: "Move a website here", title: "Move a website here", subtitle: "From a cPanel server, a cPanel, DirectAdmin or CyberPanel backup file, or another Linux server.", icon: ArrowRightLeft, testId: "nav-move-website", audience: "private", parent: "websites", keywords: "cpanel directadmin cyberpanel copy bring old server" },
  // Its own heading says where the move stands; the glossary's word names it.
  { id: "move-job", path: "/websites/move/$jobId", label: "Move", title: "Move", subtitle: "", icon: ArrowRightLeft, testId: "nav-move-job", audience: "private", parent: "websites", pattern: /^\/websites\/move\/[^/]+$/ },
  // One website's page: one entry for each of its tabs.
  { id: "website", path: "/websites/sites/$accountId", label: "Overview", title: "", subtitle: "", icon: Globe, testId: "nav-website", audience: "private", parent: "websites", pattern: /^\/websites\/sites\/[^/]+$/ },
  { id: "site-databases", path: "/websites/sites/$accountId/databases", label: "Databases", title: "", subtitle: "", icon: Database, testId: "nav-site-databases", audience: "private", parent: "websites", pattern: /^\/websites\/sites\/[^/]+\/databases$/ },
  { id: "site-backups", path: "/websites/sites/$accountId/backups", label: "Backups", title: "", subtitle: "", icon: ArchiveRestore, testId: "nav-site-backups", audience: "private", parent: "websites", pattern: /^\/websites\/sites\/[^/]+\/backups$/ },
  { id: "site-domains", path: "/websites/sites/$accountId/domains", label: "Domains and SSL", title: "", subtitle: "", icon: Globe, testId: "nav-site-domains", audience: "private", parent: "websites", pattern: /^\/websites\/sites\/[^/]+\/domains$/ },
  { id: "site-files", path: "/websites/sites/$accountId/files", label: "Files", title: "", subtitle: "", icon: Folder, testId: "nav-site-files", audience: "private", parent: "websites", pattern: /^\/websites\/sites\/[^/]+\/files$/ },
  { id: "site-cron", path: "/websites/sites/$accountId/cron", label: "Cron jobs", title: "", subtitle: "", icon: Clock, testId: "nav-site-cron", audience: "private", parent: "websites", pattern: /^\/websites\/sites\/[^/]+\/cron$/ },
  { id: "site-logs", path: "/websites/sites/$accountId/logs", label: "Logs", title: "", subtitle: "", icon: ScrollText, testId: "nav-site-logs", audience: "private", parent: "websites", pattern: /^\/websites\/sites\/[^/]+\/logs$/ },
  // A shell as the website's user: an admin's own (customerPage leaves it out).
  { id: "site-terminal", path: "/websites/sites/$accountId/terminal", label: "Terminal", title: "", subtitle: "", icon: SquareTerminal, testId: "nav-site-terminal", audience: "private", parent: "websites", pattern: /^\/websites\/sites\/[^/]+\/terminal$/ },
  { id: "site-settings", path: "/websites/sites/$accountId/settings", label: "Settings", title: "", subtitle: "", icon: Settings, testId: "nav-site-settings", audience: "private", parent: "websites", pattern: /^\/websites\/sites\/[^/]+\/settings$/ },
  { id: "customers", path: "/customers", label: "Customers", title: "Customers", subtitle: "The customers you host, and the websites each one can manage.", customerSubtitle: "The customers you gave a login, and which of your websites each one can manage.", icon: Users, testId: "nav-customers", audience: "private", menu: "main", group: "hosting", keywords: "customer login logins clients setup link", needs: ["GET /api/v1/session/my-customers", ...websitesRead] },
  // The host's named plans, under Customers (Plans.tsx): admins only.
  { id: "plans", path: "/customers/plans", label: "Plans", title: "Plans", subtitle: "The limits you give websites under one name, such as Starter.", icon: Package, testId: "nav-plans", audience: "private", parent: "customers", keywords: "hosting package packages starter" },
  // Email: a website's mailboxes where the server hosts email, and where it
  // does not, what the panel does and where a customer's email lives. Admins and customers both, each with its own
  // view (Email.tsx); only a customer's menu lists it (docs/ux-workflows.md
  // plans it there), and an admin reaches it from Settings, Other settings,
  // and from search. It reads the host's contact to say who to ask.
  { id: "email", path: "/email", label: "Email", title: "Email", subtitle: "Where email lives, and what this panel does for it.", icon: Mail, testId: "nav-email", audience: "private", menu: "main", menuFor: "customer", keywords: "mail mailbox mailboxes webmail mx forwarder forwarders catch-all autoresponder smtp inbox", needs: ["GET /api/v1/host-contact", ...websitesRead, "GET /api/v1/websites/sites/{account_id}/email"] },
  // Backup storage is the job "Backups"; its address stays under /server.
  { id: "backup-storage", path: "/server/backups", label: "Backups", title: "Backups", subtitle: "", icon: DatabaseBackup, testId: "nav-backup-storage", audience: "private", menu: "main", group: "server", keywords: "backup storage restore test nightly sftp" },
  // The server's health: its readings, services, storage and network. Its
  // entry sits under the Server heading, so it names the job, not the
  // server again, and the page's heading is Server health, so the menu
  // entry, the browser tab and the page agree. Other screens' "the Server
  // page" is the page under the Server heading.
  { id: "server", path: "/server", label: "Health", title: "Server health", subtitle: "", icon: Server, testId: "nav-services", audience: "both", menu: "main", group: "server", keywords: "server services health status cpu memory uptime" },
  { id: "storage", path: "/server/storage", label: "Storage", title: "Server health", subtitle: "", icon: HardDrive, testId: "nav-storage", audience: "both", parent: "server", keywords: "disk space usage volumes full" },
  { id: "network", path: "/server/network", label: "Network", title: "Server health", subtitle: "", icon: Network, testId: "nav-network", audience: "both", parent: "server", keywords: "traffic bandwidth" },
  // An admin's other Sifruno servers. The sidebar lists it once there is one
  // (sidebarMenu); before that it is reached from Settings and from search.
  { id: "servers", path: "/servers", label: "Servers", title: "Servers", subtitle: "This server and your other Sifruno servers, to look at.", icon: Network, testId: "nav-servers", audience: "private", menu: "main", group: "server", keywords: "other servers fleet all websites several machines" },
  { id: "security", path: "/security", label: "Security", title: "Security", subtitle: "Sessions signed in to this panel.", icon: ShieldCheck, testId: "nav-access", audience: "private", menu: "main", group: "panel", keywords: "sessions sign out passkeys" },
  { id: "admins", path: "/security/admins", label: "Admins", title: "Admins", subtitle: "Who can do everything on this server.", icon: ShieldUser, testId: "nav-admins", audience: "private", parent: "security", keywords: "add another admin administrator team invite staff second reset remove" },
  { id: "api-tokens", path: "/security/api-tokens", label: "API tokens", title: "API tokens", subtitle: "Let a program, such as your billing system, use the panel API.", icon: KeyRound, testId: "nav-api-tokens", audience: "private", parent: "security", keywords: "whmcs billing api key" },
  { id: "settings", path: "/settings", label: "Settings", title: "Settings", subtitle: "", icon: Settings, testId: "nav-budget", audience: "private", menu: "main", group: "panel", keywords: "ai spending budget limit" },
  // Updating Sifruno itself: admins only (the server refuses customers).
  { id: "updates", path: "/updates", label: "Updates", title: "Updates", subtitle: "Which Sifruno this server runs, and the latest release.", icon: CircleArrowUp, testId: "nav-updates", audience: "private", menu: "main", group: "panel", keywords: "update upgrade version release new sifruno" },
  { id: "activity", path: "/activity", label: "Activity", title: "Activity", subtitle: "Who changed what on this panel, who signed in, and when.", icon: History, testId: "nav-trail", audience: "private", menu: "more", keywords: "audit log who changed signed in sign-ins logins ip address history changes recovery checkpoints" },
  // The older hosting-accounts screen; it keeps the nav id the QA scripts click.
  { id: "hosting-accounts", path: "/customers/accounts", label: "Hosting accounts", title: "Hosting accounts", subtitle: "Linux accounts on this server and their home folders.", icon: Users, testId: "nav-accounts", audience: "private", menu: "more" },
  { id: "static-sites", path: "/websites/static", label: "Static sites (old)", title: "Static sites (old)", subtitle: "Websites made with the old static-file model.", icon: Globe, testId: "nav-static-sites", audience: "private", menu: "more" },
  // The old static sites' file screen, opened from Static sites (old) only.
  { id: "static-files", path: "/websites/static/files", label: "Static site files (old)", title: "Static site files (old)", subtitle: "Files of the websites made with the old static-file model.", icon: Folder, testId: "nav-static-files", audience: "private", parent: "static-sites", pattern: /^\/websites\/static\/files$/ },
  // The old static sites' ZIP backups; each website's own backups are its Backups tab.
  { id: "backups", path: "/websites/backups", label: "Static site backups (old)", title: "Static site backups (old)", subtitle: "ZIP backups of the websites made with the old static-file model.", icon: Archive, testId: "nav-backups", audience: "private", menu: "more" },
  // The signed-in person's own login: its password and authenticator app,
  // and for a customer the websites it manages. Admins and customers both.
  { id: "account", path: "/account", label: "Account", title: "Account", subtitle: "Your password, authenticator app and passkeys.", customerSubtitle: "Your password, authenticator app, passkeys and where you are signed in.", icon: UserRound, testId: "nav-account", audience: "private", menu: "account", keywords: "password authenticator passkey profile", needs: ["GET /api/v1/session", ...websitesRead] },
  // Where a customer lands from its setup link. It needs no session.
  { id: "setup", path: "/setup", label: "Set up your login", title: "Set up your login", subtitle: "Choose a password and connect an authenticator app.", icon: ShieldCheck, testId: "nav-setup", audience: "private", pattern: /^\/setup$/ },
  // Where the hosting control panel sends a customer; the one-time link is in the #.
  { id: "sign-in", path: "/sign-in", label: "Signing in", title: "Signing you in", subtitle: "Opening your website from the control panel.", icon: ShieldCheck, testId: "nav-sign-in", audience: "private", pattern: /^\/sign-in$/ },
];

export const serverTabs: readonly PageId[] = ["server", "storage", "network"];

export function pageById(id: PageId): Page {
  const page = pages.find((p) => p.id === id);
  if (!page) throw new Error(`Unknown page ${id}`);
  return page;
}

// A customer (a site owner) sees Home, Websites with each website's tabs
// (all but Terminal),
// Email, and Account (plan, "Panel ka dhancha"); so does an admin viewing
// the panel as a customer. The server decides what a customer may do; this only shapes
// the menu and keeps admin pages out of the way. Admins see Account too. A
// reseller is a customer with customers of its own (the session says so), and
// has Customers as well.
export type MenuRole = "admin" | "customer" | "reseller";

export function customerPage(p: Page): boolean {
  if (p.id === "site-terminal") return false;
  return p.id === "home" || p.id === "websites" || p.id === "files" || p.id === "email" || p.id === "account" || p.id === "setup" || p.id === "sign-in" || p.path.startsWith("/websites/sites/");
}

// Whether this role has the page at all. A reseller has New website and the
// progress of its websites; the pages say so when an admin does not let it
// make any.
export function opensFor(p: Page, role: MenuRole): boolean {
  return role === "admin" || customerPage(p) || (role === "reseller" && (p.id === "customers" || p.id === "new-website" || p.id === "website-job"));
}

// makes: whether the viewer makes websites (makesWebsites in
// lib/auth-api.ts). Without it New website is not offered.
export function visiblePages(publicPreview: boolean, role: MenuRole = "admin", makes = role === "admin"): Page[] {
  return pages.filter((p) => !p.pattern && (p.audience === "both" || (publicPreview ? p.audience === "preview" : p.audience === "private"))
    && opensFor(p, role) && (p.id !== "new-website" || makes));
}

// The sidebar: the jobs, the older screens folded under More, and the
// Account entry for the foot.
export interface Menu { main: Page[]; more: Page[]; account?: Page }
// otherServers: whether another server is saved.
export function sidebarMenu(publicPreview: boolean, role: MenuRole = "admin", otherServers = false): Menu {
  const shown = visiblePages(publicPreview, role).filter((p) => (!p.menuFor || p.menuFor === (role === "admin" ? "admin" : "customer")) && (p.id !== "servers" || otherServers));
  return { main: shown.filter((p) => p.menu === "main"), more: shown.filter((p) => p.menu === "more"), account: shown.find((p) => p.menu === "account") };
}

// The admin's sidebar under its headings: each group with its main-menu
// pages, in the pages' order, empty groups left out. Pages with no group
// (Home) come first, under no heading.
export interface MenuSection { id: MenuGroupId | "top"; label: string; pages: Page[] }
export function sidebarSections(publicPreview: boolean, role: MenuRole = "admin", otherServers = false): MenuSection[] {
  const main = sidebarMenu(publicPreview, role, otherServers).main;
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
export const menuActions: Partial<Record<PageId, readonly PageId[]>> = { websites: ["new-website", "move-website"], customers: ["plans"], security: ["admins", "api-tokens"] };

export function sidebarActions(under: Page, publicPreview: boolean, role: MenuRole = "admin", makes = role === "admin"): Page[] {
  const shown = visiblePages(publicPreview, role, makes);
  return (menuActions[under.id] ?? []).flatMap((id) => shown.filter((p) => p.id === id));
}

// The sidebar entry a page lights, counting those jobs: New website lights
// itself, not Websites; API tokens itself, not Security.
export function litEntry(page: Page | undefined): PageId | undefined {
  if (page && Object.values(menuActions).some((ids) => ids?.includes(page.id))) return page.id;
  return menuEntry(page);
}

// The line under a page's heading for this reader: a customer's own where
// the page has one, the page's line otherwise.
export function pageSubtitle(page: Page, role: MenuRole = "admin"): string {
  return role !== "admin" && page.customerSubtitle !== undefined ? page.customerSubtitle : page.subtitle;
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
