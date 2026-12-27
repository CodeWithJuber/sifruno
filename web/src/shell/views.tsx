import { lazy, Suspense, useCallback, useEffect } from "react";
import type { ReactNode } from "react";
import { Link, useNavigate, useRouterState } from "@tanstack/react-router";
import { ChevronRight, CircleHelp, RefreshCw, TriangleAlert } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button, buttonVariants } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { ServerOverview } from "@/Dashboard";
import { useResource, validBudget, validTrail } from "@/lib/api";
import type { Resource } from "@/lib/api";
import { AlertsSettings } from "@/shell/Alerts";
import { AIHelpSettings } from "@/shell/AIHelp";
import { ActivityLog } from "@/shell/Activity";
import { useShell } from "@/shell/context";
import { CustomersPhp } from "@/shell/CustomersPhp";
import { YourBusiness } from "@/shell/HostContact";
import { PanelAddress } from "@/shell/PanelAddress";
import { SecondNameServer } from "@/shell/SecondNameServer";
import { pageById, serverTabs } from "@/shell/pages";
import { SettingsNav, useSectionJump } from "@/shell/SettingsNav";
import { sectionsFor } from "@/lib/settings-sections";
import type { PageId } from "@/shell/pages";

const HomeScreen = lazy(() => import("@/shell/Home").then((m) => ({ default: m.HomeScreen })));
const Trail = lazy(() => import("@/Tools").then((m) => ({ default: m.Trail })));
const Budget = lazy(() => import("@/Tools").then((m) => ({ default: m.Budget })));
const Access = lazy(() => import("@/Access"));
const Admins = lazy(() => import("@/Admins").then((m) => ({ default: m.Admins })));
const ApiTokens = lazy(() => import("@/ApiTokens").then((m) => ({ default: m.ApiTokens })));
const Storage = lazy(() => import("@/HostResources").then((m) => ({ default: m.Storage })));
const NetworkResources = lazy(() => import("@/HostResources").then((m) => ({ default: m.NetworkResources })));
const PanelPreview = lazy(() => import("@/PanelPreview"));
const TerminalsSwitch = lazy(() => import("@/shell/Terminals").then((m) => ({ default: m.TerminalsSwitch })));
const Servers = lazy(() => import("@/Servers").then((m) => ({ default: m.Servers })));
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
const CustomerAccount = lazy(() => import("@/CustomerLogin").then((m) => ({ default: m.CustomerAccount })));
const Email = lazy(() => import("@/Email").then((m) => ({ default: m.Email })));
const CustomerSignIn = lazy(() => import("@/CustomerLogin").then((m) => ({ default: m.CustomerSignIn })));
const CustomerSetup = lazy(() => import("@/CustomerLogin").then((m) => ({ default: m.CustomerSetup })));

export function LoadingState({ label }: { label: string }) {
  const text = label.endsWith("…") ? label : `${label}…`;
  return <div className="flex flex-col gap-4" role="status" aria-label={text}><Skeleton className="h-28 w-full" /><Skeleton className="h-64 w-full" /><span className="sr-only">{text}</span></div>;
}

export function DataState({ resource, retry, children }: { resource: Resource<unknown>; retry: () => void; children: ReactNode }) {
  if (resource.loading && !resource.data) return <LoadingState label="Loading server readings" />;
  if (resource.error && !resource.data) return <ProblemAlert problem={{ what: "The server's readings did not load", why: resource.error, next: "", technical: resource.technical ?? "", status: 0 }} onRetry={retry} testId="data-problem" />;
  return <>
    {resource.error && <Alert variant="warning" role="status" className="mb-4">
      <TriangleAlert aria-hidden="true" />
      <AlertTitle>Showing the last readings</AlertTitle>
      <AlertDescription className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2"><span>The newest readings did not arrive.</span>
        <Button variant="outline" size="sm" onClick={retry} disabled={resource.loading} focusableWhenDisabled><RefreshCw className={resource.loading ? "motion-safe:animate-spin" : undefined} aria-hidden="true" />{resource.loading ? "Trying…" : "Try again"}</Button></AlertDescription>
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
  return <><ServerTabs active="server" />
    <SecondNameServer />
    <DataState resource={shell.services.data ? shell.services : shell.server} retry={shell.refresh}>
      <ServerOverview report={shell.server.data} services={shell.services.data} range={shell.range} setRange={shell.setRange}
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
  return <div className="flex min-w-0 flex-col gap-8">
    <ActivityLog />
    <DataState resource={trail} retry={shell.refresh}>{trail.data && <Trail report={trail.data} />}</DataState>
  </div>;
}

// Settings: Your business, Alerts, AI help, What customers may change, Panel address,
// AI spending and Other settings, with the
// list of them at the top (SettingsNav). Each section has the id its
// address names (/settings#alerts) and a heading that can take focus.
export function SettingsView() {
  const shell = useShell();
  const budget = useResource("/api/v1/budget", validBudget, shell.revision);
  useReport("settings", budget);
  const current = useSectionJump();
  const sections = sectionsFor(shell.viewer.can);
  return <div className="flex min-w-0 flex-col gap-6 lg:grid lg:grid-cols-[11rem_minmax(0,1fr)] lg:items-start lg:gap-8">
    <SettingsNav sections={sections} current={current} />
    <div className="flex min-w-0 flex-col gap-8">
      <YourBusiness />
      <AlertsSettings />
      <AIHelpSettings />
      <CustomersPhp />
      {sections.some((section) => section.id === "terminals") && <section id="terminals" aria-labelledby="terminals-heading" className="flex scroll-mt-20 flex-col gap-3" data-testid="terminals">
        <div><h2 id="terminals-heading" tabIndex={-1} className="outline-none">Terminals on websites</h2><div className="mt-1 max-w-prose text-sm text-muted-foreground">A command line in the browser on a website's page, as that website's own Linux user and never as root. Only an admin's own sign-in can open one: no customer, no reseller and no API token.</div></div>
        <Suspense fallback={<Skeleton className="h-9 w-full max-w-md" />}><TerminalsSwitch /></Suspense>
      </section>}
      <PanelAddress />
      <section id="ai-spending" aria-labelledby="ai-spending-heading" className="flex scroll-mt-20 flex-col gap-3">
        <div><h2 id="ai-spending-heading" tabIndex={-1} className="outline-none">AI spending</h2><div className="mt-1 max-w-prose text-sm text-muted-foreground">Only paid work recorded with <code>panelctl budget</code> counts here. AI help does not: set a limit for it with your AI service.</div></div>
        <DataState resource={budget} retry={shell.refresh}>{budget.data && <Budget report={budget.data} />}</DataState>
      </section>
      {/* Where the other settings an admin looks for live. */}
      <nav id="other-settings" aria-labelledby="other-settings-heading" className="flex scroll-mt-20 flex-col gap-2">
        <h2 id="other-settings-heading" tabIndex={-1} className="outline-none">Other settings</h2>
        <ul role="list" className="flex flex-col">
          {([["account", "Password, authenticator app, passkeys"], ["security", "Sessions, admins, API tokens"], ["backup-storage", "Backup storage and schedule"], ["email", "Where customers' email lives, and what this panel does for it"], ["servers", "Look at your other Sifruno servers from here"]] as const).map(([id, what]) => <li key={id} className="border-t border-border first:border-t-0">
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

export function SecurityView() {
  const { revision, setPageResource } = useShell();
  const onStatus = useCallback((value: Resource<unknown>) => setPageResource("security", value), [setPageResource]);
  return <Access revision={revision} onStatus={onStatus} />;
}

// An admin's customers, or a reseller's own. The shell opens it to nobody
// else; each keeps its own state, also when an admin goes back to its own view
// here.
export function CustomersView() {
  const { viewer } = useShell();
  return <Customers key={viewer.restricted ? "own" : "all"} mine={viewer.restricted} />;
}

export function PlansView() {
  return <Plans />;
}

// Email: a customer's view or an admin's, by who is signed in.
export function EmailView() {
  const [site, setSite] = useSearchParam("site");
  return <Email site={site} onSite={setSite} />;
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

export function AdminsView() {
  return <Admins />;
}

export function ServersView() {
  return <Servers />;
}

export function ApiTokensView() {
  return <ApiTokens />;
}

export function TourView() {
  return <PanelPreview />;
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

// One website's page with its tabs. Keyed by the id, so moving from one
// website to another starts fresh.
export function WebsiteView({ accountId }: { accountId: string }) {
  return <WebsiteLayout key={accountId} accountId={accountId} />;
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
