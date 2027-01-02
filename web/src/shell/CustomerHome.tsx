import type { MouseEvent } from "react";
import { Link, Navigate } from "@tanstack/react-router";
import { CircleAlert, ExternalLink, TriangleAlert } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
import { Meter } from "@/components/ui/meter";
import { buttonVariants } from "@/components/ui/button";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Skeleton } from "@/components/ui/skeleton";
import { StatusLight } from "@/components/ui/status-light";
import { makesWebsites } from "@/lib/auth-api";
import { hostNameOf } from "@/lib/your-host";
import { useShell } from "@/shell/context";
import { CustomerNotice } from "@/shell/CustomerNotice";
import { HomeHostContact } from "@/shell/HostContact";
import { customerNoWebsitesFor } from "@/shell/home-model";
import type { CustomerAttention, CustomerSite, CustomerUsage } from "@/shell/home-model";
import { SuspensionReason } from "@/websites/SuspensionReason";
import { useCustomerHome } from "@/shell/use-home";
import { useWordPressAdminClick } from "@/shell/use-wordpress-admin";
import { useLanguage } from "@/hooks/use-language";
import { t } from "@/lib/i18n";

// A customer's Home. With one website its panel is the home (its Overview
// has all of this and every tool), so Home goes straight there. With several,
// or for a reseller: what needs attention on its websites and who can act;
// its websites with their state, disk space and traffic, each with the way
// into its panel; and who to ask. The data and the rules are use-home.ts's
// useCustomerHome (the website list, each website with its last backup) and
// home-model's customerHome; this file is layout.

const panel = "rounded-lg border border-border bg-card";

// A website's name is not a word of the page's language: it is not
// translated, and keeps its own direction in a right-to-left page.
function Domain({ name }: { name: string }) {
  return <bdi translate="no">{name}</bdi>;
}

// A link that leaves the panel: a new tab, said to screen readers too.
function ExternalButton({ href, label, domain, testId, onClick }: { href: string; label: string; domain: string; testId: string; onClick?: (event: MouseEvent) => void }) {
  return <a href={href} target="_blank" rel="noopener noreferrer" className={buttonVariants({ variant: "outline", size: "sm" })} onClick={onClick} data-testid={testId}>
    {label}<span className="sr-only"> <Domain name={domain} /> {t("(opens in a new tab)")}</span><ExternalLink data-icon="inline-end" className="rtl:-scale-x-100" aria-hidden="true" />
  </a>;
}

function AttentionList({ items, lead }: { items: CustomerAttention[]; lead?: string }) {
  return <section className={`${panel} min-w-0 overflow-hidden`} aria-labelledby="customer-attention-heading" data-testid="customer-attention">
    <h2 id="customer-attention-heading" className="px-4 pt-4 pb-3 md:px-6">{t("Needs attention")} <span className="font-normal text-muted-foreground tabular-nums">{items.length}</span></h2>
    <ul role="list" className="border-t border-border">
      {items.map((item) => <li key={item.id} className="flex flex-wrap items-start gap-x-3 gap-y-2 border-t border-border px-4 py-3 first:border-t-0 md:px-6" data-testid={`customer-attention-${item.id}`} data-tone={item.tone}>
        {item.tone === "danger" ? <CircleAlert className="mt-0.5 size-5 shrink-0 text-destructive" aria-hidden="true" /> : <TriangleAlert className="mt-0.5 size-5 shrink-0 text-warning" aria-hidden="true" />}
        <div className="min-w-0 flex-1 basis-56">
          <h3 className="text-sm font-medium wrap-anywhere text-foreground"><span className="sr-only">{item.tone === "danger" ? t("Problem:") : t("Warning:")}{" "}</span>{item.title}</h3>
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
  useLanguage();
  const wordPressClick = useWordPressAdminClick();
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
      {(site.to || site.visit || site.admin) && <div className="flex min-w-0 flex-wrap gap-2">
        {site.visit && <ExternalButton href={site.visit} label={t("Visit website")} domain={site.domain} testId="customer-website-visit" />}
        {site.admin && <ExternalButton href={site.admin} label={site.kind === "WordPress" ? t("WordPress admin") : t("Open admin")} domain={site.domain} testId="customer-website-admin" onClick={site.signIn && wordPressClick(site.signIn, site.admin)} />}
        {site.to && <Link to={site.to} className={buttonVariants({ variant: "secondary", size: "sm" })} data-testid="customer-open-panel">{t("Open panel")}<span className="sr-only">: <Domain name={site.domain} /></span></Link>}
      </div>}
    </div>
    {usage && <dl className="m-0 flex min-w-0 flex-wrap items-center gap-x-8 gap-y-2 text-sm" data-testid={`customer-usage-${site.id}`} data-tone={usage.tone}>
      <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
        <dt className="text-muted-foreground" id={`customer-disk-${site.id}`}>{t("Disk")}</dt>
        <dd className="m-0 flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
          {usage.usage && usage.usage.disk_limit_bytes > 0 && <Meter value={usage.usage.disk_used_bytes} max={usage.usage.disk_limit_bytes} aria-labelledby={`customer-website-${site.id} customer-disk-${site.id}`} />}
          <span className="tabular-nums">{usage.disk}</span>
          {usage.usage && usage.tone !== "success" && usage.tone !== "neutral" && <StatusLight tone={usage.tone} label={usage.word} />}
        </dd>
      </div>
      {usage.traffic && <div className="flex min-w-0 flex-wrap items-baseline gap-x-3">
        <dt className="text-muted-foreground">{t("Traffic")}</dt>
        <dd className="m-0 min-w-0 tabular-nums">{usage.traffic}</dd>
      </div>}
    </dl>}
  </li>;
}

// Home shows at most this many websites, the ones with a problem first, then
// the way to all of them.
const listLimit = 5;
function Websites({ sites, usage }: { sites: CustomerSite[]; usage: CustomerUsage[] }) {
  const listed = sites.slice(0, listLimit);
  return <section className="flex min-w-0 flex-col gap-3" aria-labelledby="customer-websites-heading" data-testid="customer-websites">
    <h2 id="customer-websites-heading">{sites.length > 1 ? t("Your websites") : t("Your website")}</h2>
    <ul role="list" className={`${panel} min-w-0 divide-y divide-border`}>
      {listed.map((site) => <WebsiteRow key={site.id} site={site} usage={usage.find((u) => u.id === site.id)} />)}
    </ul>
    {sites.length > listed.length && <Link to="/websites" className="w-fit text-sm font-medium text-primary underline-offset-4 hover:underline" data-testid="customer-all-websites">{t("All websites ({n})", { n: sites.length.toLocaleString(globalThis.panelLocale) })}</Link>}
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

function Loading() {
  return <div className={`${panel} flex flex-col gap-3 p-4 md:p-6`} role="status" aria-label={t("Loading your websites…")}>
    <Skeleton className="h-7 w-1/2" /><Skeleton className="h-5 w-full" /><Skeleton className="h-5 w-2/3" />
  </div>;
}

export function CustomerHome() {
  useLanguage();
  const home = useCustomerHome();
  // The host by its name, when the admin set one (Settings, Your business).
  const { hostContact, viewer } = useShell();
  const makes = makesWebsites(viewer.session);
  const noWebsites = customerNoWebsitesFor(hostNameOf(hostContact), makes, t);
  const lead = home.primary?.source === "attention" ? home.attention.find((item) => item.action)?.id : undefined;
  // Replaced, not added, so Back does not land here and jump forward again.
  const only = home.view === "one" && !viewer.session?.reseller ? home.sites[0]?.to : undefined;
  if (only) return <><Navigate to={only} replace /><Loading /></>;
  return <div className="flex min-w-0 flex-col gap-6" data-testid="customer-home" data-view={home.view}>
    <CustomerNotice />
    {home.problem && <ProblemAlert problem={home.problem} onRetry={home.retry} retrying={home.reading} testId="customer-home-problem" />}
    {home.view === "loading" && <Loading />}
    {home.view === "none" && <Empty className={panel} data-testid="customer-no-websites">
      <EmptyHeader>
        <EmptyTitle level={2}>{noWebsites.title}</EmptyTitle>
        <EmptyDescription className="wrap-anywhere">{noWebsites.detail}</EmptyDescription>
      </EmptyHeader>
      {makes && <EmptyContent><Link to="/websites/new" className={buttonVariants({ variant: "default" })} data-testid="customer-new-website">{t("New website")}</Link></EmptyContent>}
    </Empty>}
    {home.attention.length > 0 && <AttentionList items={home.attention} lead={lead} />}
    {home.sites.length > 0 && <Websites sites={home.sites} usage={home.usage} />}
    <Help text={home.help} />
  </div>;
}
