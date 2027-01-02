import { Activity, Archive, ArrowRightLeft, Ban, ChartColumn, CircleArrowUp, CirclePause, Clock, Code, Container, Copy, Cpu, Database, ExternalLink, FileWarning, Folder, FolderLock, Forward, Gauge, GitBranch, Globe, KeyRound, LayoutDashboard, LockKeyhole, MailCheck, Mails, Network, Package, ScanSearch, ScrollText, SlidersHorizontal, SquareTerminal, StickyNote, TableProperties, UserRound, Users } from "lucide-react";
import type { LucideIcon } from "lucide-react";
import type { SiteTabId } from "../lib/site-page";

// A sentence kept as data; it is translated where it is drawn (lib/i18n.ts).
const msg = <Text extends string>(text: Text): Text => text;

// A website's tools, by the names people look for. One list drives the tools
// on a website panel's Overview (websiteToolGroups), the filter at the top
// of its menu, and the search that finds a tool by its name or by the words
// people use for it ("ftp" finds File manager, "ssl" finds HTTPS
// certificate). Each tool opens one place for one website: a page of its
// panel or a part of one, the website itself, WordPress's own admin, or the
// login's Account. Only tools this panel really has are listed; a tool a
// customer's session may not open is the caller's to leave out
// (customer-routes.json, through site-page.ts's needs).

export type ToolGroupId = "files" | "domains" | "email" | "databases" | "software" | "statistics" | "host" | "website" | "account";

// In the order the Overview shows them. A tool is also found by its group's name.
export const toolGroups: readonly { id: ToolGroupId; label: string }[] = [
  { id: "files", label: msg("Files and backups") },
  { id: "domains", label: msg("Domains and SSL") },
  { id: "email", label: msg("Email") },
  { id: "databases", label: msg("Databases") },
  { id: "software", label: msg("Software and scripts") },
  { id: "statistics", label: msg("Statistics and logs") },
  // What only an admin does to a website: its plan, its limits, a note of it.
  { id: "host", label: msg("For you as the host") },
  { id: "website", label: msg("Website") },
  { id: "account", label: msg("Your login") },
];

// A tab tool may open one part of its page: section is that part's id on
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
  // Only an admin in its own view has it: a customer's login does not have
  // the part it opens (a website's PHP version and Limits on Settings).
  adminOnly?: true;
  // Only a login that makes websites has it: an admin's, and a reseller's that
  // an admin lets (makesWebsites in lib/auth-api.ts).
  makers?: true;
  // Only websites of this type have it.
  kind?: "wordpress" | "php";
  // Its part of the page is there only while the website runs.
  activeOnly?: true;
  // The server has this reading of its own (Health, Storage), which an admin
  // who types only the word looks for first.
  serverToo?: true;
  // The plan's tool it belongs to (planTools in lib/plans-api.ts): a plan that
  // leaves it out takes this one from the website's customers.
  plan?: string;
  // Found by search only: the Overview has it as a button, or is the page itself.
  searchOnly?: true;
}

// The parts of a website's pages that a tool opens: each is the id of the
// part on its page. Those with a constant of their own elsewhere are held
// equal by palette.test.mjs: PHP settings (websites/PhpSettingsSection.tsx
// phpSettingsAnchor), Limits (lib/site-limits.ts limitsAnchor), Deploy from
// Git (websites/SiteGit.tsx gitAnchor), App in a container
// (ContainerSection.tsx containerAnchor), SFTP access (SiteFiles.tsx sftpAnchor).
export const phpSettingsSection = "php-settings";
export const limitsSection = "limits";
export const gitSection = "git";
export const containerSection = "container";
export const sftpSection = "sftp-access";
export const noteSection = "note";

const tab = (id: SiteTabId, section?: string): ToolTarget => ({ kind: "tab", tab: id, ...(section ? { section } : {}) });

export const websiteTools: readonly Tool[] = [
  { id: "files", label: msg("File manager"), description: "Upload, edit and delete files.", group: "files", icon: Folder, keywords: "files upload edit download public_html ftp sftp", target: tab("files"), plan: "files" },
  { id: "sftp", label: msg("SFTP access"), description: "Copy files with a program such as FileZilla.", group: "files", icon: KeyRound, keywords: "sftp ftp filezilla ssh key winscp cyberduck", target: tab("files", sftpSection), plan: "files" },
  { id: "git", label: msg("Deploy from Git"), description: "Put the files of a Git repository on the website.", group: "files", icon: GitBranch, keywords: "git github gitlab bitbucket repository branch push deploy key", target: tab("files", gitSection), plan: "git" },
  { id: "backups", label: msg("Backups"), description: "Get an earlier version back, or download a copy.", group: "files", icon: Archive, keywords: "backup restore download snapshot", target: tab("backups"), plan: "backups" },

  { id: "domains", label: msg("Domains"), description: "The website's domain and its other names.", group: "domains", icon: Globe, keywords: "domain alias addon parked subdomain", target: tab("domains", "domain-list") },
  { id: "redirects", label: msg("Redirects"), description: "Send visitors from one address to another.", group: "domains", icon: ArrowRightLeft, keywords: "redirect 301 302 forward address", target: tab("domains", "redirects"), plan: "domains" },
  { id: "certificate", label: msg("HTTPS certificate"), description: "Whether browsers open the website without a warning.", group: "domains", icon: LockKeyhole, keywords: "ssl https certificate tls lets encrypt force secure", target: tab("domains", "certificate") },
  { id: "dns", label: msg("DNS records"), description: "Where the domain's names point.", group: "domains", icon: Network, keywords: "dns zone editor records a mx txt cname nameserver dnssec", target: tab("domains", "dns"), plan: "dns" },
  { id: "protected-folders", label: msg("Protected folders"), description: "Ask visitors of a folder for a user name and a password.", group: "domains", icon: FolderLock, keywords: "password protect folder directory privacy htpasswd htaccess basic auth private members lock", target: tab("protection", "protected-folders"), plan: "domains" },
  { id: "blocked-addresses", label: msg("Blocked addresses"), description: "Keep visitors from an IP address or network out.", group: "domains", icon: Ban, keywords: "ip blocker block deny ban address network range cidr hacker bot firewall", target: tab("protection", "blocked-addresses"), plan: "domains" },
  { id: "malware-scan", label: msg("Malware scan"), description: "Look for harmful files, and move them to a quarantine.", group: "domains", icon: ScanSearch, keywords: "malware virus scan scanner clamav antivirus infected hacked quarantine security", target: tab("protection", "malware-scan"), plan: "domains", serverToo: true },

  { id: "mailboxes", label: msg("Mailboxes"), description: "Make a mailbox, set its password or an automatic reply.", group: "email", icon: Mails, keywords: "email mail mailbox account webmail inbox imap smtp roundcube autoresponder automatic reply vacation away out of office spam filter junk", target: tab("email", "email-mailboxes"), plan: "email" },
  { id: "forwarders", label: msg("Forwarders"), description: "Pass mail on to another address.", group: "email", icon: Forward, keywords: "email forward forwarder catch-all default address", target: tab("email", "email-forwarders"), plan: "email" },
  { id: "mail-records", label: msg("Mail DNS records"), description: "What makes your mail arrive and be trusted.", group: "email", icon: MailCheck, keywords: "email mx spf dkim dmarc deliverability spam", target: tab("email", "email-records"), plan: "email" },

  { id: "databases", label: msg("Databases"), description: "Make, size up and delete databases.", group: "databases", icon: Database, keywords: "mysql mariadb sql database download export dump", target: tab("databases"), plan: "databases" },
  { id: "database-users", label: msg("Database users"), description: "The names and passwords programs connect with.", group: "databases", icon: Users, keywords: "mysql mariadb database user password", target: tab("databases", "database-users"), plan: "databases" },
  { id: "phpmyadmin", label: msg("phpMyAdmin"), description: "See and change the tables of a database.", group: "databases", icon: TableProperties, keywords: "phpmyadmin sql tables import export query", target: tab("databases", "database-list"), plan: "databases" },

  { id: "wordpress-admin", label: msg("WordPress admin"), description: "Sign in to WordPress's own dashboard.", group: "software", icon: Gauge, keywords: "wp-admin wp admin dashboard plugins themes posts", target: { kind: "wordpress-admin" }, searchOnly: true },
  { id: "wordpress-updates", label: msg("WordPress updates"), description: "Update WordPress, its plugins and its themes.", group: "software", icon: CircleArrowUp, keywords: "wordpress update plugin theme core version", target: tab("overview", "wordpress-updates"), plan: "wordpress_updates", activeOnly: true, kind: "wordpress", serverToo: true },
  { id: "test-copy", label: msg("Test copy"), description: "Try a change on a second website before your visitors see it.", group: "software", icon: Copy, keywords: "staging clone duplicate copy test try sandbox development wordpress", target: tab("overview", "test-copy"), makers: true, activeOnly: true, kind: "wordpress" },
  { id: "php-version", label: msg("PHP version"), description: "Change the PHP version the website runs.", group: "software", icon: Code, keywords: "php version change upgrade downgrade install multiphp", target: tab("settings", "php-version"), adminOnly: true },
  { id: "php-settings", label: msg("PHP settings"), description: "The limits PHP applies to each request to the website.", group: "software", icon: SlidersHorizontal,
    keywords: "php.ini ini memory_limit upload_max_filesize post_max_size max_execution_time max_input_time max_input_vars upload size largest upload memory per request run time timeout form fields",
    target: tab("settings", phpSettingsSection) },
  { id: "container", label: msg("App in a container"), description: "Show a program from a container image on the website's domain.", group: "software", icon: Container, keywords: "container docker podman image node nodejs python go golang ruby java app port environment variables", target: tab("settings", containerSection), adminOnly: true, kind: "php" },

  { id: "usage-history", label: msg("Disk and traffic"), description: "What the website sent and stored, day by day and month by month.", group: "statistics", icon: ChartColumn, keywords: "bandwidth traffic transfer disk usage history statistics monthly daily graph chart growth", target: tab("overview", "disk-traffic"), serverToo: true },
  { id: "resource-use", label: msg("CPU and memory"), description: "What the website used over the last day and week.", group: "statistics", icon: Activity, keywords: "cpu memory ram load usage resource processes graph chart", target: tab("overview", "cpu-memory"), serverToo: true },
  { id: "logs", label: msg("Access log"), description: "Who visited, and which pages.", group: "statistics", icon: ScrollText, keywords: "logs access log visitors raw traffic", target: tab("logs", "access-log"), plan: "logs" },
  { id: "error-log", label: msg("Error log"), description: "What went wrong, in the server's words.", group: "statistics", icon: FileWarning, keywords: "logs error log errors 500 php warning fatal", target: tab("logs", "error-log"), plan: "logs" },

  { id: "cron", label: msg("Cron jobs"), description: "Commands the server runs on a schedule.", group: "software", icon: Clock, keywords: "cron schedule scheduled task job crontab", target: tab("cron"), plan: "cron" },
  { id: "terminal", label: msg("Terminal"), description: "A command line as the website's own user.", group: "software", icon: SquareTerminal, keywords: "terminal shell ssh command line console bash wp-cli composer", target: tab("terminal"), adminOnly: true },

  { id: "plan", label: msg("Plan and disk space"), description: "Which plan the website is on, and how much disk it may use.", group: "host", icon: Package, keywords: "plan package quota disk space size upgrade", target: tab("settings", "plan"), adminOnly: true, serverToo: true },
  { id: "limits", label: msg("Limits"), description: "How many processes, how much memory and CPU, and how much disk speed the website may use.", group: "host", icon: Cpu, keywords: "limit resources processes memory ram cpu disk speed io iops", target: tab("settings", limitsSection), adminOnly: true },
  { id: "note", label: msg("Note"), description: "What you want to remember about the website. Its customer never sees it.", group: "host", icon: StickyNote, keywords: "note notes remember reminder comment memo write down", target: tab("settings", noteSection), adminOnly: true },
  { id: "suspend", label: msg("Suspend or delete"), description: "Take the website offline, or remove it.", group: "host", icon: CirclePause, keywords: "suspend unsuspend resume terminate delete remove account", target: tab("settings", "suspend-or-delete"), adminOnly: true },

  { id: "visit", label: msg("Visit website"), description: "Open the website as its visitors see it.", group: "website", icon: ExternalLink, keywords: "open view site browse", target: { kind: "visit" }, searchOnly: true },
  { id: "overview", label: msg("Overview"), description: "State, disk space, traffic and every tool.", group: "website", icon: LayoutDashboard, keywords: "status usage disk space quota traffic bandwidth limits statistics", target: tab("overview"), searchOnly: true },
  { id: "account", label: msg("Password and security"), description: "Your password, authenticator app and passkeys.", group: "account", icon: UserRound, keywords: "password two-factor 2fa authenticator passkey login sign in", target: { kind: "account" } },
];

// The tools a customer's search finds.
export const customerSearchTools: readonly Tool[] = websiteTools.filter((tool) => !tool.adminOnly);

// The tools the admin's search finds for each website, by name ("ssl" finds
// "shop.example.com › HTTPS certificate"). The website itself and
// WordPress's admin open outside the panel, and Password and security is a
// customer's own, so they are not here.
export const adminWebsiteTools: readonly Tool[] = websiteTools.filter((tool) => tool.target.kind === "tab");

// What the admin's search finds a website's tool by: its name and the words
// people use for it, not its line ("website" is in every line).
export function toolNameWords(tool: Tool): string {
  return `${tool.label} ${tool.keywords}`;
}

// A page's address segment, for the admin's search, which has no session
// rules to read it from: the page's id, and "" for Overview, the website's
// own address. site-page.ts siteTab(tab).segment is the source (a test holds
// the two equal).
export function tabSegment(tab: SiteTabId): string {
  return tab === "overview" ? "" : tab;
}

// The website a tool opens: its page's id, its type, and for Visit website
// and WordPress admin its own addresses (admin_url is empty for a PHP website).
export interface ToolSite { account_id: string; kind: string; url: string; admin_url: string }

// Where a tool goes for one website, or undefined where it has no place
// (WordPress admin on a PHP website). A page's address is the website's
// address and the page's segment, as site-page.ts names it; the part of the
// page (toolSection) is the address's hash.
export function toolHref(tool: Tool, site: ToolSite, segment: (tab: SiteTabId) => string): string | undefined {
  // Only a PHP website can show an app in a container (WebsitesPage.tsx).
  if (tool.kind && tool.kind !== site.kind) return undefined;
  const base = `/websites/sites/${site.account_id}`;
  switch (tool.target.kind) {
    case "visit":
      return site.url || undefined;
    case "wordpress-admin":
      return site.kind === "wordpress" && site.admin_url ? site.admin_url : undefined;
    case "account":
      return "/account";
    case "tab": {
      const part = segment(tool.target.tab);
      return part ? `${base}/${part}` : base;
    }
  }
}

// The part of its page a tool opens, if it names one.
export function toolSection(tool: Tool): string | undefined {
  return tool.target.kind === "tab" ? tool.target.section : undefined;
}

// Whether a tool leaves the panel (opens in a new tab): the website itself
// and WordPress's admin.
export function toolExternal(tool: Tool): boolean {
  return tool.target.kind === "visit" || tool.target.kind === "wordpress-admin";
}

// What a tool is searched by: its label, its line and its keywords. Not its
// heading: "backup" would find everything under "Files and backups".
export function toolSearchText(tool: Tool): string {
  return `${tool.label} ${tool.description} ${tool.keywords}`;
}

// ---- The tools on a website's Overview -------------------------------------------
//
// Pure, so the rules are tested without a browser (customer-tools.test.mjs).

// The website, with its state: a partly deleted website has no hosting
// account left, so it has no tools.
export interface ToolListSite extends ToolSite { state: string }

export interface ToolTile { tool: Tool; href: string; section?: string; external: boolean }
export interface ToolTileGroup { id: ToolGroupId; label: string; tiles: ToolTile[] }

export interface ToolListInput {
  site: ToolListSite;
  // An admin in its own view: it has the adminOnly tools, and its own login
  // is not one of the website's tools.
  admin: boolean;
  // Whether this login makes websites (the makers tools).
  makes?: boolean;
  // viewer.can: whether this login may use a route of the server's customer table.
  can: (route: string) => boolean;
  // Whether this login has the page, as the website panel's menu lists it
  // (website-view.ts websiteSections) and by the routes the page reads.
  opensTab: (tab: SiteTabId) => boolean;
  // The routes Account reads (pages.ts); without them it is left out.
  accountNeeds: readonly string[];
  // A page's address segment (site-page.ts siteTab(tab).segment).
  segment: (tab: SiteTabId) => string;
  // What the website's plan leaves out for this login (toolsOffFor in
  // site-page.ts).
  toolsOff?: readonly string[];
}

// Whether the website's plan leaves the tool out.
export const leftOut = (tool: Tool, toolsOff: readonly string[] = []): boolean => tool.plan !== undefined && toolsOff.includes(tool.plan);

// The tools this login can open for this website, in websiteTools' order.
export function websiteToolTiles(input: ToolListInput): ToolTile[] {
  const opens = (tool: Tool): boolean => {
    if (tool.searchOnly || (tool.adminOnly && !input.admin) || (tool.makers && !input.makes) || leftOut(tool, input.toolsOff)) return false;
    if (tool.target.kind === "account") return !input.admin && input.accountNeeds.every(input.can);
    if (input.site.state === "partly_deleted" || (tool.activeOnly && input.site.state !== "active")) return false;
    return tool.target.kind !== "tab" || input.opensTab(tool.target.tab);
  };
  return websiteTools.flatMap((tool): ToolTile[] => {
    const href = opens(tool) ? toolHref(tool, input.site, input.segment) : undefined;
    const section = toolSection(tool);
    return href ? [{ tool, href, external: toolExternal(tool), ...(section ? { section } : {}) }] : [];
  });
}

// The same under their headings, a heading with no tools left out.
export function websiteToolGroups(input: ToolListInput): ToolTileGroup[] {
  const tiles = websiteToolTiles(input);
  return toolGroups.map((group) => ({ id: group.id, label: group.label, tiles: tiles.filter((tile) => tile.tool.group === group.id) })).filter((group) => group.tiles.length > 0);
}

// ---- The admin's Settings, by its parts -------------------------------------------
//
// Search also opens Settings at one of its sections ("webhook" finds
// Settings › Alerts and Settings › Tell other programs). The list is here, beside the customer's tools, so
// palette.ts reads it from the one module it already imports; the page's
// own rules for it (which sections a viewer gets, the address, the jump)
// are lib/settings-sections.ts. `id` is the section element's id and the
// address's hash (/settings#alerts), `heading` its heading's id.

export type SettingsSectionId = "your-business" | "brand" | "customer-notice" | "status-page" | "alerts" | "tell-programs" | "ai-help" | "ai-assistants" | "customers-php" | "terminals" | "panel-address" | "ai-spending" | "other-settings";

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
  { id: "your-business", label: msg("Your business"), heading: "your-business-heading", keywords: "host name support email phone contact page help what customers see" },
  { id: "brand", label: msg("Brand customers see"), heading: "brand-heading", keywords: "white label logo name colour color theme branding support link own brand", needs: "GET /api/v1/brand/server" },
  { id: "customer-notice", label: msg("Notice to customers"), heading: "customer-notice-heading", keywords: "message all customers announcement maintenance holiday banner email all users tell everyone", needs: "POST /api/v1/customer-notice" },
  { id: "status-page", label: msg("Status page"), heading: "status-page-heading", keywords: "uptime outage incident problem down maintenance public services work is it down", needs: "GET /api/v1/status-page/settings" },
  { id: "alerts", label: msg("Alerts"), heading: "alerts-heading", keywords: "alert webhook notifications notify messages server checks email smtp outgoing mail", needs: "GET /api/v1/alerts" },
  { id: "tell-programs", label: msg("Tell other programs"), heading: "tell-programs-heading", keywords: "webhook webhooks events event notify program billing chat automation integration signature secret", needs: "GET /api/v1/webhooks" },
  { id: "ai-help", label: msg("AI help"), heading: "ai-help-heading", keywords: "ai help explain error log claude anthropic model", needs: "GET /api/v1/ai-help" },
  { id: "ai-assistants", label: msg("AI assistants"), heading: "ai-assistants-heading", keywords: "mcp ai assistant connect claude cursor model context protocol", needs: "GET /api/v1/mcp" },
  { id: "customers-php", label: msg("What customers may change"), heading: "customers-php-heading", keywords: "customers' php settings allow highest", needs: "GET /api/v1/websites/php-limits" },
  { id: "terminals", label: msg("Terminals on websites"), heading: "terminals-heading", keywords: "terminal shell ssh command line allow turn on", needs: "GET /api/v1/websites/terminals" },
  { id: "panel-address", label: msg("Panel address"), heading: "panel-address-heading", keywords: "panel address host name domain https lets encrypt port 8443 url", needs: "GET /api/v1/settings/panel-address" },
  { id: "ai-spending", label: msg("AI spending"), heading: "ai-spending-heading", keywords: "ai budget monthly limit cost paid" },
  { id: "other-settings", label: msg("Other settings"), heading: "other-settings-heading", keywords: "more settings elsewhere" },
];
