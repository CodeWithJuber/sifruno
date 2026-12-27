import { Archive, Clock, Code, Container, Cpu, Database, ExternalLink, Folder, Gauge, GitBranch, Globe, LayoutDashboard, ScrollText, SlidersHorizontal, SquareTerminal, UserRound } from "lucide-react";
import type { LucideIcon } from "lucide-react";
import type { SiteTabId } from "../lib/site-page";

// A customer's tools, in groups, as cPanel's Home lists its own: one list
// drives the customer Home's grid and the search that finds a tool by its
// name or by the words people use for it ("ftp" finds File manager, "ssl"
// finds Domains and SSL). Each tool opens one place for one website: a tab
// of its page, the website itself, WordPress's own admin, or the login's
// Account. Only tools this panel really has are listed; a tool a customer's
// session may not open is the caller's to leave out (customer-routes.json,
// through site-page.ts's needs). Below them: the parts of a website's
// Settings tab that search also finds (websiteSettingsTools), and the
// admin's list of a website's tools (adminWebsiteTools).

export type ToolGroupId = "website" | "files" | "databases" | "domains" | "backups" | "advanced" | "account";

// The groups in the order the Home shows them.
export const toolGroups: readonly { id: ToolGroupId; label: string }[] = [
  { id: "website", label: "Website" },
  { id: "files", label: "Files" },
  { id: "databases", label: "Databases" },
  { id: "domains", label: "Domains and SSL" },
  { id: "backups", label: "Backups" },
  { id: "advanced", label: "Advanced" },
  { id: "account", label: "Your login" },
];

// A tab tool may open one part of its tab: section is that part's id on
// the page and the address's hash (/websites/sites/…/settings#limits).
export type ToolTarget =
  | { kind: "tab"; tab: SiteTabId; section?: string }
  | { kind: "visit" }
  | { kind: "wordpress-admin" }
  | { kind: "account" };

export interface Tool {
  id: string;
  label: string;
  // One short line under the label: what the tool is for.
  description: string;
  group: ToolGroupId;
  icon: LucideIcon;
  // Other words people search for this tool with.
  keywords: string;
  target: ToolTarget;
  // Only an admin's search lists it: a customer's login does not have the
  // part it opens (a website's PHP version and Limits on its Settings tab).
  adminOnly?: true;
}

export const customerTools: readonly Tool[] = [
  { id: "visit", label: "Visit website", description: "Open the website as its visitors see it.", group: "website", icon: ExternalLink, keywords: "open view site browse", target: { kind: "visit" } },
  { id: "wordpress-admin", label: "WordPress admin", description: "Sign in to WordPress's own dashboard.", group: "website", icon: Gauge, keywords: "wp-admin wp admin dashboard plugins themes posts", target: { kind: "wordpress-admin" } },
  { id: "overview", label: "Overview", description: "The website's state, disk space, traffic and limits.", group: "website", icon: LayoutDashboard, keywords: "status usage disk space quota traffic bandwidth limits", target: { kind: "tab", tab: "overview" } },
  { id: "files", label: "File manager", description: "Upload, edit and remove the website's files.", group: "files", icon: Folder, keywords: "files upload edit download public_html ftp sftp", target: { kind: "tab", tab: "files" } },
  { id: "databases", label: "Databases", description: "The website's databases, their users, and phpMyAdmin.", group: "databases", icon: Database, keywords: "mysql mariadb phpmyadmin sql database user", target: { kind: "tab", tab: "databases" } },
  { id: "domains", label: "Domains and SSL", description: "The website's domains, redirects and HTTPS certificate.", group: "domains", icon: Globe, keywords: "domain alias addon parked redirect ssl https certificate tls dns", target: { kind: "tab", tab: "domains" } },
  { id: "backups", label: "Backups", description: "The website's backups, and restoring one.", group: "backups", icon: Archive, keywords: "backup restore download snapshot", target: { kind: "tab", tab: "backups" } },
  { id: "cron", label: "Cron jobs", description: "Commands the server runs on a schedule.", group: "advanced", icon: Clock, keywords: "cron schedule scheduled task job crontab", target: { kind: "tab", tab: "cron" } },
  { id: "logs", label: "Logs", description: "The website's visitor and error logs.", group: "advanced", icon: ScrollText, keywords: "error log access log visitors 500 errors", target: { kind: "tab", tab: "logs" } },
  { id: "account", label: "Password and security", description: "Your password, authenticator app and passkeys.", group: "account", icon: UserRound, keywords: "password two-factor 2fa authenticator passkey login sign in", target: { kind: "account" } },
];

// ---- Parts of a website's page ------------------------------------------------------
//
// Search also opens a website's Settings tab at one of its parts, as it opens
// the panel's Settings at one of its sections: "upload size" finds the
// website's PHP settings. Found by search only; the customer's Home shows no
// tile for them. section is the part's id on the tab: PHP settings is
// websites/PhpSettingsSection.tsx phpSettingsAnchor, Limits is
// lib/site-limits.ts limitsAnchor (palette.test.mjs holds them equal). Deploy
// from Git is a part of the Files tab, websites/SiteGit.tsx gitAnchor. PHP
// version is the tab's first part, so it opens the tab's top. Terminal is an
// admin's own tab, so it is here and not among the customer's tools. A customer's
// Settings tab shows its PHP settings, which it may change as far as an
// admin allows; the PHP version and the limits are an admin's to change.
export const phpSettingsSection = "php-settings";
export const limitsSection = "limits";
export const gitSection = "git";
export const containerSection = "container";

export const websiteSettingsTools: readonly Tool[] = [
  { id: "terminal", label: "Terminal", description: "A command line as the website's own user.", group: "advanced", icon: SquareTerminal, keywords: "terminal shell ssh command line console bash wp-cli composer", target: { kind: "tab", tab: "terminal" }, adminOnly: true },
  { id: "git", label: "Deploy from Git", description: "Put the files of a Git repository on the website.", group: "files", icon: GitBranch, keywords: "git github gitlab bitbucket repository branch push deploy key", target: { kind: "tab", tab: "files", section: gitSection } },
  { id: "php-version", label: "PHP version", description: "Change the PHP version the website runs.", group: "advanced", icon: Code, keywords: "php version change upgrade downgrade install", target: { kind: "tab", tab: "settings" }, adminOnly: true },
  { id: "php-settings", label: "PHP settings", description: "The limits PHP applies to each request to the website.", group: "advanced", icon: SlidersHorizontal,
    keywords: "php.ini ini memory_limit upload_max_filesize post_max_size max_execution_time max_input_time max_input_vars upload size largest upload memory per request run time timeout form fields",
    target: { kind: "tab", tab: "settings", section: phpSettingsSection } },
  { id: "container", label: "App in a container", description: "Show a program from a container image on the website's domain.", group: "advanced", icon: Container, keywords: "container docker podman image node nodejs python go golang ruby java app port environment variables", target: { kind: "tab", tab: "settings", section: containerSection }, adminOnly: true },
  { id: "limits", label: "Limits", description: "How many processes, how much memory and CPU, and how much disk speed the website may use.", group: "advanced", icon: Cpu, keywords: "limit resources processes memory ram cpu disk speed io iops", target: { kind: "tab", tab: "settings", section: limitsSection }, adminOnly: true },
];

// The tools a customer's search finds: its Home's tools, then the parts of
// a website's Settings tab its login has.
export const customerSearchTools: readonly Tool[] = [...customerTools, ...websiteSettingsTools.filter((tool) => !tool.adminOnly)];

// The tools the admin's search finds for each website, by name ("ssl" finds
// "shop.example.com › Domains and SSL"): its page's tabs and the parts of its
// Settings tab. The website itself and WordPress's admin open outside the
// panel, and Password and security is a customer's own, so they are not here.
export const adminWebsiteTools: readonly Tool[] = [...customerTools.filter((tool) => tool.target.kind === "tab"), ...websiteSettingsTools];

// What the admin's search finds a website's tool by: its name and the words
// people use for it, not its line ("website" is in every line).
export function toolNameWords(tool: Tool): string {
  return `${tool.label} ${tool.keywords}`;
}

// A tab's address segment, for the admin's search, which has no session
// rules to read it from: the tab's id, and "" for Overview, the website's
// own address. site-page.ts siteTab(tab).segment is the source (a test holds
// the two equal).
export function tabSegment(tab: SiteTabId): string {
  return tab === "overview" ? "" : tab;
}

// The website a tool opens: its page's id, and for Visit website and
// WordPress admin its own addresses (admin_url is empty for a PHP website).
export interface ToolSite { account_id: string; kind: string; url: string; admin_url: string }

// Where a tool goes for one website, or undefined where it has no place
// (WordPress admin on a PHP website). A tab's address is the website page's
// address and the tab's segment, as site-page.ts names it.
export function toolHref(tool: Tool, site: ToolSite, segment: (tab: SiteTabId) => string): string | undefined {
  const base = `/websites/sites/${site.account_id}`;
  switch (tool.target.kind) {
    case "visit":
      return site.url || undefined;
    case "wordpress-admin":
      return site.kind === "wordpress" && site.admin_url ? site.admin_url : undefined;
    case "account":
      return "/account";
    case "tab": {
      // Only a PHP website can show an app in a container (WebsitesPage.tsx).
      if (tool.target.section === containerSection && site.kind !== "php") return undefined;
      const part = segment(tool.target.tab);
      return part ? `${base}/${part}` : base;
    }
  }
}

// Whether a tool leaves the panel (opens in a new tab): the website itself
// and WordPress's admin.
export function toolExternal(tool: Tool): boolean {
  return tool.target.kind === "visit" || tool.target.kind === "wordpress-admin";
}

// What a tool is searched by: its label, its group's label, its line and
// its keywords.
export function toolSearchText(tool: Tool): string {
  const group = toolGroups.find((g) => g.id === tool.group)?.label ?? "";
  return `${tool.label} ${group} ${tool.description} ${tool.keywords}`;
}

// ---- The customer Home's tool grid ----------------------------------------------
//
// The grid of a customer's Home: its tools in their groups for one website,
// each with where it goes, filtered by what is typed in "Search your tools".
// Pure, so the rules are tested without a browser (customer-tools.test.mjs).

// Whether a tool matches what is typed: every typed word appears in its
// search text, a plural also as its singular ("backups" finds "backup"), in
// any order. The same rule as the command palette's (palette.ts paletteMatch).
export function toolMatch(tool: Tool, query: string): boolean {
  const text = toolSearchText(tool).toLowerCase();
  return query.toLowerCase().split(/\s+/).filter(Boolean).every((word) => text.includes(word) || (word.length > 3 && word.endsWith("s") && text.includes(word.slice(0, -1))));
}

// The website the tiles open, with its state: the website itself and
// WordPress's admin are offered only while it runs, and a partly deleted
// website (no hosting account left) only has its Overview.
export interface ToolGridSite extends ToolSite { state: string }

export interface ToolTile { tool: Tool; href: string; external: boolean }
export interface ToolGroupTiles { id: ToolGroupId; label: string; tiles: ToolTile[] }

export interface ToolGridInput {
  site: ToolGridSite;
  // viewer.can: whether this login may use a route of the server's customer table.
  can: (route: string) => boolean;
  // The routes each place reads to show itself: a tab's (site-page.ts
  // siteTab(tab).needs) and Account's (pages.ts). A tool whose place needs a
  // route this login may not use is left out.
  tabNeeds: (tab: SiteTabId) => readonly string[];
  accountNeeds: readonly string[];
  // A tab's address segment (site-page.ts siteTab(tab).segment).
  segment: (tab: SiteTabId) => string;
  // What is typed in the search box; empty shows every tool.
  query?: string;
}

// The groups in toolGroups' order, each with the tools this login can open
// for this website that match the search. Groups left empty are left out.
export function customerToolGrid(input: ToolGridInput): ToolGroupTiles[] {
  const running = input.site.state === "active";
  const gone = input.site.state === "partly_deleted";
  const opens = (tool: Tool): boolean => {
    switch (tool.target.kind) {
      case "visit":
      case "wordpress-admin":
        return running;
      case "account":
        return input.accountNeeds.every(input.can);
      case "tab":
        return (!gone || tool.target.tab === "overview") && input.tabNeeds(tool.target.tab).every(input.can);
    }
  };
  const query = input.query ?? "";
  return toolGroups.map((group) => ({
    id: group.id,
    label: group.label,
    tiles: customerTools.flatMap((tool): ToolTile[] => {
      if (tool.group !== group.id || !opens(tool) || !toolMatch(tool, query)) return [];
      const href = toolHref(tool, input.site, input.segment);
      return href ? [{ tool, href, external: toolExternal(tool) }] : [];
    }),
  })).filter((group) => group.tiles.length > 0);
}

// ---- The website the tools open ---------------------------------------------------
//
// With several websites, the customer picks the one the tiles open by its
// card; this browser remembers the pick for each login.

// Home shows at most this many website cards, then "All websites (N)".
export const cardLimit = 3;

// The browser storage key of a login's pick.
export function workingSiteKey(username: string): string {
  return `sifruno-home-website:${username}`;
}

// The website the tools open: the remembered one while the login still has
// it, otherwise the first in the list.
export function pickWorkingSite(ids: readonly string[], stored: string | null | undefined): string | undefined {
  return stored && ids.includes(stored) ? stored : ids[0];
}

// The cards Home shows: the first cardLimit websites in the list's order,
// with the picked one in the last place when it would fall outside them, so
// the website the tools open always has its card.
export function shownCards<T extends { id: string }>(sites: readonly T[], picked: string | undefined, limit: number = cardLimit): T[] {
  const first = sites.slice(0, limit);
  if (sites.length <= limit || !picked || first.some((s) => s.id === picked)) return first;
  const pick = sites.find((s) => s.id === picked);
  return pick ? [...sites.slice(0, limit - 1), pick] : first;
}

// ---- The admin's Settings, by its parts -------------------------------------------
//
// Search also opens Settings at one of its sections ("webhook" finds
// Settings › Alerts). The list is here, beside the customer's tools, so
// palette.ts reads it from the one module it already imports; the page's
// own rules for it (which sections a viewer gets, the address, the jump)
// are lib/settings-sections.ts. `id` is the section element's id and the
// address's hash (/settings#alerts), `heading` its heading's id.

export type SettingsSectionId = "your-business" | "alerts" | "ai-help" | "customers-php" | "terminals" | "panel-address" | "ai-spending" | "other-settings";

export interface SettingsSection {
  id: SettingsSectionId;
  label: string;
  heading: string;
  // Other words people search for it with. Only words for this section: an
  // entry here is listed ahead of the pages, so "disk" or "password" must
  // still find Storage and Account first.
  keywords: string;
  // The route the section reads to show itself; a viewer that may not use
  // it does not get the section (Alerts draws nothing then).
  needs?: string;
}

export const settingsSections: readonly SettingsSection[] = [
  { id: "your-business", label: "Your business", heading: "your-business-heading", keywords: "host name support email phone contact page help what customers see" },
  { id: "alerts", label: "Alerts", heading: "alerts-heading", keywords: "alert webhook notifications notify messages server checks email smtp outgoing mail", needs: "GET /api/v1/alerts" },
  { id: "ai-help", label: "AI help", heading: "ai-help-heading", keywords: "ai help explain error log claude anthropic model", needs: "GET /api/v1/ai-help" },
  { id: "customers-php", label: "What customers may change", heading: "customers-php-heading", keywords: "customers' php settings allow highest", needs: "GET /api/v1/websites/php-limits" },
  { id: "terminals", label: "Terminals on websites", heading: "terminals-heading", keywords: "terminal shell ssh command line allow turn on", needs: "GET /api/v1/websites/terminals" },
  { id: "panel-address", label: "Panel address", heading: "panel-address-heading", keywords: "panel address host name domain https lets encrypt port 8443 url", needs: "GET /api/v1/settings/panel-address" },
  { id: "ai-spending", label: "AI spending", heading: "ai-spending-heading", keywords: "ai budget monthly limit cost paid" },
  { id: "other-settings", label: "Other settings", heading: "other-settings-heading", keywords: "more settings elsewhere" },
];
