import { lazy, useEffect, useRef } from "react";
import { Link } from "@tanstack/react-router";
import { BellRing, ChevronRight, CircleAlert, CircleCheck, Globe, LogIn, Plus, RefreshCw, TriangleAlert } from "lucide-react";
import { InstallerSteps } from "@/components/command-line";
import { ProblemAlert } from "@/components/problem-alert";
import { Button, buttonVariants } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { FigureRow, panel, PreviewTour, ResourceChart, serverFigures } from "@/Dashboard";
import { GetStarted } from "@/GetStarted";
import { alertSettings, homeAlertWords, readRoute } from "@/lib/alerts-api";
import { useShell } from "@/shell/context";
import type { Attention, HomeModel } from "@/shell/home-model";
import { StatusLight } from "@/components/ui/status-light";
import { useHome } from "@/shell/use-home";
import { DataState } from "@/shell/views";

// Home, laid out. The admin's: "This server" (the figures that matter, each
// with its status light), what needs attention with one action each, Get
// started while setup is not done, and the websites. Everything it shows
// comes from useHome (state and verbs) and home-model (the rules); this file
// is layout. A customer's login gets its own Home (CustomerHome.tsx), loaded
// only for it.

const CustomerHome = lazy(() => import("@/shell/CustomerHome").then((m) => ({ default: m.CustomerHome })));

const quietLink = "font-medium text-primary underline-offset-4 hover:underline";

// The server's checks could not be read: one quiet line, with Try again.
function AlertsUnread({ retry, trying, className = "" }: { retry: () => void; trying: boolean; className?: string }) {
  return <div className={`flex flex-wrap items-center gap-x-3 gap-y-2 text-sm text-muted-foreground ${className}`} data-testid="home-alerts-unread">
    <span className="min-w-0 flex-1 basis-56">{homeAlertWords.unread}</span>
    <Button type="button" variant="outline" size="sm" onClick={retry} disabled={trying} focusableWhenDisabled data-testid="home-alerts-retry">
      <RefreshCw className={trying ? "motion-safe:animate-spin" : undefined} aria-hidden="true" />{trying ? homeAlertWords.trying : homeAlertWords.tryAgain}
    </Button>
  </div>;
}

function AttentionList({ items, primary, alerts, unread, retryAlerts }: { items: Attention[]; primary: boolean; alerts: HomeModel["alerts"]; unread: boolean; retryAlerts: () => void }) {
  return <section className={`${panel} min-w-0 overflow-hidden`} aria-labelledby="attention-heading" data-testid="attention">
    <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1 px-4 pt-4 pb-3 md:px-6">
      <h2 id="attention-heading" tabIndex={-1} className="outline-none">Needs attention <span className="font-normal text-muted-foreground tabular-nums">{items.length}</span></h2>
      {alerts.state !== "none" && <Link to={alertSettings.to} hash={alertSettings.hash} className={`inline-flex items-center gap-1 text-sm ${quietLink}`} data-testid="home-alert-settings">
        {homeAlertWords.settingsLink}<ChevronRight className="size-4 shrink-0 rtl:rotate-180" aria-hidden="true" /></Link>}
    </div>
    <ul role="list" className="border-t border-border">
      {items.map((item, index) => <li key={item.id} className="flex flex-wrap items-center gap-x-3 gap-y-2 border-t border-border px-4 py-3 first:border-t-0 md:px-6" data-testid={`attention-${item.id}`} data-tone={item.tone} data-source={item.source}>
        {item.tone === "danger" ? <CircleAlert className="size-5 shrink-0 text-destructive" aria-hidden="true" /> : <TriangleAlert className="size-5 shrink-0 text-warning" aria-hidden="true" />}
        <div className="min-w-0 flex-1 basis-56">
          <h3 className="text-sm font-medium wrap-anywhere text-foreground"><span className="sr-only">{item.tone === "danger" ? "Problem: " : "Warning: "}</span>{item.title}</h3>
          {item.detail && <div className="text-sm text-muted-foreground wrap-anywhere">{item.detail}</div>}
          {item.install && <InstallerSteps step={item.install} testId={`attention-${item.id}-install`} className="mt-2 text-sm text-foreground wrap-anywhere" />}
        </div>
        <Link to={item.action.to} hash={item.action.hash} className={buttonVariants({ variant: primary && index === 0 ? "default" : "secondary", size: "sm" })} data-testid="attention-action">{item.action.label}</Link>
      </li>)}
    </ul>
    {alerts.offerMessages && <p className="flex flex-wrap items-center gap-x-2 gap-y-1 border-t border-border px-4 py-3 text-sm text-muted-foreground md:px-6" data-testid="home-alerts-offer">
      <BellRing className="size-4 shrink-0" aria-hidden="true" /><span>{homeAlertWords.offerLead}</span>
      <Link to={alertSettings.to} hash={alertSettings.hash} className={quietLink} data-testid="home-alerts-offer-link">{homeAlertWords.offerLink}</Link>
    </p>}
    {unread
      ? <AlertsUnread retry={retryAlerts} trying={alerts.state === "loading"} className="border-t border-border px-4 py-3 md:px-6" /> : null}
  </section>;
}

function Websites({ sites, primary, retry }: { sites: HomeModel["sites"]; primary: boolean; retry: () => void }) {
  return <section className={`${panel} min-w-0 overflow-hidden`} aria-labelledby="home-websites-heading" data-testid="home-websites">
    <div className="flex flex-wrap items-center justify-between gap-3 px-4 pt-4 pb-3 md:px-6">
      <h2 id="home-websites-heading">Websites {sites.total > 0 && <span className="font-normal text-muted-foreground tabular-nums">{sites.total}</span>}</h2>
      <Link to="/websites/new" className={buttonVariants({ variant: primary ? "default" : "secondary", size: "sm" })} data-testid="home-new-website"><Plus aria-hidden="true" />New website</Link>
    </div>
    {sites.loading ? <div className="flex flex-col gap-2 border-t border-border p-4" role="status" aria-label="Loading websites…"><Skeleton className="h-6 w-full" /><Skeleton className="h-6 w-2/3" /></div>
      : sites.error ? <div className="border-t border-border p-4"><ProblemAlert problem={{ what: "Your websites did not load", why: sites.error, next: "Try again. If it keeps failing, check the Panel and Panel helper services on the Server page.", technical: "", status: 0 }} onRetry={retry} testId="home-websites-problem" /></div>
      : sites.rows.length === 0 ? <div className="flex items-center gap-3 border-t border-border px-4 py-4 text-sm text-muted-foreground md:px-6"><Globe className="size-5 shrink-0" aria-hidden="true" />No websites yet.</div>
      : <ul role="list" className="border-t border-border">
        {sites.rows.map((site) => <li key={site.id} className="border-t border-border first:border-t-0">
          <Link to={site.to} className="flex flex-wrap items-center gap-x-4 gap-y-1 px-4 py-3 text-sm transition-colors hover:bg-muted focus-visible:relative focus-visible:-outline-offset-2 md:grid md:grid-cols-[minmax(0,1fr)_8rem_auto] md:px-6" data-testid="home-website">
            <span className="min-w-0 flex-1 basis-48">
              <span className="block font-medium wrap-anywhere text-foreground" translate="no">{site.domain}</span>
              <span className="block text-xs text-muted-foreground md:hidden">{site.kind}</span>
            </span>
            <span className="hidden text-xs text-muted-foreground md:block">{site.kind}</span>
            {site.state.tone === "success" ? <StatusLight tone={site.https.tone} label={site.https.word} /> : <StatusLight tone={site.state.tone} label={site.state.word} />}
          </Link>
        </li>)}
      </ul>}
    {sites.total > sites.rows.length && <div className="border-t border-border px-4 py-3 md:px-6"><Link to="/websites" className="text-sm font-medium text-primary underline-offset-4 hover:underline">All {sites.total.toLocaleString()} websites</Link></div>}
  </section>;
}

function AdminHome() {
  const shell = useShell();
  // The API tokens are read only for a viewer that may: their items say when one ends.
  const home = useHome({ revision: shell.revision, server: shell.server.data, origin: window.location.origin, restricted: shell.viewer.restricted, alerts: shell.viewer.can(readRoute), tokens: shell.viewer.can("GET /api/v1/session/tokens") });
  const quiet = home.attention.length === 0;
  const unreadLine = home.alerts.state === "unread" || (home.alerts.state === "loading" && home.alertsRetrying);
  // Try again answered: its line goes, and with it the button that had
  // focus. Focus then goes to the list it filled, or the top of Home, not
  // to the start of the page; never away from anything else.
  const hadLine = useRef(unreadLine);
  useEffect(() => {
    if (hadLine.current && !unreadLine && (!document.activeElement || document.activeElement === document.body)) {
      document.getElementById(home.attention.length ? "attention-heading" : "this-server-heading")?.focus({ preventScroll: true });
    }
    hadLine.current = unreadLine;
  }, [unreadLine, home.attention.length]);
  return <div className="flex min-w-0 flex-col gap-6">
    <section aria-labelledby="this-server-heading" className="flex min-w-0 flex-col gap-3">
      <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1">
        <h2 id="this-server-heading" tabIndex={-1} className="outline-none">This server</h2>
        {home.allClear && <span className="flex items-center gap-2 text-sm text-muted-foreground" data-testid="all-clear"><CircleCheck className="size-4 text-success" aria-hidden="true" />Nothing needs attention</span>}
        {shell.server.loadedAt && <StatusLight tone={shell.server.error ? "danger" : "success"} label={shell.server.error ? "Not updating" : "Live"} at={shell.server.loadedAt} className="text-xs md:hidden" />}
      </div>
      <FigureRow label="This server" testId="server-overview" sampledAt={shell.server.data?.sampled_at}
        figures={home.strip.map((f) => ({ label: f.label, value: f.value, tone: f.tone, word: f.detail, to: f.to, testId: `strip-${f.id}` }))} />
    </section>
    {!quiet && <AttentionList items={home.attention} primary={home.primary.source === "attention"} alerts={home.alerts} unread={unreadLine} retryAlerts={home.retryAlerts} />}
    {quiet && unreadLine && <AlertsUnread retry={home.retryAlerts} trying={home.alerts.state === "loading"} className={`${panel} px-4 py-3 md:px-6`} />}
    <div className={`grid min-w-0 items-start gap-6 ${home.setup.shown ? "xl:grid-cols-2" : ""}`}>
      <Websites sites={home.sites} primary={home.primary.source === "default"} retry={shell.refresh} />
      <GetStarted setup={home.setup} primaryFromSetup={home.primary.source === "setup"} onHide={home.hideSetup} />
    </div>
  </div>;
}

// Home on the server itself without a session, and the public preview:
// the server's readings, and the way in.
function ReadingsHome({ signedOut }: { signedOut: boolean }) {
  const shell = useShell();
  return <div className="flex min-w-0 flex-col gap-6">
    {signedOut && <section className={`${panel} flex flex-wrap items-center gap-x-4 gap-y-3 p-4 md:px-6`} aria-labelledby="home-sign-in-heading" data-testid="home-sign-in">
      <LogIn className="size-5 shrink-0 text-primary" aria-hidden="true" />
      <div className="min-w-0 flex-1 basis-56">
        <h2 id="home-sign-in-heading">Sign in to see your websites</h2>
        <div className="mt-1 text-sm text-muted-foreground">You are on the server itself, so its readings show without signing in.</div>
      </div>
      <Button className="shrink-0" onClick={shell.askSignIn} data-testid="home-sign-in-action"><LogIn aria-hidden="true" />Sign in</Button>
    </section>}
    {shell.publicPreview && <PreviewTour />}
    <DataState resource={shell.server} retry={shell.refresh}>{shell.server.data && <div className="flex flex-col gap-6">
      <FigureRow figures={serverFigures(shell.server.data)} label="This server's readings" testId="server-overview" sampledAt={shell.server.data.sampled_at} />
      <ResourceChart report={shell.server.data} range={shell.range} setRange={shell.setRange} />
    </div>}</DataState>
  </div>;
}

export function HomeScreen() {
  const shell = useShell();
  // A customer's login, and an admin viewing as a customer: its own websites.
  // The server's readings, Get started and "New website" are the admin's.
  if (!shell.publicPreview && shell.viewer.session && shell.viewer.restricted) return <CustomerHome />;
  if (!shell.publicPreview && shell.viewer.session) return <AdminHome />;
  return <ReadingsHome signedOut={!shell.publicPreview && !shell.viewer.session} />;
}
