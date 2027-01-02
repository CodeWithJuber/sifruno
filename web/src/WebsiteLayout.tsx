import { createContext, lazy, Suspense, useContext, useEffect, useId, useRef, useState } from "react";
import type { ReactNode, Ref } from "react";
import { Link, Outlet, useRouterState } from "@tanstack/react-router";
import { useLateLanding } from "@/hooks/use-section-landing";
import { CircleAlert, LoaderCircle } from "lucide-react";
import { cn } from "cn";
import { CopyButton } from "@/BackupParts";
import { Disclosure } from "@/components/disclosure";
import { ProblemAlert } from "@/components/problem-alert";
import { SettingRows } from "@/components/setting-row";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { dateLabel } from "@/lib/api";
import { copyWebsiteRoute, makesWebsites } from "@/lib/auth-api";
import { formatNumber } from "@/lib/format";
import { phpSettingsRoutes } from "@/lib/php-settings-api";
import { containerRoutes } from "@/lib/website-container";
import { canCheckWordPress, wordPressUpdateRoute } from "@/lib/wordpress-updates-api";
import { afterDeleteBackups, afterDeleteTechnical } from "@/lib/delete-website";
import { emailViewFor } from "@/lib/email-page";
import { wordpressEmailNote } from "@/lib/website-email";
import { formatWhen, getBackupStorage } from "@/lib/site-backups-api";
import type { SiteBackups } from "@/lib/site-backups-api";
import { limitsAnchor } from "@/lib/site-limits";
import { standingWords } from "@/lib/plans-api";
import { healthChecklist, recentActivity, siteTab, tabFromPath, tabLeftOut, tabRoute } from "@/lib/site-page";
import type { SiteTab, SiteTabId } from "@/lib/site-page";
import { diskUse, getCron, trafficUse } from "@/lib/site-tools-api";
import { deletedSummary, diskSpeedSummary, limitsSummary } from "@/lib/websites-api";
import type { WebsiteDeleted, WebsiteDetail, WebsiteUsage } from "@/lib/websites-api";
import { usageHistoryRoute } from "@/lib/usage-history";
import { needsAttention, siteActionsFor, stateFact } from "@/lib/website-view";
import type { Fact } from "@/lib/website-view";
import { hostLabel, onlyYourHostCan } from "@/lib/your-host";
import { customerSuspendedLine, customerSuspendedNext } from "@/lib/suspend-reason";
import { noteSaved } from "@/lib/website-note";
import { usePageTitle } from "@/hooks/use-product-name";
import { titleOf } from "@/lib/product";
import { useShell } from "@/shell/context";
import { useWordPressAdminClick } from "@/shell/use-wordpress-admin";
import { CustomerNotice } from "@/shell/CustomerNotice";
import { HomeHostContact } from "@/shell/HostContact";
import { containerSection, gitSection, limitsSection, phpSettingsSection, sftpSection } from "@/shell/tools";
import { LoadingState } from "@/shell/views";
import { ContainerSection } from "@/websites/ContainerSection";
import { AskHost } from "@/websites/AskHost";
import { PhpSettingsRows } from "@/websites/PhpSettingsSection";
import { WordPressUpdatesSection } from "@/websites/WordPressUpdatesSection";
import { LiveUse, ResourceHistorySection, UseRow, useResourceUse } from "@/websites/ResourceUseSection";
import type { ResourceRead } from "@/websites/ResourceUseSection";
import { UsageHistorySection } from "@/websites/UsageHistorySection";
import { ChangeCustomersDialog } from "@/websites/ChangeCustomersDialog";
import { NoteDialog, noteRoute, NoteText } from "@/websites/NoteDialog";
import { PlanOfWebsite, PlanToolsOff, usePlanToolsOff } from "@/websites/plan-tools";
import { tabPages, useViewAsCustomer, useWebsite } from "@/websites/use-website";
import type { PatchWebsite, WebsiteCustomers } from "@/websites/use-website";
import { useHostName, useRead } from "@/websites/state";
import type { Announcer } from "@/websites/state";
import { SiteTerminal } from "@/websites/SiteTerminal";
import { CopyLines, TestCopySection } from "@/websites/TestCopy";
import { usePutLive } from "@/websites/PutLive";
import { switchedHere, takeSwitched } from "@/websites/WebsiteSwitcher";
import { WebsiteTools } from "@/websites/WebsiteTools";
import { SiteCronSection, SiteLogsSection } from "./SiteTools";
import { linkButton, panel, SiteActions, SiteLink, StatusLight, SuspensionReason } from "./WebsitesPage";
import { RetryButton } from "@/components/retry-button";

// One website's panel. Its menu is the sidebar (shell/Sidebar.tsx), which
// this layout tells what the website is. Its Overview shows the website as an
// object (its Main domain, state, certificate, PHP version and last backup,
// with Visit website and, for an admin, whose website it is), what needs a
// look, every tool, and how much it uses. Each other page is headed by what
// it does, with its own buttons at the end of that line. Each page is an
// address of its own, so back, reload and shared links keep it. Overview,
// Settings, Cron jobs, Logs and Terminal are drawn here from the website this
// layout read; Domains, Email, Files, Databases and Backups are screens of
// their own.

interface Website {
  site: WebsiteDetail;
  // The website panel's pages, as its menu lists them.
  sections: SiteTab[];
  siteStale: boolean;
  usage?: WebsiteUsage;
  usageFailed: boolean;
  backups?: SiteBackups;
  backupsFailed: boolean;
  backupsReading: boolean;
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

// The parts of a page that bring themselves into view (useSectionLanding).
// SFTP access is in Files, which looks for it itself.
const landsItself = [phpSettingsSection, limitsSection, gitSection, containerSection, sftpSection] as const;

export function WebsiteLayout({ accountId }: { accountId: string }) {
  const { viewer, setWebsite, setActionsSlot } = useShell();
  const pathname = useRouterState({ select: (s) => s.location.pathname });
  const anchor = useRouterState({ select: (s) => s.location.hash });
  const tab = tabFromPath(pathname) ?? "overview";
  // Whose website it is: only an admin in its own view reads the customer
  // logins. A customer's session, or an admin viewing as one, never asks.
  const customersAllowed = !viewer.restricted && viewer.can("GET /api/v1/session/customers");
  const w = useWebsite(accountId, tab, siteActionsFor(viewer.can), customersAllowed);
  const headingRef = useRef<HTMLHeadingElement>(null);
  const deletedRef = useRef<HTMLHeadingElement>(null);
  const domain = w.site?.domain;

  // The menu and the breadcrumb name the website, and the menu's pages and
  // tools are its own. One that is not there has no menu.
  const gone = Boolean(w.deleted) || (!w.site && w.problem?.status === 404);
  useEffect(() => {
    if (gone) setWebsite({ account_id: accountId, gone: true });
    else if (w.site) setWebsite({ account_id: accountId, domain: w.site.domain, state: w.site.state, kind: w.site.kind, url: w.site.url, admin_url: w.site.admin_url, plan: w.site.plan });
  }, [gone, w.site, accountId, setWebsite]);
  useEffect(() => () => setWebsite(undefined), [setWebsite]);

  // Arriving at the panel, and at each of its pages: start at the page's
  // name. An address that names a part of a page (#limits) starts there.
  // On a slow server the website is read only after the reader has opened
  // something, such as Switch website: the focus stays there.
  const arrivedAt = useRef(anchor);
  arrivedAt.current = anchor;
  const named = useRef<string>(undefined);
  useEffect(() => {
    const justRead = domain !== named.current;
    named.current = domain;
    if (!domain || arrivedAt.current || (justRead && document.activeElement?.closest("[role=dialog][data-open]"))) return;
    headingRef.current?.focus({ preventScroll: true });
  }, [domain, tab]);
  useLateLanding(landsItself);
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
  usePageTitle(siteTab(tab).label, w.deleted ? undefined : domain);
  useEffect(() => {
    if (!w.deleted) return;
    deletedRef.current?.focus();
    document.title = titleOf(`${w.deleted.domain} deleted`, "Websites");
  }, [w.deleted]);

  // Keyed, so the same region stays in the page from one view to the next.
  const announcer = <div key="announcer" aria-live="polite" className="sr-only" data-testid="website-announcer">{w.announcement}</div>;

  if (w.deleted) return <div className="flex w-full max-w-3xl flex-col gap-4" data-testid="website-deleted">
    <section className={`${panel} flex flex-col gap-4 p-4 md:p-6`}>
      <h1 id="page-title" ref={deletedRef} tabIndex={-1} className="wrap-anywhere outline-none">{w.deleted.domain} was deleted</h1>
      <div className="text-sm text-foreground" data-testid="website-deleted-summary">{deletedSummary(w.deleted)}</div>
      <DeletedBackups accountId={accountId} />
      <Link to="/websites" className={linkButton("default", "w-fit")} data-testid="website-deleted-back">Back to all websites</Link>
    </section>
    {announcer}
  </div>;

  if (!w.site) return <div className="flex w-full max-w-3xl flex-col gap-4">
    {w.problem
      ? <><h1 id="page-title" className="sr-only">Website</h1><ProblemAlert problem={w.problem} onRetry={w.problem.status === 404 ? undefined : w.retry} testId="websites-problem" />
        {w.problem.status === 404 && <Link to="/websites" className={linkButton("outline", "w-fit")} data-testid="website-missing-back">Back to all websites</Link>}</>
      : w.loading && <div className={`${panel} flex flex-col gap-4 p-4 md:p-6`} aria-busy="true"><h1 id="page-title" className="sr-only">Loading the website</h1><Skeleton className="h-8 w-1/2" /><Skeleton className="h-6 w-3/4" /></div>}
    {announcer}
  </div>;

  const site = w.site;
  const shown = w.sections.some((t) => t.id === tab);
  const website: Website = { site, sections: w.sections, siteStale: w.loading || Boolean(w.problem), usage: w.usage, usageFailed: w.usageFailed, backups: w.backups, backupsFailed: w.backupsFailed, backupsReading: w.backupsReading, replace: w.replace, patch: w.patch, reload: w.retry, reloadUsage: w.retryUsage, reloadBackups: w.retryBackups, announcer: w.announcer, onDeleted: w.onDeleted };

  return <WebsiteContext.Provider value={website}><PlanOfWebsite.Provider value={site.plan}><PlanToolsOff.Provider value={w.toolsOff}>
    <div className="flex w-full min-w-0 flex-col gap-6" data-testid="website-page" data-account-id={site.account_id} data-tab={tab}>
      {w.problem && <ProblemAlert problem={{ ...w.problem, next: `${w.problem.next} What is shown is from the last successful read.` }} onRetry={w.retry} testId="websites-problem" />}
      {tab === "overview"
        ? <WebsiteHeader site={site} facts={w.facts} customers={w.customers} headingRef={headingRef} />
        : <header className="flex flex-wrap items-center gap-x-4 gap-y-3" data-testid="website-page-header">
          <h1 id="page-title" ref={headingRef} tabIndex={-1} className="outline-none">{siteTab(tab).label}</h1>
          {site.state !== "active" && <span data-testid="website-status" data-state={site.state}><StatusLight fact={stateFact(site.state)} /></span>}
          <div ref={setActionsSlot} className="ms-auto flex flex-wrap items-center gap-2 empty:hidden max-md:ms-0 max-md:w-full" data-testid="page-actions" />
        </header>}
      <Suspense fallback={<LoadingState label="Loading this section" />}>
        {tabLeftOut(tab, w.toolsOff) ? <NotInPlan tab={tab} /> : !shown ? <Gone tab={tab} />
          // Files without its files: what is left of the page is Git.
          : tab === "files" && w.toolsOff.includes("files") ? <GitOnly /> : <Outlet />}
      </Suspense>
      {announcer}
    </div>
  </PlanToolsOff.Provider></PlanOfWebsite.Provider></WebsiteContext.Provider>;
}

// The website as an object: its name, its lights and the way to open it, on
// the page itself, so the sections below are the only boxes. The lights say
// what they are ("HTTPS until…", "Backed up…"), so their names are for a
// screen reader only.
function WebsiteHeader({ site, facts, customers, headingRef }: { site: WebsiteDetail; facts: Fact[]; customers?: WebsiteCustomers; headingRef: Ref<HTMLHeadingElement> }) {
  const partly = site.state === "partly_deleted";
  const wordPressClick = useWordPressAdminClick();
  return <header className="flex flex-col gap-3" data-testid="website-header">
    <div className="flex flex-wrap items-start justify-between gap-x-6 gap-y-3">
      <h1 id="page-title" ref={headingRef} tabIndex={-1} className="min-w-0 wrap-anywhere outline-none" translate="no" data-testid="website-domain">{site.domain}</h1>
      {/* A partly deleted website no longer serves, so it has nothing to open. */}
      {!partly && <div className="flex flex-wrap gap-2">
        <SiteLink href={site.url} label="Visit website" domain={site.domain} variant="outline" size="sm" testId="open-site" />
        {site.kind !== "php" && <SiteLink href={site.admin_url} label={site.app ? "Open admin" : "WordPress admin"} domain={site.domain} variant="outline" size="sm" testId="open-admin" onClick={wordPressClick(site, site.admin_url)} />}
      </div>}
    </div>
    <dl className="flex flex-wrap items-center gap-x-6 gap-y-2 text-sm" data-testid="website-facts">
      {facts.map((fact) => <div key={fact.id} className="min-w-0">
        <dt className="sr-only">{fact.id === "state" ? "Status" : fact.id === "https" ? "Certificate" : "Backup"}</dt>
        <dd data-testid={fact.id === "state" ? "website-status" : fact.id === "https" ? "website-https" : "website-backup"} data-state={fact.id === "state" ? site.state : undefined}><StatusLight fact={fact} /></dd>
      </div>)}
      {!partly && <div className="flex min-w-0 gap-1" dir="ltr">
        <dt className="text-muted-foreground">PHP</dt>
        <dd className="text-foreground tabular-nums" data-testid="site-header-php">{site.php_version || "—"}</dd>
      </div>}
    </dl>
    <CopyLines site={site} />
    {customers && <CustomerLine key={site.account_id} customers={customers} site={site} />}
    <NoteLine site={site} />
  </header>;
}

// The admin's own note of the website, when there is one. The tool "Note"
// adds the first one; a customer's session never gets one from the server.
function NoteLine({ site }: { site: WebsiteDetail }) {
  const { viewer } = useShell();
  const { patch, announcer } = useWebsiteContext();
  const [open, setOpen] = useState(false);
  // A note removed here leaves the line, and its button, until the page is
  // left: the focus comes back to it when the dialog closes.
  const [had, setHad] = useState(Boolean(site.note));
  useEffect(() => { if (site.note) setHad(true); }, [site.note]);
  if (viewer.restricted || !viewer.can(noteRoute) || !(had || site.note || site.note_unknown)) return null;
  return <div className="flex flex-wrap items-baseline gap-x-4 gap-y-1 text-sm" data-testid="website-note-line">
    <span className="text-muted-foreground">Note</span>
    {site.note ? <NoteText note={site.note} testId="overview-note" className="line-clamp-4" /> : <span className="text-foreground">{site.note_unknown ? "Could not be read" : "None"}</span>}
    <Button variant="link" className="h-auto px-0 font-normal pointer-coarse:min-h-11" onClick={() => setOpen(true)} data-testid="overview-open-note">{site.note ? "Change" : "Add a note"}<span className="sr-only">{site.note ? " the note" : ""} of {site.domain}</span></Button>
    <NoteDialog open={open} onOpenChange={setOpen} site={site} onSaved={(note, saved) => {
      patch({ note, note_unknown: undefined });
      if (saved) announcer.say("status", noteSaved(site.domain, note));
    }} />
  </div>;
}

// Whose website it is, for an admin: the customer logins that can open it,
// each with "View as customer", or "No customer", and "Change" to choose
// which logins can open it.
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
  const one = logins?.length === 1;
  // Quiet links: the page's buttons are the website's own.
  const act = "h-auto px-0 font-normal pointer-coarse:min-h-11";
  return <div className="flex flex-col gap-2" data-testid="website-customers" data-state={state}>
    <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-sm">
      <span className="text-muted-foreground">{logins && logins.length > 1 ? "Customers" : "Customer"}</span>
      {!logins && (customers.failed
        ? <>
          <span className="text-foreground" data-testid="website-customers-failed">The customer logins could not be read. The rest of this page is not affected.</span>
          <RetryButton onRetry={customers.retry} data-testid="website-customers-retry" />
        </>
        : <span className="text-muted-foreground" aria-busy="true">Reading…</span>)}
      {logins && logins.length === 0 && <span className="text-foreground" data-testid="website-customers-none">None yet</span>}
      {logins && logins.length > 0 && <ul className={cn("m-0 list-none p-0", one ? "contents" : "flex min-w-0 flex-wrap items-center gap-x-6 gap-y-1")}>
        {logins.map((login) => <li key={login.username} className={one ? "contents" : "flex min-w-0 flex-wrap items-center gap-x-4"} data-testid="website-customer" data-username={login.username}>
          <span className="min-w-0"><bdi translate="no" className="font-medium wrap-anywhere text-foreground">{login.username}</bdi>
            {login.off && <span className="text-muted-foreground"> (login turned off)</span>}</span>
          {canView && <Button variant="link" className={act} disabled={Boolean(view.busy)} focusableWhenDisabled onClick={() => void view.open(login.username, site.account_id)} data-testid="view-as-customer">
            {view.busy === login.username && <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" />}View as customer<span className="sr-only"> {login.username}</span>
          </Button>}
        </li>)}
      </ul>}
      {canChange && logins && <Button variant="link" className={act} onClick={() => { setSaved(false); setChanging(true); }} data-testid="change-customers">{logins.length === 0 ? "Choose a customer" : "Change"}<span className="sr-only">{logins.length === 0 ? " for" : " customers of"} {site.domain}</span></Button>}
    </div>
    <div role="status" className="text-sm text-success empty:hidden" data-testid="change-customers-saved">{saved ? "Saved." : ""}</div>
    <ChangeCustomersDialog open={changing} onOpenChange={setChanging} websiteId={site.account_id} domain={site.domain} onSaved={(all) => { setSaved(all); void customers.retry(); }} />
    {view.problem && <ProblemAlert problem={view.problem} testId="view-as-problem"><Button variant="outline" size="sm" onClick={view.dismiss}>Dismiss</Button></ProblemAlert>}
  </div>;
}

// After a delete: where the website's backups are. No website lists them
// any more, so an admin whose server has backup storage is told that they
// stay there and how to bring one back, with the storage's own words under
// Technical details. Read only by an admin's own session; nothing shows
// while it is not known.
function DeletedBackups({ accountId }: { accountId: string }) {
  const { viewer } = useShell();
  const allowed = !viewer.restricted && viewer.can("GET /api/v1/websites/backup-storage");
  const storage = useRead(undefined, (signal) => getBackupStorage({ signal }), "The backup storage could not be read.", allowed);
  const line = afterDeleteBackups(storage.data?.configured);
  if (!line) return null;
  return <div className="flex flex-col gap-2 text-sm text-foreground" data-testid="website-deleted-backups">
    <div className="wrap-anywhere">{line} <Link to="/server/backups" className="text-primary underline underline-offset-4 hover:decoration-2" data-testid="website-deleted-backups-link">Open Backups</Link></div>
    <Disclosure label="Technical details" technical><span data-testid="website-deleted-backups-technical">{afterDeleteTechnical(accountId)}</span></Disclosure>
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

// A page that the website's plan leaves out, opened by its address: what that
// means for what is set up already, and who can add it.
function NotInPlan({ tab }: { tab: SiteTabId }) {
  const { site } = useWebsiteContext();
  const { setPageResource } = useShell();
  const hostName = useHostName();
  useEffect(() => { setPageResource(tabPages[tab], { data: site, loading: false, loadedAt: new Date() }); }, [tab, site, setPageResource]);
  return <Alert variant="info" className="max-w-3xl" data-testid="site-tab-not-in-plan">
    <CircleAlert aria-hidden="true" />
    <AlertTitle>This website’s plan does not include {siteTab(tab).label.toLowerCase()}</AlertTitle>
    <AlertDescription className="text-foreground wrap-anywhere">What is set up already keeps working. If you need it here, ask {hostLabel(hostName)}.</AlertDescription>
  </Alert>;
}

// The Files page of a website whose plan has Git and not the file manager.
const SiteGit = lazy(() => import("@/websites/SiteGit").then((m) => ({ default: m.SiteGit })));
function GitOnly() {
  const { site } = useWebsiteContext();
  const { setPageResource } = useShell();
  useEffect(() => { setPageResource(tabPages.files, { data: site, loading: false, loadedAt: new Date() }); }, [site, setPageResource]);
  return <div className="w-full max-w-3xl" data-testid="site-git-only"><SettingRows><SiteGit site={site} onDeployed={() => undefined} /></SettingRows></div>;
}

// A page's content, one part under another.
function TabBody({ testId, children }: { testId: string; children: ReactNode }) {
  return <div className="flex w-full flex-col gap-4" data-testid={testId}>{children}</div>;
}

// ---- Overview -----------------------------------------------------------------

// The panel's home: what needs the person, every tool, usage against its
// limits and the website's details beside them, then what it used over time
// and what happened lately. A line that needs a
// look ends in a step its reader can take: a tab to open, or, for a
// customer where only an admin can act, that its host can.
export function WebsiteOverviewTab() {
  const { site, sections, usage, usageFailed, backups, backupsFailed, backupsReading, reload, reloadUsage, reloadBackups } = useWebsiteContext();
  const { viewer } = useShell();
  const hostName = useHostName();
  const ids = useId();
  const partly = site.state === "partly_deleted";
  const toolsOff = usePlanToolsOff();
  const canFiles = siteTab("files").needs.every(viewer.can) && !toolsOff.includes("files");
  // How its cron jobs last ended: one read, for a reader who has that page.
  const canCron = site.state === "active" && siteTab("cron").needs.every(viewer.can) && !toolsOff.includes("cron");
  const cron = useRead(undefined, (signal) => getCron(site.account_id, { signal }), "The cron jobs could not be loaded.", canCron);
  const attention = needsAttention(healthChecklist(site, { data: usage, failed: usageFailed }, { data: backups, failed: backupsFailed }, undefined, viewer.restricted, canFiles, !toolsOff.includes("backups"), canCron ? cron.data : undefined));
  const canResources = !partly && viewer.can("GET /api/v1/websites/sites/{account_id}/resource-use");
  const resources = useResourceUse(site.account_id, canResources);
  // The update check runs WP-CLI as the website's user, on a live WordPress website.
  const canCheckUpdates = canCheckWordPress(site, viewer, toolsOff);
  // A copy says what is held on it to everybody who has it.
  const makes = makesWebsites(viewer.session) && viewer.can(copyWebsiteRoute);
  const canHaveCopy = site.kind === "wordpress" && site.state === "active";
  // A website that a copy was put live over says so after the copy is deleted.
  const putLive = usePutLive(site, canHaveCopy, () => { reload(); reloadUsage(); reloadBackups(); });
  const hasTestCopy = canHaveCopy && (makes || Boolean(site.copy_of) || Boolean(site.copies?.length) || Boolean(putLive.running || putLive.last));
  return <TabBody testId="website-overview">
    <h2 className="sr-only">Overview</h2>
    <CustomerNotice />
    {attention.length > 0 && <section className={`${panel} flex flex-col gap-3 p-4 md:p-5`} aria-labelledby={`${ids}-attention`} data-testid="site-health">
      <h3 id={`${ids}-attention`}>{attention.length === 1 ? "1 thing needs a look" : `${attention.length} things need a look`}</h3>
      <ul className="m-0 flex list-none flex-col divide-y divide-border p-0">
        {attention.map((line) => <li key={line.id} className="flex flex-wrap items-center justify-between gap-x-6 gap-y-3 py-3 first:pt-0 last:pb-0" data-testid="health-line" data-check={line.id} data-state={line.state}>
          <div className="flex min-w-0 max-w-prose grow basis-64 flex-col gap-1">
            <StatusLight fact={{ tone: line.state === "problem" ? "problem" : "attention", text: line.label }} className="font-medium" />
            {/* A suspended website's line: who suspended it (the host by its name for a customer), the
                admin's reason in quotes as the host's own words, then who can act. */}
            <span className="ps-4 text-sm text-muted-foreground" data-testid="health-detail">{line.byHost ? customerSuspendedLine(hostName) : line.detail}{line.host && !line.reason && <> <span className="text-foreground" data-testid="health-host">{onlyYourHostCan(line.host, hostName)}</span></>}</span>
            {line.reason && <SuspensionReason reason={line.reason} className="ps-4 text-sm text-foreground" testId="health-reason" />}
            {line.host && line.reason && <span className="ps-4 text-sm text-foreground" data-testid="health-host">{customerSuspendedNext(hostName)}</span>}
            {line.technical && <Disclosure label="Technical details" technical className="ps-4" testId="health-technical">{line.technical}</Disclosure>}
          </div>
          {line.fix && <Link to={tabRoute(line.fix)} params={{ accountId: site.account_id }} className={linkButton("outline", "shrink-0", "sm")} data-testid="health-fix">
            Open {siteTab(line.fix).label}<span className="sr-only"> for {line.label}</span>
          </Link>}
        </li>)}
      </ul>
    </section>}
    <div className="@container">
      <div className="grid items-start gap-4 @min-[56rem]:grid-cols-[minmax(0,1fr)_20rem]">
        <WebsiteTools site={site} sections={sections} toolsOff={toolsOff} />
        <div className="flex min-w-0 flex-col gap-4">
          {!partly && <UsageSection resources={resources} canResources={canResources} />}
          <DetailsSection />
          <AskHost key={site.account_id} accountId={site.account_id} domain={site.domain} />
          {/* The menu's foot has the host's name and contact; on a phone the menu is closed. */}
          {viewer.restricted && <HomeHostContact className="md:hidden" />}
        </div>
      </div>
    </div>
    {!partly && viewer.can(usageHistoryRoute) && <div id="disk-traffic" className="scroll-mt-20 min-w-0"><UsageHistorySection key={site.account_id} accountId={site.account_id} /></div>}
    {canResources && <div id="cpu-memory" className="scroll-mt-20 min-w-0"><ResourceHistorySection key={site.account_id} accountId={site.account_id} read={resources} /></div>}
    {canCheckUpdates && <div id="wordpress-updates" className="scroll-mt-20 min-w-0"><WordPressUpdatesSection site={site} backups={backups} canUpdate={viewer.can(wordPressUpdateRoute)} onEnded={() => { reloadUsage(); reloadBackups(); }} /></div>}
    {hasTestCopy && <div id="test-copy" className="scroll-mt-20 min-w-0"><TestCopySection key={site.account_id} site={site} makes={makes} live={putLive} /></div>}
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
  </TabBody>;
}

// What the website uses of what it may use, a line each. Where the server
// does not say what runs now, its limits are said in a line of their own.
function UsageSection({ resources, canResources }: { resources: ResourceRead; canResources: boolean }) {
  const { site, usage, usageFailed } = useWebsiteContext();
  const { viewer } = useShell();
  const ids = useId();
  const disk = usage ? diskUse(usage) : undefined;
  const traffic = usage && trafficUse(usage, site.plan?.traffic_gib);
  const diskSpeed = site.limits && diskSpeedSummary(site.limits);
  // Whoever may change the limits gets a link beside them.
  const canLimits = viewer.can("POST /api/v1/accounts/{id}/plan");
  // After a failed read again, the last reading stays, beside what is said about it below.
  const live = canResources && (resources.data ? resources.data.available !== false : !resources.problem);
  return <section className={`${panel} @container flex flex-col gap-3 p-4 md:p-5`} aria-labelledby={`${ids}-usage`} data-testid="site-usage">
    <div className="flex flex-wrap items-baseline justify-between gap-x-6 gap-y-1">
      <h3 id={`${ids}-usage`}>Usage</h3>
      {site.limits && canLimits && <Link to={tabRoute("settings")} params={{ accountId: site.account_id }} hash={limitsAnchor} className="text-sm text-primary underline-offset-4 hover:underline" data-testid="usage-change-limits">Change limits</Link>}
    </div>
    <dl className="flex flex-col divide-y divide-border text-sm">
      {usage && disk
        ? <UseRow label="Disk" testId="usage-disk" data-level={disk.full ? "full" : disk.near ? "near" : "ok"} words={disk.limit ? `${disk.used} of ${disk.limit}` : `${disk.used} (no limit)`} value={usage.disk_used_bytes} limit={usage.disk_limit_bytes}>
          {/* From 80% of the limit the words say so; the list above says what to do. */}
          {disk.near && !disk.full && <StatusLight fact={{ tone: "attention", text: `${disk.percent !== undefined && disk.percent >= 90 ? "Almost full" : "Getting full"}: a full disk takes no new files` }} className="@min-[24rem]:ps-[5.75rem]" testId="usage-disk-warning" />}
          {disk.full && <StatusLight fact={{ tone: "problem", text: "Full: new files cannot be written" }} className="@min-[24rem]:ps-[5.75rem]" testId="usage-disk-warning" />}
        </UseRow>
        : <UseRow label="Disk" testId="usage-disk" words={<span className="text-muted-foreground" aria-busy={!usageFailed}>{usageFailed ? "Could not be read" : "Reading…"}</span>} />}
      {live && <LiveUse read={resources} />}
      {usage && traffic && <UseRow label="Traffic" testId="usage-traffic" data-level={traffic.over ? "over" : traffic.near ? "near" : "ok"} words={traffic.words} value={traffic.limit ? usage.traffic_bytes : undefined} limit={traffic.limit || undefined}>
        {traffic.near && <StatusLight fact={{ tone: "attention", text: traffic.over ? "All of the plan’s traffic for this month is used. Nothing is cut off" : "Most of the plan’s traffic for this month is used" }} className="@min-[24rem]:ps-[5.75rem]" testId="usage-traffic-warning" />}
      </UseRow>}
    </dl>
    {!live && site.limits && <div className="border-t border-border pt-3 text-sm text-muted-foreground">
      <span data-testid="usage-limits">{limitsSummary(site.limits)} at one time, shared by its PHP, SFTP sessions and cron jobs</span>
      {diskSpeed && <>. <span data-testid="usage-disk-speed">{diskSpeed}</span></>}
    </div>}
  </section>;
}

// The website's facts. The values of its limits as the server reports them,
// the hosting account's name (for a customer, who reads it as its SFTP
// username) and the creation date are folded away under Technical details.
// A WordPress website's facts end with its own email, which may not arrive
// (WordPressEmail).
function DetailsSection() {
  const { site, siteStale, usage } = useWebsiteContext();
  const toolsOff = usePlanToolsOff();
  const { viewer } = useShell();
  // WHMCS links a service by account ID. A partly deleted website still has
  // the old ID, as can the last successful read during or after a failed refresh.
  const showAccountId = viewer.session?.role === "admin" && !viewer.restricted && !siteStale && site.state !== "partly_deleted";
  const ids = useId();
  const fact = "text-muted-foreground", value = "min-w-0 text-foreground";
  const list = "grid grid-cols-[6.5rem_minmax(0,1fr)] gap-x-4 gap-y-2";
  return <section className={`${panel} flex flex-col gap-3 p-4 md:p-5`} aria-labelledby={`${ids}-heading`}>
    <h3 id={`${ids}-heading`}>Details</h3>
    <dl className={cn(list, "text-sm")} data-testid="website-facts-details">
      <dt className={fact}>Type</dt><dd className={value} data-testid="website-type">{site.kind === "php" ? "PHP website" : site.app ? `${site.app.name} (updated from its own admin pages)` : <>WordPress <span className="tabular-nums" data-testid="website-wordpress">{site.wordpress_version}</span></>}</dd>
      {(site.plan || !viewer.restricted) && <><dt className={fact}>Plan</dt><dd className={`wrap-anywhere ${value}`} data-testid="website-plan">{site.plan ? <bdi>{site.plan.name}</bdi> : site.plan_unknown ? "Not known: the plans could not be read" : "Custom"}{site.plan?.standing && site.plan.standing !== "same" ? ` (${standingWords[site.plan.standing].toLowerCase()})` : ""}</dd></>}
      <dt className={fact}>Aliases</dt>
      <dd className={`wrap-anywhere ${value}`} data-testid="website-aliases">{site.aliases.length === 0 ? "None" : site.aliases.map((alias) => `${alias.name}${alias.https === "on" ? "" : " (http for now)"}`).join(", ")}</dd>
      <dt className={fact}>Redirects</dt>
      <dd className={`${value} tabular-nums`} data-testid="website-redirects">{site.redirect_count === 0 ? "None" : site.redirect_count}</dd>
      {/* A customer whose plan leaves SFTP out has no use for its username. */}
      {!toolsOff.includes("files") && <><dt className={fact}>{viewer.restricted ? "SFTP username" : "Hosting account"}</dt><dd className={value} data-testid="website-username"><code>{site.username}</code></dd>
      {site.kind === "php" && <><dt className={fact}>SFTP</dt><dd className={value} data-testid="website-files">As <code>{site.username}</code>, with an SSH key, into <code>public_html</code></dd></>}</>}
      {/* A partly deleted website no longer runs, so it sends nothing; a test copy's own section says that its mail is held. */}
      {site.kind === "wordpress" && site.state !== "partly_deleted" && !site.copy_of && <WordPressEmail accountId={site.account_id} restricted={viewer.restricted} page={!toolsOff.includes("email")} />}
    </dl>
    <Disclosure label="Technical details" bodyClassName="max-w-none">
      <dl className={list}>
        <dt className={fact}>Resource limits</dt>
        <dd className={`${value} tabular-nums`} data-testid="website-limits">{site.limits ? `${formatNumber(site.limits.processes)} processes, ${formatNumber(site.limits.memory_mib)} MB of memory, ${formatNumber(site.limits.cpu_percent)}% CPU (100% is one CPU)${site.limits.io_mib_per_second !== undefined && site.limits.iops !== undefined ? `, ${formatNumber(site.limits.io_mib_per_second)} MB and ${formatNumber(site.limits.iops)} disk operations a second for reads and again for writes` : ""}` : "Not reported"}</dd>
        {usage && <>
          <dt className={fact}>Disk</dt>
          <dd className={`${value} tabular-nums`} data-testid="website-disk-raw">{formatNumber(usage.disk_used_bytes)} bytes used{usage.disk_limit_bytes > 0 ? ` of ${formatNumber(usage.disk_limit_bytes)}` : ", no limit set"}</dd>
          <dt className={fact}>Traffic</dt>
          <dd className={`${value} tabular-nums`} data-testid="website-traffic-raw">{formatNumber(usage.traffic_bytes)} bytes in {usage.traffic_month}{usage.traffic_complete ? "" : ", not complete"}</dd>
        </>}
        {viewer.restricted && <><dt className={fact}>Hosting account</dt><dd className={value}><code>{site.username}</code></dd></>}
        <dt className={fact}>Created</dt><dd className={value} data-testid="website-created">{dateLabel(site.created_at)}</dd>
        {showAccountId && <>
          <dt className={fact}>Account ID</dt>
          <dd className={`flex flex-wrap items-center gap-x-3 gap-y-2 ${value}`}>
            <code dir="ltr" translate="no" className="text-xs select-all wrap-anywhere" data-testid="website-account-id">{site.account_id}</code>
            <CopyButton key={site.account_id} text={site.account_id} label="Copy account ID" testId="copy-account-id" />
          </dd>
        </>}
      </dl>
    </Disclosure>
  </section>;
}

// WordPress sends its password resets by email, and the panel sets up no
// way for a website to send email: the Email page's own sentences, in the
// reader's view (a customer the step to take, an admin what to tell
// customers), with a link to the section that says it in full, where this
// login has the page.
function WordPressEmail({ accountId, restricted, page }: { accountId: string; restricted: boolean; page: boolean }) {
  const note = wordpressEmailNote(emailViewFor(restricted));
  return <>
    <dt className="col-span-full text-muted-foreground">Email</dt>
    <dd className="col-span-full flex min-w-0 max-w-prose flex-col gap-1" data-testid="website-email-note" data-view={emailViewFor(restricted)}>
      <div className="text-foreground" data-testid="website-email-note-title">{note.title}</div>
      <div className="text-muted-foreground" data-testid="website-email-note-text">{note.text}{page && <>{" "}<Link to="/websites/sites/$accountId/email" params={{ accountId }} hash={note.link.hash} className="text-primary underline-offset-4 hover:underline pointer-coarse:inline-flex pointer-coarse:min-h-11 pointer-coarse:items-center" data-testid="website-email-note-link">{note.link.text}</Link></>}
      </div>
    </dd>
  </>;
}

// ---- Settings, Cron jobs and Logs ---------------------------------------------

export function WebsiteSettingsTab() {
  const { site, replace, patch, reload, reloadUsage, announcer, onDeleted } = useWebsiteContext();
  const { viewer } = useShell();
  const hostName = useHostName();
  return <TabBody testId="site-settings">
    <h2 className="sr-only">What can be changed</h2>
    {siteActionsFor(viewer.can)
      ? <SiteActions site={site} onChanged={replace}
        // The disk limit may be another one, which the header's meter reads apart.
        onUsageChanged={(next) => { const kept = replace(next); if (kept) reloadUsage(); return kept; }} onPatch={patch} onDeleted={onDeleted} onReload={reload} announcer={announcer} />
      // A customer's login, or an admin viewing as one: the PHP settings to
      // read, and who can change what this tab changes.
      : <>
        {viewer.can(phpSettingsRoutes.read) && site.state !== "partly_deleted" && <SettingRows label="PHP"><PhpSettingsRows site={site} onChanged={({ revision }) => patch({ revision })} onReload={reload} announcer={announcer} /></SettingRows>}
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
