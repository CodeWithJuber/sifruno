import { lazy, Suspense, useCallback, useEffect, useId, useMemo, useRef, useState, useSyncExternalStore } from "react";
import { Link, Outlet, useNavigate, useRouterState } from "@tanstack/react-router";
import { ArrowLeft, ChevronDown, Eye, Info, LogOut, Menu, Moon, RefreshCw, Search, ShieldAlert, Sun, UserRound } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Breadcrumb, BreadcrumbItem, BreadcrumbLink, BreadcrumbList, BreadcrumbPage, BreadcrumbSeparator } from "@/components/ui/breadcrumb";
import { Button, buttonVariants } from "@/components/ui/button";
import { Kbd } from "@/components/ui/kbd";
import { Sidebar, SidebarContent, SidebarFooter, SidebarGroup, SidebarGroupContent, SidebarHeader, SidebarMenu, SidebarMenuButton, SidebarMenuItem, SidebarProvider, useSidebar } from "@/components/ui/sidebar";
import { TooltipProvider } from "@/components/ui/tooltip";
import { useResource, validPlatform, validServer, validServices } from "@/lib/api";
import type { Resource } from "@/lib/api";
import type { BackupCopySelection, ZIPImportRequest } from "@/lib/backupCopy";
import type { RestoreHandoff } from "@/lib/restoreHandoff";
import { allows, currentSession, endViewAs as endViewAsRequest, onThisServer, restricted, setupStatus, signOut, viewAsCustomer } from "@/lib/auth-api";
import type { AuthSession } from "@/lib/auth-api";
import { listWebsites } from "@/lib/websites-api";
import type { Website } from "@/lib/websites-api";
import { AuthGate } from "@/shell/AuthGate";
import { CommandPalette } from "@/shell/CommandPalette";
import type { Command, CommandGroup } from "@/shell/CommandPalette";
import { ShellContext } from "@/shell/context";
import type { Crumb, Shell, SiteHandoff } from "@/shell/context";
import { customerPage, menuEntry, pageById, pages, sidebarMenu, visiblePages } from "@/shell/pages";
import type { MenuRole, Page, PageId } from "@/shell/pages";
import { paletteGroups } from "@/shell/palette";
import { splitServices } from "@/shell/server-model";
import { StatusLight } from "@/components/ui/status-light";
import { LoadingState } from "@/shell/views";

const Websites = lazy(() => import("@/Websites"));
const Accounts = lazy(() => import("@/Accounts"));
const Backups = lazy(() => import("@/Backups"));
const FileManager = lazy(() => import("@/FileManager"));

// These screens hold work in progress (uploads, unsaved edits), so once opened
// they stay mounted and are hidden instead of unmounted on navigation.
// "static-sites" is the old Websites screen for static-file sites, and
// "static-files" its file screen; Files in the menu is each website's
// own home folder now (SiteFiles).
const keptAlive = ["static-sites", "static-files", "backups", "hosting-accounts"] as const;
type KeptAlive = (typeof keptAlive)[number];

export function isPublicPreview(): boolean {
  return Boolean(document.querySelector('meta[name="sifruno-public-preview"]'));
}

// Ctrl+K and Cmd+K both open search; show the one this keyboard has.
const shortcutLabel = /Mac|iPhone|iPad/.test(navigator.userAgent) ? "⌘K" : "Ctrl K";

function pageForPath(pathname: string): Page | undefined {
  const path = pathname.length > 1 ? pathname.replace(/\/+$/, "") : pathname;
  return pages.find((p) => p.path === path || p.pattern?.test(path));
}

// The reading direction of the page: a right-to-left language sets dir="rtl"
// on <html>. shadcn's Sidebar places its fixed panel by a physical side, so the
// shell follows the direction and puts the menu on its start side.
function subscribeDirection(onChange: () => void) {
  const observer = new MutationObserver(onChange);
  observer.observe(document.documentElement, { attributes: true, attributeFilter: ["dir"] });
  return () => observer.disconnect();
}
const documentDirection = (): "ltr" | "rtl" => document.documentElement.dir.toLowerCase() === "rtl" ? "rtl" : "ltr";

const focusLost = () => !document.activeElement || document.activeElement === document.body;
const focusMain = () => document.getElementById("panel-main")?.focus({ preventScroll: true });

function initialTheme(): "light" | "dark" {
  try {
    if (localStorage.getItem("sifruno-theme") === "dark") return "dark";
  } catch { /* Persistence is optional: private windows can refuse storage. */ }
  return "light";
}

// The charts' time range lives in the address (?range=300); one minute is
// the default and is left out.
const ranges = ["60", "300", "600"];

export function AppShell() {
  const publicPreview = isPublicPreview();
  const navigate = useNavigate();
  const pathname = useRouterState({ select: (s) => s.location.pathname });
  const rangeParam = useRouterState({ select: (s) => String((s.location.search as Record<string, unknown>).range ?? "") });
  const page = pageForPath(pathname);
  const direction = useSyncExternalStore(subscribeDirection, documentDirection);
  const [theme, setTheme] = useState(initialTheme);
  const [revision, setRevision] = useState(0);
  const range = ranges.includes(rangeParam) ? rangeParam : "60";
  const [paletteOpen, setPaletteOpen] = useState(false);
  const [paletteQuery, setPaletteQuery] = useState("");
  const [paletteSites, setPaletteSites] = useState<Website[]>([]);
  const [visited, setVisited] = useState<ReadonlySet<PageId>>(() => new Set());
  const [filesHandoff, setFilesHandoff] = useState<SiteHandoff>();
  const [backupsHandoff, setBackupsHandoff] = useState<SiteHandoff>();
  const [importRequest, setImportRequest] = useState<ZIPImportRequest>();
  const [pageResources, setPageResources] = useState<Partial<Record<PageId, Resource<unknown>>>>({});
  // The breadcrumb step a page names itself by (a website's domain).
  const [crumb, setCrumb] = useState<Crumb>();
  // Who is signed in. Private pages wait for this; monitoring pages do not.
  const [auth, setAuth] = useState<{ checked: boolean; session: AuthSession | null; adminRequired: boolean; error: string }>({ checked: false, session: null, adminRequired: false, error: "" });
  // Bumped on sign-out so the kept-alive screens drop what they had loaded.
  const [authEpoch, setAuthEpoch] = useState(0);
  // Home's "Sign in" on the server itself: the sign-in form, at ?sign-in=1,
  // until the person signs in or goes back (the browser's Back too).
  const signInAsked = useRouterState({ select: (s) => String((s.location.search as Record<string, unknown>)["sign-in"] ?? "") === "1" });
  const setSignInAsked = useCallback((on: boolean) => {
    void navigate({ to: pathname, search: (prev: Record<string, unknown>) => ({ ...prev, "sign-in": on ? 1 : undefined }), replace: !on });
  }, [navigate, pathname]);
  const handoffSequence = useRef(0);
  // Over the network every reading needs a session, so nothing is fetched
  // until an admin is signed in there. A customer's session never reads the
  // server, on the server itself either.
  const remote = !publicPreview && !onThisServer();
  const limited = restricted(auth.session);
  // Someone opening a setup link is about to be a customer: it sees that menu.
  const menuRole: MenuRole = limited || (!auth.session && page?.id === "setup") ? "customer" : "admin";
  const readingsAllowed = !limited && (!remote || Boolean(auth.session && !auth.adminRequired));
  const platform = useResource(readingsAllowed ? "/api/v1/platform" : null, validPlatform, revision);
  const server = useResource(readingsAllowed ? `/api/v1/server?range_seconds=${range}` : null, validServer, revision, 5000);
  const services = useResource(readingsAllowed ? "/api/v1/services" : null, validServices, revision, 30000);
  const refresh = useCallback(() => setRevision((v) => v + 1), []);
  const setRange = useCallback((value: string) => {
    void navigate({ to: pathname, search: (prev: Record<string, unknown>) => ({ ...prev, range: value === "60" ? undefined : Number(value) }), replace: true });
  }, [navigate, pathname]);
  const setPageResource = useCallback((id: PageId, value: Resource<unknown>) => setPageResources((current) => current[id] === value ? current : { ...current, [id]: value }), []);
  const reporters = useMemo(() => Object.fromEntries(keptAlive.map((id) => [id, (value: Resource<unknown>) => setPageResource(id, value)])) as Record<KeptAlive, (value: Resource<unknown>) => void>, [setPageResource]);
  const consumeImportRequest = useCallback((requestId: number) => setImportRequest((current) => current?.requestId === requestId ? undefined : current), []);
  const consumeFilesHandoff = useCallback((requestId: number) => setFilesHandoff((current) => current?.requestId === requestId ? undefined : current), []);
  const consumeBackupsHandoff = useCallback((requestId: number) => setBackupsHandoff((current) => current?.requestId === requestId ? undefined : current), []);
  const openSiteTool = useCallback((destination: "files" | "backups", siteId: string, siteName: string, restore?: RestoreHandoff) => {
    const request = { requestId: ++handoffSequence.current, siteId, siteName, ...(destination === "backups" && restore ? { restore } : {}) };
    if (destination === "files") setFilesHandoff(request); else setBackupsHandoff(request);
    navigate({ to: pageById(destination === "files" ? "static-files" : destination).path });
  }, [navigate]);
  const openZIPImport = useCallback((snapshot?: BackupCopySelection) => {
    setImportRequest({ requestId: ++handoffSequence.current, snapshot });
    navigate({ to: "/websites/static" });
  }, [navigate]);

  const refreshAuth = useCallback(async () => {
    try {
      const [status, session] = await Promise.all([setupStatus(), currentSession()]);
      setAuth({ checked: true, session, adminRequired: status.admin_required, error: "" });
    } catch (error) {
      setAuth((current) => ({ ...current, checked: true, error: error instanceof Error ? error.message : "The panel could not check your sign-in." }));
    }
  }, []);
  const signedIn = Boolean(auth.session && !auth.adminRequired);
  useEffect(() => { if (!publicPreview) void refreshAuth(); }, [publicPreview, refreshAuth]);
  // A session ends after 30 minutes unused (24 hours if kept signed in) and at its
  // hard limit; notice it on return to the tab or within a minute. This check is
  // not activity, so an open tab still goes idle.
  useEffect(() => {
    if (publicPreview || !auth.session) return;
    const onFocus = () => { void refreshAuth(); };
    window.addEventListener("focus", onFocus);
    const timer = window.setInterval(onFocus, 60000);
    return () => { window.removeEventListener("focus", onFocus); window.clearInterval(timer); };
  }, [publicPreview, auth.session, refreshAuth]);
  const onSession = useCallback((session: AuthSession, adminCreated: boolean) => {
    setAuth((current) => ({ checked: true, session, adminRequired: adminCreated ? false : current.adminRequired, error: "" }));
    setSignInAsked(false);
    // Screens that were open before the session ended pick up the new one.
    refresh();
  }, [refresh, setSignInAsked]);
  const endSession = useCallback(async () => {
    const csrf = auth.session?.csrf_token;
    try { if (csrf) await signOut(csrf); } catch { /* Already ended on the server; clear it here either way. */ }
    setAuth((current) => ({ ...current, session: null }));
    setVisited(new Set());
    setPaletteSites([]);
    setAuthEpoch((value) => value + 1);
  }, [auth.session]);
  // Viewing as a customer changes what the session may see, so the screens
  // kept open drop what they loaded, as at a sign-out.
  const switchView = useCallback((session: AuthSession, to: string) => {
    setAuth((current) => ({ ...current, session }));
    setVisited(new Set());
    setPaletteSites([]);
    setAuthEpoch((value) => value + 1);
    refresh();
    navigate({ to });
  }, [navigate, refresh]);
  const viewAs = useCallback(async (username: string) => {
    if (!auth.session) return;
    switchView(await viewAsCustomer(auth.session.csrf_token, username), "/websites");
  }, [auth.session, switchView]);
  const endViewAs = useCallback(async () => {
    if (!auth.session) return;
    switchView(await endViewAsRequest(auth.session.csrf_token), "/customers");
  }, [auth.session, switchView]);

  const pageId = page?.id;
  // A customer's setup link opens before anyone is signed in. Until the
  // first admin exists, every page is the first-run setup, so a new owner
  // meets it on Home instead of only after opening a private page; until
  // the check answers, a page waits for it rather than flash the panel.
  const gated = !publicPreview && pageId !== "setup" && (page?.audience === "private" || remote || auth.adminRequired || !auth.checked || signInAsked) && !signedIn;
  // A page a customer has no use for; the server refuses its data anyway.
  const adminPage = Boolean(signedIn && limited && page && !customerPage(page));
  useEffect(() => {
    if (!pageId) return;
    if (signedIn && (keptAlive as readonly string[]).includes(pageId)) setVisited((current) => current.has(pageId) ? current : new Set(current).add(pageId));
    // A ZIP import or restore request belongs to the visit that asked for it.
    if (pageId !== "static-sites") setImportRequest(undefined);
    if (pageId !== "backups") setBackupsHandoff((current) => current?.restore ? undefined : current);
  }, [pageId, signedIn]);
  useEffect(() => {
    document.documentElement.classList.toggle("dark", theme === "dark");
    try { localStorage.setItem("sifruno-theme", theme); } catch { /* Optional, see initialTheme. */ }
    // The browser's own bar takes the top bar's colour in each theme.
    const color = getComputedStyle(document.documentElement).getPropertyValue("--card").trim();
    if (color) document.querySelector('meta[name="theme-color"]')?.setAttribute("content", color);
  }, [theme]);
  useEffect(() => {
    const onKey = (event: KeyboardEvent) => {
      if (event.key.toLowerCase() === "k" && (event.ctrlKey || event.metaKey)) {
        event.preventDefault();
        setPaletteOpen((value) => !value);
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, []);
  // The websites in search, read again each time it opens.
  useEffect(() => {
    if (!paletteOpen || publicPreview || !signedIn) return;
    const controller = new AbortController();
    listWebsites({ signal: controller.signal }).then(setPaletteSites).catch(() => { /* Search still lists pages and actions; the websites come back on the next open. */ });
    return () => controller.abort();
  }, [paletteOpen, publicPreview, signedIn]);
  // When the focused control goes away (a Get started link that opened a
  // new page, a row that was removed or hidden), focus would fall to nothing and the
  // next Tab would start again at the top of the page. The page's main
  // region takes it instead, so the keyboard continues from the page's start
  // and a screen reader names the page. A control that moves focus itself
  // (a dialog returning it to its opener) has done so by the next frame, and
  // a sidebar link stays in place and keeps it. Browsers that do not report
  // the loss are caught when the address changes.
  useEffect(() => {
    const onFocusOut = (event: FocusEvent) => {
      const control = event.target;
      if (event.relatedTarget || !(control instanceof Element)) return;
      // A page that is still loading keeps the old one in the document,
      // hidden, until it is ready; so "gone" means removed or hidden, read
      // once the page has settled.
      window.requestAnimationFrame(() => { if ((!control.isConnected || !control.checkVisibility()) && focusLost()) focusMain(); });
    };
    document.addEventListener("focusout", onFocusOut);
    return () => document.removeEventListener("focusout", onFocusOut);
  }, []);
  const previousPath = useRef(pathname);
  useEffect(() => {
    if (previousPath.current === pathname) return;
    previousPath.current = pathname;
    if (focusLost()) focusMain();
  }, [pathname]);

  // A customer's Home reads its own websites, not the server (CustomerHome),
  // and reports that read as Home's.
  const active: Resource<unknown> | undefined = !page ? undefined
    : page.id === "home" && limited ? pageResources.home
    : page.id === "home" || page.id === "storage" || page.id === "network" ? server
    : page.id === "server" ? services
    : pageResources[page.id];
  const toggleTheme = useCallback(() => setTheme((value) => value === "light" ? "dark" : "light"), []);
  const signOutNow = useCallback(() => { void endSession(); }, [endSession]);
  const shell: Shell = { publicPreview, revision, refresh, server, services, platform, range, setRange, setPageResource, setCrumb,
    viewer: { session: signedIn ? auth.session : null, restricted: limited, can: (route: string) => allows(auth.session, route) }, viewAs, endViewAs, signOut: signOutNow, setSession: (session: AuthSession) => onSession(session, false),
    askSignIn: () => setSignInAsked(true) };

  const commandGroups = useMemo<CommandGroup[]>(() => {
    const groups = paletteGroups({
      pages: visiblePages(publicPreview, menuRole),
      parentLabel: (p) => p.parent ? pageById(p.parent).label : undefined,
      admin: menuRole === "admin" && signedIn, signedIn, theme,
      websites: paletteSites, services: limited ? [] : splitServices(services.data?.items ?? []).hosting.map((h) => ({ id: h.item.id, name: h.item.name, display_name: `${h.title} (${h.software})` })), query: paletteQuery,
    });
    const runs: Record<string, () => void> = { theme: toggleTheme, refresh, "sign-out": signOutNow };
    return groups.map((group) => ({ value: group.value, items: group.items.map((c): Command => ({
      id: c.id, label: c.label, hint: c.hint, search: c.search,
      run: c.run ? runs[c.run] : () => navigate({ to: c.to ?? "/" }),
    })) }));
  }, [publicPreview, menuRole, signedIn, theme, paletteSites, paletteQuery, limited, services.data, toggleTheme, refresh, signOutNow, navigate]);

  const heading = page ? page.title : "Page not found";
  const subtitle = page ? page.subtitle : "";
  const parent = page?.parent ? pageById(page.parent) : undefined;

  // Before sign-in a visitor has one job: sign in, or finish a setup link. So the
  // page shows that form alone, without the menu, page names, search or readings.
  const signedOut = !publicPreview && !signedIn && (gated || pageId === "setup");
  useEffect(() => {
    document.title = signedOut ? `${pageId === "setup" ? "Set up your login" : auth.adminRequired ? "Set up the panel" : "Sign in"} · Sifruno` : page ? `${page.label} · Sifruno` : "Page not found · Sifruno";
  }, [page, pageId, signedOut, auth.adminRequired]);
  // The first Tab stop, and the same element in both layouts below: on the
  // server itself the full panel replaces "Checking your sign-in" when the
  // check answers, and a Tab pressed before that stays on this link.
  const skipLink = !signedOut || !auth.checked ? <a href="#panel-main" className="skip-link">Skip to panel content</a> : null;
  if (signedOut) return <ShellContext.Provider value={shell}>
    <TooltipProvider>
      {skipLink}
      <main id="panel-main" className="flex min-h-dvh flex-col items-center gap-6 bg-background px-4 py-12 sm:justify-center" data-testid="signed-out">
        <img className="h-9 w-auto" src={`/brand/logos/sifruno-logo-${theme === "dark" ? "on-dark" : "primary"}.svg`} alt="Sifruno" width="131" height="36" />
        <h1 className="sr-only">{pageId === "setup" ? "Set up your login" : "Sign in to Sifruno"}</h1>
        <div className="w-full max-w-md">
          <Suspense fallback={<LoadingState label="Loading page" />}>
            {!gated ? <Outlet /> : auth.checked
              ? <>{auth.error && <SignInCheckProblem error={auth.error} />}<AuthGate adminRequired={auth.adminRequired} keySession={auth.session} onSession={onSession} /></>
              : <LoadingState label="Checking your sign-in" />}
          </Suspense>
          {signInAsked && !auth.adminRequired && <Button variant="link" className="mt-3 px-0" onClick={() => setSignInAsked(false)} data-testid="sign-in-back">
            <ArrowLeft className="rtl:rotate-180" aria-hidden="true" />Back to Home without signing in
          </Button>}
        </div>
        {/* Not while the sign-in check runs: on the server itself the full
            panel replaces this page when it answers, and a control focused
            here would vanish under the keyboard. */}
        {auth.checked && <Button variant="ghost" size="sm" className="text-muted-foreground" onClick={toggleTheme}>
          {theme === "light" ? <Moon aria-hidden="true" /> : <Sun aria-hidden="true" />}{theme === "light" ? "Dark theme" : "Light theme"}
        </Button>}
      </main>
    </TooltipProvider>
  </ShellContext.Provider>;

  return <ShellContext.Provider value={shell}>
    <TooltipProvider>
      {skipLink}
      <SidebarProvider>
        <PanelSidebar direction={direction} page={page} publicPreview={publicPreview} role={menuRole} theme={theme} onToggleTheme={toggleTheme} session={signedIn ? auth.session : null} onSignOut={() => void endSession()} />
        <div className="flex min-w-0 flex-1 flex-col bg-background">
          <header className="sticky top-0 z-20 flex h-14 items-center gap-3 border-b border-border bg-card px-4 md:px-6">
            <MobileMenuButton />
            <img className="h-7 w-auto md:hidden" src={`/brand/logos/sifruno-logo-${theme === "dark" ? "on-dark" : "primary"}.svg`} alt="Sifruno" width="100" height="28" />
            {/* One row: a long name is cut short, with its full name in the
                title, so the bar never grows a second line, and the controls
                at the end keep their size. Below 1024 px wide, beside the
                menu, the controls leave the breadcrumb no room, and the
                page's own heading names the page. */}
            {parent && <Breadcrumb className="hidden min-w-0 lg:block">
              <BreadcrumbList className="flex-nowrap">
                <BreadcrumbItem className="shrink-0"><BreadcrumbLink render={<Link to={parent.path} activeOptions={{ exact: true }} />}>{parent.label}</BreadcrumbLink></BreadcrumbItem><BreadcrumbSeparator />
                {crumb && <><BreadcrumbItem className="min-w-0"><BreadcrumbLink render={<Link to={crumb.to} />} className="block truncate" translate="no" title={crumb.label} data-testid="breadcrumb-crumb">{crumb.label}</BreadcrumbLink></BreadcrumbItem><BreadcrumbSeparator /></>}
                <BreadcrumbItem className="min-w-0"><BreadcrumbPage className="block truncate">{page ? page.label : "Page not found"}</BreadcrumbPage></BreadcrumbItem>
              </BreadcrumbList>
            </Breadcrumb>}
            <div className="ms-auto flex shrink-0 items-center gap-2">
              <Freshness resource={active} tour={page?.id === "tour"} />
              <Button variant="outline" className="px-3 text-muted-foreground sm:w-56 sm:justify-start" onClick={() => setPaletteOpen(true)} aria-label="Search pages, websites and actions" data-testid="open-search">
                <Search aria-hidden="true" /><span className="hidden sm:inline">Search…</span><Kbd className="ms-auto hidden sm:inline-flex">{shortcutLabel}</Kbd>
              </Button>
              <Button variant="outline" size="icon" onClick={refresh} disabled={active?.loading} focusableWhenDisabled aria-label={active?.loading ? "Refreshing…" : "Refresh"} title="Refresh">
                <RefreshCw className={active?.loading ? "motion-safe:animate-spin" : undefined} aria-hidden="true" />
              </Button>
            </div>
          </header>
          {signedIn && auth.session?.view_as && <ViewAsBanner customer={auth.session.view_as} admin={auth.session.username} onBack={endViewAs} />}
          <main id="panel-main" tabIndex={-1} aria-labelledby={heading ? "page-title" : undefined} className="mx-auto w-full max-w-400 min-w-0 flex-1 px-4 py-6 outline-none md:px-6">
            {heading && <div className="mb-6"><h1 id="page-title" className="text-balance">{heading}</h1>{subtitle && <div className="mt-1 text-sm text-muted-foreground">{subtitle}</div>}</div>}
            {publicPreview && page && page.id !== "home" && <div className="mb-4 flex items-center gap-2 text-xs text-muted-foreground" role="status"><Info className="size-4" aria-hidden="true" /><span>{page.id === "tour" ? "Sample content. Changes stay in the local panel." : "Public preview of this server's readings."}</span></div>}
              <Suspense fallback={<LoadingState label="Loading page" />}>
                {gated && (auth.checked
                  ? <>{auth.error && <SignInCheckProblem error={auth.error} />}<AuthGate adminRequired={auth.adminRequired} keySession={auth.session} onSession={onSession} /></>
                  : <LoadingState label="Checking your sign-in" />)}
                {!gated && adminPage && <AdminPageNotice />}
                {!gated && !adminPage && <Outlet />}
                <div hidden={gated || adminPage} key={authEpoch}>
                {!publicPreview && visited.has("static-sites") && <div hidden={pageId !== "static-sites"}><Websites revision={revision} active={pageId === "static-sites"} onStatus={reporters["static-sites"]} onOpenSiteTool={openSiteTool} importRequest={importRequest} onImportRequestConsumed={consumeImportRequest} /></div>}
                {!publicPreview && visited.has("hosting-accounts") && <div hidden={pageId !== "hosting-accounts"}><Accounts revision={revision} active={pageId === "hosting-accounts"} onStatus={reporters["hosting-accounts"]} /></div>}
                {!publicPreview && visited.has("backups") && <div hidden={pageId !== "backups"}><Backups revision={revision} active={pageId === "backups"} onStatus={reporters.backups} siteHandoff={backupsHandoff} onHandoffConsumed={consumeBackupsHandoff} onImportZIP={openZIPImport} /></div>}
                {!publicPreview && visited.has("static-files") && <div hidden={pageId !== "static-files"}><FileManager revision={revision} active={pageId === "static-files"} onStatus={reporters["static-files"]} siteHandoff={filesHandoff} onHandoffConsumed={consumeFilesHandoff} /></div>}
                </div>
              </Suspense>
          </main>
        </div>
        <CommandPalette open={paletteOpen} onOpenChange={(open) => { setPaletteOpen(open); if (!open) setPaletteQuery(""); }} groups={commandGroups} query={paletteQuery} onQueryChange={setPaletteQuery} />
      </SidebarProvider>
    </TooltipProvider>
  </ShellContext.Provider>;
}

// When the page's readings were last read: the status light in the top bar.
// A page that reads nothing for it (Account, Customers) shows nothing.
function Freshness({ resource, tour }: { resource?: Resource<unknown>; tour: boolean }) {
  if (tour) return <span className="hidden md:inline-flex"><StatusLight tone="neutral" label="Sample content" className="text-xs" /></span>;
  if (!resource) return null;
  const light = resource.error ? { tone: "danger" as const, label: "Not updating", at: resource.loadedAt }
    : resource.loadedAt ? { tone: "success" as const, label: "Live", at: resource.loadedAt }
    : { tone: "neutral" as const, label: "Checking…" };
  return <span className="hidden md:inline-flex" data-testid="freshness" title={resource.error}><StatusLight tone={light.tone} label={light.label} at={light.at} className="text-xs" /></span>;
}

// The panel could not ask the server who is signed in, so it cannot tell
// whether to show the sign-in form or the page.
function SignInCheckProblem({ error }: { error: string }) {
  return <div className="mb-4"><ProblemAlert problem={{ what: "The panel could not check your sign-in", why: error, next: "Check that this computer is online and the panel is running, then reload the page.", technical: "", status: 0 }} testId="sign-in-check-problem" /></div>;
}

// While an admin views the panel as a customer: whose account this is, that
// changes are recorded as the admin's, and the way back. It sits at the top
// of the page and scrolls with it, so it never stacks with the top bar.
function ViewAsBanner({ customer, admin, onBack }: { customer: string; admin?: string; onBack: () => Promise<void> }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const back = async () => {
    setBusy(true); setError("");
    try { await onBack(); }
    catch (e) { setError(e instanceof Error ? e.message : "The panel could not go back to your admin view."); }
    finally { setBusy(false); }
  };
  return <section aria-label="Viewing as a customer" className="border-b border-s-2 border-b-border border-s-primary bg-secondary px-4 py-3 md:px-6" data-testid="view-as-banner">
    <div className="mx-auto flex w-full max-w-400 flex-wrap items-center gap-x-4 gap-y-2">
      <Eye className="size-4 shrink-0 text-primary" aria-hidden="true" />
      <div className="min-w-64 flex-1 text-sm text-foreground">
        Viewing as <strong className="font-semibold wrap-anywhere" translate="no">{customer}</strong>: only this customer's websites. Changes are recorded as yours{admin ? <> (<span translate="no">{admin}</span>)</> : null}.
      </div>
      <Button variant="outline" onClick={() => void back()} disabled={busy} data-testid="end-view-as"><ArrowLeft aria-hidden="true" className="rtl:rotate-180" />{busy ? "Going back…" : "Back to admin view"}</Button>
      {error && <div className="basis-full"><ProblemAlert problem={{ what: "You are still viewing as this customer", why: error, next: "Reload the page, then choose Back to admin view again.", technical: "", status: 0 }} testId="end-view-as-problem" /></div>}
    </div>
  </section>;
}

function AdminPageNotice() {
  return <Alert variant="info" data-testid="admin-page-notice">
    <ShieldAlert aria-hidden="true" />
    <AlertTitle>This page is for the server's admin</AlertTitle>
    <AlertDescription className="flex flex-col items-start gap-3"><span>Your login manages your own websites only.</span><Link to="/websites" className={buttonVariants({ variant: "outline", size: "sm" })}>Go to your websites</Link></AlertDescription>
  </Alert>;
}

function MobileMenuButton() {
  const { openMobile, toggleSidebar } = useSidebar();
  return <Button variant="ghost" size="icon" className="md:hidden" onClick={toggleSidebar} aria-label="Menu" aria-expanded={openMobile}>
    <Menu aria-hidden="true" />
  </Button>;
}

// More, folded or open; this browser remembers it. It opens by itself on
// one of its pages.
const moreKey = "sifruno-menu-more";
function readMore(): boolean {
  try { return localStorage.getItem(moreKey) === "1"; } catch { return false; }
}

function PanelSidebar({ direction, page, publicPreview, role, theme, onToggleTheme, session, onSignOut }: { direction: "ltr" | "rtl"; page?: Page; publicPreview: boolean; role: MenuRole; theme: "light" | "dark"; onToggleTheme: () => void; session: AuthSession | null; onSignOut: () => void }) {
  const { setOpenMobile } = useSidebar();
  const pathname = useRouterState({ select: (s) => s.location.pathname });
  useEffect(() => { setOpenMobile(false); }, [pathname, setOpenMobile]);
  // Tapping the page you are already on changes no URL, so close it here too.
  const closeMobile = () => setOpenMobile(false);
  const menu = sidebarMenu(publicPreview, role);
  const lit = menuEntry(page);
  const moreId = useId();
  const inMore = menu.more.some((p) => p.id === lit);
  const [moreOpen, setMoreOpen] = useState(readMore);
  const showMore = moreOpen || inMore;
  const toggleMore = () => setMoreOpen((open) => {
    try { localStorage.setItem(moreKey, open ? "0" : "1"); } catch { /* Optional: the choice lasts until reload. */ }
    return !open;
  });
  const item = (p: Page) => {
    const Icon = p.icon;
    return <SidebarMenuItem key={p.id}>
      <SidebarMenuButton isActive={lit === p.id} render={<Link to={p.path} activeOptions={{ exact: true }} />} onClick={closeMobile} data-testid={p.testId} className="h-9 text-sidebar-foreground/90 data-active:text-sidebar-accent-foreground [&_svg]:text-sidebar-muted-foreground data-active:[&_svg]:text-sidebar-primary">
        <Icon aria-hidden="true" /><span>{p.label}</span>
      </SidebarMenuButton>
    </SidebarMenuItem>;
  };
  return <Sidebar side={direction === "rtl" ? "right" : "left"} dir={direction}>
    <SidebarHeader className="border-b border-sidebar-border px-4 py-4">
      <Link to="/" activeOptions={{ exact: true }} aria-label="Sifruno home" className="w-fit"><img src="/brand/logos/sifruno-logo-on-dark.svg" alt="Sifruno" width="148" height="42" className="block h-auto w-37" /></Link>
    </SidebarHeader>
    <SidebarContent className="overscroll-contain">
      <nav aria-label="Panel sections">
      <SidebarGroup>
        <SidebarGroupContent><SidebarMenu className="gap-1">{menu.main.map(item)}</SidebarMenu></SidebarGroupContent>
      </SidebarGroup>
      {menu.more.length > 0 && <SidebarGroup>
        <button type="button" onClick={toggleMore} aria-expanded={showMore} aria-controls={moreId} disabled={inMore} data-testid="menu-more"
          className="flex h-8 w-full items-center justify-between rounded-lg px-2 text-xs font-medium text-sidebar-muted-foreground transition-colors hover:bg-sidebar-accent hover:text-sidebar-accent-foreground disabled:cursor-default disabled:hover:bg-transparent">
          More<ChevronDown className={`size-4 transition-transform ${showMore ? "rotate-180" : ""}`} aria-hidden="true" />
        </button>
        <SidebarGroupContent id={moreId} hidden={!showMore}><SidebarMenu className="gap-1">{menu.more.map(item)}</SidebarMenu></SidebarGroupContent>
      </SidebarGroup>}
      </nav>
    </SidebarContent>
    <SidebarFooter className="gap-1 border-t border-sidebar-border px-3 py-3">
      {session && menu.account && <Link to={menu.account.path} onClick={closeMobile} data-testid={menu.account.testId} aria-current={page?.id === "account" ? "page" : undefined}
        className="flex min-w-0 items-center gap-2 rounded-lg px-2 py-2 text-xs text-sidebar-foreground transition-colors hover:bg-sidebar-accent hover:text-sidebar-accent-foreground aria-[current=page]:bg-sidebar-accent">
        <UserRound className="size-4 shrink-0 text-sidebar-muted-foreground" aria-hidden="true" />
        <span className="min-w-0 flex-1 wrap-anywhere" data-testid="signed-in-as">{session.view_as ? <>Viewing as <strong className="font-medium" translate="no">{session.view_as}</strong></> : session.username ? <>Signed in as <strong className="font-medium" translate="no">{session.username}</strong></> : "Signed in with the access key"}</span>
        <span className="text-sidebar-muted-foreground">Account</span>
      </Link>}
      <div className="flex items-center justify-between gap-2">
        <Button variant="ghost" className="justify-start gap-2 px-2 text-xs text-sidebar-muted-foreground hover:bg-sidebar-accent hover:text-sidebar-accent-foreground" onClick={onToggleTheme} aria-label={`Switch to ${theme === "light" ? "dark" : "light"} theme`}>
          {theme === "light" ? <Moon aria-hidden="true" /> : <Sun aria-hidden="true" />}{theme === "light" ? "Dark theme" : "Light theme"}
        </Button>
        {session && <Button variant="ghost" size="sm" className="px-2 text-xs text-sidebar-muted-foreground hover:bg-sidebar-accent hover:text-sidebar-accent-foreground" onClick={onSignOut}><LogOut className="rtl:-scale-x-100" aria-hidden="true" />Sign out</Button>}
      </div>
    </SidebarFooter>
  </Sidebar>;
}
