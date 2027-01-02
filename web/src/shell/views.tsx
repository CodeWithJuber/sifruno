import { lazy, Suspense, useCallback, useEffect } from "react";
import type { ReactNode } from "react";
import { Link, useNavigate, useRouterState } from "@tanstack/react-router";
import { ChevronRight, CircleHelp, TriangleAlert } from "lucide-react";
import { Disclosure } from "@/components/disclosure";
import { ProblemAlert } from "@/components/problem-alert";
import { SectionHeader } from "@/components/section-header";
import { SettingRow, SettingRows } from "@/components/setting-row";
import { RetryButton } from "@/components/retry-button";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { buttonVariants } from "@/components/ui/button";
import { Meter } from "@/components/ui/meter";
import { Skeleton } from "@/components/ui/skeleton";
import { ServerOverview } from "@/Dashboard";
import { usd, useResource, validBudget, validTrail } from "@/lib/api";
import type { BudgetReport, Resource } from "@/lib/api";
import { AlertsSettings } from "@/shell/Alerts";
import { AIHelpSettings } from "@/shell/AIHelp";
import { ActivityLog } from "@/shell/Activity";
import { useShell } from "@/shell/context";
import { CustomersPhp } from "@/shell/CustomersPhp";
import { CustomerNoticeSettings } from "@/shell/CustomerNotice";
import { StatusPageSettings } from "@/shell/StatusPageSettings";
import { TellPrograms } from "@/shell/TellPrograms";
import { BrandSettings } from "@/shell/Brand";
import { YourBusiness } from "@/shell/HostContact";
import { PanelAddress } from "@/shell/PanelAddress";
import { SecondNameServer, useSecondNameServer } from "@/shell/SecondNameServer";
import { useLateLanding } from "@/hooks/use-section-landing";
import { pageById, serverTabs } from "@/shell/pages";
import { SettingsNav, useSectionJump } from "@/shell/SettingsNav";
import { sectionsFor } from "@/lib/settings-sections";
import type { PageId } from "@/shell/pages";

const ServerFirewall = lazy(() => import("@/firewall/ServerFirewall").then((m) => ({ default: m.ServerFirewall })));
const HomeScreen = lazy(() => import("@/shell/Home").then((m) => ({ default: m.HomeScreen })));
const Trail = lazy(() => import("@/Tools").then((m) => ({ default: m.Trail })));
const Access = lazy(() => import("@/Access"));
const SecurityAdvice = lazy(() => import("@/SecurityAdvice").then((m) => ({ default: m.SecurityAdvice })));
const MalwareScanner = lazy(() => import("@/MalwareScanner").then((m) => ({ default: m.MalwareScanner })));
const Admins = lazy(() => import("@/Admins").then((m) => ({ default: m.Admins })));
const ApiTokens = lazy(() => import("@/ApiTokens").then((m) => ({ default: m.ApiTokens })));
const FirewallPage = lazy(() => import("@/Firewall").then((m) => ({ default: m.FirewallPage })));
const Storage = lazy(() => import("@/HostResources").then((m) => ({ default: m.Storage })));
const NetworkResources = lazy(() => import("@/HostResources").then((m) => ({ default: m.NetworkResources })));
const Assistants = lazy(() => import("@/shell/Assistants").then((m) => ({ default: m.Assistants })));
const TerminalsSwitch = lazy(() => import("@/shell/Terminals").then((m) => ({ default: m.TerminalsSwitch })));
const ServerLogs = lazy(() => import("@/shell/ServerLogs").then((m) => ({ default: m.ServerLogs })));
const Servers = lazy(() => import("@/Servers").then((m) => ({ default: m.Servers })));
const DnsZonesPage = lazy(() => import("@/DnsZones").then((m) => ({ default: m.DnsZonesPage })));
const MailQueuePage = lazy(() => import("@/MailQueue").then((m) => ({ default: m.MailQueuePage })));
const CertificatesPage = lazy(() => import("@/Certificates").then((m) => ({ default: m.CertificatesPage })));
const RequestsPage = lazy(() => import("@/customers/RequestsPage").then((m) => ({ default: m.RequestsPage })));
const Plans = lazy(() => import("@/Plans").then((m) => ({ default: m.Plans })));
const NewWebsite = lazy(() => import("@/NewWebsite").then((m) => ({ default: m.NewWebsite })));
const WebsiteJob = lazy(() => import("@/NewWebsite").then((m) => ({ default: m.WebsiteJob })));
const MoveWebsite = lazy(() => import("@/MoveWebsite").then((m) => ({ default: m.MoveWebsite })));
const MoveJob = lazy(() => import("@/MoveWebsite").then((m) => ({ default: m.MoveJob })));
const WebsitesList = lazy(() => import("@/WebsitesPage").then((m) => ({ default: m.WebsitesList })));
const WebsiteLayout = lazy(() => import("@/WebsiteLayout").then((m) => ({ default: m.WebsiteLayout })));
const BackupStorage = lazy(() => import("@/BackupStorage").then((m) => ({ default: m.BackupStorage })));
const Updates = lazy(() => import("@/Updates").then((m) => ({ default: m.Updates })));
const FilesSitePicker = lazy(() => import("@/SiteFiles").then((m) => ({ default: m.FilesSitePicker })));
const Customers = lazy(() => import("@/Customers").then((m) => ({ default: m.Customers })));
const CustomerPage = lazy(() => import("@/customers/CustomerPage").then((m) => ({ default: m.CustomerPage })));
const CustomerAccount = lazy(() => import("@/CustomerLogin").then((m) => ({ default: m.CustomerAccount })));
const Email = lazy(() => import("@/Email").then((m) => ({ default: m.Email })));
const CustomerSignIn = lazy(() => import("@/CustomerLogin").then((m) => ({ default: m.CustomerSignIn })));
const NewPassword = lazy(() => import("@/CustomerLogin").then((m) => ({ default: m.NewPassword })));
const CustomerSetup = lazy(() => import("@/CustomerLogin").then((m) => ({ default: m.CustomerSetup })));

export function LoadingState({ label }: { label: string }) {
  const text = label.endsWith("…") ? label : `${label}…`;
  return <div className="flex flex-col gap-4" role="status" aria-label={text}><Skeleton className="h-28 w-full" /><Skeleton className="h-64 w-full" /><span className="sr-only">{text}</span></div>;
}

export function DataState({ resource, retry, children }: { resource: Resource<unknown>; retry: () => void; children: ReactNode }) {
  // Read again after a failure, the failure stays until the answer.
  if (resource.error && !resource.data) return <ProblemAlert problem={{ what: "The server's readings did not load", why: resource.error, next: "", technical: resource.technical ?? "", status: 0 }} onRetry={retry} retrying={resource.loading} testId="data-problem" />;
  if (resource.loading && !resource.data) return <LoadingState label="Loading server readings" />;
  return <>
    {resource.error && <Alert variant="warning" role="status" className="mb-4">
      <TriangleAlert aria-hidden="true" />
      <AlertTitle>Showing the last readings</AlertTitle>
      <AlertDescription className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2"><span>The newest readings did not arrive.</span>
        <RetryButton onRetry={retry} retrying={resource.loading} /></AlertDescription>
    </Alert>}
    {/* A part that is loaded only now waits in its own place: without this
        the page around it, already read, would give way to "Loading page". */}
    <Suspense fallback={<LoadingState label="Loading server readings" />}>{children}</Suspense>
  </>;
}

function useReport(id: PageId, resource: Resource<unknown>) {
  const { setPageResource } = useShell();
  useEffect(() => { setPageResource(id, resource); }, [id, resource, setPageResource]);
}

// The address's search part, for filters kept in the URL (?q=, ?state=).
function useSearchParam(name: string): [string, (value: string, fallback?: string) => void] {
  const navigate = useNavigate();
  const pathname = useRouterState({ select: (s) => s.location.pathname });
  const search = useRouterState({ select: (s) => s.location.search as Record<string, unknown> });
  const raw = search[name];
  const value = typeof raw === "string" ? raw : typeof raw === "number" ? String(raw) : "";
  const set = useCallback((next: string, fallback = "") => {
    void navigate({ to: pathname, search: (prev: Record<string, unknown>) => ({ ...prev, [name]: next && next !== fallback ? next : undefined }), replace: true });
  }, [navigate, pathname, name]);
  return [value, set];
}

export function HomeView() {
  // Home decides by who is signed in: the admin's Home, or a customer's own
  // (shell/Home.tsx, HomeScreen).
  return <HomeScreen />;
}

export function ServerTabs({ active }: { active: PageId }) {
  return <nav aria-label="Server sections" className="mb-6 flex flex-wrap gap-1 border-b border-border">
    {serverTabs.map((id) => {
      const page = pageById(id);
      const current = id === active;
      return <Link key={id} to={page.path} activeOptions={{ exact: true }} data-testid={id === "server" ? "tab-services" : page.testId} aria-current={current ? "page" : undefined}
        className={`-mb-px border-b-2 px-2 py-2 sm:px-3 text-sm font-medium transition-colors ${current ? "border-primary text-foreground" : "border-transparent text-muted-foreground hover:border-border hover:text-foreground"}`}>
        {id === "server" ? "Overview" : page.label}
      </Link>;
    })}
  </nav>;
}

export function ServicesView() {
  const shell = useShell();
  const [query, setQuery] = useSearchParam("q");
  const [state, setState] = useSearchParam("state");
  const filter = state === "running" || state === "stopped" ? state : "all";
  const nameServer = useSecondNameServer();
  const second = <SecondNameServer reading={nameServer} />;
  return <><ServerTabs active="server" />
    {!shell.services.data && !shell.server.data && second}
    <DataState resource={shell.services.data ? shell.services : shell.server} retry={shell.refresh}>
      <ServerOverview report={shell.server.data} services={shell.services.data} second={second} range={shell.range} setRange={shell.setRange}
        query={query} setQuery={(q) => setQuery(q)} filter={filter} setFilter={(f) => setState(f, "all")} />
    </DataState>
  </>;
}

export function StorageView() {
  const shell = useShell();
  return <><ServerTabs active="storage" /><DataState resource={shell.server} retry={shell.refresh}>{shell.server.data && <Storage report={shell.server.data} />}</DataState></>;
}

export function NetworkView() {
  const shell = useShell();
  return <><ServerTabs active="network" /><DataState resource={shell.server} retry={shell.refresh}>{shell.server.data && <NetworkResources report={shell.server.data} range={shell.range} setRange={shell.setRange} />}</DataState></>;
}

// Which log, and whether only its problems, are in the address, so a
// service's Log button and a shared link open the same one.
export function ServerLogsView() {
  const [service, setService] = useSearchParam("service");
  const [show, setShow] = useSearchParam("show");
  return <><ServerTabs active="server-logs" /><Suspense fallback={<LoadingState label="Loading the logs" />}><ServerLogs service={service} setService={setService} problems={show === "problems"} setProblems={(only) => setShow(only ? "problems" : "")} /></Suspense></>;
}

export function BackupStorageView() {
  return <BackupStorage />;
}

export function UpdatesView() {
  return <Updates />;
}

export function ActivityView() {
  const shell = useShell();
  const trail = useResource("/api/v1/trail", validTrail, shell.revision);
  useReport("activity", trail);
  // One customer's part of the record is an address of its own
  // (/activity?customer=bakery), so a reload and a shared link keep it.
  const [customer, setCustomer] = useSearchParam("customer");
  return <div className="flex min-w-0 flex-col gap-8">
    <ActivityLog customer={customer} onEveryone={() => setCustomer("")} />
    <DataState resource={trail} retry={shell.refresh}>{trail.data && <Trail report={trail.data} />}</DataState>
  </div>;
}

// "2026-12" as "December 2026" in the reader's language.
function monthName(month: string): string {
  const [year, number] = month.split("-").map(Number);
  if (!year || !number) return month;
  return (globalThis.panelDate ?? String)(new Intl.DateTimeFormat(globalThis.panelLocale, { month: "long", year: "numeric", timeZone: "UTC" }).format(new Date(Date.UTC(year, number - 1, 1))));
}

// AI spending: this month's limit and what of it is used, as one row.
function Spending({ report }: { report: BudgetReport }) {
  const used = report.spent_usd_micros + report.reserved_usd_micros;
  return <>
    {(report.over_cap || report.reconciliation_required) && <Alert variant="destructive">
      <TriangleAlert aria-hidden="true" />
      <AlertTitle>Paid AI work is stopped</AlertTitle>
      <AlertDescription>{report.over_cap ? "This month's spending reached its limit. It starts again next month." : "The spending record needs its costs checked before more paid work runs."}</AlertDescription>
    </Alert>}
    <SettingRows labelledBy="ai-spending-heading">
      <SettingRow title={monthName(report.month)} state={<div className="tabular-nums">
        <span className="text-foreground">{usd(report.remaining_usd_micros)} left of {usd(report.cap_usd_micros)}.</span> {usd(report.spent_usd_micros)} spent, {usd(report.reserved_usd_micros)} reserved. {report.approval_required ? "An admin approves each paid task." : "Paid tasks run without approval."}
      </div>} below={report.cap_usd_micros > 0 && <Meter aria-label="Spent and reserved" className="max-w-md" value={Math.min(used, report.cap_usd_micros)} max={report.cap_usd_micros}
        getAriaValueText={() => `${usd(used)} spent or reserved of ${usd(report.cap_usd_micros)}`} />} />
    </SettingRows>
  </>;
}

// Settings: Your business, Brand customers see, Notice to customers, Status page, Alerts, Tell other programs, AI help, What customers may change,
// Terminals, Panel address, AI spending and Other settings, with the list of
// them beside (SettingsNav). Each section has the id its address names
// (/settings#alerts) and a heading that can take focus.
export function SettingsView() {
  const shell = useShell();
  const budget = useResource("/api/v1/budget", validBudget, shell.revision);
  useReport("settings", budget);
  const current = useSectionJump();
  const sections = sectionsFor(shell.viewer.can);
  return <div className="flex min-w-0 flex-col gap-6 lg:grid lg:grid-cols-[11rem_minmax(0,1fr)] lg:items-start lg:gap-8">
    <SettingsNav sections={sections} current={current} />
    <div className="flex w-full max-w-3xl min-w-0 flex-col gap-8">
      <YourBusiness />
      {sections.some((section) => section.id === "brand") && <BrandSettings owner="server" />}
      <CustomerNoticeSettings />
      <StatusPageSettings />
      <AlertsSettings />
      <TellPrograms />
      <AIHelpSettings />
      {sections.some((section) => section.id === "ai-assistants") && <section id="ai-assistants" aria-labelledby="ai-assistants-heading" className="flex scroll-mt-20 flex-col gap-3" data-testid="ai-assistants">
        <SectionHeader id="ai-assistants-heading" title="AI assistants" tabIndex={-1}>Ask an assistant you already use, such as Claude or Cursor, about this server&apos;s websites. It connects over MCP.</SectionHeader>
        <SettingRows labelledBy="ai-assistants-heading">
          <Suspense fallback={<div className="py-4"><Skeleton className="h-9 w-full max-w-md" /></div>}><Assistants /></Suspense>
        </SettingRows>
      </section>}
      <CustomersPhp />
      {sections.some((section) => section.id === "terminals") && <section id="terminals" aria-labelledby="terminals-heading" className="flex scroll-mt-20 flex-col gap-3" data-testid="terminals">
        <SectionHeader id="terminals-heading" title="Terminals on websites" tabIndex={-1}>A command line on a website's page, as that website's own Linux user and never as root.</SectionHeader>
        <SettingRows labelledBy="terminals-heading">
          <div className="flex flex-col gap-3 py-4">
            <Suspense fallback={<Skeleton className="h-9 w-full max-w-md" />}><TerminalsSwitch /></Suspense>
            <Disclosure label="Who can open one">Only an admin's own sign-in: no customer, no reseller and no API token.</Disclosure>
          </div>
        </SettingRows>
      </section>}
      <PanelAddress />
      <section id="ai-spending" aria-labelledby="ai-spending-heading" className="flex scroll-mt-20 flex-col gap-3">
        <SectionHeader id="ai-spending-heading" title="AI spending" tabIndex={-1}>Only paid work recorded with <code>panelctl budget</code> counts here, not AI help.</SectionHeader>
        <DataState resource={budget} retry={shell.refresh}>{budget.data && <Spending report={budget.data} />}</DataState>
      </section>
      {/* Where the other settings an admin looks for live. */}
      <nav id="other-settings" aria-labelledby="other-settings-heading" className="flex scroll-mt-20 flex-col gap-3">
        <h2 id="other-settings-heading" tabIndex={-1} className="outline-none">Other settings</h2>
        <ul role="list" className="divide-y divide-border rounded-lg border border-border bg-card px-4 md:px-6">
          {([["account", "Password, authenticator app, passkeys"], ["security", "Sessions, admins, API tokens, firewall, malware scanning"], ["backup-storage", "Backup storage and schedule"], ["email", "Where customers' email lives, and what this panel does for it"], ["servers", "Look at your other Sifruno servers from here"]] as const).map(([id, what]) => <li key={id}>
            <Link to={pageById(id).path} className="flex items-center gap-3 py-3 text-sm hover:text-primary">
              <span className="flex min-w-0 flex-1 flex-col"><span className="font-medium">{pageById(id).label}</span><span className="text-muted-foreground">{what}</span></span>
              <ChevronRight className="size-4 shrink-0 text-muted-foreground rtl:rotate-180" aria-hidden="true" />
            </Link>
          </li>)}
        </ul>
      </nav>
    </div>
  </div>;
}

const noOwnLanding: readonly string[] = [];

export function SecurityView() {
  const { revision, setPageResource } = useShell();
  const onStatus = useCallback((value: Resource<unknown>) => setPageResource("security", value), [setPageResource]);
  // A check's button, and search, may name a part of this page.
  useLateLanding(noOwnLanding);
  // How safe the server is first, then the sessions, the firewall and
  // malware scanning on this server (an admin's).
  return <div className="flex w-full min-w-0 flex-col gap-8">
    <Suspense fallback={null}><SecurityAdvice /></Suspense>
    <Access revision={revision} onStatus={onStatus} />
    <Suspense fallback={null}><ServerFirewall /></Suspense>
    <MalwareScanner />
  </div>;
}

// An admin's customers, or a reseller's own. The shell opens it to nobody
// else; each keeps its own state, also when an admin goes back to its own view
// here.
export function CustomersView() {
  const { viewer } = useShell();
  return <Customers key={viewer.restricted ? "own" : "all"} mine={viewer.restricted} />;
}

// One customer's page, an admin's. Keyed by the username, so moving from one
// customer to another starts fresh.
export function CustomerView({ username }: { username: string }) {
  return <CustomerPage key={username} username={username} />;
}

export function PlansView() {
  return <Plans />;
}

// Email: a customer's view or an admin's, by who is signed in.
export function EmailView() {
  const [site] = useSearchParam("site");
  return <Email site={site} />;
}

export function AccountView() {
  return <CustomerAccount />;
}

// Where a customer's setup link lands; the secret is in the address's #.
export function CustomerSetupView() {
  return <CustomerSetup />;
}

// Where a link from the hosting control panel lands; the secret is in the address's #.
export function CustomerSignInView() {
  return <CustomerSignIn />;
}

// Where the emailed link for a forgotten password lands; the secret is in the address's #.
export function NewPasswordView() {
  return <NewPassword />;
}

export function AdminsView() {
  return <Admins />;
}

export function DnsView() {
  return <DnsZonesPage />;
}

export function CertificatesView() {
  return <CertificatesPage />;
}

// What an admin's customers ask for, or a reseller's own: a change of who
// looks starts the page again.
export function RequestsView() {
  const { viewer } = useShell();
  return <RequestsPage key={viewer.restricted ? "own" : "all"} mine={viewer.restricted} />;
}

export function MailQueueView() {
  return <MailQueuePage />;
}

export function ServersView() {
  return <Servers />;
}

export function ApiTokensView() {
  return <ApiTokens />;
}

export function FirewallView() {
  return <FirewallPage />;
}

export function NewWebsiteView() {
  return <NewWebsite />;
}

// Keyed by the id, so moving from one setup job to another starts fresh.
export function WebsiteJobView({ jobId }: { jobId: string }) {
  return <WebsiteJob key={jobId} jobId={jobId} />;
}

export function MoveWebsiteView() {
  return <MoveWebsite />;
}

// Keyed by the id, so moving from one move to another starts fresh.
export function MoveJobView({ jobId }: { jobId: string }) {
  return <MoveJob key={jobId} jobId={jobId} />;
}

export function WebsitesView() {
  return <WebsitesList />;
}

// One website's panel. Keyed by the website and by who looks at it, so
// another website, and the same one viewed as its customer, start fresh:
// what the admin had read is not shown in the customer's view.
export function WebsiteView({ accountId }: { accountId: string }) {
  const { viewer } = useShell();
  return <WebsiteLayout key={`${accountId} ${viewer.session?.view_as ?? ""}`} accountId={accountId} />;
}

// Websites → Files: choose a website, then its Files page opens.
export function FilesView() {
  return <FilesSitePicker />;
}

// Kept-alive screens (Static sites and their files, Backups, Customers) are rendered by the
// shell itself so their unsaved state survives navigation; their routes only
// claim the URL.
export function ShellRendered() {
  return null;
}

export function NotFoundView() {
  return <Alert variant="info">
    <CircleHelp aria-hidden="true" />
    <AlertTitle>This page does not exist</AlertTitle>
    <AlertDescription className="flex flex-col items-start gap-3"><span>The address may be old or mistyped.</span><Link to="/" activeOptions={{ exact: true }} className={buttonVariants({ size: "sm" })}>Go to Home</Link></AlertDescription>
  </Alert>;
}
