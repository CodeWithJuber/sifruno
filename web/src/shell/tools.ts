import { Archive, Clock, Database, ExternalLink, Folder, Gauge, Globe, LayoutDashboard, ScrollText, UserRound } from "lucide-react";
import type { LucideIcon } from "lucide-react";
import type { SiteTabId } from "../lib/site-page";

// A customer's tools, in groups, as cPanel's Home lists its own: one list
// drives the customer Home's grid and the search that finds a tool by its
// name or by the words people use for it ("ftp" finds File manager, "ssl"
// finds Domains and SSL). Each tool opens one place for one website: a tab
// of its page, the website itself, WordPress's own admin, or the login's
// Account. Only tools this panel really has are listed; a tool a customer's
// session may not open is the caller's to leave out (customer-routes.json,
// through site-page.ts's needs).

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

export type ToolTarget =
  | { kind: "tab"; tab: SiteTabId }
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
