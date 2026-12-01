import { useEffect, useId, useRef, useState } from "react";
import type { ComponentProps, ReactNode } from "react";
import { Link, useNavigate } from "@tanstack/react-router";
import { Menu } from "@base-ui/react/menu";
import { cn } from "cn";
import { ArrowRightLeft, CircleAlert, CircleCheck, ExternalLink, Globe, MoreHorizontal, Plus, RefreshCw, TriangleAlert } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button, buttonVariants } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { Skeleton } from "@/components/ui/skeleton";
import { StatusLight as SharedStatusLight } from "@/components/ui/status-light";
import type { StatusTone } from "@/components/ui/status-light";
import { TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { listWebsites } from "@/lib/websites-api";
import type { Website, WebsiteDeleted, WebsiteDetail } from "@/lib/websites-api";
import { certificateFact, stateFact } from "@/lib/website-view";
import type { Fact, Tone } from "@/lib/website-view";
import { useShell } from "@/shell/context";
import { useSiteActions } from "@/websites/use-site-actions";
import type { SiteAction } from "@/websites/use-site-actions";
import { problemFrom, useRead } from "@/websites/state";
import type { Announcer, Problem } from "@/websites/state";
import { DiskMeter, trafficText } from "./SiteTools";
// The busy ring a working button shows, as on the wizard's screens.
import "./new-website.css";

// Websites: the list of WordPress and PHP websites, and the parts a
// website's page (WebsiteLayout) shares with it: status lights, the row
// action menu, problems and the Settings tab's actions. Sizes, colours and
// corners are the design system's (docs/design-system.md).

export { problemFrom, useRead };
export type { Problem };

export const panel = "rounded-lg border border-border bg-card";
// A link drawn as a button. cn() merges the variant's classes the way the
// Button component does, so a class passed here wins over the variant's.
export const linkButton = (variant: "default" | "secondary" | "outline" | "ghost", className = "", size: "sm" | "default" = "default") =>
  cn(buttonVariants({ variant, size, className }));

// ---- Shared parts -------------------------------------------------------------

// What happened (the title), why, what to do next, and the request under
// Technical details, closed. It can name its retry button and carry its own
// actions. role="alert": a failed read or change is announced at once.
export function ProblemAlert({ problem, onRetry, retryLabel = "Try again", testId = "websites-problem", children }: { problem: Problem; onRetry?: () => void; retryLabel?: string; testId?: string; children?: ReactNode }) {
  return <Alert variant="destructive" data-testid={testId}>
    <CircleAlert aria-hidden="true" />
    <AlertTitle>{problem.what}</AlertTitle>
    <AlertDescription className="flex flex-col gap-3">
      <div className="flex flex-col gap-1">
        <div>{problem.why}</div>
        {problem.next && <div><span className="font-medium">Next step:</span> {problem.next}</div>}
      </div>
      {problem.technical && <details>
        <summary className="w-fit cursor-pointer text-muted-foreground underline-offset-4 hover:text-foreground hover:underline">Technical details</summary>
        <div className="mt-2 rounded-lg border border-border bg-card p-3 font-mono text-xs break-words whitespace-pre-wrap text-foreground">{problem.technical}</div>
      </details>}
      {(onRetry || children) && <div className="flex flex-wrap gap-2">
        {onRetry && <Button variant="outline" size="sm" className="w-fit" onClick={onRetry}><RefreshCw aria-hidden="true" />{retryLabel}</Button>}
        {children}
      </div>}
    </AlertDescription>
  </Alert>;
}

// A change that worked: one line with a check, where the change was made.
export function Outcome({ text, testId }: { text: string; testId: string }) {
  if (!text) return null;
  return <div className="flex items-start gap-2 text-sm text-foreground" data-testid={testId}><CircleCheck className="size-4 shrink-0 translate-y-0.5 text-success" aria-hidden="true" />{text}</div>;
}

const tones: Record<Tone, StatusTone> = { ok: "success", attention: "warning", problem: "danger", neutral: "neutral" };

// A Fact as the panel's status light (components/ui/status-light), with
// the time of the event it reports in mono after it, isolated so a
// right-to-left page does not reorder it. The light's own `at` means
// "checked at", which is not what a backup's time is.
export function StatusLight({ fact, testId, className = "" }: { fact: Pick<Fact, "tone" | "text" | "when">; testId?: string; className?: string }) {
  return <span className={cn("inline-flex min-w-0 flex-wrap items-baseline gap-x-2", className)} data-testid={testId} data-tone={fact.tone}>
    <SharedStatusLight tone={tones[fact.tone]} label={fact.text} />
    {fact.when && <bdi className="font-mono text-xs whitespace-nowrap text-muted-foreground tabular-nums">{fact.when}</bdi>}
  </span>;
}

// The website's state, as the list and the page's header show it.
export function StatusBadge({ state }: { state: string }) {
  return <span data-testid="website-status" data-state={state}><StatusLight fact={stateFact(state)} /></span>;
}

// External links name the website, so each is distinct for a screen reader,
// and say that they open a new tab.
export function SiteLink({ href, label, domain, variant, testId, size = "default" }: { href: string; label: string; domain: string; variant: "default" | "outline" | "ghost"; testId: string; size?: "sm" | "default" }) {
  return <a href={href} target="_blank" rel="noopener noreferrer" className={linkButton(variant, "", size)} data-testid={testId}>
    {label}<span className="sr-only"> {domain} (opens in a new tab)</span><ExternalLink data-icon="inline-end" className="rtl:-scale-x-100" aria-hidden="true" />
  </a>;
}

// One row's actions behind one button, so a list shows one control a row.
// An item opens a page of the panel (to, with params), opens an address in a
// new tab (href) or runs an action (onClick).
export interface MenuAction { label: string; to?: string; params?: Record<string, string>; search?: Record<string, string>; href?: string; onClick?: () => void; danger?: boolean; testId?: string }

export function ActionMenu({ label, actions, testId }: { label: string; actions: MenuAction[]; testId?: string }) {
  const navigate = useNavigate();
  const item = "flex min-h-9 cursor-default items-center gap-2 rounded-lg px-3 text-sm outline-none select-none data-[highlighted]:bg-muted pointer-coarse:min-h-11";
  return <Menu.Root>
    <Menu.Trigger render={<Button variant="ghost" size="icon-sm" />} data-testid={testId}>
      <MoreHorizontal aria-hidden="true" /><span className="sr-only">{label}</span>
    </Menu.Trigger>
    <Menu.Portal>
      <Menu.Positioner className="isolate z-50 outline-none" align="end" sideOffset={4}>
        <Menu.Popup className="min-w-48 rounded-lg border border-border bg-popover p-1 text-popover-foreground shadow-lg outline-none">
          {actions.map((action) => action.href
            ? <Menu.LinkItem key={action.label} href={action.href} target="_blank" rel="noopener noreferrer" className={item} data-testid={action.testId}>
              {action.label}<span className="sr-only"> (opens in a new tab)</span><ExternalLink className="ms-auto size-4 text-muted-foreground rtl:-scale-x-100" aria-hidden="true" />
            </Menu.LinkItem>
            : <Menu.Item key={action.label} className={cn(item, action.danger && "text-destructive")} data-testid={action.testId}
              onClick={() => { if (action.to) void navigate({ to: action.to, params: action.params, search: action.search }); else action.onClick?.(); }}>
              {action.label}
            </Menu.Item>)}
        </Menu.Popup>
      </Menu.Positioner>
    </Menu.Portal>
  </Menu.Root>;
}

// ---- Websites list ------------------------------------------------------------

export function WebsitesList() {
  const { viewer } = useShell();
  const { data: sites, problem, loading, retry } = useRead("websites", (signal) => listWebsites({ signal }), "Your websites could not be loaded.");
  // A customer's login cannot make websites or reach the old static sites,
  // so it is not offered either.
  const canCreate = viewer.can("POST /api/v1/websites/wordpress");
  const canMove = viewer.can("POST /api/v1/websites/migrations/whm");
  const canStatic = viewer.can("GET /api/v1/sites");
  const empty = sites?.length === 0;
  return <div className="flex w-full flex-col gap-4" data-testid="websites-page">
    <div className="flex flex-wrap items-center justify-between gap-3">
      <div className="text-sm text-muted-foreground tabular-nums" data-testid="websites-count">
        {sites?.length ? (sites.length === 1 ? "1 website" : `${sites.length} websites`) : ""}
      </div>
      {(canMove || canCreate) && !empty && <div className="flex flex-wrap items-center gap-2">
        {canMove && <Link to="/websites/move" className={linkButton("outline")} data-testid="move-website-link"><ArrowRightLeft aria-hidden="true" />Move a website here</Link>}
        {canCreate && <Link to="/websites/new" className={linkButton("default")} data-testid="new-website-link"><Plus aria-hidden="true" />New website</Link>}
      </div>}
    </div>
    {problem && (sites
      ? <ProblemAlert problem={{ ...problem, next: `${problem.next} The list is from the last successful read.` }} onRetry={retry} />
      : <ProblemAlert problem={problem} onRetry={retry} />)}
    {!sites && loading && <ListLoading />}
    {sites && sites.length === 0 && <NoWebsites canCreate={canCreate} canMove={canMove} />}
    {sites && sites.length > 0 && <SiteTable sites={sites} />}
    {canStatic && <div className="text-sm text-muted-foreground">
      Older static sites: <Link to="/websites/static" className="text-primary underline underline-offset-4 hover:decoration-2" data-testid="static-sites-link">Static sites (old)</Link>
    </div>}
  </div>;
}

// A placeholder in the list's shape. Not a live region: "loading" is not
// worth announcing; the busy region and its hidden text say it.
function ListLoading() {
  return <div className={`${panel} flex flex-col gap-3 p-4`} aria-busy="true" data-testid="websites-loading">
    <span className="sr-only">Loading websites</span>
    {[0, 1, 2].map((row) => <Skeleton key={row} className="h-10 w-full" />)}
  </div>;
}

function NoWebsites({ canCreate, canMove }: { canCreate: boolean; canMove: boolean }) {
  return <Empty className={`${panel} border-dashed py-12`} data-testid="websites-empty">
    <EmptyHeader>
      <EmptyMedia variant="icon"><Globe aria-hidden="true" /></EmptyMedia>
      <EmptyTitle><h2 className="text-sm font-medium">No websites yet</h2></EmptyTitle>
      <EmptyDescription>{canCreate ? "Create a WordPress or PHP website, or move one here." : "Ask whoever gave you this login to add your websites."}</EmptyDescription>
    </EmptyHeader>
    {(canCreate || canMove) && <EmptyContent className="flex-row flex-wrap justify-center gap-2">
      {canCreate && <Link to="/websites/new" className={linkButton("default")} data-testid="new-website-link"><Plus aria-hidden="true" />New website</Link>}
      {canMove && <Link to="/websites/move" className={linkButton("outline")} data-testid="empty-move-website"><ArrowRightLeft aria-hidden="true" />Move a website here</Link>}
    </EmptyContent>}
  </Empty>;
}

// The website's other domains and redirects under its name, when it has any.
function OtherDomains({ site }: { site: Website }) {
  if (site.aliases.length === 0 && site.redirect_count === 0) return null;
  const parts = [
    ...(site.aliases.length ? [`Also ${site.aliases.map((alias) => alias.name).join(", ")}`] : []),
    ...(site.redirect_count ? [site.redirect_count === 1 ? "1 redirect" : `${site.redirect_count} redirects`] : []),
  ];
  return <span className="mt-1 block text-xs font-normal wrap-anywhere text-muted-foreground" data-testid="website-other-domains">{parts.join(" · ")}</span>;
}

// A table while there is room for its columns. In a narrower container each
// row becomes a card: the header row is hidden and each cell shows its column
// name from data-label.
const stacked = "@max-[62rem]:block";
const stackedCell = `${stacked} @max-[62rem]:grid @max-[62rem]:grid-cols-[6rem_minmax(0,1fr)] @max-[62rem]:items-center @max-[62rem]:gap-x-3 @max-[62rem]:px-0 @max-[62rem]:py-1 @max-[62rem]:before:content-[attr(data-label)] @max-[62rem]:before:text-muted-foreground`;

function SiteTable({ sites }: { sites: Website[] }) {
  return <div className={`${panel} @container`}>
    {/* Focusable so a keyboard can scroll it if the table is ever wider than the panel. */}
    <div className="overflow-x-auto p-2 @max-[62rem]:p-3" role="region" aria-label="Your websites" tabIndex={0}>
      <table className={`w-full caption-bottom text-sm ${stacked}`} data-testid="websites-table">
        <caption className="sr-only">Your websites, newest first</caption>
        <TableHeader className="@max-[62rem]:hidden">
          <TableRow className="hover:bg-transparent">
            <TableHead scope="col">Website</TableHead>
            <TableHead scope="col">Status</TableHead>
            <TableHead scope="col">Certificate</TableHead>
            <TableHead scope="col">PHP</TableHead>
            <TableHead scope="col">Type</TableHead>
            <TableHead scope="col">Disk</TableHead>
            <TableHead scope="col" className="text-end"><span className="sr-only">Actions</span></TableHead>
          </TableRow>
        </TableHeader>
        <tbody className={`${stacked} @max-[62rem]:flex @max-[62rem]:flex-col @max-[62rem]:gap-3`}>
          {sites.map((site) => <TableRow key={site.account_id} data-testid="website-row" data-domain={site.domain} data-account-id={site.account_id}
            className={`${stacked} @max-[62rem]:relative @max-[62rem]:rounded-lg @max-[62rem]:border @max-[62rem]:border-border @max-[62rem]:p-3 @max-[62rem]:hover:bg-transparent`}>
            <th scope="row" className={`px-3 py-2 text-start align-middle font-medium text-foreground ${stacked} @max-[62rem]:px-0 @max-[62rem]:pt-0 @max-[62rem]:pe-10 @max-[62rem]:pb-2`}>
              <Link to="/websites/sites/$accountId" params={{ accountId: site.account_id }} className="wrap-anywhere text-primary underline-offset-4 hover:underline" translate="no" data-testid="website-name-link">{site.domain}</Link>
              <OtherDomains site={site} />
            </th>
            <TableCell data-label="Status" className={stackedCell}><StatusBadge state={site.state} /></TableCell>
            <TableCell data-label="Certificate" className={`${stackedCell} whitespace-normal`} data-testid="website-https" data-https={site.https.on ? "on" : "off"}>
              {site.state === "partly_deleted" ? <span className="text-muted-foreground">None</span> : <StatusLight fact={certificateFact(site.https)} />}
            </TableCell>
            <TableCell data-label="PHP" className={`${stackedCell} tabular-nums`} data-testid="website-php">{site.php_version || <span className="text-muted-foreground">Not reported</span>}</TableCell>
            <TableCell data-label="Type" className={stackedCell} data-testid="website-type">{site.kind === "php" ? "PHP site"
              : <span>WordPress <span className="text-muted-foreground tabular-nums" data-testid="website-wordpress">{site.wordpress_version}</span></span>}</TableCell>
            <TableCell data-label="Disk" className={`${stackedCell} whitespace-normal`} data-testid="website-usage">{site.usage
              ? <span className="flex flex-col gap-1" title={`Traffic: ${trafficText(site.usage)}`}><DiskMeter usage={site.usage} /></span>
              : <span className="text-muted-foreground">Not reported</span>}</TableCell>
            <TableCell className={`text-end ${stacked} @max-[62rem]:absolute @max-[62rem]:end-2 @max-[62rem]:top-2 @max-[62rem]:p-0`}>
              <ActionMenu label={`Actions for ${site.domain}`} testId="website-actions" actions={[
                { label: "Manage website", to: "/websites/sites/$accountId", params: { accountId: site.account_id }, testId: "website-details-link" },
                ...(site.state !== "partly_deleted" ? [{ label: "Open site", href: site.url, testId: "open-site" }] : []),
                ...(site.state !== "partly_deleted" && site.kind === "wordpress" ? [{ label: "WordPress admin", href: site.admin_url, testId: "open-admin" }] : []),
                ...(site.state !== "partly_deleted" ? [{ label: "Files", to: "/websites/sites/$accountId/files", params: { accountId: site.account_id } }, { label: "Backups", to: "/websites/sites/$accountId/backups", params: { accountId: site.account_id } }] : []),
              ]} />
            </TableCell>
          </TableRow>)}
        </tbody>
      </table>
    </div>
  </div>;
}

// ---- The website's Settings ---------------------------------------------------

// A button that says it is working and cannot be pressed twice. It stays
// focusable while busy, so focus is not lost.
export function BusyButton({ busy, busyLabel, children, className = "", disabled, ...props }: ComponentProps<typeof Button> & { busy: boolean; busyLabel: string }) {
  return <Button {...props} className={className} disabled={busy || disabled} focusableWhenDisabled={busy}>
    {busy && <progress className="wizard-spinner" aria-hidden="true" />}
    {busy ? busyLabel : children}
  </Button>;
}

// One setting: what it is and its state on the start side, its control on
// the end side; they stack on a phone.
function SettingRow({ title, state, children, testId }: { title: string; state: ReactNode; children?: ReactNode; testId?: string }) {
  return <div className="flex flex-wrap items-center justify-between gap-x-6 gap-y-3 py-4 first:pt-0 last:pb-0" data-testid={testId}>
    <div className="flex min-w-0 grow basis-64 flex-col gap-1">
      <h3>{title}</h3>
      <div className="text-sm text-muted-foreground">{state}</div>
    </div>
    {children && <div className="flex flex-wrap items-end gap-2">{children}</div>}
  </div>;
}

// The Settings tab: PHP version, then Suspend and Delete. The folder notice
// shows only when the website's folder was changed from inside the hosting
// account.
export function SiteActions({ site, onChanged, onDeleted, onReload, announcer }: {
  site: WebsiteDetail; onChanged: (site: WebsiteDetail) => void; onDeleted: (done: WebsiteDeleted) => void; onReload: () => void; announcer: Announcer;
}) {
  const s = useSiteActions({ site, onChanged, onDeleted, onReload, announcer });
  const { viewer } = useShell();
  // Each part shows only when the viewer may use its route.
  const can = {
    folder: viewer.can("POST /api/v1/websites/sites/{account_id}/folder"),
    php: viewer.can("POST /api/v1/websites/sites/{account_id}/php"),
    // Installing a PHP version changes the server: admins only.
    install: viewer.can("POST /api/v1/websites/php-versions"),
    state: viewer.can("POST /api/v1/websites/sites/{account_id}/state"),
    delete: viewer.can("POST /api/v1/websites/sites/{account_id}/delete"),
  };
  const ids = useId();
  const confirmRef = useRef<HTMLInputElement>(null);
  const [suspending, setSuspending] = useState(false);
  const folderRef = useRef<HTMLDivElement>(null);
  // The button that was pressed is gone once the folder is used.
  useEffect(() => { if (s.last === "folder" && !s.folder) folderRef.current?.focus(); }, [s.last, s.folder]);
  const busy = Boolean(s.busy);
  const outcome = (name: SiteAction) => <Outcome text={s.said(name)} testId="site-action-outcome" />;
  const failed = (name: SiteAction) => {
    const problem = s.failed(name);
    return problem ? <ProblemAlert problem={problem} testId="site-action-problem" retryLabel="Reload this website" onRetry={() => { s.reset(); onReload(); }} /> : null;
  };
  const sectionClass = `${panel} flex flex-col p-4 md:p-6`;
  const canChangeState = site.state === "active" || s.suspended;

  return <>
    {can.folder && (s.folder || s.last === "folder") && <section className={`${sectionClass} gap-3`} data-busy={s.busy ?? ""}>
      <div ref={folderRef} tabIndex={-1} className="flex flex-col gap-3 outline-none" data-testid="site-action-folder" data-kind={s.folder?.kind ?? "done"}>
        {s.folder && <Alert variant="warning" role="region" aria-labelledby={`${ids}-folder-title`} data-testid="site-folder-notice">
          <TriangleAlert aria-hidden="true" />
          <AlertTitle id={`${ids}-folder-title`}>{s.folder.what}</AlertTitle>
          <AlertDescription className="flex flex-col gap-3">
            <div>{s.folder.why} <span className="font-medium">Next step:</span> {s.folder.next}</div>
            <BusyButton variant="outline" className="w-fit" busy={s.busy === "folder"} busyLabel="Using the folder…" disabled={busy} onClick={s.adoptFolder} data-testid="use-current-folder">Use current public_html</BusyButton>
          </AlertDescription>
        </Alert>}
        {outcome("folder")}
        {failed("folder")}
      </div>
    </section>}

    {can.php && <section className={sectionClass} aria-labelledby={`${ids}-php-heading`} data-testid="site-actions" data-busy={s.busy ?? ""}>
      <h2 id={`${ids}-php-heading`} tabIndex={-1} className="sr-only outline-none">PHP version</h2>
      <SettingRow title="PHP version" testId="site-action-php" state={<span data-testid="php-installed">
        {site.php_version ? `PHP ${site.php_version}` : "Not reported"}{s.php.kind === "ready" ? "" : `. ${s.php.why}`}
      </span>}>
        {s.php.kind === "ready" && <>
          <div className="flex flex-col gap-2">
            <FieldLabel htmlFor={`${ids}-php`}>Change to</FieldLabel>
            <NativeSelect id={`${ids}-php`} className="min-w-32" value={s.chosen} disabled={busy} onChange={(event) => s.setVersion(event.target.value)} data-testid="php-version-select">
              {s.php.versions.map((option) => <NativeSelectOption key={option} value={option}>PHP {option}</NativeSelectOption>)}
            </NativeSelect>
          </div>
          <BusyButton variant="outline" busy={s.busy === "php"} busyLabel="Changing PHP…" disabled={busy} onClick={s.changePhp} data-testid="change-php">Change PHP version</BusyButton>
        </>}
      </SettingRow>
      {outcome("php")}
      {failed("php")}
      {can.install && s.install.kind === "ready" && <details className="mt-3 text-sm" data-testid="site-action-install-php">
        <summary className="w-fit cursor-pointer text-muted-foreground underline-offset-4 hover:text-foreground hover:underline">Install another PHP version on this server</summary>
        <div className="mt-3 flex flex-col gap-3">
          <div className="text-muted-foreground">Takes a few minutes. This website keeps its version until you change it.</div>
          <div className="flex flex-wrap items-end gap-2">
            <div className="flex flex-col gap-2">
              <FieldLabel htmlFor={`${ids}-install`}>Version</FieldLabel>
              <NativeSelect id={`${ids}-install`} className="min-w-32" value={s.toInstall} disabled={busy} onChange={(event) => s.setInstallVersion(event.target.value)} data-testid="php-install-select">
                {s.install.versions.map((option) => <NativeSelectOption key={option} value={option}>PHP {option}</NativeSelectOption>)}
              </NativeSelect>
            </div>
            <BusyButton variant="outline" busy={s.busy === "install"} busyLabel="Installing PHP…" disabled={busy} onClick={s.installPhp} data-testid="install-php">Install PHP {s.toInstall}</BusyButton>
          </div>
          {outcome("install")}
          {failed("install")}
        </div>
      </details>}
    </section>}

    {(can.state || can.delete) && <section className={`${sectionClass} divide-y divide-border`} aria-label={can.state && can.delete ? "Suspend or delete" : can.state ? "Suspend" : "Delete"} data-testid="site-manage" data-busy={s.busy ?? ""}>
      {can.state && <div data-testid="site-action-state">
        <SettingRow title={s.suspended ? "Resume website" : "Suspend website"} state={s.suspended ? "Suspended: visitors see an error page."
          : canChangeState ? "Visitors see an error page. Nothing is deleted."
          : s.partly ? "The hosting account is already deleted."
          : "The hosting account needs a check by whoever runs this server first."}>
          {canChangeState && <BusyButton variant="outline" busy={s.busy === "state"} busyLabel={s.suspended ? "Resuming…" : "Suspending…"} disabled={busy} onClick={s.suspended ? s.toggleState : () => setSuspending(true)} data-testid="change-state">
            {s.suspended ? "Resume website" : "Suspend website"}
          </BusyButton>}
          {s.suspended && <BusyButton variant="ghost" busy={s.busy === "resuspend"} busyLabel="Applying…" disabled={busy} title="For a suspended website that still answers visitors" onClick={s.reapplySuspension} data-testid="reapply-suspension">Apply suspension again</BusyButton>}
        </SettingRow>
        <div className="flex flex-col gap-3 empty:hidden">{outcome("state")}{failed("state")}{outcome("resuspend")}{failed("resuspend")}</div>
      </div>}
      {can.delete && <div data-testid="site-action-delete">
        <SettingRow title="Delete website" state={<span data-testid="delete-website-hint">{s.partly ? "Its database is still on this server. Delete again to remove it." : "Removes its files, databases and hosting account. Cannot be undone."}</span>}>
          <Button variant="destructive" disabled={busy} onClick={() => s.setDialog(true)} data-testid="delete-website">Delete website…</Button>
        </SettingRow>
      </div>}

      {/* Suspending takes the website offline at once, so it asks first; Resume undoes it. */}
      <Dialog open={suspending} onOpenChange={setSuspending}>
        <DialogContent className="sm:max-w-md" showCloseButton={false} data-testid="suspend-website-dialog">
          <DialogHeader>
            <DialogTitle className="wrap-anywhere leading-snug">Suspend <bdi translate="no">{site.domain}</bdi>?</DialogTitle>
            <DialogDescription className="text-start">Visitors see an error page and the hosting account cannot sign in. Nothing is deleted; Resume brings it back.</DialogDescription>
          </DialogHeader>
          <DialogFooter>
            <DialogClose render={<Button type="button" variant="outline" />} data-testid="cancel-suspend">Keep it live</DialogClose>
            <Button type="button" variant="destructive" onClick={() => { setSuspending(false); s.toggleState(); }} data-testid="confirm-suspend">Suspend website</Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={s.confirming} onOpenChange={s.setDialog}>
        <DialogContent className="sm:max-w-md" showCloseButton={false} initialFocus={confirmRef} data-testid="delete-website-dialog">
          <form className="contents" onSubmit={s.removeSite} noValidate>
            <DialogHeader>
              <DialogTitle className="wrap-anywhere leading-snug">Delete {site.domain}?</DialogTitle>
              <DialogDescription className="text-start">
                {s.partly ? "This removes its database. It cannot be undone."
                  : <>This removes its files, its databases and the hosting account <code>{site.username}</code>. It cannot be undone.</>}
              </DialogDescription>
            </DialogHeader>
            <Field>
              <FieldLabel htmlFor={`${ids}-confirm`} className="flex-wrap gap-x-1">Type <span className="font-mono wrap-anywhere">{site.domain}</span> to confirm</FieldLabel>
              <Input id={`${ids}-confirm`} ref={confirmRef} type="text" inputMode="url" autoComplete="off" autoCapitalize="none" autoCorrect="off" spellCheck={false} maxLength={253}
                aria-describedby={`${ids}-confirm-hint`} value={s.typed} readOnly={s.busy === "delete"} onChange={(event) => s.setTyped(event.target.value.trim().toLowerCase())} data-testid="confirm-domain" />
              <FieldDescription id={`${ids}-confirm-hint`}>Delete works once the domain matches.</FieldDescription>
            </Field>
            {s.failed("delete") && <ProblemAlert problem={s.failed("delete")!} testId="site-action-problem" />}
            <DialogFooter>
              <DialogClose render={<Button type="button" variant="outline" />} disabled={s.busy === "delete"} data-testid="cancel-delete">Keep the website</DialogClose>
              <BusyButton type="submit" variant="destructive" busy={s.busy === "delete"} busyLabel="Deleting…" disabled={!s.matches} data-testid="confirm-delete">Delete website</BusyButton>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </section>}
  </>;
}
