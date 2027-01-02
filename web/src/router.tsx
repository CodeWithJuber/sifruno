import { lazy } from "react";
import type { ReactNode } from "react";
import { createRootRoute, createRoute, createRouter } from "@tanstack/react-router";
import { StatusRoute } from "@/StatusRoute";
import { AccountView, ActivityView, AdminsView, ApiTokensView, FirewallView, CustomerSetupView, CustomerSignInView, NewPasswordView, CustomersView, CustomerView, BackupStorageView, CertificatesView, DnsView, MailQueueView, EmailView, FilesView, HomeView, NetworkView, NewWebsiteView, NotFoundView, SecurityView, ServicesView, SettingsView, ShellRendered, StorageView, UpdatesView, PlansView, RequestsView, WebsiteJobView, WebsitesView, WebsiteView, ServerLogsView, MoveJobView, MoveWebsiteView, ServersView } from "@/shell/views";

// Every page has its own URL, so back, reload and shared links work. The Go
// server already answers unknown extension-less paths with index.html.

const rootRoute = createRootRoute({ component: StatusRoute, notFoundComponent: NotFoundView });

const route = (path: string, component: () => ReactNode) =>
  createRoute({ getParentRoute: () => rootRoute, path, component });

// One setup job's progress. The id is in the address, so a reload keeps it.
const websiteJobRoute = createRoute({ getParentRoute: () => rootRoute, path: "/websites/jobs/$jobId", component: WebsiteJobRoute });
function WebsiteJobRoute() {
  const { jobId } = websiteJobRoute.useParams();
  return <WebsiteJobView jobId={jobId} />;
}

// One website move's progress, comparison and cutover, by its job's id.
const moveJobRoute = createRoute({ getParentRoute: () => rootRoute, path: "/websites/move/$jobId", component: MoveJobRoute });
function MoveJobRoute() {
  const { jobId } = moveJobRoute.useParams();
  return <MoveJobView jobId={jobId} />;
}

// One website's panel, by its hosting account's id: each of its pages is a
// child route at its own address, and the layout route's own address is its
// Overview.
const websiteRoute = createRoute({ getParentRoute: () => rootRoute, path: "/websites/sites/$accountId", component: WebsiteRoute });
function WebsiteRoute() {
  const { accountId } = websiteRoute.useParams();
  return <WebsiteView accountId={accountId} />;
}
const siteTab = (path: string, component: () => ReactNode) => createRoute({ getParentRoute: () => websiteRoute, path, component });
const SiteOverviewTab = lazy(() => import("@/WebsiteLayout").then((m) => ({ default: m.WebsiteOverviewTab })));
const SiteSettingsTab = lazy(() => import("@/WebsiteLayout").then((m) => ({ default: m.WebsiteSettingsTab })));
const SiteCronTab = lazy(() => import("@/WebsiteLayout").then((m) => ({ default: m.WebsiteCronTab })));
const SiteLogsTab = lazy(() => import("@/WebsiteLayout").then((m) => ({ default: m.WebsiteLogsTab })));
const SiteTerminalTab = lazy(() => import("@/WebsiteLayout").then((m) => ({ default: m.WebsiteTerminalTab })));
const siteOverviewRoute = siteTab("/", () => <SiteOverviewTab />);
const siteSettingsRoute = siteTab("settings", () => <SiteSettingsTab />);
const siteCronRoute = siteTab("cron", () => <SiteCronTab />);
const siteLogsRoute = siteTab("logs", () => <SiteLogsTab />);
const siteTerminalRoute = siteTab("terminal", () => <SiteTerminalTab />);

// The Databases page. Keyed by the id, so moving from one website to another
// starts fresh.
const SiteDatabases = lazy(() => import("@/SiteDatabases").then((m) => ({ default: m.SiteDatabases })));
const siteDatabasesRoute = createRoute({ getParentRoute: () => websiteRoute, path: "databases", component: SiteDatabasesRoute });
function SiteDatabasesRoute() {
  const { accountId } = siteDatabasesRoute.useParams();
  return <SiteDatabases key={accountId} accountId={accountId} />;
}

// The Backups page, keyed by the id like Databases.
const SiteBackups = lazy(() => import("@/SiteBackups").then((m) => ({ default: m.SiteBackups })));
const siteBackupsRoute = createRoute({ getParentRoute: () => websiteRoute, path: "backups", component: SiteBackupsRoute });
function SiteBackupsRoute() {
  const { accountId } = siteBackupsRoute.useParams();
  return <SiteBackups key={accountId} accountId={accountId} />;
}

// The Domains and SSL page: the site's other domains and its redirects.
const SiteDomains = lazy(() => import("@/SiteDomains").then((m) => ({ default: m.SiteDomains })));
const siteDomainsRoute = createRoute({ getParentRoute: () => websiteRoute, path: "domains", component: SiteDomainsRoute });
function SiteDomainsRoute() {
  const { accountId } = siteDomainsRoute.useParams();
  return <SiteDomains key={accountId} accountId={accountId} />;
}

// The Protection page: folders with a password, and blocked addresses.
const SiteProtection = lazy(() => import("@/SiteProtection").then((m) => ({ default: m.SiteProtection })));
const siteProtectionRoute = createRoute({ getParentRoute: () => websiteRoute, path: "protection", component: SiteProtectionRoute });
function SiteProtectionRoute() {
  const { accountId } = siteProtectionRoute.useParams();
  return <SiteProtection key={accountId} accountId={accountId} />;
}

// The Files page. The folder is in the address (?path=), so back, reload and
// shared links open the same folder.
const SiteFiles = lazy(() => import("@/SiteFiles").then((m) => ({ default: m.SiteFiles })));
const siteFilesRoute = createRoute({
  getParentRoute: () => websiteRoute, path: "files", component: SiteFilesRoute,
  // ?view=trash shows the website's trash, over the folder it was opened from.
  validateSearch: (search: Record<string, unknown>): { path?: string; view?: "trash" } => ({
    ...(typeof search.path === "string" && search.path ? { path: search.path } : {}),
    ...(search.view === "trash" ? { view: "trash" as const } : {}),
  }),
});
function SiteFilesRoute() {
  const { accountId } = siteFilesRoute.useParams();
  const { path, view } = siteFilesRoute.useSearch();
  return <SiteFiles key={accountId} accountId={accountId} path={path ?? ""} trash={view === "trash"} />;
}

// The Email page. An open connection to the old server is in the address
// (?source=), which email/mail-move-state.ts keeps.
const SiteEmail = lazy(() => import("@/Email").then((m) => ({ default: m.SiteEmail })));
const siteEmailRoute = createRoute({ getParentRoute: () => websiteRoute, path: "email", component: SiteEmailRoute });
function SiteEmailRoute() {
  const { accountId } = siteEmailRoute.useParams();
  return <SiteEmail key={accountId} accountId={accountId} />;
}

// One customer's page, by its username. Under logins/, so a username cannot
// be taken for one of Customers' other pages, such as plans.
const customerRoute = createRoute({ getParentRoute: () => rootRoute, path: "/customers/logins/$username", component: CustomerRoute });
function CustomerRoute() {
  const { username } = customerRoute.useParams();
  return <CustomerView username={username} />;
}

const routeTree = rootRoute.addChildren([
  route("/", HomeView),
  route("/websites", WebsitesView),
  route("/websites/new", NewWebsiteView),
  websiteJobRoute,
  route("/websites/move", MoveWebsiteView),
  moveJobRoute,
  websiteRoute.addChildren([siteOverviewRoute, siteDomainsRoute, siteProtectionRoute, siteEmailRoute, siteFilesRoute, siteDatabasesRoute, siteBackupsRoute, siteCronRoute, siteLogsRoute, siteTerminalRoute, siteSettingsRoute]),
  route("/websites/static", ShellRendered),
  route("/websites/static/files", ShellRendered),
  route("/websites/files", FilesView),
  route("/websites/backups", ShellRendered),
  route("/activity", ActivityView),
  route("/customers", CustomersView),
  route("/customers/accounts", ShellRendered),
  route("/customers/plans", PlansView),
  customerRoute,
  route("/requests", RequestsView),
  route("/email", EmailView),
  route("/account", AccountView),
  route("/setup", CustomerSetupView),
  route("/sign-in", CustomerSignInView),
  route("/new-password", NewPasswordView),
  route("/server", ServicesView),
  route("/server/storage", StorageView),
  route("/server/network", NetworkView),
  route("/server/logs", ServerLogsView),
  route("/server/backups", BackupStorageView),
  route("/server/dns", DnsView),
  route("/server/certificates", CertificatesView),
  route("/server/mail-queue", MailQueueView),
  route("/security", SecurityView),
  route("/security/admins", AdminsView),
  route("/security/api-tokens", ApiTokensView),
  route("/security/firewall", FirewallView),
  route("/settings", SettingsView),
  route("/updates", UpdatesView),
  route("/servers", ServersView),
]);

export const router = createRouter({ routeTree });
