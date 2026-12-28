import { createContext, Suspense, useContext, useEffect, useId, useRef, useState } from "react";
import type { ReactNode, Ref } from "react";
import { Link, Outlet, useRouterState } from "@tanstack/react-router";
import { ArrowLeft, ChevronDown, CircleAlert, Eye, LoaderCircle, Mail } from "lucide-react";
import { CopyButton } from "@/BackupParts";
import { ProblemAlert } from "@/components/problem-alert";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { dateLabel } from "@/lib/api";
import { formatNumber } from "@/lib/format";
import { phpSettingsRoutes } from "@/lib/php-settings-api";
import { containerRoutes } from "@/lib/website-container";
import { wordPressUpdateRoute, wordPressUpdatesRoute } from "@/lib/wordpress-updates-api";
import { afterDeleteBackups, afterDeleteTechnical } from "@/lib/delete-website";
import { emailViewFor } from "@/lib/email-page";
import { wordpressEmailNote } from "@/lib/website-email";
import { formatWhen, getBackupStorage } from "@/lib/site-backups-api";
import type { SiteBackups } from "@/lib/site-backups-api";
import { limitsAnchor } from "@/lib/site-limits";
import { standingWords } from "@/lib/plans-api";
import { healthChecklist, recentActivity, siteTab, tabFromPath, tabRoute } from "@/lib/site-page";
import type { SiteTab, SiteTabId } from "@/lib/site-page";
import { diskUse } from "@/lib/site-tools-api";
import { canIncreaseDisk, deletedSummary, diskSpeedSummary, limitsSummary } from "@/lib/websites-api";
import type { WebsiteDeleted, WebsiteDetail, WebsiteUsage } from "@/lib/websites-api";
import { needsAttention } from "@/lib/website-view";
import type { Fact } from "@/lib/website-view";
import { onlyYourHostCan } from "@/lib/your-host";
import { customerSuspendedLine, customerSuspendedNext } from "@/lib/suspend-reason";
import { useShell } from "@/shell/context";
import { LoadingState } from "@/shell/views";
import { ContainerSection } from "@/websites/ContainerSection";
import { PhpSettingsSection } from "@/websites/PhpSettingsSection";
import { WordPressUpdatesSection } from "@/websites/WordPressUpdatesSection";
import { DiskSection } from "@/websites/LimitsSection";
import { ResourceUseSection } from "@/websites/ResourceUseSection";
import { ChangeCustomersDialog } from "@/websites/ChangeCustomersDialog";
import { tabPages, useViewAsCustomer, useWebsite } from "@/websites/use-website";
import type { PatchWebsite, WebsiteCustomers } from "@/websites/use-website";
import { useHostName, useRead } from "@/websites/state";
import type { Announcer } from "@/websites/state";
import { SiteTerminal } from "@/websites/SiteTerminal";
import { switchedHere, takeSwitched, WebsiteSwitcher } from "@/websites/WebsiteSwitcher";
import { DiskMeter, SiteCronSection, SiteLogsSection, trafficText } from "./SiteTools";
import { linkButton, panel, SiteActions, SiteLink, StatusLight, SuspensionReason } from "./WebsitesPage";
import "./website-tabs.css";
import { RetryButton } from "@/components/retry-button";

// One website's page: a header that shows the website as an object (its
// Main domain, state, certificate, PHP version, disk and last backup, with
// Visit website and, for an admin, whose website it is), then its sections.
// Each section is an address of its own, so
// back, reload and shared links keep it: links in a nav with aria-current,
// a row of tabs where they fit and one "Section" button on a phone.
// Overview, Settings, Cron jobs, Logs and Terminal are drawn here from the
// website this page read; Domains, Files, Databases and Backups are screens of
// their own.

interface Website {
  site: WebsiteDetail;
  siteStale: boolean;
  usage?: WebsiteUsage;
  usageFailed: boolean;
  backups?: SiteBackups;
  backupsFailed: boolean;
  backupsReading: boolean;
  navigated: boolean;
  replace: (site: WebsiteDetail) => boolean;
  patch: PatchWebsite;
  reload: () => void;
  reloadUsage: () => void;
  reloadBackups: () => void;
  announcer: Announcer;
  onDeleted: (done: WebsiteDeleted) => void;
}

const WebsiteContext = createContext<Website | null>(null);

function useWebsiteContext(): Website {
  const website = useContext(WebsiteContext);
  if (!website) throw new Error("A website tab must be inside a website's page");
  return website;
}

// Whether the viewer may change the website's PHP, folder or state, or
// delete it: the Settings tab's own actions. A customer's login may not.
const siteActionsFor = (can: (route: string) => boolean) => can("POST /api/v1/websites/sites/{account_id}/php") || can("POST /api/v1/websites/sites/{account_id}/folder")
  || can("POST /api/v1/websites/sites/{account_id}/state") || can("POST /api/v1/websites/sites/{account_id}/delete");

export function WebsiteLayout({ accountId }: { accountId: string }) {
  const { viewer, setCrumb } = useShell();
  const pathname = useRouterState({ select: (s) => s.location.pathname });
  const tab = tabFromPath(pathname) ?? "overview";
  // Whose website it is: only an admin in its own view reads the customer
  // logins. A customer's session, or an admin viewing as one, never asks.
  const customersAllowed = !viewer.restricted && viewer.can("GET /api/v1/session/customers");
  const w = useWebsite(accountId, tab, siteActionsFor(viewer.can), customersAllowed);
  const headingRef = useRef<HTMLHeadingElement>(null);
  const deletedRef = useRef<HTMLHeadingElement>(null);
  const domain = w.site?.domain;

  // The top bar's breadcrumb names the website: Websites › its Main domain ›
  // the section, the domain linking to the website's Overview.
  useEffect(() => {
    if (!domain || w.deleted) return;
    setCrumb({ label: domain, to: `/websites/sites/${accountId}` });
    return () => setCrumb(undefined);
  }, [domain, accountId, w.deleted, setCrumb]);

  // Arriving from the list: start at the website's name.
  useEffect(() => { if (domain) headingRef.current?.focus(); }, [domain]);
  // Arriving from "Switch website": also say the new website's name, since
  // a tab may move focus to its own heading once it has read.
  const switched = useRef(switchedHere(accountId));
  const { announcer: say } = w;
  useEffect(() => {
    if (!domain || !switched.current) return;
    switched.current = false;
    takeSwitched(accountId);
    say.say("switch", `Switched to ${domain}, ${siteTab(tab).label}.`, 700);
    // Once, when the new website's name is known.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [domain]);
  // Name the browser tab after the website and the section. The shell names
  // it after the page in its own effect, which runs after this one.
  useEffect(() => {
    if (!domain || w.deleted) return;
    const title = `${siteTab(tab).label} · ${domain} · Sifruno`;
    queueMicrotask(() => { document.title = title; });
  }, [tab, domain, w.deleted]);
  useEffect(() => {
    if (!w.deleted) return;
    deletedRef.current?.focus();
    document.title = `${w.deleted.domain} deleted · Websites · Sifruno`;
  }, [w.deleted]);

  const back = <Link to="/websites" className={linkButton("ghost", "w-fit -ms-3", "sm")} data-testid="back-to-websites"><ArrowLeft data-icon="inline-start" className="rtl:rotate-180" aria-hidden="true" />All websites</Link>;
  // Keyed, so the same region stays in the page from one view to the next.
  const announcer = <div key="announcer" aria-live="polite" className="sr-only" data-testid="website-announcer">{w.announcement}</div>;

  if (w.deleted) return <div className="flex w-full max-w-3xl flex-col gap-4" data-testid="website-deleted">
    {back}
    <section className={`${panel} flex flex-col gap-4 p-4 md:p-6`}>
      <h1 ref={deletedRef} tabIndex={-1} className="wrap-anywhere outline-none">{w.deleted.domain} was deleted</h1>
      <div className="text-sm text-foreground" data-testid="website-deleted-summary">{deletedSummary(w.deleted)}</div>
      <DeletedBackups accountId={accountId} />
      <Link to="/websites" className={linkButton("default", "w-fit")}>Back to all websites</Link>
    </section>
    {announcer}
  </div>;

  if (!w.site) return <div className="flex w-full max-w-3xl flex-col gap-4">
    {back}
    {w.problem
      ? <><h1 className="sr-only">Website</h1><ProblemAlert problem={w.problem} onRetry={w.problem.status === 404 ? undefined : w.retry} testId="websites-problem" /></>
      : w.loading && <div className={`${panel} flex flex-col gap-4 p-4 md:p-6`} aria-busy="true"><h1 className="sr-only">Loading the website</h1><Skeleton className="h-8 w-1/2" /><Skeleton className="h-6 w-3/4" /></div>}
    {announcer}
  </div>;

  const site = w.site;
  const shown = w.sections.some((t) => t.id === tab);
  const website: Website = { site, siteStale: w.loading || Boolean(w.problem), usage: w.usage, usageFailed: w.usageFailed, backups: w.backups, backupsFailed: w.backupsFailed, backupsReading: w.backupsReading, navigated: w.navigated, replace: w.replace, patch: w.patch, reload: w.retry, reloadUsage: w.retryUsage, reloadBackups: w.retryBackups, announcer: w.announcer, onDeleted: w.onDeleted };

  return <WebsiteContext.Provider value={website}>
    <div className="flex w-full max-w-5xl min-w-0 flex-col gap-4" data-testid="website-page" data-account-id={site.account_id} data-tab={tab}>
      {back}
      {w.problem && <ProblemAlert problem={{ ...w.problem, next: `${w.problem.next} What is shown is from the last successful read.` }} onRetry={w.retry} testId="websites-problem" />}
      <WebsiteHeader site={site} facts={w.facts} usage={w.usage} customers={w.customers} headingRef={headingRef}
        switcher={<WebsiteSwitcher accountId={site.account_id} tab={tab} siteActions={siteActionsFor(viewer.can)} />} />
      <SectionNav accountId={site.account_id} tabs={w.sections} current={shown ? tab : undefined} />
      <Suspense fallback={<LoadingState label="Loading this section" />}>
        {shown ? <Outlet /> : <Gone tab={tab} />}
      </Suspense>
      {announcer}
    </div>
  </WebsiteContext.Provider>;
}

// The website as an object: its name, its lights and the way to open it. The
// one rich block on the page; each section below has its own action.
// switcher: "Switch website", beside the name, to the same tab of another.
function WebsiteHeader({ site, facts, usage, customers, headingRef, switcher }: { site: WebsiteDetail; facts: Fact[]; usage?: WebsiteUsage; customers?: WebsiteCustomers; headingRef: Ref<HTMLHeadingElement>; switcher?: ReactNode }) {
  const partly = site.state === "partly_deleted";
  return <header className={`${panel} flex flex-col gap-4 p-4 md:p-5`} data-testid="website-header">
    <div className="flex flex-wrap items-start justify-between gap-x-6 gap-y-3">
      <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-2">
        <h1 ref={headingRef} tabIndex={-1} className="min-w-0 wrap-anywhere outline-none" data-testid="website-domain">{site.domain}</h1>
        {switcher}
      </div>
      {/* A partly deleted website no longer serves, so it has nothing to open. */}
      {!partly && <div className="flex flex-wrap gap-2">
        <SiteLink href={site.url} label="Visit website" domain={site.domain} variant="outline" size="sm" testId="open-site" />
        {site.kind !== "php" && <SiteLink href={site.admin_url} label={site.app ? "Open admin" : "WordPress admin"} domain={site.domain} variant="outline" size="sm" testId="open-admin" />}
      </div>}
    </div>
    {customers && <CustomerLine key={site.account_id} customers={customers} site={site} />}
    <dl className="grid grid-cols-2 gap-x-6 gap-y-3 text-sm sm:flex sm:flex-wrap sm:gap-x-8" data-testid="website-facts">
      {facts.map((fact) => <div key={fact.id} className="flex min-w-0 flex-col gap-1">
        <dt className="text-xs text-muted-foreground">{fact.id === "state" ? "Status" : fact.id === "https" ? "Certificate" : "Backup"}</dt>
        <dd data-testid={fact.id === "state" ? "website-status" : fact.id === "https" ? "website-https" : "website-backup"} data-state={fact.id === "state" ? site.state : undefined}><StatusLight fact={fact} /></dd>
      </div>)}
      {!partly && <div className="flex min-w-0 flex-col gap-1">
        <dt className="text-xs text-muted-foreground">PHP</dt>
        <dd className="font-mono tabular-nums text-foreground" data-testid="site-header-php">{site.php_version || "—"}</dd>
      </div>}
      {!partly && <div className="col-span-2 flex min-w-0 flex-col gap-1 sm:col-span-1">
        <dt className="text-xs text-muted-foreground" id="header-disk">Disk</dt>
        <dd className="text-foreground tabular-nums" data-testid="site-header-disk">{usage ? <DiskMeter usage={usage} labelledBy="header-disk" /> : <span className="text-muted-foreground">—</span>}</dd>
      </div>}
    </dl>
  </header>;
}

// Whose website it is, for an admin: the customer logins that can open it,
// each with "View as customer", or "No customer" with the way to Customers,
// and "Change…" to choose which logins can open it.
// If the logins could not be read the line says so and the page works as
// before. A customer never sees this line.
function CustomerLine({ customers, site }: { customers: WebsiteCustomers; site: WebsiteDetail }) {
  const { viewer } = useShell();
  const view = useViewAsCustomer();
  const canView = viewer.can("POST /api/v1/session/view-as");
  const canChange = site.state !== "partly_deleted" && viewer.can("POST /api/v1/session/customers/{username}/websites");
  const [changing, setChanging] = useState(false);
  const [saved, setSaved] = useState(false);
  const logins = customers.logins;
  const state = logins ? (logins.length === 0 ? "none" : "listed") : customers.failed ? "failed" : "reading";
  return <div className="flex flex-col gap-2" data-testid="website-customers" data-state={state}>
    <div className="flex flex-wrap items-center gap-x-4 gap-y-2 text-sm">
      <span className="text-muted-foreground">{logins && logins.length > 1 ? "Customers" : "Customer"}</span>
      {!logins && (customers.failed
        ? <>
          <span className="text-foreground" data-testid="website-customers-failed">The customer logins could not be read. The rest of this page is not affected.</span>
          <RetryButton onRetry={customers.retry} data-testid="website-customers-retry" />
        </>
        : <span className="text-muted-foreground" aria-busy="true">Reading…</span>)}
      {logins && logins.length === 0 && <>
        <span className="text-foreground" data-testid="website-customers-none">No customer</span>
        <Link to="/customers" className="text-primary underline underline-offset-4 hover:decoration-2" data-testid="website-customers-open">Open Customers</Link>
      </>}
      {logins && logins.length > 0 && <ul className="m-0 flex list-none flex-wrap items-center gap-x-6 gap-y-2 p-0">
        {logins.map((login) => <li key={login.username} className="flex min-w-0 flex-wrap items-center gap-2" data-testid="website-customer" data-username={login.username}>
          <bdi translate="no" className="min-w-0 font-medium wrap-anywhere text-foreground">{login.username}</bdi>
          {login.off && <span className="text-muted-foreground">(login turned off)</span>}
          {canView && <Button variant="outline" size="sm" disabled={Boolean(view.busy)} focusableWhenDisabled onClick={() => void view.open(login.username)} data-testid="view-as-customer">
            {view.busy === login.username ? <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" /> : <Eye aria-hidden="true" data-icon="inline-start" />}View as customer<span className="sr-only"> {login.username}</span>
          </Button>}
        </li>)}
      </ul>}
      {canChange && logins && <Button variant="outline" size="sm" onClick={() => { setSaved(false); setChanging(true); }} data-testid="change-customers">Change…<span className="sr-only"> customers of {site.domain}</span></Button>}
    </div>
    <div role="status" className="text-sm text-success empty:hidden" data-testid="change-customers-saved">{saved ? "Saved." : ""}</div>
    <ChangeCustomersDialog open={changing} onOpenChange={setChanging} websiteId={site.account_id} domain={site.domain} onSaved={(all) => { setSaved(all); void customers.retry(); }} />
    {view.problem && <ProblemAlert problem={view.problem} testId="view-as-problem"><Button variant="outline" size="sm" onClick={view.dismiss}>Dismiss</Button></ProblemAlert>}
  </div>;
}

// The sections: a row of tabs where they fit, else one "Section" button that
// opens the list. Never sticky, so it does not stack under the shell's bar.
// After a delete: where the website's backups are. No website
// lists them any more, so an admin whose server has backup storage is told
// that they stay there and how to bring one back, with the storage's own words under Technical details. Read
// only by an admin's own session; nothing shows while it is not known.
function DeletedBackups({ accountId }: { accountId: string }) {
  const { viewer } = useShell();
  const allowed = !viewer.restricted && viewer.can("GET /api/v1/websites/backup-storage");
  const storage = useRead(undefined, (signal) => getBackupStorage({ signal }), "The backup storage could not be read.", allowed);
  const line = afterDeleteBackups(storage.data?.configured);
  if (!line) return null;
  return <div className="flex flex-col gap-2 text-sm text-foreground" data-testid="website-deleted-backups">
    <div className="wrap-anywhere">{line} <Link to="/server/backups" className="text-primary underline underline-offset-4 hover:decoration-2" data-testid="website-deleted-backups-link">Open Backups</Link></div>
    <details>
      <summary className="w-fit cursor-pointer text-muted-foreground underline-offset-4 hover:text-foreground hover:underline">Technical details</summary>
      <div translate="no" className="mt-2 rounded-lg border border-border bg-card p-3 font-mono text-xs wrap-anywhere whitespace-pre-wrap text-foreground" data-testid="website-deleted-backups-technical">{afterDeleteTechnical(accountId)}</div>
    </details>
  </div>;
}

function SectionNav({ accountId, tabs, current }: { accountId: string; tabs: SiteTab[]; current?: SiteTabId }) {
  const id = useId();
  const [open, setOpen] = useState(false);
  useEffect(() => { setOpen(false); }, [current]);
  const label = current ? siteTab(current).label : "Choose a section";
  const link = "relative inline-flex h-10 items-center px-3 text-sm font-medium whitespace-nowrap text-muted-foreground transition-colors after:pointer-events-none after:absolute after:start-0 after:end-0 after:bottom-0 after:border-b-2 after:border-transparent hover:text-foreground focus-visible:-outline-offset-4 aria-[current=page]:text-foreground aria-[current=page]:after:border-primary pointer-coarse:h-11";
  return <div className="@container min-w-0">
    <nav aria-label="Website sections" data-testid="site-tabs">
      <ul className="site-tabs m-0 hidden list-none gap-1 border-b border-border p-0 @min-[48rem]:flex">
        {tabs.map((t) => <li key={t.id} className="flex-none">
          <Link to={tabRoute(t.id)} params={{ accountId }} activeOptions={{ exact: true, includeSearch: false }} aria-current={t.id === current ? "page" : undefined} data-testid={`site-tab-${t.id}`} className={link}>{t.label}</Link>
        </li>)}
      </ul>
      <div className="@min-[48rem]:hidden">
        <button type="button" aria-expanded={open} aria-controls={`${id}-list`} onClick={() => setOpen((value) => !value)} data-testid="site-sections-button"
          className="flex h-11 w-full items-center justify-between gap-2 rounded-lg border border-border bg-card px-3 text-sm font-medium text-foreground hover:bg-muted">
          <span><span className="text-muted-foreground">Section: </span>{label}</span>
          <ChevronDown className={`size-4 text-muted-foreground motion-safe:transition-transform ${open ? "rotate-180" : ""}`} aria-hidden="true" />
        </button>
        <ul id={`${id}-list`} hidden={!open} className="m-0 mt-2 list-none divide-y divide-border rounded-lg border border-border bg-card p-0" data-testid="site-sections-list">
          {tabs.map((t) => <li key={t.id}>
            <Link to={tabRoute(t.id)} params={{ accountId }} aria-current={t.id === current ? "page" : undefined} data-testid={`site-section-${t.id}`}
              className="flex h-11 items-center px-3 text-sm text-foreground hover:bg-muted aria-[current=page]:font-medium aria-[current=page]:text-primary">{t.label}</Link>
          </li>)}
        </ul>
      </div>
    </nav>
  </div>;
}

// A section's address for a website that no longer has that part: only a
// partly deleted website gets here, where the hosting account is gone.
function Gone({ tab }: { tab: SiteTabId }) {
  const { site } = useWebsiteContext();
  const { setPageResource, viewer } = useShell();
  const canDelete = viewer.can("POST /api/v1/websites/sites/{account_id}/delete");
  const hostName = useHostName();
  useEffect(() => { setPageResource(tabPages[tab], { data: site, loading: false, loadedAt: new Date() }); }, [tab, site, setPageResource]);
  return <Alert variant="info" data-testid="site-tab-gone">
    <CircleAlert aria-hidden="true" />
    <AlertTitle>This part of the website is gone</AlertTitle>
    <AlertDescription className="flex flex-col gap-3">
      <div className="text-foreground">The hosting account was deleted with its files, domains, cron jobs and logs. The database is still on this server.</div>
      {canDelete
        ? <Link to={tabRoute("settings")} params={{ accountId: site.account_id }} className={linkButton("outline", "w-fit", "sm")}>Open Settings to delete the rest</Link>
        : <div className="text-foreground wrap-anywhere">{onlyYourHostCan("delete the rest", hostName)}</div>}
    </AlertDescription>
  </Alert>;
}

// A section's content. After a move between sections it puts focus on its
// first heading, as the other sections' screens do once they have read.
function TabBody({ testId, children }: { testId: string; children: ReactNode }) {
  const { navigated } = useWebsiteContext();
  const ref = useRef<HTMLDivElement>(null);
  const anchor = useRouterState({ select: (s) => s.location.hash });
  useEffect(() => {
    if (!navigated) return;
    // An address that names a section of this tab (#limits) leaves focus to
    // that section, which takes it itself.
    if (anchor && ref.current?.querySelector(`#${CSS.escape(anchor)}`)) return;
    ref.current?.querySelector<HTMLElement>("h2[tabindex]")?.focus();
    // On arrival at the tab only; a later change of the address is the section's concern.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [navigated]);
  return <div ref={ref} className="flex w-full flex-col gap-4" data-testid={testId}>{children}</div>;
}

// ---- Overview -----------------------------------------------------------------

// What the header does not say: what needs the person, usage against its
// limits, recent activity and the website's details. A line that needs a
// look ends in a step its reader can take: a tab to open, or, for a
// customer where only an admin can act, that its host can.
export function WebsiteOverviewTab() {
  const { site, usage, usageFailed, backups, backupsFailed, backupsReading, reloadUsage, reloadBackups } = useWebsiteContext();
  const { viewer } = useShell();
  const hostName = useHostName();
  const ids = useId();
  const partly = site.state === "partly_deleted";
  const canFiles = siteTab("files").needs.every(viewer.can);
  const attention = needsAttention(healthChecklist(site, { data: usage, failed: usageFailed }, { data: backups, failed: backupsFailed }, undefined, viewer.restricted, canFiles));
  const disk = usage ? diskUse(usage) : undefined;
  const diskSpeed = site.limits && diskSpeedSummary(site.limits);
  // Whoever may change the limits gets a link from the line that states them.
  const canLimits = viewer.can("POST /api/v1/accounts/{id}/plan");
  // The update check runs WP-CLI as the website's user: an admin's, on a live WordPress website.
  const canCheckUpdates = site.kind === "wordpress" && site.state === "active" && !viewer.restricted && viewer.can(wordPressUpdatesRoute);
  return <TabBody testId="website-overview">
    <h2 id={`${ids}-heading`} tabIndex={-1} className="sr-only outline-none">Overview</h2>
    {attention.length > 0 && <section className={`${panel} flex flex-col gap-3 p-4 md:p-5`} aria-labelledby={`${ids}-attention`} data-testid="site-health">
      <h3 id={`${ids}-attention`}>{attention.length === 1 ? "1 thing needs a look" : `${attention.length} things need a look`}</h3>
      <ul className="m-0 flex list-none flex-col divide-y divide-border p-0">
        {attention.map((line) => <li key={line.id} className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 py-2 first:pt-0 last:pb-0" data-testid="health-line" data-check={line.id} data-state={line.state}>
          <div className="flex min-w-0 grow basis-64 flex-col gap-1">
            <StatusLight fact={{ tone: line.state === "problem" ? "problem" : "attention", text: line.label }} className="font-medium" />
            {/* A suspended website's line: who suspended it (the host by its name for a customer), the
                admin's reason in quotes as the host's own words, then who can act. */}
            <span className="ps-4 text-sm text-muted-foreground" data-testid="health-detail">{line.byHost ? customerSuspendedLine(hostName) : line.detail}{line.host && !line.reason && <> <span className="text-foreground" data-testid="health-host">{onlyYourHostCan(line.host, hostName)}</span></>}</span>
            {line.reason && <SuspensionReason reason={line.reason} className="ps-4 text-sm text-foreground" testId="health-reason" />}
            {line.host && line.reason && <span className="ps-4 text-sm text-foreground" data-testid="health-host">{customerSuspendedNext(hostName)}</span>}
            {line.technical && <details className="ps-4 text-sm" data-testid="health-technical">
              <summary className="w-fit cursor-pointer text-muted-foreground underline-offset-4 hover:text-foreground hover:underline">Technical details</summary>
              <div translate="no" className="mt-2 font-mono text-xs break-words text-foreground">{line.technical}</div>
            </details>}
          </div>
          {line.fix && <Link to={tabRoute(line.fix)} params={{ accountId: site.account_id }} className={linkButton("outline", "shrink-0", "sm")} data-testid="health-fix">
            Open {siteTab(line.fix).label}<span className="sr-only"> for {line.label}</span>
          </Link>}
        </li>)}
      </ul>
    </section>}
    <div className="grid gap-4 md:grid-cols-2">
      {!partly && <section className={`${panel} flex flex-col gap-3 p-4 md:p-5`} aria-labelledby={`${ids}-usage`} data-testid="site-usage">
        <h3 id={`${ids}-usage`}>Usage and limits</h3>
        {usage && disk ? <dl className="grid grid-cols-[max-content_minmax(0,1fr)] gap-x-6 gap-y-2 text-sm">
          <dt className="text-muted-foreground" id={`${ids}-disk`}>Disk space</dt>
          <dd className="flex min-w-0 flex-col gap-1 text-foreground" data-testid="usage-disk" data-level={disk.full ? "full" : disk.near ? "near" : "ok"}>
            <span className="flex flex-wrap items-center gap-x-3 gap-y-1">
              <DiskMeter usage={usage} labelledBy={`${ids}-disk`} wrap />
              {disk.percent !== undefined && <span className="text-muted-foreground tabular-nums" data-testid="usage-disk-share">{disk.percent}% used</span>}
            </span>
            {/* From 80% of the limit the words say so; the checklist above says what to do. */}
            {disk.near && !disk.full && <StatusLight fact={{ tone: "attention", text: `${disk.percent !== undefined && disk.percent >= 90 ? "Almost full" : "Getting full"}: when the disk is full, new files cannot be written` }} testId="usage-disk-warning" />}
            {disk.full && <StatusLight fact={{ tone: "problem", text: "Full: new files cannot be written" }} testId="usage-disk-warning" />}
          </dd>
          <dt className="text-muted-foreground">Traffic</dt>
          <dd className="text-foreground tabular-nums" data-testid="usage-traffic">{trafficText(usage)}</dd>
          {site.limits && <>
            <dt className="text-muted-foreground">Limits</dt>
            <dd className="text-foreground">
              <span data-testid="usage-limits">{limitsSummary(site.limits)} at one time, shared by its PHP, SFTP sessions and cron jobs</span>
              {diskSpeed && <>. <span data-testid="usage-disk-speed">{diskSpeed}</span></>}
              {canLimits && <>{diskSpeed ? " " : ". "}<Link to={tabRoute("settings")} params={{ accountId: site.account_id }} hash={limitsAnchor} className="text-primary underline underline-offset-4 hover:decoration-2" data-testid="usage-change-limits">Change limits</Link></>}
            </dd>
          </>}
        </dl> : <div className="text-sm text-muted-foreground" aria-busy={!usageFailed}>{usageFailed ? "The usage could not be read." : "Reading the usage…"}</div>}
      </section>}
      <section className={`${panel} flex flex-col gap-3 p-4 md:p-5`} aria-labelledby={`${ids}-activity`} data-testid="site-activity">
        <h3 id={`${ids}-activity`}>Recent activity</h3>
        <ol className="m-0 flex list-none flex-col gap-2 p-0">
          {recentActivity(site, backups).map((item) => <li key={item.id} className="flex flex-col gap-1 wrap-anywhere" data-testid="activity-item" data-kind={item.id} data-ok={String(item.ok)}>
            <StatusLight fact={{ tone: item.ok ? "ok" : "problem", text: item.title, when: formatWhen(item.at, backups?.timezone ?? "") }} />
            {item.id === "access-not-applied" && <span className="ps-4 text-sm break-words text-muted-foreground" data-testid="activity-detail">{item.detail}</span>}
          </li>)}
        </ol>
        {backupsReading && <div className="text-sm text-muted-foreground" aria-busy="true" data-testid="activity-reading">Reading the backup history…</div>}
      </section>
    </div>
    {!partly && viewer.can("GET /api/v1/websites/sites/{account_id}/resource-use") && <ResourceUseSection key={site.account_id} accountId={site.account_id} />}
    {canCheckUpdates && <WordPressUpdatesSection site={site} canUpdate={viewer.can(wordPressUpdateRoute)} onEnded={() => { reloadUsage(); reloadBackups(); }} />}
    <DetailsSection />
  </TabBody>;
}

// The website's facts. The limits in plain words are in Usage and limits;
// the values as the server reports them, the hosting account's name (for a
// customer, who reads it as its SFTP username) and the creation date are
// folded away under Technical details. A WordPress website's facts end with
// its own email, which may not arrive (WordPressEmail).
function DetailsSection() {
  const { site, siteStale, usage } = useWebsiteContext();
  const { viewer } = useShell();
  // WHMCS links a service by account ID. A partly deleted website still has
  // the old ID, as can the last successful read during or after a failed refresh.
  const showAccountId = viewer.session?.role === "admin" && !viewer.restricted && !siteStale && site.state !== "partly_deleted";
  const ids = useId();
  const fact = "text-muted-foreground", value = "text-foreground";
  return <section className={`${panel} flex flex-col gap-3 p-4 md:p-5`} aria-labelledby={`${ids}-heading`}>
    <h3 id={`${ids}-heading`}>Details</h3>
    <dl className="grid grid-cols-[max-content_minmax(0,1fr)] gap-x-6 gap-y-2 text-sm" data-testid="website-facts-details">
      <dt className={fact}>Type</dt><dd className={value} data-testid="website-type">{site.kind === "php" ? "PHP website" : site.app ? `${site.app.name} (updated from its own admin pages)` : <>WordPress <span className="text-muted-foreground tabular-nums" data-testid="website-wordpress">{site.wordpress_version}</span></>}</dd>
      {(site.plan || !viewer.restricted) && <><dt className={fact}>Plan</dt><dd className={`wrap-anywhere ${value}`} data-testid="website-plan">{site.plan ? <bdi>{site.plan.name}</bdi> : site.plan_unknown ? "Not known: the plans could not be read" : "Custom"}{site.plan?.standing && site.plan.standing !== "same" ? ` (${standingWords[site.plan.standing].toLowerCase()})` : ""}</dd></>}
      <dt className={fact}>Aliases</dt>
      <dd className={`wrap-anywhere ${value}`} data-testid="website-aliases">{site.aliases.length === 0 ? "None" : site.aliases.map((alias) => `${alias.name}${alias.https === "on" ? "" : " (http for now)"}`).join(", ")}</dd>
      <dt className={fact}>Redirects</dt>
      <dd className={`${value} tabular-nums`} data-testid="website-redirects">{site.redirect_count === 0 ? "None" : site.redirect_count}</dd>
      <dt className={fact}>{viewer.restricted ? "SFTP username" : "Hosting account"}</dt><dd className={value} data-testid="website-username"><code>{site.username}</code></dd>
      {site.kind === "php" && <><dt className={fact}>SFTP</dt><dd className={value} data-testid="website-files">As <code>{site.username}</code>, with an SSH key, into <code>public_html</code></dd></>}
    </dl>
    {/* A partly deleted website no longer runs, so it sends nothing. */}
    {site.kind === "wordpress" && site.state !== "partly_deleted" && <WordPressEmail restricted={viewer.restricted} />}
    <details className="text-sm">
      <summary className="w-fit cursor-pointer text-muted-foreground underline-offset-4 hover:text-foreground hover:underline">Technical details</summary>
      <dl className="mt-2 grid grid-cols-[max-content_minmax(0,1fr)] gap-x-6 gap-y-2">
        <dt className={fact}>Resource limits</dt>
        <dd className={`${value} tabular-nums`} data-testid="website-limits">{site.limits ? `${formatNumber(site.limits.processes)} processes, ${formatNumber(site.limits.memory_mib)} MiB of memory, ${formatNumber(site.limits.cpu_percent)}% CPU (100% is one CPU)${site.limits.io_mib_per_second !== undefined && site.limits.iops !== undefined ? `, ${formatNumber(site.limits.io_mib_per_second)} MiB and ${formatNumber(site.limits.iops)} disk operations a second for reads and again for writes` : ""}` : "Not reported"}</dd>
        {usage && <>
          <dt className={fact}>Disk</dt>
          <dd className={`${value} tabular-nums`} data-testid="website-disk-raw">{formatNumber(usage.disk_used_bytes)} bytes used{usage.disk_limit_bytes > 0 ? ` of ${formatNumber(usage.disk_limit_bytes)}` : ", no limit set"}</dd>
          <dt className={fact}>Traffic</dt>
          <dd className={`${value} tabular-nums`} data-testid="website-traffic-raw">{formatNumber(usage.traffic_bytes)} bytes in {usage.traffic_month}{usage.traffic_complete ? "" : ", not complete"}</dd>
        </>}
        {viewer.restricted && <><dt className={fact}>Hosting account</dt><dd className={value}><code>{site.username}</code></dd></>}
        <dt className={fact}>Created</dt><dd className={value} data-testid="website-created">{dateLabel(site.created_at)}</dd>
        {showAccountId && <>
          <dt className={`${fact} max-sm:col-span-2 sm:self-center`}>Account ID</dt>
          <dd className={`flex min-w-0 flex-wrap items-center gap-x-3 gap-y-2 max-sm:col-span-2 ${value}`}>
            <code dir="ltr" translate="no" className="select-all wrap-anywhere max-sm:text-xs" data-testid="website-account-id">{site.account_id}</code>
            <CopyButton key={site.account_id} text={site.account_id} label="Copy account ID" testId="copy-account-id" />
          </dd>
        </>}
      </dl>
    </details>
  </section>;
}

// WordPress sends its password resets by email, and the panel sets up no
// way for a website to send email: the Email page's own sentences, in the
// reader's view (a customer the step to take, an admin what to tell
// customers), with a link to the section that says it in full.
function WordPressEmail({ restricted }: { restricted: boolean }) {
  const note = wordpressEmailNote(emailViewFor(restricted));
  return <div className="flex items-start gap-2 border-t border-border pt-3 text-sm" data-testid="website-email-note" data-view={emailViewFor(restricted)}>
    <Mail className="mt-0.5 size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
    <div className="flex min-w-0 flex-col gap-1">
      <div className="font-medium text-foreground" data-testid="website-email-note-title">{note.title}</div>
      <div className="text-foreground" data-testid="website-email-note-text">{note.text}{" "}
        <Link to={note.link.to} hash={note.link.hash} className="font-medium text-primary underline-offset-4 hover:underline pointer-coarse:inline-flex pointer-coarse:min-h-11 pointer-coarse:items-center" data-testid="website-email-note-link">{note.link.text}</Link>
      </div>
    </div>
  </div>;
}

// ---- Settings, Cron jobs and Logs ---------------------------------------------

export function WebsiteSettingsTab() {
  const { site, replace, patch, reload, reloadUsage, announcer, onDeleted } = useWebsiteContext();
  const [increased, setIncreased] = useState<WebsiteDetail>();
  const { viewer } = useShell();
  const hostName = useHostName();
  const ids = useId();
  return <TabBody testId="site-settings">
    <h2 id={`${ids}-heading`} tabIndex={-1} className="sr-only outline-none">Settings</h2>
    {increased === site && <p className="text-sm text-success">Disk limit increased to {site.quota_mib} MiB.</p>}
    {!viewer.restricted && viewer.can("POST /api/v1/websites/sites/{account_id}/disk") && canIncreaseDisk(site) &&
      <DiskSection key={`${site.account_id}-${site.revision}`} site={site} announcer={announcer}
        onChanged={next => { if (replace(next)) { setIncreased(next); reloadUsage(); } }} onReload={() => { reload(); reloadUsage(); }} />}
    {siteActionsFor(viewer.can)
      ? <SiteActions site={site} onChanged={replace}
        // A plan can change the disk limit, which the header's meter reads apart.
        onPlanChanged={(next) => { const kept = replace(next); if (kept) reloadUsage(); return kept; }} onPatch={patch} onDeleted={onDeleted} onReload={reload} announcer={announcer} />
      // A customer's login, or an admin viewing as one: the PHP settings to
      // read, and who can change what this tab changes.
      : <>
        {viewer.can(phpSettingsRoutes.read) && site.state !== "partly_deleted" && <PhpSettingsSection site={site} onChanged={({ revision }) => patch({ revision })} onReload={reload} announcer={announcer} />}
        {site.kind === "php" && viewer.can(containerRoutes.read) && site.state !== "partly_deleted" && <ContainerSection site={site} announcer={announcer} />}
        <div className="text-sm text-foreground wrap-anywhere" data-testid="site-settings-none">{onlyYourHostCan("change the PHP version, suspend or delete this website", hostName)}</div>
      </>}
  </TabBody>;
}

export function WebsiteCronTab() {
  const { site, patch } = useWebsiteContext();
  return <TabBody testId="site-cron-tab"><SiteCronSection site={site} onRevision={(revision) => patch({ revision })} /></TabBody>;
}

export function WebsiteLogsTab() {
  const { site, patch, replace } = useWebsiteContext();
  return <TabBody testId="site-logs-tab"><SiteLogsSection site={site} changes={{ onSaved: (revision) => patch({ revision }), onPhpChanged: replace }} /></TabBody>;
}

export function WebsiteTerminalTab() {
  const { site } = useWebsiteContext();
  return <TabBody testId="site-terminal-tab"><SiteTerminal key={site.account_id} site={site} /></TabBody>;
}
