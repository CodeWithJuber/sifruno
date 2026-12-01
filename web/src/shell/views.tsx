import { lazy, Suspense, useCallback, useEffect } from "react";
import type { ReactNode } from "react";
import { Link, useNavigate } from "@tanstack/react-router";
import { CircleHelp, LogIn, RefreshCw, TriangleAlert } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button, buttonVariants } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { HostingWorkspace, Overview, panel, ServiceInventory } from "@/Dashboard";
import { useResource, validBudget, validTrail } from "@/lib/api";
import type { Resource } from "@/lib/api";
import { useShell } from "@/shell/context";
import { pageById, serverTabs } from "@/shell/pages";
import type { PageId } from "@/shell/pages";

const Trail = lazy(() => import("@/Tools").then((m) => ({ default: m.Trail })));
const Budget = lazy(() => import("@/Tools").then((m) => ({ default: m.Budget })));
const Access = lazy(() => import("@/Access"));
const ApiTokens = lazy(() => import("@/ApiTokens").then((m) => ({ default: m.ApiTokens })));
const Storage = lazy(() => import("@/HostResources").then((m) => ({ default: m.Storage })));
const NetworkResources = lazy(() => import("@/HostResources").then((m) => ({ default: m.NetworkResources })));
const PanelPreview = lazy(() => import("@/PanelPreview"));
const GetStarted = lazy(() => import("@/GetStarted").then((m) => ({ default: m.GetStarted })));
const NewWebsite = lazy(() => import("@/NewWebsite").then((m) => ({ default: m.NewWebsite })));
const WebsiteJob = lazy(() => import("@/NewWebsite").then((m) => ({ default: m.WebsiteJob })));
const MoveWebsite = lazy(() => import("@/MoveWebsite").then((m) => ({ default: m.MoveWebsite })));
const MoveJob = lazy(() => import("@/MoveWebsite").then((m) => ({ default: m.MoveJob })));
const WebsitesList = lazy(() => import("@/WebsitesPage").then((m) => ({ default: m.WebsitesList })));
const WebsiteLayout = lazy(() => import("@/WebsiteLayout").then((m) => ({ default: m.WebsiteLayout })));
const BackupStorage = lazy(() => import("@/BackupStorage").then((m) => ({ default: m.BackupStorage })));
const FilesSitePicker = lazy(() => import("@/SiteFiles").then((m) => ({ default: m.FilesSitePicker })));
const Customers = lazy(() => import("@/Customers").then((m) => ({ default: m.Customers })));
const CustomerAccount = lazy(() => import("@/CustomerLogin").then((m) => ({ default: m.CustomerAccount })));
const CustomerSetup = lazy(() => import("@/CustomerLogin").then((m) => ({ default: m.CustomerSetup })));

export function LoadingState({ label }: { label: string }) {
  return <div className="flex flex-col gap-4" role="status" aria-label={label}><Skeleton className="h-28 w-full" /><Skeleton className="h-64 w-full" /><span className="sr-only">{label}</span></div>;
}

export function DataState({ resource, retry, children }: { resource: Resource<unknown>; retry: () => void; children: ReactNode }) {
  if (resource.loading && !resource.data) return <LoadingState label="Loading server data" />;
  if (resource.error && !resource.data) return <ProblemAlert problem={{ what: "Server data is unavailable", why: resource.error, next: "Check that the Sifruno service is running, then try again.", technical: "", status: 0 }} onRetry={retry} testId="data-problem" />;
  return <>
    {resource.error && <Alert variant="warning" role="status" className="mb-4">
      <TriangleAlert aria-hidden="true" />
      <AlertTitle>Showing the last successful reading</AlertTitle>
      <AlertDescription className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2"><span>{resource.error}</span>
        <Button variant="outline" size="sm" onClick={retry}><RefreshCw aria-hidden="true" />Try again</Button></AlertDescription>
    </Alert>}
    {children}
  </>;
}

function useReport(id: PageId, resource: Resource<unknown>) {
  const { setPageResource } = useShell();
  useEffect(() => { setPageResource(id, resource); }, [id, resource, setPageResource]);
}

export function HomeView() {
  const shell = useShell();
  const navigate = useNavigate();
  // A customer's Home is its websites; the server's readings are the admin's.
  if (shell.viewer.restricted) return <WebsitesList />;
  // The checklist reads admin-only routes, so it waits for an admin's sign-in.
  // On the server itself Home opens without one, so it says so and offers it.
  const admin = !shell.publicPreview && Boolean(shell.viewer.session);
  const signedOut = !shell.publicPreview && !shell.viewer.session;
  return <div className="flex min-w-0 flex-col gap-6">
    {admin && <Suspense fallback={<LoadingState label="Loading Get started" />}><GetStarted revision={shell.revision} origin={window.location.origin} /></Suspense>}
    {signedOut && <section className={`${panel} flex flex-wrap items-center gap-x-4 gap-y-3 p-4 md:px-6`} aria-labelledby="home-sign-in-heading" data-testid="home-sign-in">
      <LogIn className="size-5 shrink-0 text-primary" aria-hidden="true" />
      <div className="min-w-0 flex-1 basis-56">
        <h2 id="home-sign-in-heading">Sign in to see what is next</h2>
        <div className="mt-1 text-sm text-muted-foreground">You are not signed in. Once you are, Get started lists what this server still needs, and your websites and customers open.</div>
      </div>
      <Button className="shrink-0" onClick={shell.askSignIn} data-testid="home-sign-in-action"><LogIn aria-hidden="true" />Sign in</Button>
    </section>}
    <HostingWorkspace publicPreview={shell.publicPreview} platform={shell.platform.data} onNavigate={(to) => navigate({ to })} onPreview={() => navigate({ to: "/tour" })} />
    <section className="flex min-w-0 flex-col gap-4" aria-labelledby="monitoring-heading">
      <div className="flex items-center justify-between gap-4">
        <div className="min-w-0"><h2 id="monitoring-heading">Server monitoring</h2><div className="mt-1 text-sm text-muted-foreground">Measured resources and installed services.</div></div>
        <Badge variant="outline" className="text-muted-foreground">Read-only</Badge>
      </div>
      <DataState resource={shell.server} retry={shell.refresh}>{shell.server.data && <Overview report={shell.server.data} platform={shell.platform.data} range={shell.range} setRange={shell.setRange} />}</DataState>
      <DataState resource={shell.services} retry={shell.refresh}>{shell.services.data && <ServiceInventory report={shell.services.data} compact query={shell.serviceQuery} setQuery={shell.setServiceQuery} viewAll={() => navigate({ to: "/server" })} />}</DataState>
    </section>
  </div>;
}

export function ServerTabs({ active }: { active: PageId }) {
  const { publicPreview } = useShell();
  // The public demo has no backup storage; it shows only its own tabs.
  const tabs = serverTabs.filter((id) => !publicPreview || pageById(id).audience !== "private");
  return <nav aria-label="Server sections" className="mb-6 flex flex-wrap gap-1 border-b border-border">
    {tabs.map((id) => {
      const page = pageById(id);
      const current = id === active;
      return <Link key={id} to={page.path} activeOptions={{ exact: true }} data-testid={id === "server" ? "tab-services" : page.testId} aria-current={current ? "page" : undefined}
        className={`-mb-px border-b-2 px-2 py-2 sm:px-3 text-sm font-medium transition-colors ${current ? "border-primary text-foreground" : "border-transparent text-muted-foreground hover:border-border hover:text-foreground"}`}>
        {id === "server" ? "Services" : page.label}
      </Link>;
    })}
  </nav>;
}

export function ServicesView() {
  const shell = useShell();
  return <><ServerTabs active="server" /><DataState resource={shell.services} retry={shell.refresh}>{shell.services.data && <ServiceInventory report={shell.services.data} query={shell.serviceQuery} setQuery={shell.setServiceQuery} />}</DataState></>;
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
  return <><ServerTabs active="backup-storage" /><BackupStorage /></>;
}

export function ActivityView() {
  const shell = useShell();
  const trail = useResource("/api/v1/trail", validTrail, shell.revision);
  useReport("activity", trail);
  return <DataState resource={trail} retry={shell.refresh}>{trail.data && <Trail report={trail.data} />}</DataState>;
}

export function SettingsView() {
  const shell = useShell();
  const budget = useResource("/api/v1/budget", validBudget, shell.revision);
  useReport("settings", budget);
  return <section aria-labelledby="ai-spending-heading" className="flex flex-col gap-3">
    <div><h2 id="ai-spending-heading">AI spending</h2><p className="mt-1 text-sm">Paid AI work stops when this month's limit is reached.</p></div>
    <DataState resource={budget} retry={shell.refresh}>{budget.data && <Budget report={budget.data} />}</DataState>
  </section>;
}

export function SecurityView() {
  const { revision, setPageResource } = useShell();
  const onStatus = useCallback((value: Resource<unknown>) => setPageResource("security", value), [setPageResource]);
  return <Access revision={revision} onStatus={onStatus} />;
}

export function CustomersView() {
  return <Customers />;
}

export function AccountView() {
  return <CustomerAccount />;
}

// Where a customer's setup link lands; the secret is in the address's #.
export function CustomerSetupView() {
  return <CustomerSetup />;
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
  return <Alert variant="info" role={undefined}>
    <CircleHelp aria-hidden="true" />
    <AlertTitle>This page does not exist</AlertTitle>
    <AlertDescription className="flex flex-col items-start gap-3"><span>The address may be old or mistyped. Pages moved when the menu was rebuilt.</span><Link to="/" activeOptions={{ exact: true }} className={buttonVariants({ variant: "outline", size: "sm" })}>Go to Home</Link></AlertDescription>
  </Alert>;
}
