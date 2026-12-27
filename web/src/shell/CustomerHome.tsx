import { useMemo, useRef, useState } from "react";
import { Link } from "@tanstack/react-router";
import { Check, CircleAlert, CircleCheck, ExternalLink, Globe, LifeBuoy, Search, SearchX, TriangleAlert } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
import { Badge } from "@/components/ui/badge";
import { Button, buttonVariants } from "@/components/ui/button";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { StatusLight } from "@/components/ui/status-light";
import { makesWebsites } from "@/lib/auth-api";
import { siteTab } from "@/lib/site-page";
import type { SiteTabId } from "@/lib/site-page";
import { hostNameOf } from "@/lib/your-host";
import { useShell } from "@/shell/context";
import { HomeHostContact } from "@/shell/HostContact";
import { customerNoWebsitesFor, quotaBadPercent, quotaWarnPercent } from "@/shell/home-model";
import type { CustomerAttention, CustomerSite, CustomerUsage } from "@/shell/home-model";
import { pageById } from "@/shell/pages";
import { SuspensionReason } from "@/websites/SuspensionReason";
import { roleLabel } from "@/shell/roles";
import { customerToolGrid, shownCards } from "@/shell/tools";
import type { ToolGroupTiles, ToolTile } from "@/shell/tools";
import { useCustomerHome, useWorkingSite } from "@/shell/use-home";
// The disk gauge (meter.site-meter), as on a website's Overview.
import "@/new-website.css";

// A customer's Home, laid out as a hosting control panel's home: what needs
// attention on its websites and who can act; its websites as cards, each
// name opening its website (with several, the card picked is the website
// the tools open, at first the one the attention list leads with); its
// tools in groups with a search box; and beside them (below them on a
// phone) its account at a glance: the login, each website's state, disk
// space and traffic, and who to ask. No server readings and no Get started:
// those are the admin's. "New website" is on it only for a reseller that
// makes its own and has none yet. Everything it shows comes from
// useCustomerHome (the website list, each website with its last backup),
// home-model's customerHome and tools.ts's customerToolGrid (the rules);
// this file is layout.

const panel = "rounded-lg border border-border bg-card";

// A website's name is not a word of the page's language: it is not
// translated, and keeps its own direction in a right-to-left page.
function Domain({ name }: { name: string }) {
  return <bdi translate="no">{name}</bdi>;
}

// A link that leaves the panel: a new tab, said to screen readers too.
function ExternalButton({ href, label, testId }: { href: string; label: string; testId: string }) {
  return <a href={href} target="_blank" rel="noopener noreferrer" className={buttonVariants({ variant: "outline", size: "sm" })} data-testid={testId}>
    {label}<span className="sr-only"> (opens in a new tab)</span><ExternalLink data-icon="inline-end" className="rtl:-scale-x-100" aria-hidden="true" />
  </a>;
}

function AttentionList({ items, lead }: { items: CustomerAttention[]; lead?: string }) {
  return <section className={`${panel} min-w-0 overflow-hidden`} aria-labelledby="customer-attention-heading" data-testid="customer-attention">
    <h2 id="customer-attention-heading" className="px-4 pt-4 pb-3 md:px-6">Needs attention <span className="font-normal text-muted-foreground tabular-nums">{items.length}</span></h2>
    <ul role="list" className="border-t border-border">
      {items.map((item) => <li key={item.id} className="flex flex-wrap items-start gap-x-3 gap-y-2 border-t border-border px-4 py-3 first:border-t-0 md:px-6" data-testid={`customer-attention-${item.id}`} data-tone={item.tone}>
        {item.tone === "danger" ? <CircleAlert className="mt-0.5 size-5 shrink-0 text-destructive" aria-hidden="true" /> : <TriangleAlert className="mt-0.5 size-5 shrink-0 text-warning" aria-hidden="true" />}
        <div className="min-w-0 flex-1 basis-56">
          <h3 className="text-sm font-medium wrap-anywhere text-foreground"><span className="sr-only">{item.tone === "danger" ? "Problem: " : "Warning: "}</span>{item.title}</h3>
          <div className="text-sm wrap-anywhere text-muted-foreground">{item.detail}</div>
          {item.reason && <SuspensionReason reason={item.reason} className="mt-1 text-sm text-foreground" testId="customer-attention-reason" />}
          <div className="mt-1 text-sm wrap-anywhere text-foreground">{item.next}</div>
        </div>
        {item.action && <Link to={item.action.to} className={`${buttonVariants({ variant: item.id === lead ? "default" : "secondary", size: "sm" })} shrink-0`}>{item.action.label}</Link>}
      </li>)}
    </ul>
  </section>;
}

function AllClear() {
  return <span className="flex items-center gap-2 text-sm text-muted-foreground" data-testid="customer-all-clear"><CircleCheck className="size-4 shrink-0 text-success" aria-hidden="true" />Nothing needs attention</span>;
}

// One website as a card: its name with its kind and PHP version, its state
// and HTTPS in words, and its quick buttons. Its name opens the website's
// page, as in the Websites list. With several websites the rest of the
// card is a toggle that makes it the website the tools open, marked
// "Working on" on the card's top edge. Three short rows, so three cards and
// the first tools fit a phone's screen.
function WebsiteCard({ site, choosable, picked, onPick }: { site: CustomerSite; choosable: boolean; picked: boolean; onPick: (id: string) => void }) {
  const files = site.kind === "PHP" ? site.links.find((link) => link.id === "files") : undefined;
  const marked = choosable && picked;
  const focusRing = "has-[button[aria-pressed]:focus-visible]:outline-2 has-[button[aria-pressed]:focus-visible]:outline-offset-2 has-[button[aria-pressed]:focus-visible]:outline-solid";
  return <li className={`relative flex min-w-0 flex-col gap-1.5 rounded-lg border bg-card px-3 py-2.5 ${marked ? "border-primary ring-1 ring-primary" : "border-border"} ${choosable ? `transition-colors hover:bg-muted ${focusRing}` : ""}`}
    data-testid="customer-website" data-account-id={site.id} data-working={marked ? "true" : undefined}>
    {marked && <Badge className="absolute -top-3 end-3" data-testid="customer-working-on"><Check data-icon="inline-start" aria-hidden="true" />Working on</Badge>}
    <div className="flex min-w-0 flex-wrap items-baseline justify-between gap-x-3">
      {/* The name sits above the card's toggle, as the quick buttons do. */}
      <h3 className="relative z-10 min-w-0 text-base font-semibold wrap-anywhere text-foreground">
        {site.to ? <Link to={site.to} className="text-primary underline-offset-4 hover:underline" data-testid="customer-card-name"><Domain name={site.domain} /></Link> : <Domain name={site.domain} />}
      </h3>
      {/* "WordPress" and "PHP 8.3"; a PHP website says its kind and version in one, "PHP 8.2". */}
      <span className="flex gap-x-2 text-sm text-muted-foreground">{site.kind === "PHP" && site.php ? <span>PHP {site.php}</span> : <><span>{site.kind}</span>{site.php && <span>PHP {site.php}</span>}</>}</span>
    </div>
    {/* The card's toggle: it covers the card, under the name and the quick
        buttons. Its words are for screen readers and voice control. */}
    {choosable && <button type="button" aria-pressed={picked} onClick={() => onPick(site.id)} className="absolute inset-0 cursor-pointer rounded-lg focus-visible:outline-none" data-testid="customer-website-pick">
      <span className="sr-only">Tools for <Domain name={site.domain} /></span>
    </button>}
    <div className="flex min-w-0 flex-wrap items-center gap-x-4 gap-y-1">
      <StatusLight tone={site.state.tone} label={site.state.word} />
      {site.https && <StatusLight tone={site.https.tone} label={site.https.word} />}
    </div>
    {(site.visit || site.admin || files) && <div className="relative z-10 mt-0.5 flex min-w-0 flex-wrap gap-2">
      {site.visit && <ExternalButton href={site.visit} label="Visit" testId="customer-website-visit" />}
      {site.admin && <ExternalButton href={site.admin} label={site.kind === "WordPress" ? "WordPress admin" : "Open admin"} testId="customer-website-admin" />}
      {files && <Link to={files.to} className={buttonVariants({ variant: "outline", size: "sm" })} data-testid="customer-website-files">Files<span className="sr-only"> of <Domain name={site.domain} /></span></Link>}
    </div>}
  </li>;
}

function WebsiteCards({ sites, picked, onPick, quiet }: { sites: CustomerSite[]; picked?: string; onPick: (id: string) => void; quiet: boolean }) {
  const several = sites.length > 1;
  const cards = shownCards(sites, picked);
  return <section className="flex min-w-0 flex-col gap-3" aria-labelledby="customer-websites-heading" data-testid="customer-websites">
    <div className="flex flex-wrap items-baseline gap-x-4 gap-y-1">
      <h2 id="customer-websites-heading">{several ? <>Your websites <span className="font-normal text-muted-foreground tabular-nums">{sites.length}</span></> : "Your website"}</h2>
      {several && <span className="text-sm text-muted-foreground" id="customer-websites-hint">Pick one for the tools below.</span>}
      <div className="ms-auto flex flex-wrap items-center gap-x-4 gap-y-1">
        {quiet && <AllClear />}
        {sites.length > cards.length && <Link to="/websites" className="text-sm font-medium text-primary underline-offset-4 hover:underline" data-testid="customer-all-websites">All websites ({sites.length.toLocaleString()})</Link>}
      </div>
    </div>
    {/* Room above each card for the "Working on" mark on its top edge. */}
    <ul role="list" className={several ? "mt-1 grid min-w-0 gap-x-3 gap-y-3.5 md:grid-cols-2 xl:grid-cols-3" : "grid min-w-0"} aria-describedby={several ? "customer-websites-hint" : undefined}>
      {cards.map((site) => <WebsiteCard key={site.id} site={site} choosable={several} picked={site.id === picked} onPick={onPick} />)}
    </ul>
  </section>;
}

function ToolLink({ tile }: { tile: ToolTile }) {
  const Icon = tile.tool.icon;
  const className = "flex min-w-0 items-start gap-3 rounded-lg px-2.5 py-1.5 transition-colors hover:bg-muted focus-visible:-outline-offset-2";
  const body = <>
    <Icon className="mt-0.5 size-5 shrink-0 text-primary" aria-hidden="true" />
    <span className="min-w-0 flex-1">
      <span className="block text-sm font-medium text-foreground">{tile.tool.label}{tile.external && <span className="sr-only"> (opens in a new tab)</span>}</span>
      <span className="block text-sm text-muted-foreground">{tile.tool.description}</span>
    </span>
    {tile.external && <ExternalLink className="mt-0.5 size-4 shrink-0 text-muted-foreground rtl:-scale-x-100" aria-hidden="true" />}
  </>;
  return tile.external
    ? <a href={tile.href} target="_blank" rel="noopener noreferrer" className={className} data-testid={`customer-tool-${tile.tool.id}`}>{body}</a>
    : <Link to={tile.href} className={className} data-testid={`customer-tool-${tile.tool.id}`}>{body}</Link>;
}

function ToolGroup({ group }: { group: ToolGroupTiles }) {
  return <section className={`${panel} min-w-0 overflow-hidden`} aria-labelledby={`customer-tool-group-${group.id}-heading`} data-testid={`customer-tool-group-${group.id}`}>
    <h3 id={`customer-tool-group-${group.id}-heading`} className="border-b border-border px-4 py-2 text-sm font-semibold text-foreground">{group.label}</h3>
    <ul role="list" className="flex flex-col gap-0.5 p-1.5">
      {group.tiles.map((tile) => <li key={tile.tool.id} className="min-w-0"><ToolLink tile={tile} /></li>)}
    </ul>
  </section>;
}

// Each tab's routes and address segment, and the Account page's routes: a
// tool shows only where this login may open its place.
const tabNeeds = (tab: SiteTabId) => siteTab(tab).needs;
const segment = (tab: SiteTabId) => siteTab(tab).segment;
const accountNeeds = pageById("account").needs ?? [];

// The tools for one website in their groups, with the search box at their
// top. The box filters as it is typed; Escape clears it. It has no key of
// its own to reach it: "/" is the panel's search everywhere.
function Tools({ site, named }: { site: CustomerSite; named: boolean }) {
  const { viewer } = useShell();
  const [query, setQuery] = useState("");
  const field = useRef<HTMLInputElement>(null);
  const groups = useMemo(() => customerToolGrid({ site: site.toolSite, can: viewer.can, tabNeeds, accountNeeds, segment, query }), [site.toolSite, viewer.can, query]);
  const count = groups.reduce((n, group) => n + group.tiles.length, 0);
  const typed = query.trim();
  const clear = () => { setQuery(""); field.current?.focus(); };
  return <section className="flex min-w-0 flex-col gap-3" aria-labelledby="customer-tools-heading" data-testid="customer-tools" data-account-id={site.id}>
    <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1.5">
      <h2 id="customer-tools-heading" className="min-w-0 wrap-anywhere">Tools{named && <span className="text-sm font-normal text-muted-foreground" data-testid="customer-tools-for"> for <Domain name={site.domain} /></span>}</h2>
      <div className="relative w-full sm:w-72">
        <Search className="pointer-events-none absolute start-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
        <Input ref={field} type="search" value={query} onChange={(event) => setQuery(event.target.value)}
          onKeyDown={(event) => { if (event.key === "Escape" && query) { event.preventDefault(); event.stopPropagation(); setQuery(""); } }}
          placeholder="Search your tools" aria-label="Search your tools" aria-controls="customer-tool-groups" autoComplete="off" spellCheck={false} enterKeyHint="search"
          className="ps-9" data-testid="customer-tool-search" />
      </div>
    </div>
    <div role="status" className="sr-only">{typed ? count === 0 ? `No tool matches “${typed}”` : `${count} ${count === 1 ? "tool matches" : "tools match"} “${typed}”` : ""}</div>
    <div id="customer-tool-groups" className="min-w-0">
      {count === 0
        ? <Empty className={`${panel} border-dashed py-8`} data-testid="customer-tools-empty">
          <EmptyHeader>
            <EmptyMedia variant="icon"><SearchX aria-hidden="true" /></EmptyMedia>
            <EmptyTitle className="wrap-anywhere">No tool matches “{typed}”</EmptyTitle>
            <EmptyDescription>Try another word, such as files, database or backup.</EmptyDescription>
          </EmptyHeader>
          <EmptyContent><Button variant="outline" size="sm" onClick={clear} data-testid="customer-tools-clear">Clear search</Button></EmptyContent>
        </Empty>
        : <div className="grid min-w-0 items-start gap-4 sm:grid-cols-2">{groups.map((group) => <ToolGroup key={group.id} group={group} />)}</div>}
    </div>
  </section>;
}

// Disk space against its limit in words, with a gauge that turns warning and
// danger at the marks the words do, and this month's traffic. The plan's
// limits stay on the website's Overview, so the column stays short.
function UsageRows({ row }: { row: CustomerUsage }) {
  return <dl className="mt-2 flex flex-col gap-2 text-sm">
    <div className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3 gap-y-1">
      <dt className="text-muted-foreground" id={`customer-disk-${row.id}`}>Disk space</dt>
      {row.usage ? <dd><StatusLight tone={row.tone} label={row.word} /></dd> : <dd className="sr-only">{row.word}</dd>}
      <dd className="col-span-2 flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
        <span className="tabular-nums">{row.disk}</span>
        {row.usage && row.usage.disk_limit_bytes > 0 && <meter className="site-meter" min={0} max={row.usage.disk_limit_bytes} low={row.usage.disk_limit_bytes * quotaWarnPercent / 100} high={row.usage.disk_limit_bytes * quotaBadPercent / 100}
          optimum={0} value={Math.min(row.usage.disk_used_bytes, row.usage.disk_limit_bytes)} aria-labelledby={`customer-glance-name-${row.id} customer-disk-${row.id}`}>{row.disk}</meter>}
      </dd>
    </div>
    {row.traffic && <div className="flex flex-wrap items-baseline justify-between gap-x-3">
      <dt className="text-muted-foreground">Traffic</dt>
      <dd className="min-w-0 tabular-nums">{row.traffic}</dd>
    </div>}
  </dl>;
}

// The account at a glance, as a hosting panel's side column: who is signed
// in and in which role, each website's state with its disk space and
// traffic, and who to ask. A long list stops at glanceLimit websites.
const glanceLimit = 5;
function AtAGlance({ username, sites, usage, help }: { username?: string; sites: CustomerSite[]; usage: CustomerUsage[]; help: string }) {
  const listed = sites.slice(0, glanceLimit);
  const { viewer } = useShell();
  return <aside className={`${panel} min-w-0 overflow-hidden`} aria-labelledby="customer-glance-heading" data-testid="customer-account">
    <h2 id="customer-glance-heading" className="px-4 pt-4 pb-3">At a glance</h2>
    <dl className="border-t border-border px-4 py-3 text-sm">
      <dt className="text-muted-foreground">Signed in as</dt>
      <dd className="mt-1 flex min-w-0 flex-wrap items-center gap-2">
        {username && <span className="font-medium wrap-anywhere text-foreground" translate="no" data-testid="customer-account-login">{username}</span>}
        <Badge variant="secondary" data-testid="customer-account-role">{roleLabel[viewer.session?.reseller ? "reseller" : "customer"]}</Badge>
      </dd>
    </dl>
    <ul role="list" className="border-t border-border" aria-label="Your websites">
      {listed.map((site) => {
        const row = usage.find((u) => u.id === site.id);
        return <li key={site.id} className="border-t border-border px-4 py-3 first:border-t-0" data-testid={`customer-usage-${site.id}`} data-tone={row?.tone}>
          <div className="flex min-w-0 flex-wrap items-center justify-between gap-x-3 gap-y-1">
            <h3 id={`customer-glance-name-${site.id}`} className="min-w-0 text-sm font-medium wrap-anywhere text-foreground"><Domain name={site.domain} /></h3>
            <StatusLight tone={site.state.tone} label={site.state.word} />
          </div>
          {row && <UsageRows row={row} />}
        </li>;
      })}
    </ul>
    {sites.length > listed.length && <div className="border-t border-border px-4 py-3"><Link to="/websites" className="text-sm font-medium text-primary underline-offset-4 hover:underline">All websites ({sites.length.toLocaleString()})</Link></div>}
    <div className="border-t border-border px-4 py-3" data-testid="customer-home-help">
      <h3 className="flex items-center gap-2 text-sm font-medium text-foreground"><LifeBuoy className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />Your host</h3>
      <HomeHostContact className="mt-2" />
      <div className="mt-1 text-sm wrap-anywhere text-muted-foreground">{help}</div>
    </div>
  </aside>;
}

function Help({ text }: { text: string }) {
  return <div className="flex items-start gap-3 text-sm text-muted-foreground" data-testid="customer-home-help">
    <LifeBuoy className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
    <div className="flex min-w-0 flex-col gap-2"><span className="min-w-0 wrap-anywhere">{text}</span><HomeHostContact /></div>
  </div>;
}

export function CustomerHome() {
  const home = useCustomerHome();
  const ids = useMemo(() => home.sites.map((site) => site.id), [home.sites]);
  const { picked, pick } = useWorkingSite(home.username, ids);
  const working = home.sites.find((site) => site.id === picked);
  // The host by its name, when the admin set one (Settings, Your business).
  const { hostContact, viewer } = useShell();
  const makes = makesWebsites(viewer.session);
  const noWebsites = customerNoWebsitesFor(hostNameOf(hostContact), makes);
  const quiet = home.attention.length === 0;
  const lead = home.primary?.source === "attention" ? home.attention.find((item) => item.action)?.id : undefined;
  return <div className="flex min-w-0 flex-col gap-6" data-testid="customer-home" data-view={home.view}>
    {home.problem && <ProblemAlert problem={home.problem} onRetry={home.retry} retrying={home.reading} testId="customer-home-problem" />}
    {home.view === "loading" && <div className={`${panel} flex flex-col gap-3 p-4 md:p-6`} role="status" aria-label="Loading your websites…">
      <Skeleton className="h-7 w-1/2" /><Skeleton className="h-5 w-full" /><Skeleton className="h-5 w-2/3" />
    </div>}
    {home.view === "none" && <Empty className={`${panel} border-dashed py-12`} data-testid="customer-no-websites">
      <EmptyHeader>
        <EmptyMedia variant="icon"><Globe aria-hidden="true" /></EmptyMedia>
        <EmptyTitle level={2}>{noWebsites.title}</EmptyTitle>
        <EmptyDescription className="wrap-anywhere">{noWebsites.detail}</EmptyDescription>
      </EmptyHeader>
      {makes && <EmptyContent><Link to="/websites/new" className={buttonVariants({ variant: "default" })} data-testid="customer-new-website">New website</Link></EmptyContent>}
    </Empty>}
    {!quiet && <AttentionList items={home.attention} lead={lead} />}
    {home.sites.length > 0
      ? <div className="grid min-w-0 items-start gap-6 xl:grid-cols-[minmax(0,1fr)_16rem]">
        <div className="flex min-w-0 flex-col gap-5 md:gap-6">
          {/* "Nothing needs attention" when the list's answer lists nothing. */}
          <WebsiteCards sites={home.sites} picked={picked} onPick={pick} quiet={home.allClear} />
          {working && <Tools site={working} named={home.sites.length > 1} />}
        </div>
        <AtAGlance username={home.username} sites={home.sites} usage={home.usage} help={home.help} />
      </div>
      : <Help text={home.help} />}
  </div>;
}
