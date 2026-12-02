import { createContext, Suspense, useContext, useEffect, useId, useRef, useState } from "react";
import type { ReactNode, Ref } from "react";
import { Link, Outlet, useRouterState } from "@tanstack/react-router";
import { ArrowLeft, ChevronDown, CircleAlert } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Skeleton } from "@/components/ui/skeleton";
import { dateLabel } from "@/lib/api";
import { formatWhen } from "@/lib/site-backups-api";
import type { SiteBackups } from "@/lib/site-backups-api";
import { healthChecklist, recentActivity, siteTab, tabFromPath, tabRoute } from "@/lib/site-page";
import type { SiteTab, SiteTabId } from "@/lib/site-page";
import { deletedSummary, limitsSummary } from "@/lib/websites-api";
import type { WebsiteDeleted, WebsiteDetail, WebsiteUsage } from "@/lib/websites-api";
import { needsAttention } from "@/lib/website-view";
import type { Fact } from "@/lib/website-view";
import { useShell } from "@/shell/context";
import { LoadingState } from "@/shell/views";
import { tabPages, useWebsite } from "@/websites/use-website";
import type { Announcer } from "@/websites/state";
import { DiskMeter, SiteCronSection, SiteLogsSection, trafficText } from "./SiteTools";
import { linkButton, panel, ProblemAlert, SiteActions, SiteLink, StatusLight } from "./WebsitesPage";
import "./website-tabs.css";

// One website's page: a header that shows the website as an object (its
// Main domain, state, certificate, PHP version, disk and last backup, with
// Open site), then its sections. Each section is an address of its own, so
// back, reload and shared links keep it: links in a nav with aria-current,
// a row of tabs where they fit and one "Section" button on a phone.
// Overview, Settings, Cron jobs and Logs are drawn here from the website
// this page read; Domains, Files, Databases and Backups are screens of
// their own.

interface Website {
  site: WebsiteDetail;
  usage?: WebsiteUsage;
  usageFailed: boolean;
  backups?: SiteBackups;
  backupsFailed: boolean;
  backupsReading: boolean;
  navigated: boolean;
  replace: (site: WebsiteDetail) => void;
  reload: () => void;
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
  const w = useWebsite(accountId, tab, siteActionsFor(viewer.can));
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
      <Link to="/websites" className={linkButton("default", "w-fit")}>Back to all websites</Link>
    </section>
    {announcer}
  </div>;

  if (!w.site) return <div className="flex w-full max-w-3xl flex-col gap-4">
    {back}
    {w.problem
      ? <><h1 className="sr-only">Website</h1><ProblemAlert problem={w.problem} onRetry={w.problem.status === 404 ? undefined : w.retry} /></>
      : w.loading && <div className={`${panel} flex flex-col gap-4 p-4 md:p-6`} aria-busy="true"><h1 className="sr-only">Loading the website</h1><Skeleton className="h-8 w-1/2" /><Skeleton className="h-6 w-3/4" /></div>}
    {announcer}
  </div>;

  const site = w.site;
  const shown = w.sections.some((t) => t.id === tab);
  const website: Website = { site, usage: w.usage, usageFailed: w.usageFailed, backups: w.backups, backupsFailed: w.backupsFailed, backupsReading: w.backupsReading, navigated: w.navigated, replace: w.replace, reload: w.retry, announcer: w.announcer, onDeleted: w.onDeleted };

  return <WebsiteContext.Provider value={website}>
    <div className="flex w-full max-w-5xl min-w-0 flex-col gap-4" data-testid="website-page" data-account-id={site.account_id} data-tab={tab}>
      {back}
      {w.problem && <ProblemAlert problem={{ ...w.problem, next: `${w.problem.next} What is shown is from the last successful read.` }} onRetry={w.retry} />}
      <WebsiteHeader site={site} facts={w.facts} usage={w.usage} headingRef={headingRef} />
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
function WebsiteHeader({ site, facts, usage, headingRef }: { site: WebsiteDetail; facts: Fact[]; usage?: WebsiteUsage; headingRef: Ref<HTMLHeadingElement> }) {
  const partly = site.state === "partly_deleted";
  return <header className={`${panel} flex flex-col gap-4 p-4 md:p-5`} data-testid="website-header">
    <div className="flex flex-wrap items-start justify-between gap-x-6 gap-y-3">
      <h1 ref={headingRef} tabIndex={-1} className="min-w-0 wrap-anywhere outline-none" data-testid="website-domain">{site.domain}</h1>
      {/* A partly deleted website no longer serves, so it has nothing to open. */}
      {!partly && <div className="flex flex-wrap gap-2">
        <SiteLink href={site.url} label="Open site" domain={site.domain} variant="outline" size="sm" testId="open-site" />
        {site.kind === "wordpress" && <SiteLink href={site.admin_url} label="WordPress admin" domain={site.domain} variant="outline" size="sm" testId="open-admin" />}
      </div>}
    </div>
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

// The sections: a row of tabs where they fit, else one "Section" button that
// opens the list. Never sticky, so it does not stack under the shell's bar.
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
  useEffect(() => { setPageResource(tabPages[tab], { data: site, loading: false, loadedAt: new Date() }); }, [tab, site, setPageResource]);
  return <Alert variant="info" data-testid="site-tab-gone">
    <CircleAlert aria-hidden="true" />
    <AlertTitle>This part of the website is gone</AlertTitle>
    <AlertDescription className="flex flex-col gap-3">
      <div className="text-foreground">The hosting account was deleted with its files, domains, cron jobs and logs. The database is still on this server.</div>
      {canDelete
        ? <Link to={tabRoute("settings")} params={{ accountId: site.account_id }} className={linkButton("outline", "w-fit", "sm")}>Open Settings to delete the rest</Link>
        : <div className="text-foreground">Whoever runs this server can delete the rest.</div>}
    </AlertDescription>
  </Alert>;
}

// A section's content. After a move between sections it puts focus on its
// first heading, as the other sections' screens do once they have read.
function TabBody({ testId, children }: { testId: string; children: ReactNode }) {
  const { navigated } = useWebsiteContext();
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => { if (navigated) ref.current?.querySelector<HTMLElement>("h2[tabindex]")?.focus(); }, [navigated]);
  return <div ref={ref} className="flex w-full flex-col gap-4" data-testid={testId}>{children}</div>;
}

// ---- Overview -----------------------------------------------------------------

// What the header does not say: what needs the person, usage, recent
// activity and the website's details.
export function WebsiteOverviewTab() {
  const { site, usage, usageFailed, backups, backupsFailed, backupsReading } = useWebsiteContext();
  const ids = useId();
  const partly = site.state === "partly_deleted";
  const attention = needsAttention(healthChecklist(site, { data: usage, failed: usageFailed }, { data: backups, failed: backupsFailed }), site.created_at);
  return <TabBody testId="website-overview">
    <h2 id={`${ids}-heading`} tabIndex={-1} className="sr-only outline-none">Overview</h2>
    {attention.length > 0 && <section className={`${panel} flex flex-col gap-3 p-4 md:p-5`} aria-labelledby={`${ids}-attention`} data-testid="site-health">
      <h3 id={`${ids}-attention`}>{attention.length === 1 ? "1 thing needs a look" : `${attention.length} things need a look`}</h3>
      <ul className="m-0 flex list-none flex-col divide-y divide-border p-0">
        {attention.map((line) => <li key={line.id} className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 py-2 first:pt-0 last:pb-0" data-testid="health-line" data-check={line.id} data-state={line.state}>
          <div className="flex min-w-0 grow basis-64 flex-col gap-1">
            <StatusLight fact={{ tone: line.state === "problem" ? "problem" : "attention", text: line.label }} className="font-medium" />
            <span className="ps-4 text-sm text-muted-foreground" data-testid="health-detail">{line.detail}</span>
          </div>
          {line.fix && <Link to={tabRoute(line.fix)} params={{ accountId: site.account_id }} className={linkButton("outline", "shrink-0", "sm")} data-testid="health-fix">
            Open {siteTab(line.fix).label}<span className="sr-only"> for {line.label}</span>
          </Link>}
        </li>)}
      </ul>
    </section>}
    <div className="grid gap-4 md:grid-cols-2">
      {!partly && <section className={`${panel} flex flex-col gap-3 p-4 md:p-5`} aria-labelledby={`${ids}-usage`} data-testid="site-usage">
        <h3 id={`${ids}-usage`}>Usage</h3>
        {usage ? <dl className="grid grid-cols-[max-content_minmax(0,1fr)] gap-x-6 gap-y-2 text-sm">
          <dt className="text-muted-foreground" id={`${ids}-disk`}>Disk</dt>
          <dd className="text-foreground" data-testid="usage-disk"><DiskMeter usage={usage} labelledBy={`${ids}-disk`} /></dd>
          <dt className="text-muted-foreground">Traffic</dt>
          <dd className="text-foreground tabular-nums" data-testid="usage-traffic">{trafficText(usage)}</dd>
        </dl> : <div className="text-sm text-muted-foreground" aria-busy={!usageFailed}>{usageFailed ? "The usage could not be read." : "Reading the usage…"}</div>}
      </section>}
      <section className={`${panel} flex flex-col gap-3 p-4 md:p-5`} aria-labelledby={`${ids}-activity`} data-testid="site-activity">
        <h3 id={`${ids}-activity`}>Recent activity</h3>
        <ol className="m-0 flex list-none flex-col gap-2 p-0">
          {recentActivity(site, backups).map((item) => <li key={item.id} className="flex flex-col gap-1" data-testid="activity-item" data-kind={item.id} data-ok={String(item.ok)}>
            <StatusLight fact={{ tone: item.ok ? "ok" : "problem", text: item.title, when: formatWhen(item.at, backups?.timezone ?? "") }} />
            {item.id === "access-not-applied" && <span className="ps-4 text-sm break-words text-muted-foreground" data-testid="activity-detail">{item.detail}</span>}
          </li>)}
        </ol>
        {backupsReading && <div className="text-sm text-muted-foreground" aria-busy="true" data-testid="activity-reading">Reading the backup history…</div>}
      </section>
    </div>
    <DetailsSection />
  </TabBody>;
}

// The website's facts, with resource limits and the creation date folded
// away under Technical details.
function DetailsSection() {
  const { site } = useWebsiteContext();
  const ids = useId();
  const fact = "text-muted-foreground", value = "text-foreground";
  return <section className={`${panel} flex flex-col gap-3 p-4 md:p-5`} aria-labelledby={`${ids}-heading`}>
    <h3 id={`${ids}-heading`}>Details</h3>
    <dl className="grid grid-cols-[max-content_minmax(0,1fr)] gap-x-6 gap-y-2 text-sm" data-testid="website-facts-details">
      <dt className={fact}>Type</dt><dd className={value} data-testid="website-type">{site.kind === "php" ? "PHP site" : <>WordPress <span className="text-muted-foreground tabular-nums" data-testid="website-wordpress">{site.wordpress_version}</span></>}</dd>
      <dt className={fact}>Aliases</dt>
      <dd className={`wrap-anywhere ${value}`} data-testid="website-aliases">{site.aliases.length === 0 ? "None" : site.aliases.map((alias) => `${alias.name}${alias.https === "on" ? "" : " (http for now)"}`).join(", ")}</dd>
      <dt className={fact}>Redirects</dt>
      <dd className={`${value} tabular-nums`} data-testid="website-redirects">{site.redirect_count === 0 ? "None" : site.redirect_count}</dd>
      <dt className={fact}>Hosting account</dt><dd className={value} data-testid="website-username"><code>{site.username}</code></dd>
      {site.kind === "php" && <><dt className={fact}>SFTP</dt><dd className={value} data-testid="website-files">As <code>{site.username}</code>, with an SSH key, into <code>public_html</code></dd></>}
    </dl>
    <details className="text-sm">
      <summary className="w-fit cursor-pointer text-muted-foreground underline-offset-4 hover:text-foreground hover:underline">Technical details</summary>
      <dl className="mt-2 grid grid-cols-[max-content_minmax(0,1fr)] gap-x-6 gap-y-2">
        <dt className={fact}>Resource limits</dt>
        <dd className={value} data-testid="website-limits">{site.limits ? `${limitsSummary(site.limits)}, shared by its PHP, SFTP sessions and cron jobs` : "Not reported"}</dd>
        <dt className={fact}>Created</dt><dd className={value} data-testid="website-created">{dateLabel(site.created_at)}</dd>
      </dl>
    </details>
  </section>;
}

// ---- Settings, Cron jobs and Logs ---------------------------------------------

export function WebsiteSettingsTab() {
  const { site, replace, reload, announcer, onDeleted } = useWebsiteContext();
  const { viewer } = useShell();
  const ids = useId();
  return <TabBody testId="site-settings">
    <h2 id={`${ids}-heading`} tabIndex={-1} className="sr-only outline-none">Settings</h2>
    {siteActionsFor(viewer.can)
      ? <SiteActions site={site} onChanged={replace} onDeleted={onDeleted} onReload={reload} announcer={announcer} />
      // Reached by its address with nothing here for this login.
      : <div className="text-sm text-foreground" data-testid="site-settings-none">Only whoever runs this server can change these settings.</div>}
  </TabBody>;
}

export function WebsiteCronTab() {
  const { site, replace } = useWebsiteContext();
  return <TabBody testId="site-cron-tab"><SiteCronSection site={site} onRevision={(revision) => replace({ ...site, revision })} /></TabBody>;
}

export function WebsiteLogsTab() {
  const { site } = useWebsiteContext();
  return <TabBody testId="site-logs-tab"><SiteLogsSection site={site} /></TabBody>;
}
