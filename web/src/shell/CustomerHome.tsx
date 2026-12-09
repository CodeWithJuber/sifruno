import { Link } from "@tanstack/react-router";
import { Archive, CircleAlert, CircleCheck, Database, ExternalLink, Folder, Globe, LifeBuoy, TriangleAlert } from "lucide-react";
import type { LucideIcon } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
import { buttonVariants } from "@/components/ui/button";
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { Skeleton } from "@/components/ui/skeleton";
import { StatusLight } from "@/components/ui/status-light";
import { customerJobHelp, customerNoWebsites, quotaBadPercent, quotaWarnPercent } from "@/shell/home-model";
import type { CustomerAttention, CustomerJob, CustomerSite, CustomerUsage } from "@/shell/home-model";
import { useCustomerHome } from "@/shell/use-home";
// The disk gauge (meter.site-meter), as on a website's Overview.
import "@/new-website.css";

// A customer's Home, laid out: what needs attention on its websites and who
// can act, the websites with a link straight to each job (one website is
// the centre of the page, not a one-row list), their disk space and traffic,
// and who to ask. No server readings, no Get started and no "New website":
// those are the admin's. Everything it shows comes from useCustomerHome
// (the one read) and home-model's customerHome (the rules); this file is
// layout.

const panel = "rounded-lg border border-border bg-card";
const jobIcon: Record<CustomerJob, LucideIcon> = { files: Folder, databases: Database, backups: Archive, domains: Globe };

// A website's name is not a word of the page's language: it is not
// translated, and keeps its own direction in a right-to-left page.
function Domain({ name }: { name: string }) {
  return <bdi translate="no">{name}</bdi>;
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

// The list, for a login with several websites: each with its state in words
// and its jobs one click away.
function WebsiteList({ sites, quiet }: { sites: CustomerSite[]; quiet: boolean }) {
  return <section className={`${panel} min-w-0 overflow-hidden`} aria-labelledby="customer-websites-heading" data-testid="customer-websites">
    <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1 px-4 pt-4 pb-3 md:px-6">
      <h2 id="customer-websites-heading">Your websites <span className="font-normal text-muted-foreground tabular-nums">{sites.length}</span></h2>
      {quiet && <AllClear />}
    </div>
    <ul role="list" className="border-t border-border">
      {sites.map((site) => <li key={site.id} className="flex flex-wrap items-center gap-x-4 gap-y-3 border-t border-border px-4 py-3 first:border-t-0 md:px-6" data-testid="customer-website" data-account-id={site.id}>
        <div className="min-w-0 flex-1 basis-56">
          <h3 className="text-sm font-medium wrap-anywhere text-foreground">
            {site.to ? <Link to={site.to} className="text-primary underline-offset-4 hover:underline"><Domain name={site.domain} /></Link> : <Domain name={site.domain} />}
          </h3>
          <div className="mt-1 flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
            <StatusLight tone={site.state.tone} label={site.state.word} />
            <span>{site.kind}</span>
            {site.https && <span>{site.https.word}</span>}
          </div>
        </div>
        {site.links.length > 0 && <ul role="list" className="flex min-w-0 flex-wrap gap-2" aria-label={`Jobs of ${site.domain}`}>
          {site.links.map((link) => <li key={link.id}>
            <Link to={link.to} className={buttonVariants({ variant: "outline", size: "sm" })}>{link.label}<span className="sr-only"> of <Domain name={site.domain} /></span></Link>
          </li>)}
        </ul>}
      </li>)}
    </ul>
  </section>;
}

// One website: the centre of the page.
function OneWebsite({ site, quiet, filled }: { site: CustomerSite; quiet: boolean; filled: boolean }) {
  const external = (href: string, label: string) => <a href={href} target="_blank" rel="noopener noreferrer" className={buttonVariants({ variant: "outline" })}>
    {label}<span className="sr-only"> (opens in a new tab)</span><ExternalLink data-icon="inline-end" className="rtl:-scale-x-100" aria-hidden="true" />
  </a>;
  return <section className={`${panel} flex min-w-0 flex-col gap-5 p-4 md:p-6`} aria-labelledby="customer-website-heading" data-testid="customer-one-website" data-account-id={site.id}>
    <div className="flex flex-wrap items-start justify-between gap-x-4 gap-y-3">
      <div className="min-w-0">
        <div className="text-sm text-muted-foreground">Your website</div>
        <h2 id="customer-website-heading" className="text-2xl wrap-anywhere"><Domain name={site.domain} /></h2>
        <div className="mt-2 flex flex-wrap items-center gap-x-3 gap-y-1 text-sm text-muted-foreground">
          <StatusLight tone={site.state.tone} label={site.state.word} />
          <span>{site.kind}</span>
          {site.https && <span>{site.https.word}</span>}
        </div>
      </div>
      {quiet && <AllClear />}
    </div>
    {(site.to || site.visit || site.admin) && <div className="flex flex-wrap gap-2">
      {site.to && <Link to={site.to} className={buttonVariants({ variant: filled ? "default" : "secondary" })} data-testid="customer-manage-website">Manage website</Link>}
      {site.visit && external(site.visit, "Visit website")}
      {site.admin && external(site.admin, "WordPress admin")}
    </div>}
    {site.links.length > 0 && <ul role="list" className="grid min-w-0 gap-3 sm:grid-cols-2 xl:grid-cols-4" aria-label="Jobs of this website">
      {site.links.map((link) => {
        const Icon = jobIcon[link.id];
        return <li key={link.id} className="min-w-0">
          <Link to={link.to} className="flex h-full min-w-0 items-start gap-3 rounded-lg border border-border p-3 transition-colors hover:bg-muted focus-visible:-outline-offset-2" data-testid={`customer-job-${link.id}`}>
            <Icon className="mt-0.5 size-5 shrink-0 text-primary" aria-hidden="true" />
            <span className="min-w-0">
              <span className="block text-sm font-medium text-foreground">{link.label}</span>
              <span className="block text-sm text-muted-foreground">{customerJobHelp[link.id]}</span>
            </span>
          </Link>
        </li>;
      })}
    </ul>}
  </section>;
}

// Disk space against its limit as a gauge, with the same words beside it:
// the gauge turns warning and danger at the marks the words do.
function Usage({ rows, named }: { rows: CustomerUsage[]; named: boolean }) {
  return <section className={`${panel} min-w-0 overflow-hidden`} aria-labelledby="customer-usage-heading" data-testid="customer-usage">
    <h2 id="customer-usage-heading" className="px-4 pt-4 pb-3 md:px-6">Usage</h2>
    <ul role="list" className="border-t border-border">
      {rows.map((row) => <li key={row.id} className="border-t border-border px-4 py-3 first:border-t-0 md:px-6" data-testid={`customer-usage-${row.id}`} data-tone={row.tone}>
        {named && <h3 id={`customer-usage-name-${row.id}`} className="mb-2 text-sm font-medium wrap-anywhere text-foreground"><Domain name={row.domain} /></h3>}
        {/* On a phone a value sits under its label, so each pair keeps close and apart from the next. */}
        <dl className="grid gap-x-6 gap-y-1 text-sm sm:grid-cols-[8rem_minmax(0,1fr)] sm:gap-y-2 [&>dt:not(:first-child)]:mt-2 sm:[&>dt:not(:first-child)]:mt-0">
          <dt className="text-muted-foreground" id={`customer-disk-${row.id}`}>Disk space</dt>
          <dd className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
            {row.usage && row.usage.disk_limit_bytes > 0 && <meter className="site-meter" min={0} max={row.usage.disk_limit_bytes} low={row.usage.disk_limit_bytes * quotaWarnPercent / 100} high={row.usage.disk_limit_bytes * quotaBadPercent / 100}
              optimum={0} value={Math.min(row.usage.disk_used_bytes, row.usage.disk_limit_bytes)} aria-labelledby={named ? `customer-usage-name-${row.id} customer-disk-${row.id}` : `customer-disk-${row.id}`}>{row.disk}</meter>}
            <span className="tabular-nums">{row.disk}</span>
            {row.usage && <StatusLight tone={row.tone} label={row.word} />}
          </dd>
          {row.traffic && <>
            <dt className="text-muted-foreground">Traffic</dt>
            <dd className="min-w-0 tabular-nums">{row.traffic}</dd>
          </>}
          {row.limits && <>
            <dt className="text-muted-foreground">Plan</dt>
            <dd className="min-w-0">{row.limits}</dd>
          </>}
        </dl>
      </li>)}
    </ul>
  </section>;
}

function Help({ text }: { text: string }) {
  return <div className="flex items-start gap-3 text-sm text-muted-foreground" data-testid="customer-home-help">
    <LifeBuoy className="mt-0.5 size-4 shrink-0" aria-hidden="true" />
    <span className="min-w-0 wrap-anywhere">{text}</span>
  </div>;
}

export function CustomerHome() {
  const home = useCustomerHome();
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
        <EmptyTitle level={2}>{customerNoWebsites.title}</EmptyTitle>
        <EmptyDescription>{customerNoWebsites.detail}</EmptyDescription>
      </EmptyHeader>
    </Empty>}
    {!quiet && <AttentionList items={home.attention} lead={lead} />}
    {home.view === "one" && <OneWebsite site={home.sites[0]} quiet={quiet} filled={home.primary?.source === "website"} />}
    {home.view === "many" && <WebsiteList sites={home.sites} quiet={quiet} />}
    {home.usage.length > 0 && <Usage rows={home.usage} named={home.view === "many"} />}
    <Help text={home.help} />
  </div>;
}
