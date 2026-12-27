import { useEffect, useId, useState } from "react";
import type { KeyboardEvent, ReactNode, RefObject } from "react";
import { Link, useRouterState } from "@tanstack/react-router";
import { ChevronDown, ExternalLink, LogOut, Moon, Search, Server, Sun, UserRound, Wrench, X } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Kbd } from "@/components/ui/kbd";
import { Sidebar, SidebarContent, SidebarFooter, SidebarGroup, SidebarGroupContent, SidebarGroupLabel, SidebarHeader, SidebarInput, SidebarMenu, SidebarMenuButton, SidebarMenuItem, SidebarMenuSub, SidebarMenuSubButton, SidebarMenuSubItem, useSidebar } from "@/components/ui/sidebar";
import type { AuthSession } from "@/lib/auth-api";
import type { HostContact } from "@/lib/host-contact";
import { SidebarHostContact } from "@/shell/HostContact";
import { litEntry, sidebarActions, sidebarMenu, sidebarSections } from "@/shell/pages";
import type { MenuRole, Page } from "@/shell/pages";
import { menuView, paletteMatch, rankTools } from "@/shell/palette";
import type { PaletteCommand } from "@/shell/palette";
import { roleLabel, roleScope } from "@/shell/roles";
import { customerSearchTools } from "@/shell/tools";
import { cn } from "cn";

// The panel's sidebar. Who is signed in comes first (a chip, "Server admin"
// or "Customer", with what that role looks after), then a search field a
// person can see, then the menu: an admin's under three headings as WHM
// groups its tools, a customer's as a short list, the older screens folded
// under More, and Account, the theme and Sign out at the foot. Typing in
// the field filters the menu (as WHM's sidebar filter does) and, for a
// customer, lists its tools; Enter opens the full search with the words,
// where an admin also finds each website's tools.

// What each role's full search finds, for the field's last row.
const everywhere: Record<MenuRole, string> = {
  admin: "websites and their tools, pages and actions",
  customer: "tools, websites and pages",
  reseller: "tools, websites and pages",
};

// "Server admin" or "Customer": which side of the panel this is. An admin
// viewing as a customer sees "Customer", beside the viewing-as bar.
export function RoleChip({ role, testId, className, scopeHidden }: { role: MenuRole; testId: string; className?: string; scopeHidden?: boolean }) {
  const Icon = role === "admin" ? Server : UserRound;
  return <Badge variant="secondary" className={className} data-testid={testId} data-role={role} title={roleScope[role]}>
    <Icon aria-hidden="true" />{roleLabel[role]}{scopeHidden && <span className="sr-only">: {roleScope[role]}</span>}
  </Badge>;
}

// More, folded or open; this browser remembers it. It opens by itself on
// one of its pages.
const moreKey = "sifruno-menu-more";
function readMore(): boolean {
  try { return localStorage.getItem(moreKey) === "1"; } catch { return false; }
}

const entryClass = "h-9 text-sidebar-foreground/90 data-active:text-sidebar-accent-foreground [&_svg]:text-sidebar-muted-foreground data-active:[&_svg]:text-sidebar-primary";
const labelClass = "h-7 text-sidebar-muted-foreground";

export interface PanelSidebarProps {
  direction: "ltr" | "rtl";
  page?: Page;
  publicPreview: boolean;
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
  // A restricted session's tools (palette.ts toolCommands), filtered here
  // as the person types; empty for an admin.
  tools: readonly PaletteCommand[];
  // The host's name and contact, for a restricted viewer only; shown at
  // the menu's foot when the admin set it.
  hostContact?: HostContact;
  // Whether another server is saved, so that Servers is in the menu.
  otherServers: boolean;
}

export function PanelSidebar({ direction, page, publicPreview, role, makes, theme, onToggleTheme, session, onSignOut, query, onQueryChange, onSearchEverything, searchRef, tools, hostContact, otherServers }: PanelSidebarProps) {
  const { setOpenMobile } = useSidebar();
  const pathname = useRouterState({ select: (s) => s.location.pathname });
  // A new page closes the phone menu and empties the filter, so the whole
  // menu is back.
  useEffect(() => { setOpenMobile(false); onQueryChange(""); }, [pathname, setOpenMobile, onQueryChange]);
  // Tapping the page you are already on changes no URL, so close it here too.
  const closeMobile = () => setOpenMobile(false);
  const menu = sidebarMenu(publicPreview, role);
  const typed = query.trim();
  const view = menuView(sidebarSections(publicPreview, role, otherServers), menu.more, (p) => sidebarActions(p, publicPreview, role, makes), typed);
  const toolsShown = typed ? rankTools(tools.filter((t) => paletteMatch(t.search, typed)), typed) : [];
  const found = view.count + toolsShown.length;
  const lit = litEntry(page);
  const moreId = useId();
  const searchId = useId();
  const searchHelpId = useId();
  const inMore = menu.more.some((p) => p.id === lit);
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
        <Icon aria-hidden="true" /><span>{p.label}</span>
      </SidebarMenuButton>
      {actions.length > 0 && <SidebarMenuSub className="me-0 ms-4 mt-1">
        {actions.map((a) => {
          const ActionIcon = a.icon;
          return <SidebarMenuSubItem key={a.id}>
            <SidebarMenuSubButton isActive={lit === a.id} render={<Link to={a.path} activeOptions={{ exact: true }} />} onClick={closeMobile} data-testid={a.testId}
              className="h-8 text-sidebar-foreground/90 [&>svg]:text-sidebar-muted-foreground data-active:[&>svg]:text-sidebar-primary">
              <ActionIcon aria-hidden="true" /><span>{a.label}</span>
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
    <SidebarHeader className="gap-3 border-b border-sidebar-border px-4 pt-4 pb-3">
      <Link to="/" activeOptions={{ exact: true }} aria-label="Sifruno home" className="w-fit"><img src="/brand/logos/sifruno-logo-on-dark.svg" alt="Sifruno" width="148" height="42" className="block h-auto w-37" /></Link>
      {session && <div className="flex flex-col items-start gap-1">
        <RoleChip role={role} testId="role-chip" />
        <p className="text-xs text-sidebar-muted-foreground" data-testid="role-scope">{roleScope[role]}</p>
      </div>}
      {/* The field spans the menu's width below it, so its words fit. */}
      <div role="search" className="-mx-2 flex flex-col gap-1.5">
        <div className="relative">
          <label htmlFor={searchId} className="sr-only">Search tools and websites</label>
          <Search className="pointer-events-none absolute start-2.5 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
          <SidebarInput ref={searchRef} id={searchId} type="search" value={query} onChange={(event) => onQueryChange(event.target.value)} onKeyDown={onKeyDown}
            placeholder="Search tools and websites…" autoComplete="off" spellCheck={false} enterKeyHint="search" aria-describedby={searchHelpId}
            className={cn("h-9 ps-8 [&::-webkit-search-cancel-button]:appearance-none", query ? "pe-9 pointer-coarse:pe-11" : "pe-3")} data-testid="menu-search" />
          {query && <button type="button" onClick={() => { onQueryChange(""); searchRef.current?.focus(); }} aria-label="Clear search" data-testid="menu-search-clear"
            className="absolute end-1 top-1/2 inline-flex size-7 -translate-y-1/2 items-center justify-center rounded-lg text-muted-foreground transition-colors hover:bg-muted hover:text-foreground pointer-coarse:size-9">
            <X className="size-4" aria-hidden="true" />
          </button>}
        </div>
        {/* The keys, where there is a keyboard. */}
        <p className="flex items-center gap-1 px-1 text-xs text-sidebar-muted-foreground max-md:hidden" aria-hidden="true" data-testid="menu-search-keys">
          <Kbd>/</Kbd>to search<span className="px-0.5">·</span><Kbd>Enter</Kbd>for everything
        </p>
        <span id={searchHelpId} className="sr-only">Filters the menu as you type. Enter searches {everywhere[role]}. Press / to come back to this field.</span>
      </div>
    </SidebarHeader>
    <SidebarContent className="overscroll-contain">
      <nav aria-label="Panel sections">
        {view.sections.map((section) => <MenuGroup key={section.id} label={section.label}>
          {section.entries.map((e) => entry(e.page, e.actions))}
        </MenuGroup>)}
        {!typed && menu.more.length > 0 && <SidebarGroup className="py-1">
          <button type="button" onClick={toggleMore} aria-expanded={showMore} aria-controls={moreId} disabled={inMore} data-testid="menu-more"
            className="flex h-8 w-full items-center justify-between rounded-lg px-2 text-xs font-medium text-sidebar-muted-foreground transition-colors hover:bg-sidebar-accent hover:text-sidebar-accent-foreground disabled:cursor-default disabled:hover:bg-transparent">
            More<ChevronDown className={`size-4 transition-transform ${showMore ? "rotate-180" : ""}`} aria-hidden="true" />
          </button>
          <SidebarGroupContent id={moreId} hidden={!showMore}><SidebarMenu className="gap-1">{menu.more.map((p) => entry(p, []))}</SidebarMenu></SidebarGroupContent>
        </SidebarGroup>}
        {typed && view.more.length > 0 && <MenuGroup label="More">{view.more.map((p) => entry(p, []))}</MenuGroup>}
        {toolsShown.length > 0 && <MenuGroup label="Tools">
          {toolsShown.map((t) => <li key={t.id}><ToolLink tool={t} onOpen={closeMobile} /></li>)}
        </MenuGroup>}
      </nav>
      {typed && <div className="flex flex-col gap-1 px-2 pt-1 pb-3">
        {found === 0 && <p className="px-2 py-1 text-xs text-sidebar-muted-foreground" data-testid="menu-search-empty">Nothing in the menu matches “<bdi>{typed}</bdi>”.</p>}
        <button type="button" onClick={onSearchEverything} data-testid="menu-search-everything"
          className="flex min-h-9 w-full items-center gap-2 rounded-lg px-2 py-1.5 text-start text-sm text-sidebar-foreground transition-colors hover:bg-sidebar-accent hover:text-sidebar-accent-foreground">
          <Search className="size-4 shrink-0 text-sidebar-muted-foreground" aria-hidden="true" />
          <span className="min-w-0 flex-1 wrap-anywhere">Search everything for “<bdi>{typed}</bdi>”<span className="sr-only"> ({everywhere[role]})</span></span>
        </button>
      </div>}
      <p className="sr-only" role="status">{typed ? found === 1 ? "1 menu entry matches." : `${found} menu entries match.` : ""}</p>
    </SidebarContent>
    <SidebarFooter className="gap-1 border-t border-sidebar-border px-3 py-3">
      {session && <SidebarHostContact contact={hostContact} />}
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

// One heading and its entries; a section without a heading (Home, or a
// customer's whole menu) is a plain list.
function MenuGroup({ label, children }: { label: string; children: ReactNode }) {
  const labelId = useId();
  return <SidebarGroup className="py-1" role={label ? "group" : undefined} aria-labelledby={label ? labelId : undefined}>
    {label && <SidebarGroupLabel id={labelId} className={labelClass} data-testid="menu-heading">{label}</SidebarGroupLabel>}
    <SidebarGroupContent><SidebarMenu className="gap-1">{children}</SidebarMenu></SidebarGroupContent>
  </SidebarGroup>;
}

// A customer's tool found by the filter: a page of the panel (at its part,
// such as a website's PHP settings), or the website (or WordPress's admin)
// in a new tab.
function ToolLink({ tool, onOpen }: { tool: PaletteCommand; onOpen: () => void }) {
  const className = "flex h-9 w-full min-w-0 items-center gap-2 rounded-lg px-2 text-start text-sm text-sidebar-foreground/90 transition-colors hover:bg-sidebar-accent hover:text-sidebar-accent-foreground [&>svg]:size-4 [&>svg]:shrink-0 [&>svg]:text-sidebar-muted-foreground";
  const Icon = customerSearchTools.find((t) => `tool-${t.id}` === tool.id)?.icon ?? Wrench;
  const body = <><Icon aria-hidden="true" /><span className="min-w-0 flex-1 truncate">{tool.label}</span></>;
  if (tool.href) return <a href={tool.href} target="_blank" rel="noopener noreferrer" className={className} data-testid={`menu-${tool.id}`}>
    {body}<ExternalLink aria-hidden="true" className="rtl:-scale-x-100" /><span className="sr-only"> (opens in a new tab)</span>
  </a>;
  return <Link to={tool.to ?? "/"} hash={tool.toHash} onClick={onOpen} className={className} data-testid={`menu-${tool.id}`}>{body}</Link>;
}
