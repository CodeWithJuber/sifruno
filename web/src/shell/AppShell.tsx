import { lazy, Suspense, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from "react";
import { Link, Outlet, useNavigate, useRouterState } from "@tanstack/react-router";
import { ArrowLeft, Eye, Menu, Moon, RefreshCw, Search, ShieldAlert, Sun } from "lucide-react";
import { AccentLine, BrandLogo, homeLabel } from "@/components/brand-mark";
import { ProblemAlert } from "@/components/problem-alert";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Breadcrumb, BreadcrumbItem, BreadcrumbLink, BreadcrumbList, BreadcrumbPage, BreadcrumbSeparator } from "@/components/ui/breadcrumb";
import { Button, buttonVariants } from "@/components/ui/button";
import { SidebarProvider, useSidebar } from "@/components/ui/sidebar";
import { TooltipProvider } from "@/components/ui/tooltip";
import { useResource, validPlatform, validServer, validServices } from "@/lib/api";
import type { Resource } from "@/lib/api";
import type { BackupCopySelection, ZIPImportRequest } from "@/lib/backupCopy";
import type { RestoreHandoff } from "@/lib/restoreHandoff";
import { allows, currentSession, endViewAs as endViewAsRequest, makesWebsites, restricted, setupStatus, signOut, viewAsCustomer } from "@/lib/auth-api";
import type { AuthSession } from "@/lib/auth-api";
import { getShownBrand, supportLink, tabIcon } from "@/lib/brand";
import { listCustomers } from "@/lib/customers-api";
import { getHostContact, readRoute as hostContactRoute } from "@/lib/host-contact";
import { getCustomerRequests, myRequestsRoute, requestsRoute } from "@/lib/customer-requests";
import { listServers, readRoute as serversRoute } from "@/lib/servers-api";
import type { HostContact } from "@/lib/host-contact";
import { phpSettingsRoutes } from "@/lib/php-settings-api";
import { setProductName, titleOf } from "@/lib/product";
import { siteTab, tabFromPath, toolsOffFor } from "@/lib/site-page";
import { forgetWelcome } from "@/lib/setup-welcome";
import { openRoute } from "@/lib/terminal-api";
import { siteActionsFor, websiteSections } from "@/lib/website-view";
import { listWebsites } from "@/lib/websites-api";
import type { Website } from "@/lib/websites-api";
import { hostNameOf } from "@/lib/your-host";
import { AuthGate } from "@/shell/AuthGate";
import { CommandPalette } from "@/shell/CommandPalette";
import type { Command, CommandGroup } from "@/shell/CommandPalette";
import { ShellContext } from "@/shell/context";
import type { PanelWebsite, Shell, ShownBrand, SiteHandoff } from "@/shell/context";
import { linkPage, opensFor, pageById, pagePlace, pages, visiblePages, websitePage } from "@/shell/pages";
import type { MenuRole, Page, PageId } from "@/shell/pages";
import { paletteGroups, toolCommands } from "@/shell/palette";
import type { PaletteCustomer, ToolAccess } from "@/shell/palette";
import type { PaletteActionAsked } from "@/shell/PaletteAction";
import { PanelSidebar } from "@/shell/Sidebar";
import type { SidebarWebsite } from "@/shell/Sidebar";
import { customerSearchTools, websiteTools } from "@/shell/tools";
import type { Tool } from "@/shell/tools";
import { useWordPressAdminState } from "@/shell/use-wordpress-admin";
import { splitServices } from "@/shell/server-model";
import { StatusLight } from "@/components/ui/status-light";
import { formatDateTime } from "@/lib/format";
import { LoadingState } from "@/shell/views";
import { useDirection } from "@/hooks/use-direction";
import { useLanguage } from "@/hooks/use-language";
import { t, tx } from "@/lib/i18n";
import { synonymsOf } from "@/shell/synonyms";

// A sentence kept as data; it is translated where it is drawn.
const msg = <Text extends string>(text: Text): Text => text;

const PaletteAction = lazy(() => import("@/shell/PaletteAction"));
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

function pageForPath(pathname: string): Page | undefined {
  const path = pathname.length > 1 ? pathname.replace(/\/+$/, "") : pathname;
  return pages.find((p) => p.path === path || p.pattern?.test(path));
}

// The address "View as customer" was started from, with its search, so that
// going back returns to the same list; kept for this tab, since a reload
// keeps the session's view.
const viewAsFromKey = "sifruno-view-as-from";
function keepViewAsFrom(href: string) {
  try { window.sessionStorage.setItem(viewAsFromKey, href); } catch { /* Storage refused: going back then opens Customers. */ }
}
function takeViewAsFrom(): string {
  try {
    const from = window.sessionStorage.getItem(viewAsFromKey) ?? "";
    window.sessionStorage.removeItem(viewAsFromKey);
    if (pageForPath(from.split(/[?#]/)[0])) return from;
  } catch { /* As above. */ }
  return "/customers";
}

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

// A command's name in the chosen language. Its parts around "›" are each a
// name of their own; a domain or a username stays as it is.
const inWords = (label: string) => label.split(" › ").map((part) => t(part)).join(" › ");
function commandLabel(command: { label: string; act?: { verb: string; username?: string } }): string {
  if (command.act?.verb === "view-as") return t("View as {name}", { name: command.act.username ?? "" });
  return inWords(command.label);
}

export function AppShell() {
  const language = useLanguage();
  const navigate = useNavigate();
  const pathname = useRouterState({ select: (s) => s.location.pathname });
  const href = useRouterState({ select: (s) => s.location.href });
  const rangeParam = useRouterState({ select: (s) => String((s.location.search as Record<string, unknown>).range ?? "") });
  const page = pageForPath(pathname);
  // shadcn's Sidebar places its fixed panel by a physical side, so the shell
  // follows the direction and puts the menu on its start side.
  const direction = useDirection();
  const [theme, setTheme] = useState(initialTheme);
  const [revision, setRevision] = useState(0);
  const range = ranges.includes(rangeParam) ? rangeParam : "60";
  const [paletteOpen, setPaletteOpen] = useState(false);
  const [paletteQuery, setPaletteQuery] = useState("");
  // The customer logins in the admin's search; undefined until read.
  const [paletteCustomers, setPaletteCustomers] = useState<PaletteCustomer[]>();
  // A change chosen in search; round tells two choices of one apart.
  const [paletteAct, setPaletteAct] = useState<{ round: number; asked: PaletteActionAsked }>();
  // What is typed in the sidebar's search field; Enter hands it to the palette.
  const [menuQuery, setMenuQuery] = useState("");
  const menuSearch = useRef<HTMLInputElement>(null);
  const [visited, setVisited] = useState<ReadonlySet<PageId>>(() => new Set());
  const [filesHandoff, setFilesHandoff] = useState<SiteHandoff>();
  const [backupsHandoff, setBackupsHandoff] = useState<SiteHandoff>();
  const [importRequest, setImportRequest] = useState<ZIPImportRequest>();
  const [pageResources, setPageResources] = useState<Partial<Record<PageId, Resource<unknown>>>>({});
  // The website whose panel is open, once its layout has read it.
  const [website, setWebsite] = useState<PanelWebsite>();
  const [actionsSlot, setActionsSlot] = useState<HTMLElement | null>(null);
  // Who is signed in. Private pages wait for this; monitoring pages do not.
  const [auth, setAuth] = useState<{ checked: boolean; session: AuthSession | null; adminRequired: boolean; error: string }>({ checked: false, session: null, adminRequired: false, error: "" });
  // The websites in search. A customer's are read when it signs in too: how
  // many there are decides its menu. Undefined until read.
  // whose: the sign-in (and the view as a customer) they were read for, so
  // one login's websites never shape another's menu.
  const [sitesRead, setSitesRead] = useState<{ whose: string; sites: Website[] }>();
  const whose = `${auth.session?.username ?? ""} ${auth.session?.view_as ?? ""}`;
  const readSites = sitesRead?.whose === whose ? sitesRead.sites : undefined;
  const paletteSites = useMemo(() => readSites ?? [], [readSites]);
  // Bumped on sign-out so the kept-alive screens drop what they had loaded.
  const [authEpoch, setAuthEpoch] = useState(0);
  const handoffSequence = useRef(0);
  // Every reading needs an admin's session, on the server itself too (a
  // customer's PHP and cron jobs run there), so nothing is fetched until an
  // admin is signed in. A customer's session never reads the server.
  const limited = restricted(auth.session);
  // Someone opening a setup link is about to be a customer: it sees that menu.
  const menuRole: MenuRole = limited && auth.session?.reseller ? "reseller" : limited || (!auth.session && linkPage(page)) ? "customer" : "admin";
  const makes = menuRole === "admin" || (menuRole === "reseller" && makesWebsites(auth.session));
  // The readings wait for the sign-in check: until it answers, nobody knows
  // whether a customer is reading, and a customer's page load would send
  // the server requests it refuses. The page itself waits for the check
  // (gated, below), so an admin's readings start no later than its page.
  const readingsAllowed = auth.checked && !limited && Boolean(auth.session && !auth.adminRequired);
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
  // It belongs to the page and the view it was chosen in. PaletteAction runs
  // it when it mounts, so one kept past a view-as or a sign-out would run
  // again on the way back.
  useEffect(() => { setPaletteAct(undefined); }, [pathname, signedIn, limited]);
  useEffect(() => { void refreshAuth(); }, [refreshAuth]);
  // A session ends after 30 minutes unused (24 hours if kept signed in) and at its
  // hard limit; notice it on return to the tab or within a minute. This check is
  // not activity, so an open tab still goes idle.
  useEffect(() => {
    if (!auth.session) return;
    const onFocus = () => { void refreshAuth(); };
    window.addEventListener("focus", onFocus);
    const timer = window.setInterval(onFocus, 60000);
    return () => { window.removeEventListener("focus", onFocus); window.clearInterval(timer); };
  }, [auth.session, refreshAuth]);
  const onSession = useCallback((session: AuthSession, adminCreated: boolean) => {
    setAuth((current) => ({ checked: true, session, adminRequired: adminCreated ? false : current.adminRequired, error: "" }));
    // Screens that were open before the session ended pick up the new one.
    refresh();
  }, [refresh]);
  const endSession = useCallback(async () => {
    const csrf = auth.session?.csrf_token;
    try { if (csrf) await signOut(csrf); } catch { /* Already ended on the server; clear it here either way. */ }
    // A finished setup's welcome is kept for this tab; it ends with the
    // session, so /setup without a link no longer greets the login that left.
    try { forgetWelcome(window.sessionStorage); } catch { /* Storage refused: nothing was kept. */ }
    setAuth((current) => ({ ...current, session: null }));
    setVisited(new Set());
    setSitesRead(undefined);
    setPaletteCustomers(undefined);
    setAuthEpoch((value) => value + 1);
  }, [auth.session]);
  // Viewing as a customer changes what the session may see, so the screens
  // kept open drop what they loaded, as at a sign-out.
  const switchView = useCallback((session: AuthSession, to: string) => {
    setAuth((current) => ({ ...current, session }));
    setVisited(new Set());
    setSitesRead(undefined);
    setPaletteCustomers(undefined);
    setAuthEpoch((value) => value + 1);
    refresh();
    navigate({ href: to });
  }, [navigate, refresh]);
  const viewAs = useCallback(async (username: string, accountId?: string) => {
    if (!auth.session) return;
    const session = await viewAsCustomer(auth.session.csrf_token, username);
    keepViewAsFrom(href);
    switchView(session, accountId ? `/websites/sites/${accountId}` : "/");
  }, [auth.session, href, switchView]);
  const endViewAs = useCallback(async () => {
    if (!auth.session) return;
    const session = await endViewAsRequest(auth.session.csrf_token);
    switchView(session, takeViewAsFrom());
  }, [auth.session, switchView]);

  const pageId = page?.id;
  // A customer's setup link opens before anyone is signed in. Every other
  // page, Home and Server health included, asks for sign-in first (until
  // the first admin exists, the first-run setup); until the check answers,
  // a page waits for it rather than flash the panel.
  const gated = !linkPage(page) && !signedIn;
  // A page a customer has no use for; the server refuses its data anyway.
  const adminPage = Boolean(signedIn && limited && page && !opensFor(page, menuRole));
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
  // The websites in search, read again each time it opens; a customer's when
  // it signs in and with each Refresh too, for its menu.
  const sitesWanted = signedIn && (paletteOpen || limited);
  const customerRevision = limited ? revision : 0;
  useEffect(() => {
    if (!sitesWanted) return;
    const controller = new AbortController();
    listWebsites({ signal: controller.signal }).then((sites) => setSitesRead({ whose, sites })).catch(() => {
      // Search still lists pages and actions, and a customer has the menu
      // above its websites; the websites come back on the next read.
      if (!controller.signal.aborted) setSitesRead((current) => current?.whose === whose ? current : { whose, sites: [] });
    });
    return () => controller.abort();
  }, [sitesWanted, paletteOpen, customerRevision, whose]);
  // The customer logins, for an admin's own session that may list them,
  // read with the websites each time search opens. A customer, and an admin
  // viewing as one, never asks for them.
  // The host's name and contact, read once for each session (and each view
  // as a customer), and replaced by an admin's save. A read that fails
  // leaves it unset: a customer then sees the generic words, and no error.
  const [hostContact, setHostContact] = useState<HostContact>();
  const contactSession = signedIn && allows(auth.session, hostContactRoute) ? `${auth.session?.username ?? ""} ${auth.session?.view_as ?? ""}` : "";
  useEffect(() => {
    setHostContact(undefined);
    if (!contactSession) return;
    const controller = new AbortController();
    getHostContact({ signal: controller.signal }).then(setHostContact).catch(() => { /* The generic words stay; Settings shows an admin the problem. */ });
    return () => controller.abort();
  }, [contactSession]);
  // The brand in place of Sifruno (lib/brand.ts): the sign-in page's until
  // somebody is signed in, then a customer's own, or that of the customer an
  // admin views as. An admin's own session keeps Sifruno and asks for none.
  // whose: the sign-in it was read for, so one login's brand is never shown to
  // another; until it is read, the page shows neither.
  const brandFor = !auth.checked ? "" : !signedIn ? "signed-out" : limited ? `as ${whose}` : "admin";
  const [brandRead, setBrandRead] = useState<{ whose: string; brand: ShownBrand }>();
  const [brandRound, setBrandRound] = useState(0);
  const reloadBrand = useCallback(() => setBrandRound((v) => v + 1), []);
  const brand: ShownBrand = brandFor === "admin" ? undefined : brandRead?.whose === brandFor ? brandRead.brand : "reading";
  useEffect(() => {
    if (!brandFor || brandFor === "admin") return;
    const controller = new AbortController();
    getShownBrand(brandFor !== "signed-out", controller.signal).then(
      (read) => setBrandRead({ whose: brandFor, brand: read.name ? read : undefined }),
      () => { if (!controller.signal.aborted) setBrandRead((current) => current?.whose === brandFor ? current : { whose: brandFor, brand: "unknown" }); });
    return () => controller.abort();
  }, [brandFor, brandRound]);
  const product = typeof brand === "object" ? brand.name : brand ? "" : undefined;
  useLayoutEffect(() => { setProductName(product); }, [product]);
  // The browser tab's icon goes with the name; Sifruno's own come back.
  const tab = typeof brand === "object" ? tabIcon(brand) : undefined;
  useEffect(() => {
    if (!tab) return;
    const icons = [...document.querySelectorAll<HTMLLinkElement>('link[rel="icon"]')];
    const before = icons.map((icon) => [icon.getAttribute("href") ?? "", icon.type] as const);
    for (const icon of icons) { icon.type = ""; icon.href = tab; }
    return () => icons.forEach((icon, i) => { icon.type = before[i][1]; icon.setAttribute("href", before[i][0]); });
  }, [tab]);
  // How many other servers are saved, for the sidebar. Only the saved list is
  // read, which contacts no server.
  const [otherServers, setOtherServers] = useState(0);
  const serversSession = signedIn && !limited && allows(auth.session, serversRoute) ? auth.session?.username ?? "" : undefined;
  useEffect(() => {
    setOtherServers(0);
    if (serversSession === undefined) return;
    const controller = new AbortController();
    listServers({ signal: controller.signal }).then((list) => setOtherServers(list.servers.length)).catch(() => { /* Settings still leads to the page, which shows the problem. */ });
    return () => controller.abort();
  }, [serversSession]);
  // How many of the customers' requests wait, for the count beside Requests in
  // the menu: once a session, and again on each refresh. A reseller's are its
  // own customers'.
  const [openRequests, setOpenRequests] = useState(0);
  const ownRequests = menuRole === "reseller";
  const requestsSession = signedIn && (ownRequests || !limited) && allows(auth.session, ownRequests ? myRequestsRoute : requestsRoute) ? `${auth.session?.username ?? ""} ${auth.session?.view_as ?? ""}` : undefined;
  useEffect(() => setOpenRequests(0), [requestsSession]);
  useEffect(() => {
    if (requestsSession === undefined) return;
    const controller = new AbortController();
    getCustomerRequests({ signal: controller.signal, mine: ownRequests }).then((list) => setOpenRequests(list.open)).catch(() => { /* The page shows the problem. */ });
    return () => controller.abort();
  }, [requestsSession, ownRequests, revision]);
  const findsCustomers = signedIn && !limited && allows(auth.session, "GET /api/v1/session/customers");
  const customersWanted = findsCustomers && paletteOpen;
  useEffect(() => {
    if (!customersWanted) return;
    const controller = new AbortController();
    listCustomers({ signal: controller.signal }).then((list) => setPaletteCustomers(list.items)).catch(() => { /* Search still finds pages, actions and websites without them. */ });
    return () => controller.abort();
  }, [customersWanted]);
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
  const viewer: Shell["viewer"] = { session: signedIn ? auth.session : null, restricted: limited, can: (route: string) => allows(auth.session, route) };
  const { wordPressAdmin, view: wordPressAdminView } = useWordPressAdminState(viewer, hostNameOf(hostContact));
  const shell: Shell = { revision, refresh, server, services, platform, range, setRange, setPageResource, setWebsite, actionsSlot, setActionsSlot,
    viewer, viewAs, endViewAs, signOut: signOutNow, wordPressAdmin, setSession: (session: AuthSession) => onSession(session, false),
    hostContact, setHostContact, brand, reloadBrand, setOtherServers, setOpenRequests };

  // A restricted session's tools: each opens only where its login may read
  // what the tool shows (its tab's routes, as site-page.ts names them).
  const session = auth.session;
  const toolAccess = useMemo<ToolAccess | undefined>(() => {
    if (!limited) return undefined;
    const can = (route: string) => allows(session, route);
    const opens = (tool: Tool) => tool.makers && !makesWebsites(session) ? false : tool.target.kind === "tab" ? siteTab(tool.target.tab).needs.every(can)
      : tool.target.kind === "account" ? (pageById("account").needs ?? []).every(can) : true;
    return { segment: (tab) => siteTab(tab).segment, opens, toolsOff: (site) => toolsOffFor(site, true) };
  }, [limited, session]);

  // Which website's panel is open. The address says so; a customer with one
  // website lives in that website's panel, so its Account keeps that menu.
  const websiteId = websitePage(page) ? pathname.split("/")[3] : undefined;
  const onlySite = menuRole === "customer" && readSites?.length === 1 ? readSites[0] : undefined;
  const panelId = websiteId ?? onlySite?.account_id;
  const panelSite: PanelWebsite | undefined = !panelId ? undefined : website?.account_id === panelId ? website : readSites?.find((s) => s.account_id === panelId);
  const sidebarWebsite = useMemo<SidebarWebsite | undefined>(() => {
    if (!panelId) return undefined;
    const can = (route: string) => allows(session, route);
    const siteActions = siteActionsFor(can);
    const current = websiteId ? tabFromPath(pathname) ?? "overview" : undefined;
    const known = panelSite && !panelSite.gone ? panelSite : undefined;
    return {
      accountId: panelId, domain: known?.domain, url: known && known.state !== "partly_deleted" ? known.url || undefined : undefined, gone: Boolean(panelSite?.gone), siteActions, current,
      tabs: panelSite?.gone ? [] : websiteSections(known?.state ?? "active", siteActions, current, can(phpSettingsRoutes.read), !limited && can(openRoute), toolsOffFor(known, limited)),
      back: !limited ? { to: "/websites", label: msg("Back to the server panel") } : !readSites ? undefined
        // One website needs no list, except from an address that is not it
        // (back to the one it has) or that is no longer there.
        : onlySite && onlySite.account_id !== panelId ? { to: `/websites/sites/${onlySite.account_id}`, label: msg("Back to your website") }
        : onlySite && !panelSite?.gone ? undefined
        : { to: "/websites", label: msg("All websites") },
    };
  }, [panelId, panelSite, websiteId, pathname, session, limited, onlySite, readSites]);
  // The menu's filter lists the tools of the website whose panel is open; for
  // a customer above its websites' panels, of its websites.
  const menuTools = useMemo(() => {
    const known = panelSite && !panelSite.gone ? [panelSite] : undefined;
    if (toolAccess) return toolCommands(known ?? paletteSites, toolAccess, customerSearchTools);
    return known ? toolCommands(known, { segment: (tab) => siteTab(tab).segment, opens: (tool) => tool.target.kind !== "account" }, websiteTools) : [];
  }, [toolAccess, panelSite, paletteSites]);
  // The website panel is light and the server panel dark, so that an admin
  // sees which one it is in (index.css). Before the first paint.
  const websitePanel = limited || Boolean(panelId);
  useLayoutEffect(() => { document.documentElement.classList.toggle("website-panel", websitePanel); }, [websitePanel]);

  const commandGroups = useMemo<CommandGroup[]>(() => {
    const groups = paletteGroups({
      pages: visiblePages(menuRole, makes),
      placeLabel: (p) => pagePlace(p, menuRole),
      admin: menuRole === "admin" && signedIn, signedIn, theme,
      websites: paletteSites, services: limited ? [] : splitServices(services.data?.items ?? []).hosting.map((h) => ({ id: h.item.id, name: h.item.name, display_name: `${h.title} (${h.software})` })), query: paletteQuery,
      tools: toolAccess, customers: limited ? undefined : paletteCustomers,
      acts: limited || !signedIn ? undefined : { viewAs: allows(auth.session, "POST /api/v1/session/view-as"), changeState: allows(auth.session, "POST /api/v1/websites/sites/{account_id}/state") },
    });
    const start = (asked: PaletteActionAsked) => setPaletteAct((before) => ({ round: (before?.round ?? 0) + 1, asked }));
    const runs: Record<string, () => void> = { theme: toggleTheme, refresh, "sign-out": signOutNow };
    return groups.map((group) => ({ value: t(group.value), items: group.items.map((c): Command => ({
      // Found by its English words, its name in the chosen language, and its
      // Roman Urdu and Hindi words, whatever the language.
      id: c.id, label: commandLabel(c), hint: t(c.hint), search: `${c.search} ${commandLabel(c)} ${synonymsOf(c.id)}`, external: Boolean(c.href),
      run: c.act ? () => {
        const act = c.act!;
        if (act.verb === "view-as") { start(act); return; }
        const site = paletteSites.find((s) => s.account_id === act.accountId);
        if (site) start({ verb: act.verb, site });
      } : c.run ? runs[c.run] : c.href ? () => { if (c.signIn && wordPressAdmin.signsIn(c.signIn)) wordPressAdmin.open(c.signIn, c.href!); else window.open(c.href, "_blank", "noopener,noreferrer"); } : () => navigate({ to: c.to ?? "/", ...(c.toSearch ? { search: c.toSearch } : {}), ...(c.toHash ? { hash: c.toHash } : {}) }),
    })) }));
  }, [menuRole, makes, signedIn, auth.session, theme, paletteSites, paletteCustomers, paletteQuery, limited, services.data, toolAccess, toggleTheme, refresh, signOutNow, navigate, wordPressAdmin, language]);
  // Enter in the sidebar's field: the full search, with the words typed.
  const searchEverything = useCallback(() => {
    setPaletteQuery(menuQuery.trim());
    setPaletteOpen(true);
  }, [menuQuery]);

  // A customer's page ends the breadcrumb with its username, and draws its
  // own heading; one this login may not open is an ordinary admin page.
  const customerName = page?.id === "customer" && !adminPage ? pathname.split("/")[3] : "";
  const heading = customerName ? "" : page ? t(page.title) : t("Page not found");
  const subtitle = page?.subtitle ?? "";
  const parent = page?.parent ? pageById(page.parent) : undefined;
  // A website's page sits under the list and the website ("Websites ›
  // example.com › Databases"); its Overview is the website itself. A customer
  // with one website has no list above it.
  const crumb = websiteId && panelSite && !panelSite.gone ? panelSite.domain : undefined;
  const overview = page?.id === "website";

  // Before sign-in a visitor has one job: sign in, or finish a setup link. So the
  // page shows that form alone, without the menu, page names, search or readings.
  const support = typeof brand === "object" ? supportLink(brand.support) : undefined;
  const signedOut = !signedIn && (gated || linkPage(page));
  // `/` goes to the sidebar's search field, as it goes to the search box in
  // WHM and cPanel; where the sidebar is hidden (a phone) it opens the full
  // search. Not while typing in a field or inside a dialog.
  useEffect(() => {
    if (signedOut) return;
    const onKey = (event: KeyboardEvent) => {
      if (event.key !== "/" || event.ctrlKey || event.metaKey || event.altKey || event.defaultPrevented) return;
      const target = event.target;
      if (target instanceof HTMLElement && (target.isContentEditable || target.closest('input, textarea, select, [role="dialog"], [role="alertdialog"], dialog'))) return;
      event.preventDefault();
      const field = menuSearch.current;
      if (field?.checkVisibility()) { field.focus(); field.select(); } else setPaletteOpen(true);
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [signedOut]);
  useEffect(() => {
    document.title = titleOf(signedOut ? page && linkPage(page) ? t(page.title) : auth.adminRequired ? t("Set up the panel") : t("Sign in") : page ? t(page.label) : t("Page not found"));
  }, [page, pageId, signedOut, auth.adminRequired, language, product]);
  // The first Tab stop, and the same element in both layouts below: on the
  // server itself the full panel replaces "Checking your sign-in" when the
  // check answers, and a Tab pressed before that stays on this link.
  const skipLink = !signedOut || !auth.checked ? <a href="#panel-main" className="skip-link">{t("Skip to panel content")}</a> : null;
  if (signedOut) return <ShellContext.Provider value={shell}>
    <TooltipProvider>
      {skipLink}
      <main id="panel-main" className="flex min-h-dvh flex-col items-center gap-6 bg-background px-4 py-12 sm:justify-center" data-testid="signed-out">
        <AccentLine brand={brand} className="fixed" />
        <BrandLogo brand={brand} dark={theme === "dark"} size="page" />
        <h1 className="sr-only">{page && linkPage(page) ? t(page.title) : brand && typeof brand !== "object" ? t("Sign in") : t("Sign in to {name}", { name: product ?? "Sifruno" })}</h1>
        <div className="w-full max-w-md">
          <Suspense fallback={<LoadingState label={t("Loading page")} />}>
            {!gated ? <Outlet /> : auth.checked
              ? <>{auth.error && <SignInCheckProblem error={auth.error} />}<AuthGate adminRequired={auth.adminRequired} keySession={auth.session} onSession={onSession} /></>
              : <LoadingState label={t("Checking your sign-in")} />}
          </Suspense>
        </div>
        {auth.checked && support && <a href={support.href} {...(support.mail ? {} : { target: "_blank", rel: "noopener noreferrer" })} className="text-sm text-primary underline-offset-4 hover:underline" data-testid="sign-in-support">
          {t("Get help signing in")}{!support.mail && <span className="sr-only"> {t("(opens in a new tab)")}</span>}</a>}
        {/* Not while the sign-in check runs: on the server itself the full
            panel replaces this page when it answers, and a control focused
            here would vanish under the keyboard. */}
        {auth.checked && <Button variant="ghost" size="sm" className="text-muted-foreground" onClick={toggleTheme}>
          {theme === "light" ? <Moon aria-hidden="true" /> : <Sun aria-hidden="true" />}{theme === "light" ? t("Dark theme") : t("Light theme")}
        </Button>}
      </main>
    </TooltipProvider>
  </ShellContext.Provider>;

  return <ShellContext.Provider value={shell}>
    <TooltipProvider>
      {skipLink}
      <SidebarProvider>
        <PanelSidebar direction={direction} page={page} website={sidebarWebsite} reading={menuRole === "customer" && limited && !panelId && !readSites} role={menuRole} makes={makes} theme={theme} onToggleTheme={toggleTheme} session={signedIn ? auth.session : null} onSignOut={() => void endSession()} hostContact={limited ? hostContact : undefined} brand={brand} otherServers={otherServers > 0} openRequests={openRequests}
          query={menuQuery} onQueryChange={setMenuQuery} onSearchEverything={searchEverything} searchRef={menuSearch} tools={menuTools} />
        <div className="flex min-w-0 flex-1 flex-col bg-background">
          {/* Only where the sidebar is a menu behind a button: the button,
              the logo, search and Refresh. Beside the sidebar the page's own
              first line has what this bar would hold. */}
          <header className="sticky top-0 z-20 flex h-14 items-center gap-2 border-b border-border bg-card px-4 md:hidden">
            <AccentLine brand={brand} />
            <MobileMenuButton />
            <Link to="/" activeOptions={{ exact: true }} aria-label={homeLabel()} className="min-w-0"><BrandLogo brand={brand} dark={theme === "dark"} size="bar" /></Link>
            <div className="ms-auto flex shrink-0 items-center gap-2">
              {/* A word, not only a magnifier: on a phone the bare icon was not
                  recognised as search. */}
              <Button variant="outline" className="gap-2 px-3" onClick={() => setPaletteOpen(true)} aria-label={limited ? t("Search tools, websites and pages") : t("Search websites, pages and actions")} data-testid="open-search">
                <Search aria-hidden="true" />{t("Search")}
              </Button>
              <RefreshButton resource={active} onRefresh={refresh} />
            </div>
          </header>
          {signedIn && auth.session?.view_as && <ViewAsBanner customer={auth.session.view_as} admin={auth.session.username} onBack={endViewAs} />}
          <main id="panel-main" tabIndex={-1} aria-labelledby={heading || websiteId || customerName ? "page-title" : undefined} className="mx-auto w-full max-w-300 min-w-0 flex-1 px-4 py-6 outline-none md:px-6">
            {/* The page's own first lines: where it sits, its name, when its
                readings came in, Refresh, and at the end the page's buttons
                (components/page-actions.tsx). A long name in the breadcrumb is
                cut short, with the full one in its title. */}
            <div className={heading ? "mb-6" : overview && onlySite ? "mb-4 max-md:mb-0" : "mb-4"}>
              {parent && <div className={`mb-1 flex min-h-9 min-w-0 items-center gap-4${overview && onlySite ? " max-md:hidden" : ""}`}>
                {!(overview && onlySite) && <Breadcrumb className="min-w-0">
                  <BreadcrumbList className="flex-nowrap">
                    {!(websiteId && onlySite) && <><BreadcrumbItem className="shrink-0"><BreadcrumbLink render={<Link to={parent.path} activeOptions={{ exact: true }} />}>{t(parent.label)}</BreadcrumbLink></BreadcrumbItem><BreadcrumbSeparator /></>}
                    {crumb && !overview && <><BreadcrumbItem className="min-w-0"><BreadcrumbLink render={<Link to="/websites/sites/$accountId" params={{ accountId: panelId ?? "" }} />} className="block truncate" translate="no" title={crumb} data-testid="breadcrumb-crumb">{crumb}</BreadcrumbLink></BreadcrumbItem><BreadcrumbSeparator /></>}
                    <BreadcrumbItem className={overview || customerName ? "min-w-0" : "shrink-0"}><BreadcrumbPage className="min-w-0">{overview && crumb ? <bdi className="block truncate" translate="no" title={crumb}>{crumb}</bdi> : customerName ? <bdi className="block truncate" translate="no" title={customerName}>{customerName}</bdi> : page && t(page.label)}</BreadcrumbPage></BreadcrumbItem>
                  </BreadcrumbList>
                </Breadcrumb>}
                {!heading && <PageRefresh resource={active} onRefresh={refresh} />}
              </div>}
              {/* What the page is for stands under its name: on a phone
                  above the buttons, on a wide screen below the whole row. */}
              {heading && <div className="flex flex-wrap items-center gap-x-4 gap-y-3">
                <h1 id="page-title" className="text-balance">{heading}</h1>
                <PageRefresh resource={active} onRefresh={refresh} />
                {subtitle && <div className="-mt-2 w-full md:order-last"><div className="max-w-prose text-sm text-muted-foreground">{subtitle}</div></div>}
                <div ref={setActionsSlot} className="flex flex-wrap items-center gap-2 empty:hidden max-md:w-full" data-testid="page-actions" />
              </div>}
              {!heading && subtitle && <div className="mt-1 max-w-prose text-sm text-muted-foreground">{subtitle}</div>}
            </div>
              {signedIn && !limited && paletteAct && <Suspense fallback={null}><PaletteAction key={paletteAct.round} asked={paletteAct.asked} /></Suspense>}
              <Suspense fallback={<LoadingState label="Loading page" />}>
                {gated && (auth.checked
                  ? <>{auth.error && <SignInCheckProblem error={auth.error} />}<AuthGate adminRequired={auth.adminRequired} keySession={auth.session} onSession={onSession} /></>
                  : <LoadingState label="Checking your sign-in" />)}
                {!gated && adminPage && <AdminPageNotice />}
                {!gated && !adminPage && <Outlet />}
                <div hidden={gated || adminPage} key={authEpoch}>
                {visited.has("static-sites") && <div hidden={pageId !== "static-sites"}><Websites revision={revision} active={pageId === "static-sites"} onStatus={reporters["static-sites"]} onOpenSiteTool={openSiteTool} importRequest={importRequest} onImportRequestConsumed={consumeImportRequest} /></div>}
                {visited.has("hosting-accounts") && <div hidden={pageId !== "hosting-accounts"}><Accounts revision={revision} active={pageId === "hosting-accounts"} onStatus={reporters["hosting-accounts"]} /></div>}
                {visited.has("backups") && <div hidden={pageId !== "backups"}><Backups revision={revision} active={pageId === "backups"} onStatus={reporters.backups} siteHandoff={backupsHandoff} onHandoffConsumed={consumeBackupsHandoff} onImportZIP={openZIPImport} /></div>}
                {visited.has("static-files") && <div hidden={pageId !== "static-files"}><FileManager revision={revision} active={pageId === "static-files"} onStatus={reporters["static-files"]} siteHandoff={filesHandoff} onHandoffConsumed={consumeFilesHandoff} /></div>}
                </div>
              </Suspense>
          </main>
        </div>
        <CommandPalette open={paletteOpen} onOpenChange={(open) => { setPaletteOpen(open); if (!open) setPaletteQuery(""); }} groups={commandGroups} query={paletteQuery} onQueryChange={setPaletteQuery}
          placeholder={limited ? msg("Search tools, websites and pages…") : findsCustomers ? msg("Search websites, customers, pages and actions…") : msg("Search websites, pages and actions…")} />
        {wordPressAdminView}
      </SidebarProvider>
    </TooltipProvider>
  </ShellContext.Provider>;
}

function RefreshButton({ resource, onRefresh }: { resource?: Resource<unknown>; onRefresh: () => void }) {
  return <Button variant="ghost" size="icon" onClick={onRefresh} disabled={resource?.loading} focusableWhenDisabled aria-label={resource?.loading ? t("Refreshing…") : t("Refresh")} title={t("Refresh")}>
    <RefreshCw className={resource?.loading ? "motion-safe:animate-spin" : undefined} aria-hidden="true" />
  </Button>;
}

// Beside a page's name on a wide screen: when its readings were last read,
// or that they no longer come in, and Refresh. A phone has Refresh in its bar.
function PageRefresh({ resource, onRefresh }: { resource?: Resource<unknown>; onRefresh: () => void }) {
  return <div className="ms-auto hidden shrink-0 items-center gap-1 md:flex">
    <Freshness resource={resource} />
    <RefreshButton resource={resource} onRefresh={onRefresh} />
  </div>;
}

function Freshness({ resource }: { resource?: Resource<unknown> }) {
  if (!resource) return null;
  const at = resource.loadedAt ? new Date(resource.loadedAt) : undefined;
  const time = at && !Number.isNaN(at.getTime()) ? <time dateTime={at.toISOString()}>{formatDateTime(at, "auto")}</time> : undefined;
  return <span className="text-xs text-muted-foreground tabular-nums" data-testid="freshness" title={resource.error}>
    {resource.error ? <StatusLight tone="danger" label={t("Not updating")} className="text-xs" /> : time ? <>{tx("Updated {time}", { time })}</> : t("Reading…")}
    {resource.error && time && <>, {tx("last read {time}", { time })}</>}
  </span>;
}

// The panel could not ask the server who is signed in, so it cannot tell
// whether to show the sign-in form or the page.
// Shown before anyone is known to be signed in, to an admin or a customer:
// a step either can take.
function SignInCheckProblem({ error }: { error: string }) {
  return <div className="mb-4"><ProblemAlert problem={{ what: t("The panel could not check your sign-in"), why: error, next: t("Check that this device is online, then reload the page in a minute."), technical: "", status: 0 }} testId="sign-in-check-problem" /></div>;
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
  return <section aria-label={t("Viewing as a customer")} className="border-b border-s-2 border-b-border border-s-primary bg-secondary px-4 py-3 md:px-6" data-testid="view-as-banner">
    <div className="mx-auto flex w-full max-w-400 flex-wrap items-center gap-x-4 gap-y-2">
      <Eye className="size-4 shrink-0 text-primary" aria-hidden="true" />
      <div className="min-w-64 flex-1 text-sm text-foreground">
        {tx("Viewing as {name}: only this customer's websites. Changes are recorded as yours{admin}.", { name: <strong key="name" className="font-semibold wrap-anywhere" translate="no">{customer}</strong>, admin: admin ? <span key="admin" className="bidi-page"> (<span translate="no">{admin}</span>)</span> : "" })}
      </div>
      <Button variant="outline" onClick={() => void back()} disabled={busy} data-testid="end-view-as"><ArrowLeft aria-hidden="true" className="rtl:rotate-180" />{busy ? t("Going back…") : t("Back to admin view")}</Button>
      {error && <div className="basis-full"><ProblemAlert problem={{ what: "You are still viewing as this customer", why: error, next: "Reload the page, then choose Back to admin view again.", technical: "", status: 0 }} testId="end-view-as-problem" /></div>}
    </div>
  </section>;
}

function AdminPageNotice() {
  return <Alert variant="info" data-testid="admin-page-notice">
    <ShieldAlert aria-hidden="true" />
    <AlertTitle>{t("This page is for the server's admin")}</AlertTitle>
    <AlertDescription className="flex flex-col items-start gap-3"><span>{t("Your login manages your own websites only.")}</span><Link to="/websites" className={buttonVariants({ variant: "outline", size: "sm" })}>{t("Go to your websites")}</Link></AlertDescription>
  </Alert>;
}

function MobileMenuButton() {
  const { openMobile, toggleSidebar } = useSidebar();
  return <Button variant="ghost" size="icon" className="md:hidden" onClick={toggleSidebar} aria-label={t("Menu")} aria-expanded={openMobile}>
    <Menu aria-hidden="true" />
  </Button>;
}
