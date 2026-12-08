import { lazy } from "react";
import { Link } from "@tanstack/react-router";
import { CircleAlert, CircleCheck, Globe, LogIn, Plus, TriangleAlert } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
import { Button, buttonVariants } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { FigureRow, panel, PreviewTour, ResourceChart, serverFigures } from "@/Dashboard";
import { GetStarted } from "@/GetStarted";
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

function AttentionList({ items, primary }: { items: Attention[]; primary: boolean }) {
  return <section className={`${panel} min-w-0 overflow-hidden`} aria-labelledby="attention-heading" data-testid="attention">
    <h2 id="attention-heading" className="px-4 pt-4 pb-3 md:px-6">Needs attention <span className="font-normal text-muted-foreground tabular-nums">{items.length}</span></h2>
    <ul role="list" className="border-t border-border">
      {items.map((item, index) => <li key={item.id} className="flex flex-wrap items-center gap-x-3 gap-y-2 border-t border-border px-4 py-3 first:border-t-0 md:px-6" data-testid={`attention-${item.id}`} data-tone={item.tone}>
        {item.tone === "danger" ? <CircleAlert className="size-5 shrink-0 text-destructive" aria-hidden="true" /> : <TriangleAlert className="size-5 shrink-0 text-warning" aria-hidden="true" />}
        <div className="min-w-0 flex-1 basis-56">
          <h3 className="text-sm font-medium wrap-anywhere text-foreground"><span className="sr-only">{item.tone === "danger" ? "Problem: " : "Warning: "}</span>{item.title}</h3>
          {item.detail && <div className="text-sm text-muted-foreground wrap-anywhere">{item.detail}</div>}
        </div>
        <Link to={item.action.to} className={buttonVariants({ variant: primary && index === 0 ? "default" : "secondary", size: "sm" })}>{item.action.label}</Link>
      </li>)}
    </ul>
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
          <Link to={site.to} className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-4 gap-y-1 px-4 py-3 text-sm transition-colors hover:bg-muted focus-visible:relative focus-visible:-outline-offset-2 md:grid-cols-[minmax(0,1fr)_8rem_auto] md:px-6" data-testid="home-website">
            <span className="min-w-0">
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
  const home = useHome({ revision: shell.revision, server: shell.server.data, origin: window.location.origin, restricted: shell.viewer.restricted });
  const quiet = home.attention.length === 0;
  return <div className="flex min-w-0 flex-col gap-6">
    <section aria-labelledby="this-server-heading" className="flex min-w-0 flex-col gap-3">
      <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1">
        <h2 id="this-server-heading">This server</h2>
        {quiet && !home.setup.shown && <span className="flex items-center gap-2 text-sm text-muted-foreground" data-testid="all-clear"><CircleCheck className="size-4 text-success" aria-hidden="true" />Nothing needs attention</span>}
        {shell.server.loadedAt && <StatusLight tone={shell.server.error ? "danger" : "success"} label={shell.server.error ? "Not updating" : "Live"} at={shell.server.loadedAt} className="text-xs md:hidden" />}
      </div>
      <FigureRow label="This server" testId="server-overview" sampledAt={shell.server.data?.sampled_at}
        figures={home.strip.map((f) => ({ label: f.label, value: f.value, tone: f.tone, word: f.detail, to: f.to, testId: `strip-${f.id}` }))} />
    </section>
    {!quiet && <AttentionList items={home.attention} primary={home.primary.source === "attention"} />}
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
