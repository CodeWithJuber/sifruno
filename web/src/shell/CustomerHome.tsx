import { useMemo } from "react";
import { Link } from "@tanstack/react-router";
import { CircleAlert, ExternalLink, TriangleAlert } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
import { Meter } from "@/components/ui/meter";
import { buttonVariants } from "@/components/ui/button";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { Skeleton } from "@/components/ui/skeleton";
import { StatusLight } from "@/components/ui/status-light";
import { makesWebsites } from "@/lib/auth-api";
import { siteTab } from "@/lib/site-page";
import type { SiteTabId } from "@/lib/site-page";
import { hostNameOf } from "@/lib/your-host";
import { useShell } from "@/shell/context";
import { HomeHostContact } from "@/shell/HostContact";
import { customerNoWebsitesFor } from "@/shell/home-model";
import type { CustomerAttention, CustomerSite, CustomerUsage } from "@/shell/home-model";
import { pageById } from "@/shell/pages";
import { SuspensionReason } from "@/websites/SuspensionReason";
import { customerToolList } from "@/shell/tools";
import type { ToolTile } from "@/shell/tools";
import { useCustomerHome, useWorkingSite } from "@/shell/use-home";

// A customer's Home: what needs attention on its websites and who can act;
// its websites with their state, disk space and traffic, each name opening
// its website; the tools of one website (with several, the one picked in
// the list above them, at first the one the attention list leads with); and
// who to ask. The data and the rules are use-home.ts's useCustomerHome (the
// website list, each website with its last backup), home-model's
// customerHome and tools.ts's customerToolList; this file is layout.

const panel = "rounded-lg border border-border bg-card";

// A website's name is not a word of the page's language: it is not
// translated, and keeps its own direction in a right-to-left page.
function Domain({ name }: { name: string }) {
  return <bdi translate="no">{name}</bdi>;
}

// A link that leaves the panel: a new tab, said to screen readers too.
function ExternalButton({ href, label, domain, testId }: { href: string; label: string; domain: string; testId: string }) {
  return <a href={href} target="_blank" rel="noopener noreferrer" className={buttonVariants({ variant: "outline", size: "sm" })} data-testid={testId}>
    {label}<span className="sr-only"> <Domain name={domain} /> (opens in a new tab)</span><ExternalLink data-icon="inline-end" className="rtl:-scale-x-100" aria-hidden="true" />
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

// One website: its name, which opens its page as in the Websites list; its
// state and HTTPS in words; and the disk space it uses with this month's
// traffic. A gauge near its limit says so in words too.
function WebsiteRow({ site, usage }: { site: CustomerSite; usage?: CustomerUsage }) {
  return <li className="flex min-w-0 flex-col gap-3 px-4 py-4 md:px-6" data-testid="customer-website" data-account-id={site.id}>
    <div className="flex min-w-0 flex-wrap items-center justify-between gap-x-6 gap-y-3">
      <div className="flex min-w-0 grow basis-64 flex-col gap-1">
        <h3 id={`customer-website-${site.id}`} className="min-w-0 text-base font-medium wrap-anywhere text-foreground">
          {site.to ? <Link to={site.to} className="text-primary underline-offset-4 hover:underline" data-testid="customer-website-name"><Domain name={site.domain} /></Link> : <Domain name={site.domain} />}
        </h3>
        <div className="flex min-w-0 flex-wrap items-center gap-x-4 gap-y-1 text-sm">
          <StatusLight tone={site.state.tone} label={site.state.word} />
          {site.https && <StatusLight tone={site.https.tone} label={site.https.word} />}
          <span className="text-muted-foreground">{site.kind !== "PHP" && `${site.kind}, `}{site.php ? `PHP ${site.php}` : site.kind === "PHP" ? "PHP" : ""}</span>
        </div>
      </div>
      {(site.visit || site.admin) && <div className="flex min-w-0 flex-wrap gap-2">
        {site.visit && <ExternalButton href={site.visit} label="Visit website" domain={site.domain} testId="customer-website-visit" />}
        {site.admin && <ExternalButton href={site.admin} label={site.kind === "WordPress" ? "WordPress admin" : "Open admin"} domain={site.domain} testId="customer-website-admin" />}
      </div>}
    </div>
    {usage && <dl className="m-0 flex min-w-0 flex-wrap items-center gap-x-8 gap-y-2 text-sm" data-testid={`customer-usage-${site.id}`} data-tone={usage.tone}>
      <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
        <dt className="text-muted-foreground" id={`customer-disk-${site.id}`}>Disk</dt>
        <dd className="m-0 flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
          {usage.usage && usage.usage.disk_limit_bytes > 0 && <Meter value={usage.usage.disk_used_bytes} max={usage.usage.disk_limit_bytes} aria-labelledby={`customer-website-${site.id} customer-disk-${site.id}`} />}
          <span className="tabular-nums">{usage.disk}</span>
          {usage.usage && usage.tone !== "success" && usage.tone !== "neutral" && <StatusLight tone={usage.tone} label={usage.word} />}
        </dd>
      </div>
      {usage.traffic && <div className="flex min-w-0 flex-wrap items-baseline gap-x-3">
        <dt className="text-muted-foreground">Traffic</dt>
        <dd className="m-0 min-w-0 tabular-nums">{usage.traffic}</dd>
      </div>}
    </dl>}
  </li>;
}

// Home shows at most this many websites, the ones with a problem first, then
// the way to all of them. The one its tools are shown for is always among them.
const listLimit = 5;
function Websites({ sites, usage, picked }: { sites: CustomerSite[]; usage: CustomerUsage[]; picked?: string }) {
  const listed = sites.filter((site, index) => index < listLimit || site.id === picked);
  return <section className="flex min-w-0 flex-col gap-3" aria-labelledby="customer-websites-heading" data-testid="customer-websites">
    <h2 id="customer-websites-heading">{sites.length > 1 ? "Your websites" : "Your website"}</h2>
    <ul role="list" className={`${panel} min-w-0 divide-y divide-border`}>
      {listed.map((site) => <WebsiteRow key={site.id} site={site} usage={usage.find((u) => u.id === site.id)} />)}
    </ul>
    {sites.length > listed.length && <Link to="/websites" className="w-fit text-sm font-medium text-primary underline-offset-4 hover:underline" data-testid="customer-all-websites">All websites ({sites.length.toLocaleString()})</Link>}
  </section>;
}

function ToolLink({ tile }: { tile: ToolTile }) {
  const Icon = tile.tool.icon;
  return <Link to={tile.href} className="flex min-w-0 items-start gap-3 rounded-lg px-3 py-2 transition-colors hover:bg-muted focus-visible:-outline-offset-2" data-testid={`customer-tool-${tile.tool.id}`}>
    <Icon className="size-5 shrink-0 text-muted-foreground" aria-hidden="true" />
    <span className="min-w-0 flex-1">
      <span className="block text-sm font-medium text-foreground">{tile.tool.label}</span>
      <span className="block text-sm text-muted-foreground">{tile.tool.description}</span>
    </span>
  </Link>;
}

// Each tab's routes and address segment, and the Account page's routes: a
// tool shows only where this login may open its place.
const tabNeeds = (tab: SiteTabId) => siteTab(tab).needs;
const segment = (tab: SiteTabId) => siteTab(tab).segment;
const accountNeeds = pageById("account").needs ?? [];

// The tools of one website in one list. With several websites, which one is
// picked beside the heading. "/" searches them, as everywhere.
function Tools({ sites, site, onPick }: { sites: CustomerSite[]; site: CustomerSite; onPick: (id: string) => void }) {
  const { viewer } = useShell();
  const tiles = useMemo(() => customerToolList({ site: site.toolSite, can: viewer.can, tabNeeds, accountNeeds, segment }), [site.toolSite, viewer.can]);
  return <section className="flex min-w-0 flex-col gap-3" aria-labelledby="customer-tools-heading" data-testid="customer-tools" data-account-id={site.id}>
    <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-2">
      <h2 id="customer-tools-heading" className="min-w-0">{sites.length > 1 ? "Tools for" : "Tools"}</h2>
      {sites.length > 1 && <NativeSelect className="max-w-full min-w-0" value={site.id} aria-label="Website the tools open" onChange={(event) => onPick(event.target.value)} translate="no" data-testid="customer-tools-website">
        {sites.map((s) => <NativeSelectOption key={s.id} value={s.id}>{s.domain}</NativeSelectOption>)}
      </NativeSelect>}
    </div>
    <ul role="list" className={`${panel} grid min-w-0 gap-1 p-2 sm:grid-cols-2 md:px-3`}>
      {tiles.map((tile) => <li key={tile.tool.id} className="min-w-0"><ToolLink tile={tile} /></li>)}
    </ul>
  </section>;
}

// Who to ask. The menu's foot has the host's name and contact on every page;
// on a phone the menu is closed, so they are here too.
function Help({ text }: { text: string }) {
  return <div className="flex min-w-0 flex-col gap-3 text-sm text-muted-foreground" data-testid="customer-home-help">
    <p className="max-w-prose wrap-anywhere">{text}</p>
    <HomeHostContact className="md:hidden" />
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
  const lead = home.primary?.source === "attention" ? home.attention.find((item) => item.action)?.id : undefined;
  return <div className="flex min-w-0 flex-col gap-6" data-testid="customer-home" data-view={home.view}>
    {home.problem && <ProblemAlert problem={home.problem} onRetry={home.retry} retrying={home.reading} testId="customer-home-problem" />}
    {home.view === "loading" && <div className={`${panel} flex flex-col gap-3 p-4 md:p-6`} role="status" aria-label="Loading your websites…">
      <Skeleton className="h-7 w-1/2" /><Skeleton className="h-5 w-full" /><Skeleton className="h-5 w-2/3" />
    </div>}
    {home.view === "none" && <Empty className={panel} data-testid="customer-no-websites">
      <EmptyHeader>
        <EmptyTitle level={2}>{noWebsites.title}</EmptyTitle>
        <EmptyDescription className="wrap-anywhere">{noWebsites.detail}</EmptyDescription>
      </EmptyHeader>
      {makes && <EmptyContent><Link to="/websites/new" className={buttonVariants({ variant: "default" })} data-testid="customer-new-website">New website</Link></EmptyContent>}
    </Empty>}
    {home.attention.length > 0 && <AttentionList items={home.attention} lead={lead} />}
    {home.sites.length > 0 && <Websites sites={home.sites} usage={home.usage} picked={picked} />}
    {working && <Tools sites={home.sites} site={working} onPick={pick} />}
    <Help text={home.help} />
  </div>;
}
