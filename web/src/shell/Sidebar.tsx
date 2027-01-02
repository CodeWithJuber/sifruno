import { useEffect, useId, useState } from "react";
import type { KeyboardEvent, ReactNode, RefObject } from "react";
import { Link, useRouterState } from "@tanstack/react-router";
import { ArrowLeft, ChevronDown, ExternalLink, LogOut, Moon, Search, Sun, Wrench, X } from "lucide-react";
import { AccentLine, BrandLogo, homeLabel } from "@/components/brand-mark";
import { Button } from "@/components/ui/button";
import { Kbd } from "@/components/ui/kbd";
import { Skeleton } from "@/components/ui/skeleton";
import { Sidebar, SidebarContent, SidebarFooter, SidebarGroup, SidebarGroupContent, SidebarGroupLabel, SidebarHeader, SidebarInput, SidebarMenu, SidebarMenuButton, SidebarMenuItem, SidebarMenuSub, SidebarMenuSubButton, SidebarMenuSubItem, useSidebar } from "@/components/ui/sidebar";
import type { AuthSession } from "@/lib/auth-api";
import type { HostContact } from "@/lib/host-contact";
import { formatNumber } from "@/lib/format";
import { tabRoute } from "@/lib/site-page";
import type { SiteTab, SiteTabId } from "@/lib/site-page";
import type { ShownBrand } from "@/shell/context";
import { SidebarHostContact } from "@/shell/HostContact";
import { litEntry, sidebarActions, sidebarMenu, sidebarSections, websitePageOf } from "@/shell/pages";
import type { MenuRole, Page } from "@/shell/pages";
import { menuView, paletteMatch, rankTools } from "@/shell/palette";
import type { PaletteCommand } from "@/shell/palette";
import { roleLabel, roleScope } from "@/shell/roles";
import { websiteTools } from "@/shell/tools";
import { useWordPressAdminClick } from "@/shell/use-wordpress-admin";
import { WebsiteSwitcher } from "@/websites/WebsiteSwitcher";
import { cn } from "cn";
import { useLanguage } from "@/hooks/use-language";
import { useProductName } from "@/hooks/use-product-name";
import { t, tn, tx } from "@/lib/i18n";
import { synonymsOf } from "@/shell/synonyms";

// A sentence kept as data; it is translated where it is drawn.
const msg = <Text extends string>(text: Text): Text => text;

// The panel's sidebar: the logo, one search field, the menu, and at the
// foot who is signed in (the name and its role, "Server admin" or
// "Customer", which opens Account), the theme and Sign out. In the server
// panel the menu is an admin's under three headings as WHM groups its tools,
// with the older screens folded under More; a customer with several websites
// has a short list there. In a website's panel it is that website's: the way
// back to the list, its name (which switches to another), and its pages.
// Typing in the field filters the menu (as WHM's sidebar filter does) and
// lists the website's tools; Enter opens the full search with the words.

// A menu page is also found by its translated name and by its Roman Urdu and
// Hindi words.
const searched = (p: Page): Page => ({ ...p, keywords: `${p.keywords ?? ""} ${t(p.label)} ${synonymsOf(`page-${p.id}`)}` });

// What each role's full search finds, for the field's last row.
const everywhere: Record<MenuRole, string> = {
  admin: msg("websites and their tools, pages and actions"),
  customer: msg("tools, websites and pages"),
  reseller: msg("tools, websites and pages"),
};

// More, folded or open; this browser remembers it. It opens by itself on
// one of its pages.
const moreKey = "sifruno-menu-more";
function readMore(): boolean {
  try { return localStorage.getItem(moreKey) === "1"; } catch { return false; }
}

const entryClass = "text-sidebar-foreground/90 data-active:text-sidebar-accent-foreground [&_svg]:text-sidebar-muted-foreground data-active:[&_svg]:text-sidebar-primary";
const labelClass = "h-7 text-sidebar-muted-foreground";
const footButton = "text-sidebar-muted-foreground hover:bg-sidebar-accent hover:text-sidebar-accent-foreground";

// The website whose panel is open. Its id is in the address, so its pages
// are there at once; its name and address come once it is read.
export interface SidebarWebsite {
  accountId: string;
  domain?: string;
  url?: string;
  // The website is not there: only the way back is.
  gone: boolean;
  siteActions: boolean;
  // The page that is open; undefined on the customer's own Account page.
  current?: SiteTabId;
  tabs: readonly SiteTab[];
  // The list above this panel. A customer with one website has none.
  back?: { to: string; label: string };
}

export interface PanelSidebarProps {
  direction: "ltr" | "rtl";
  page?: Page;
  website?: SidebarWebsite;
  // Which menu a customer has is not known until its websites are read.
  reading: boolean;
  role: MenuRole;
  // Whether New website is in the menu: an admin's, and a reseller's that an
  // admin lets make websites.
  makes: boolean;
  theme: "light" | "dark";
  onToggleTheme: () => void;
  session: AuthSession | null;
  onSignOut: () => void;
  // What is typed in the search field; the shell keeps it, so Enter can
  // hand it to the full search and `/` can reach the field.
  query: string;
  onQueryChange: (query: string) => void;
  onSearchEverything: () => void;
  searchRef: RefObject<HTMLInputElement | null>;
  // The tools of the website whose panel is open, or of a customer's
  // websites (palette.ts toolCommands), filtered here as the person types.
  tools: readonly PaletteCommand[];
  // The host's name and contact, for a restricted viewer only; shown at
  // the menu's foot when the admin set it.
  hostContact?: HostContact;
  // The brand in place of Sifruno, for a restricted viewer only.
  brand: ShownBrand;
  // Whether another server is saved, so that Servers is in the menu.
  otherServers: boolean;
  // How many of the customers' requests wait for an answer.
  openRequests: number;
}

export function PanelSidebar({ direction, page, website, reading, role, makes, theme, onToggleTheme, session, onSignOut, query, onQueryChange, onSearchEverything, searchRef, tools, hostContact, brand, otherServers, openRequests }: PanelSidebarProps) {
  const { setOpenMobile } = useSidebar();
  useLanguage();
  useProductName();
  const pathname = useRouterState({ select: (s) => s.location.pathname });
  // A new page closes the phone menu and empties the filter, so the whole
  // menu is back.
  useEffect(() => { setOpenMobile(false); onQueryChange(""); }, [pathname, setOpenMobile, onQueryChange]);
  // Tapping the page you are already on changes no URL, so close it here too.
  const closeMobile = () => setOpenMobile(false);
  const ownMenu = !website && !reading;
  const menu = sidebarMenu(role);
  const older = ownMenu ? menu.more : [];
  const typed = query.trim();
  const view = menuView(ownMenu ? sidebarSections(role, otherServers).map((section) => ({ ...section, pages: section.pages.map(searched) })) : [], older.map(searched), (p) => sidebarActions(p, role, makes).map(searched), typed);
  const tabs = website ? website.tabs.filter((tab) => !typed || paletteMatch(`${tab.label} ${t(tab.label)} ${synonymsOf(`page-site-${tab.id}`)}`, typed)) : [];
  // A tool that is one of the menu's own entries is listed once.
  const listed = new Set(tabs.map((tab) => tabRoute(tab.id).replace("$accountId", website?.accountId ?? "")));
  const toolsShown = typed ? rankTools(tools.filter((tool) => paletteMatch(`${tool.search} ${synonymsOf(tool.id)}`, typed) && !(tool.to && !tool.toHash && listed.has(tool.to))), typed) : [];
  const found = view.count + tabs.length + toolsShown.length;
  const lit = litEntry(page);
  const moreId = useId();
  const searchId = useId();
  const searchHelpId = useId();
  const inMore = older.some((p) => p.id === lit);
  const [moreOpen, setMoreOpen] = useState(readMore);
  const showMore = moreOpen || inMore;
  const toggleMore = () => setMoreOpen((open) => {
    try { localStorage.setItem(moreKey, open ? "0" : "1"); } catch { /* Optional: the choice lasts until reload. */ }
    return !open;
  });
  const entry = (p: Page, actions: readonly Page[]) => {
    const Icon = p.icon;
    return <SidebarMenuItem key={p.id}>
      <SidebarMenuButton isActive={lit === p.id} render={<Link to={p.path} activeOptions={{ exact: true }} />} onClick={closeMobile} data-testid={p.testId} className={entryClass}>
        <Icon aria-hidden="true" /><span>{t(p.label)}</span>
        {p.id === "requests" && openRequests > 0 && <span className="ms-auto shrink-0 rounded-full border border-sidebar-border bg-sidebar-accent px-2 text-xs tabular-nums" data-testid="nav-requests-open">
          <span aria-hidden="true">{formatNumber(openRequests)}</span><span className="sr-only">{tn(openRequests, "{n} waits for an answer", "{n} wait for an answer")}</span>
        </span>}
      </SidebarMenuButton>
      {actions.length > 0 && <SidebarMenuSub className="me-0 ms-4 gap-1 py-1">
        {actions.map((a) => {
          const ActionIcon = a.icon;
          return <SidebarMenuSubItem key={a.id}>
            <SidebarMenuSubButton isActive={lit === a.id} render={<Link to={a.path} activeOptions={{ exact: true }} />} onClick={closeMobile} data-testid={a.testId}
              className="h-8 text-sidebar-foreground/90 [&>svg]:text-sidebar-muted-foreground data-active:[&>svg]:text-sidebar-primary">
              <ActionIcon aria-hidden="true" /><span>{t(a.label)}</span>
            </SidebarMenuSubButton>
          </SidebarMenuSubItem>;
        })}
      </SidebarMenuSub>}
    </SidebarMenuItem>;
  };
  const onKeyDown = (event: KeyboardEvent<HTMLInputElement>) => {
    if (event.key === "Enter") {
      event.preventDefault();
      onSearchEverything();
    } else if (event.key === "Escape" && query) {
      // Escape empties the field first; with nothing typed it closes the phone menu.
      event.preventDefault();
      event.stopPropagation();
      onQueryChange("");
    }
  };
  return <Sidebar side={direction === "rtl" ? "right" : "left"} dir={direction}>
    <SidebarHeader className="relative gap-4 px-4 pt-5 pb-2">
      <AccentLine brand={brand} />
      <Link to="/" activeOptions={{ exact: true }} onClick={closeMobile} aria-label={homeLabel()} className="w-fit max-w-full"><BrandLogo brand={brand} dark={theme === "dark" || (role === "admin" && !website)} size="sidebar" /></Link>
      {website && <div className="-mx-2 flex flex-col gap-2" data-testid="menu-panel" data-account-id={website.accountId}>
        {website.back && <Link to={website.back.to} onClick={closeMobile} data-testid="menu-back"
          className="flex min-h-8 w-fit items-center gap-2 rounded-lg px-2 text-sm text-sidebar-muted-foreground transition-colors hover:bg-sidebar-accent hover:text-sidebar-accent-foreground pointer-coarse:min-h-11">
          <ArrowLeft className="size-4 rtl:rotate-180" aria-hidden="true" />{t(website.back.label)}
        </Link>}
        {!website.gone && <div className="flex min-w-0 items-center gap-1">
          <WebsiteSwitcher accountId={website.accountId} domain={website.domain} tab={website.current ?? "overview"} siteActions={website.siteActions} />
          {website.url && <a href={website.url} target="_blank" rel="noopener noreferrer" title={t("Visit website")} data-testid="menu-visit-website"
            className="inline-flex size-10 shrink-0 items-center justify-center rounded-lg text-sidebar-muted-foreground transition-colors hover:bg-sidebar-accent hover:text-sidebar-accent-foreground pointer-coarse:size-11">
            <ExternalLink className="size-4 rtl:-scale-x-100" aria-hidden="true" /><span className="sr-only">{tx("Visit {domain} (opens in a new tab)", { domain: <span key="domain" translate="no">{website.domain}</span> })}</span>
          </a>}
        </div>}
      </div>}
      {/* The field spans the menu's width below it, so its words fit. */}
      <div role="search" className="relative -mx-2">
        <label htmlFor={searchId} className="sr-only">{t("Search tools and websites")}</label>
        <Search className="pointer-events-none absolute start-3 top-1/2 size-4 -translate-y-1/2 text-sidebar-muted-foreground" aria-hidden="true" />
        <SidebarInput ref={searchRef} id={searchId} type="search" value={query} onChange={(event) => onQueryChange(event.target.value)} onKeyDown={onKeyDown}
          placeholder={t("Search")} autoComplete="off" spellCheck={false} enterKeyHint="search" aria-describedby={searchHelpId}
          className="h-9 border-sidebar-border bg-sidebar-accent ps-9 pe-9 text-sidebar-foreground placeholder:text-sidebar-muted-foreground pointer-coarse:pe-11 [&::-webkit-search-cancel-button]:appearance-none" data-testid="menu-search" />
        {query ? <button type="button" onClick={() => { onQueryChange(""); searchRef.current?.focus(); }} aria-label={t("Clear search")} data-testid="menu-search-clear"
          className="absolute end-1 top-1/2 inline-flex size-7 -translate-y-1/2 items-center justify-center rounded-lg text-sidebar-muted-foreground transition-colors hover:text-sidebar-foreground pointer-coarse:size-9">
          <X className="size-4" aria-hidden="true" />
        </button>
          // The key that comes here, where there is a keyboard.
          : <Kbd className="pointer-events-none absolute end-2 top-1/2 -translate-y-1/2 border-sidebar-border bg-transparent text-sidebar-muted-foreground max-md:hidden" aria-hidden="true" data-testid="menu-search-keys">/</Kbd>}
        <span id={searchHelpId} className="sr-only">{t("Filters the menu as you type. Enter searches {what}. Press / to come back to this field.", { what: t(everywhere[role]) })}</span>
      </div>
    </SidebarHeader>
    <SidebarContent className="overscroll-contain">
      <nav aria-label={website ? t("Website sections") : t("Panel sections")}>
        {reading && <div className="flex flex-col gap-3 px-4 py-3" aria-busy="true"><span className="sr-only">{t("Loading the menu…")}</span>{[0, 1, 2].map((n) => <Skeleton key={n} className="h-5 w-full" />)}</div>}
        {website && tabs.length > 0 && <MenuGroup label="">
          {tabs.map((tab) => {
            const Icon = websitePageOf(tab.id).icon;
            const open = tab.id === website.current;
            return <SidebarMenuItem key={tab.id}>
              <SidebarMenuButton isActive={open} render={<Link to={tabRoute(tab.id)} params={{ accountId: website.accountId }} activeOptions={{ exact: true, includeSearch: false }} aria-current={open ? "page" : undefined} />} onClick={closeMobile} data-testid={`site-tab-${tab.id}`} className={entryClass}>
                <Icon aria-hidden="true" /><span>{t(tab.label)}</span>
              </SidebarMenuButton>
            </SidebarMenuItem>;
          })}
        </MenuGroup>}
        {view.sections.map((section) => <MenuGroup key={section.id} label={section.label && t(section.label)}>
          {section.entries.map((e) => entry(e.page, e.actions))}
        </MenuGroup>)}
        {!typed && older.length > 0 && <SidebarGroup className="py-1">
          <button type="button" onClick={toggleMore} aria-expanded={showMore} aria-controls={moreId} disabled={inMore} data-testid="menu-more"
            className="flex h-8 w-full items-center justify-between rounded-lg px-2 text-xs font-medium text-sidebar-muted-foreground transition-colors hover:bg-sidebar-accent hover:text-sidebar-accent-foreground disabled:cursor-default disabled:hover:bg-transparent">
            {t("More")}<ChevronDown className={`size-4 transition-transform ${showMore ? "rotate-180" : ""}`} aria-hidden="true" />
          </button>
          <SidebarGroupContent id={moreId} hidden={!showMore}><SidebarMenu className="gap-1">{older.map((p) => entry(p, []))}</SidebarMenu></SidebarGroupContent>
        </SidebarGroup>}
        {typed && view.more.length > 0 && <MenuGroup label={t("More")}>{view.more.map((p) => entry(p, []))}</MenuGroup>}
        {toolsShown.length > 0 && <MenuGroup label={t("Tools")}>
          {toolsShown.map((tool) => <li key={tool.id}><ToolLink tool={tool} onOpen={closeMobile} /></li>)}
        </MenuGroup>}
      </nav>
      {typed && <div className="flex flex-col gap-1 px-2 pt-1 pb-3">
        {found === 0 && <p className="px-2 py-1 text-xs text-sidebar-muted-foreground" data-testid="menu-search-empty">{tx("Nothing in the menu matches “{query}”.", { query: <bdi key="query">{typed}</bdi> })}</p>}
        <button type="button" onClick={onSearchEverything} data-testid="menu-search-everything"
          className="flex min-h-9 w-full items-center gap-2 rounded-lg px-2 py-2 text-start text-sm text-sidebar-foreground transition-colors hover:bg-sidebar-accent hover:text-sidebar-accent-foreground">
          <Search className="size-4 shrink-0 text-sidebar-muted-foreground" aria-hidden="true" />
          <span className="min-w-0 flex-1 wrap-anywhere">{tx("Search everything for “{query}”", { query: <bdi key="query">{typed}</bdi> })}<span className="sr-only"> ({t(everywhere[role])})</span></span>
        </button>
      </div>}
      <p className="sr-only" role="status">{typed ? tn(found, "1 menu entry matches.", "{n} menu entries match.") : ""}</p>
    </SidebarContent>
    <SidebarFooter className="gap-1 border-t border-sidebar-border px-3 py-3">
      {session && <SidebarHostContact contact={hostContact} />}
      <div className="flex items-center gap-1">
        {session && menu.account && <Link to={menu.account.path} onClick={closeMobile} data-testid={menu.account.testId} aria-current={page?.id === "account" ? "page" : undefined} title={t("Your account")}
          className="flex min-w-0 flex-1 flex-col rounded-lg px-2 py-1 text-sm text-sidebar-foreground transition-colors hover:bg-sidebar-accent hover:text-sidebar-accent-foreground aria-[current=page]:bg-sidebar-accent">
          <span className="truncate" data-testid="signed-in-as">{session.view_as
            ? <><span className="sr-only">{t("Viewing as")} </span><strong className="font-medium" translate="no">{session.view_as}</strong></>
            : session.username ? <><span className="sr-only">{t("Signed in as")} </span><strong className="font-medium" translate="no">{session.username}</strong></> : t("Access key")}</span>
          <span className="truncate text-xs text-sidebar-muted-foreground" data-testid="role-chip" data-role={role} title={t(roleScope[role])}>{t(roleLabel[role])}<span className="sr-only">. {t("Open your account")}</span></span>
        </Link>}
        <Button variant="ghost" size="icon" className={cn("ms-auto", footButton)} onClick={onToggleTheme} aria-label={theme === "light" ? t("Switch to dark theme") : t("Switch to light theme")} title={theme === "light" ? t("Dark theme") : t("Light theme")}>
          {theme === "light" ? <Moon aria-hidden="true" /> : <Sun aria-hidden="true" />}
        </Button>
        {session && <Button variant="ghost" size="icon" className={footButton} onClick={onSignOut} aria-label={t("Sign out")} title={t("Sign out")}><LogOut className="rtl:-scale-x-100" aria-hidden="true" /></Button>}
      </div>
    </SidebarFooter>
  </Sidebar>;
}

// One heading and its entries; a section without a heading (Home, or a
// customer's whole menu) is a plain list.
function MenuGroup({ label, children }: { label: string; children: ReactNode }) {
  const labelId = useId();
  return <SidebarGroup className="py-1" role={label ? "group" : undefined} aria-labelledby={label ? labelId : undefined}>
    {label && <SidebarGroupLabel id={labelId} className={labelClass} data-testid="menu-heading">{label}</SidebarGroupLabel>}
    <SidebarGroupContent><SidebarMenu className="gap-1">{children}</SidebarMenu></SidebarGroupContent>
  </SidebarGroup>;
}

// A website's tool found by the filter: a page of the panel (at its part,
// such as a website's PHP settings), or the website (or WordPress's admin)
// in a new tab.
function ToolLink({ tool, onOpen }: { tool: PaletteCommand; onOpen: () => void }) {
  const className = "flex h-9 w-full min-w-0 items-center gap-2 rounded-lg px-2 text-start text-sm text-sidebar-foreground/90 transition-colors hover:bg-sidebar-accent hover:text-sidebar-accent-foreground [&>svg]:size-4 [&>svg]:shrink-0 [&>svg]:text-sidebar-muted-foreground";
  const Icon = websiteTools.find((t) => `tool-${t.id}` === tool.id)?.icon ?? Wrench;
  const wordPressClick = useWordPressAdminClick();
  const click = tool.signIn && tool.href ? wordPressClick(tool.signIn, tool.href) : undefined;
  const body = <><Icon aria-hidden="true" /><span className="min-w-0 flex-1 truncate">{tool.label.split(" › ").map((part) => t(part)).join(" › ")}</span></>;
  if (tool.href) return <a href={tool.href} target="_blank" rel="noopener noreferrer" className={className} onClick={click && ((event) => { click(event); if (event.defaultPrevented) onOpen(); })} data-testid={`menu-${tool.id}`}>
    {body}<ExternalLink aria-hidden="true" className="rtl:-scale-x-100" /><span className="sr-only"> {t("(opens in a new tab)")}</span>
  </a>;
  return <Link to={tool.to ?? "/"} hash={tool.toHash} onClick={onOpen} className={className} data-testid={`menu-${tool.id}`}>{body}</Link>;
}
