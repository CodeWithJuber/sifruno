import { Fragment, useCallback, useEffect, useId, useMemo, useRef, useState } from "react";
import type { ComponentProps, FormEvent, ReactNode } from "react";
import { Link, useNavigate, useRouterState } from "@tanstack/react-router";
import { Menu } from "@base-ui/react/menu";
import { cn } from "cn";
import { ArrowRight, ArrowRightLeft, CircleAlert, CircleCheck, ExternalLink, Globe, LoaderCircle, MoreHorizontal, Plus, RefreshCw, Search, SearchX, TriangleAlert } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button, buttonVariants } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { Skeleton } from "@/components/ui/skeleton";
import { StatusLight as SharedStatusLight } from "@/components/ui/status-light";
import type { StatusTone } from "@/components/ui/status-light";
import { TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { dateLabel } from "@/lib/api";
import { makesWebsites } from "@/lib/auth-api";
import { listCustomers } from "@/lib/customers-api";
import { arrivingText, busyRowMoves, moveStillChanging, movesReadProblem, recentMovesPollMs, rereadDelay, rowMoveText, websiteMoves } from "@/lib/move-history";
import type { MoveLine, RowMark } from "@/lib/move-history";
import { adminSuspendedState, changeReasonHint, noReasonGiven, reasonBody, reasonCount, reasonHint, reasonLabel, reasonProblem, suspendedBy } from "@/lib/suspend-reason";
import { SuspensionReason } from "@/websites/SuspensionReason";
import { customerLabel, loginsByWebsite } from "@/lib/website-customers";
import { certificatesOffOn } from "@/lib/dns-help";
import { listWebsites, setWebsiteState } from "@/lib/websites-api";
import { getWebsiteJob, WordPressApiError } from "@/lib/wordpress-api";
import { phpSettingsRoutes } from "@/lib/php-settings-api";
import { containerRoutes } from "@/lib/website-container";
import type { Website, WebsiteSuspension } from "@/lib/websites-api";
import {
  certificateFact, customerNames, filterWebsites, noWebsiteFilter, searchFromRows, stateFact, websiteFilterActive, websiteFilterWords,
  websiteListFilter, websiteListSearch, websitesCountText, websiteStatusOptions,
} from "@/lib/website-view";
import type { Fact, Tone, WebsiteCustomerFilter, WebsiteListFilter, WebsiteStatusFilter } from "@/lib/website-view";
import { replaceRow, rowEntries, rowProblemWhat, stateDone, stateFailed, viewAsFailed } from "@/lib/website-rows";
import type { RowAccess, RowCustomers, RowEntry } from "@/lib/website-rows";
import { contactHost, nextStepFor, onlyYourHostCan } from "@/lib/your-host";
import { useRecentMoves } from "@/move/MoveHistory";
import { useShell } from "@/shell/context";
import { LimitsSection } from "@/websites/LimitsSection";
import { PlanSection } from "@/websites/PlanSection";
import { readPlansRoute, setPlanRoute } from "@/lib/plans-api";
import { ContainerSection } from "@/websites/ContainerSection";
import { PhpSettingsSection } from "@/websites/PhpSettingsSection";
import { BusyButton } from "@/websites/busy-button";
import { DeleteWebsite } from "@/websites/DeleteWebsite";
import { MakeButton, OwnJobs, useMaking } from "@/websites/MakeWebsites";
import { useSiteActions } from "@/websites/use-site-actions";
import type { SiteAction, SiteActionsProps } from "@/websites/use-site-actions";
import { problemFrom, useAnnouncer, useChange, useHostName, useRead } from "@/websites/state";
import type { Problem } from "@/websites/state";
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

// The admin's reason for a suspension (websites/SuspensionReason.tsx),
// passed on to the screens that took it from here.
export { SuspensionReason };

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
// group: the heading an item sits under; consecutive items of a group are
// drawn together, and a menu of more than one group names each and puts a
// line between them. disabled: shown, but cannot be chosen (a change on
// its way).
export interface MenuAction { label: string; to?: string; params?: Record<string, string>; search?: Record<string, string | number>; href?: string; onClick?: () => void; danger?: boolean; testId?: string; group?: string; disabled?: boolean }

export function ActionMenu({ label, actions, testId }: { label: string; actions: MenuAction[]; testId?: string }) {
  const navigate = useNavigate();
  const item = "flex min-h-9 cursor-default items-center gap-2 rounded-lg px-3 text-sm outline-none select-none data-[highlighted]:bg-muted data-disabled:opacity-60 pointer-coarse:min-h-11";
  const groups: { label?: string; actions: MenuAction[] }[] = [];
  for (const action of actions) {
    const last = groups[groups.length - 1];
    if (last && last.label === action.group) last.actions.push(action); else groups.push({ label: action.group, actions: [action] });
  }
  const named = groups.length > 1;
  const items = (list: MenuAction[]) => list.map((action) => action.href
    ? <Menu.LinkItem key={action.label} href={action.href} target="_blank" rel="noopener noreferrer" className={item} data-testid={action.testId}>
      {action.label}<span className="sr-only"> (opens in a new tab)</span><ExternalLink className="ms-auto size-4 text-muted-foreground rtl:-scale-x-100" aria-hidden="true" />
    </Menu.LinkItem>
    : <Menu.Item key={action.label} className={cn(item, action.danger && "text-destructive")} data-testid={action.testId} disabled={action.disabled}
      onClick={() => { if (action.to) void navigate({ to: action.to, params: action.params, search: action.search }); else action.onClick?.(); }}>
      {action.label}
    </Menu.Item>);
  return <Menu.Root>
    <Menu.Trigger render={<Button variant="ghost" size="icon-sm" />} data-testid={testId}>
      <MoreHorizontal aria-hidden="true" /><span className="sr-only">{label}</span>
    </Menu.Trigger>
    <Menu.Portal>
      <Menu.Positioner className="isolate z-50 outline-none" align="end" sideOffset={4}>
        <Menu.Popup className="min-w-48 rounded-lg border border-border bg-popover p-1 text-popover-foreground shadow-lg outline-none">
          {named ? groups.map((group, index) => <Fragment key={`${index}-${group.label ?? ""}`}>
            {index > 0 && <Menu.Separator className="-mx-1 my-1 h-px bg-border" />}
            <Menu.Group data-testid="menu-group" data-group={group.label ?? ""}>
              {group.label && <Menu.GroupLabel className="px-3 pt-1 pb-0.5 text-xs font-medium text-muted-foreground">{group.label}</Menu.GroupLabel>}
              {items(group.actions)}
            </Menu.Group>
          </Fragment>) : items(actions)}
        </Menu.Popup>
      </Menu.Positioner>
    </Menu.Portal>
  </Menu.Root>;
}

// ---- Filters kept in the address ------------------------------------------------

// A list's search and filters, kept in the address so a reload or a shared
// link shows the same list. The screen works on its own copy, which changes
// at once; the address follows without a new history step (while typing, a
// moment later, so a key press is not a navigation). When the address
// changes from elsewhere (a link, the menu), the copy takes it over once the
// person has stopped changing it.
const typingPauseMs = 250;
const settleMs = 600;

export function useAddressFilter<F>(read: (search: Readonly<Record<string, unknown>>) => F, write: (filter: F) => Record<string, string | undefined>): [F, (next: F, typing?: boolean) => void] {
  const navigate = useNavigate();
  const pathname = useRouterState({ select: (s) => s.location.pathname });
  const search = useRouterState({ select: (s) => s.location.search as Record<string, unknown> });
  const inAddress = read(search);
  const addressKey = JSON.stringify(write(inAddress));
  const [filter, setFilter] = useState(inAddress);
  const latest = useRef({ navigate, pathname, write, inAddress });
  latest.current = { navigate, pathname, write, inAddress };
  const changedAt = useRef(0);
  const timer = useRef<number | undefined>(undefined);
  useEffect(() => {
    let wait: number | undefined;
    const adopt = () => {
      const left = settleMs - (Date.now() - changedAt.current);
      if (left > 0) { wait = window.setTimeout(adopt, left); return; }
      setFilter((current) => JSON.stringify(latest.current.write(current)) === addressKey ? current : latest.current.inAddress);
    };
    adopt();
    return () => window.clearTimeout(wait);
  }, [addressKey]);
  // A change still waiting when the person leaves the list is dropped: it
  // must not bring them back.
  useEffect(() => () => window.clearTimeout(timer.current), []);
  const change = useCallback((next: F, typing = false) => {
    changedAt.current = Date.now();
    setFilter(next);
    window.clearTimeout(timer.current);
    const send = () => {
      const { navigate: go, pathname: to, write: toSearch } = latest.current;
      void go({ to, search: (prev: Record<string, unknown>) => ({ ...prev, ...toSearch(next) }), replace: true, resetScroll: false });
    };
    if (typing) timer.current = window.setTimeout(send, typingPauseMs); else send();
  }, []);
  return [filter, change];
}

// ---- Websites list ------------------------------------------------------------

// Whose website each row is, for the admin: the customer logins that can
// open it, still being read, or not read (the list works without them).
type CustomerColumn = { state: "ready"; whose: ReadonlyMap<string, readonly string[]> } | { state: "reading" } | { state: "failed" };

const customersRoute = "GET /api/v1/session/customers";

export function WebsitesList() {
  const { viewer } = useShell();
  const { data: sites, problem, loading, retry, replace } = useRead("websites", (signal) => listWebsites({ signal }), "Your websites could not be loaded.");
  // A customer's login cannot make websites or reach the old static sites,
  // so it is not offered either. A reseller makes some where an admin lets it,
  // up to a number, and sees those being made for it.
  const canCreate = makesWebsites(viewer.session);
  const maker = canCreate && viewer.restricted;
  const making = useMaking(maker, retry);
  const canMove = viewer.can("POST /api/v1/websites/migrations/whm");
  const canStatic = viewer.can("GET /api/v1/sites");
  // Only an admin's own session may read the customer logins. A customer,
  // and an admin viewing as one, never asks for them and has no Customer
  // column or filter.
  const showCustomers = !viewer.restricted && viewer.can(customersRoute);
  const customers = useRead(undefined, (signal) => listCustomers({ signal }), "The customer logins could not be loaded.", showCustomers);
  const whose = useMemo(() => customers.data ? loginsByWebsite(customers.data.items) : undefined, [customers.data]);
  const column: CustomerColumn | undefined = !showCustomers ? undefined : whose ? { state: "ready", whose } : customers.problem ? { state: "failed" } : { state: "reading" };
  const rows = useRowActions(sites, replace, retry, showCustomers ? whose : undefined);
  // The admin's moves (lib/move-history.ts): a website being moved in is
  // marked on its row from the move it carries in the list (read from the
  // move's own record, however old), and a running move, which has no row
  // until it is copied, is one line above the table, from the server's
  // newest 20 jobs. Moves are the admin's only; a customer, and an admin
  // viewing as one (this list may stay open across the switch), sees none
  // of them. While the jobs could not be read, only that line is missing.
  const readsMoves = !viewer.restricted && viewer.can("GET /api/v1/websites/jobs");
  const moves = useRecentMoves(readsMoves);
  const into = useMemo(() => websiteMoves(readsMoves, sites, moves.jobs, moves.problem), [readsMoves, sites, moves.jobs, moves.problem]);
  // A row whose move still compares or ends its last step changes soon.
  // Each such move is read again on its own after each answer, as the Move
  // page reads its moves (a cheap read; the whole list costs the server a
  // disk-use reading per website), and the websites once a move would give
  // its row a new mark. A read that failed is tried again later, less often
  // each time (rereadDelay); a move that is gone, or a sign-in that ended,
  // reads the websites again, whose answer or problem says what is true.
  // A login that cannot read a move on its own reads the websites instead.
  const readsMove = readsMoves && viewer.can("GET /api/v1/websites/jobs/{id}");
  const busyMoves = busyRowMoves(into.rows).join(",");
  useEffect(() => {
    if (!busyMoves) return;
    if (!readsMove) {
      const timer = window.setTimeout(retry, recentMovesPollMs);
      return () => window.clearTimeout(timer);
    }
    const ids = busyMoves.split(",");
    const controller = new AbortController();
    let timer: number | undefined;
    let failures = 0;
    const read = async () => {
      try {
        const jobs = await Promise.all(ids.map((id) => getWebsiteJob(id, { signal: controller.signal })));
        if (controller.signal.aborted) return;
        failures = 0;
        if (jobs.every(moveStillChanging)) { timer = window.setTimeout(() => void read(), recentMovesPollMs); return; }
      } catch (error) {
        if (controller.signal.aborted) return;
        const status = error instanceof WordPressApiError ? error.status : 0;
        failures += 1;
        const wait = status === 404 ? 0 : rereadDelay(status, failures);
        if (wait > 0) { timer = window.setTimeout(() => void read(), wait); return; }
      }
      retry();
    };
    timer = window.setTimeout(() => void read(), recentMovesPollMs);
    return () => { window.clearTimeout(timer); controller.abort(); };
  }, [busyMoves, readsMove, sites, retry]);
  // A running move that has ended while the list is open: the websites are
  // read again, so its row shows. Only a fresh answer counts: a move that
  // is hidden because the moves could not be read has not ended.
  const fresh = readsMoves && !moves.problem && Boolean(moves.jobs);
  const arriving = into.arriving.map((line) => line.id).join(",");
  const wereArriving = useRef("");
  useEffect(() => {
    if (!fresh) return;
    const now = arriving.split(",");
    if (wereArriving.current.split(",").some((id) => id && !now.includes(id))) retry();
    wereArriving.current = arriving;
  }, [fresh, arriving, retry]);

  const [asked, setFilter] = useAddressFilter(websiteListFilter, websiteListSearch);
  // A filter the viewer has no control for, or that cannot be answered
  // because the customers were not read, is not applied: the list never
  // hides a website for a reason it does not show.
  const filter: WebsiteListFilter = column && column.state !== "failed" ? asked : { ...asked, customer: "any" };
  const active = websiteFilterActive(filter);
  // While the customers are still being read, a search (it also finds their
  // names) or "No customer" cannot be answered yet. The list waits, so no
  // row shows that is about to go.
  const waiting = column?.state === "reading" && active && (filter.customer === "none" || filter.query.trim() !== "");
  const shown = sites ? filterWebsites(sites, filter, whose) : [];
  const clear = () => setFilter(noWebsiteFilter);
  const empty = sites?.length === 0;
  return <div className="flex w-full flex-col gap-4" data-testid="websites-page">
    <div className="flex flex-wrap items-center justify-between gap-3">
      <div className="text-sm text-muted-foreground tabular-nums" role="status" data-testid="websites-count">
        {sites ? websitesCountText(shown.length, sites.length, active && !waiting) : ""}
      </div>
      {(canMove || canCreate) && !empty && <div className="flex flex-wrap items-center gap-2">
        {canMove && <Link to="/websites/move" className={linkButton("outline")} data-testid="move-website-link"><ArrowRightLeft aria-hidden="true" />Move a website here</Link>}
        {maker ? <MakeButton allowance={making.allowance} failed={making.failed} /> : canCreate && <Link to="/websites/new" className={linkButton("default")} data-testid="new-website-link"><Plus aria-hidden="true" />New website</Link>}
      </div>}
    </div>
    <OwnJobs lines={making.lines} />
    {sites && (sites.length >= searchFromRows || websiteFilterActive(asked)) && <ListFilter asked={asked} column={column} onChange={setFilter} onClear={clear} />}
    {problem && (sites
      ? <ProblemAlert problem={{ ...problem, next: `${problem.next} The list is from the last successful read.` }} onRetry={retry} />
      : <ProblemAlert problem={problem} onRetry={retry} />)}
    {showCustomers && customers.problem && sites && sites.length > 0 && <ProblemAlert testId="website-customers-problem" onRetry={customers.retry} problem={{
      ...customers.problem,
      what: "The customers of these websites could not be read.",
      next: `${customers.problem.next} ${whose ? "The Customer column is from the last successful read." : `Every website is still listed${asked.customer === "none" ? ", so the No customer filter is not applied" : ""}.`}`,
    }} />}
    {readsMoves && sites && moves.problem && <ProblemAlert testId="website-moves-problem" problem={movesReadProblem(moves.problem)} onRetry={moves.retry} />}
    {into.arriving.map((line) => <ArrivingMove key={line.id} line={line} />)}
    {(!sites && loading || sites && waiting) && <ListLoading />}
    {sites && sites.length === 0 && <NoWebsites canCreate={canCreate} canMove={canMove} restricted={viewer.restricted} make={maker ? <MakeButton allowance={making.allowance} failed={making.failed} /> : undefined} />}
    {sites && sites.length > 0 && !waiting && shown.length === 0 && <NoMatch filter={filter} total={sites.length} onClear={clear} />}
    {rows.notice}
    {sites && !waiting && shown.length > 0 && <SiteTable sites={shown} column={column} actionsOf={rows.actionsOf} busyId={rows.busyId} moves={into.rows} />}
    {rows.dialog}
    {canStatic && <div className="text-sm text-muted-foreground">
      Older static sites: <Link to="/websites/static" className="text-primary underline underline-offset-4 hover:decoration-2" data-testid="static-sites-link">Static sites (old)</Link>
    </div>}
  </div>;
}

// The search box and the filters. The Customer filter is the admin's; while
// the customers could not be read it cannot be answered, and the problem
// above the list says so.
function ListFilter({ asked, column, onChange, onClear }: { asked: WebsiteListFilter; column: CustomerColumn | undefined; onChange: (next: WebsiteListFilter, typing?: boolean) => void; onClear: () => void }) {
  return <div className="flex flex-wrap items-center gap-2" role="search" aria-label="Find a website" data-testid="websites-filter">
    <div className="relative min-w-0 grow basis-64">
      <Search className="pointer-events-none absolute start-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
      <Input type="search" name="website-search" autoComplete="off" autoCapitalize="none" spellCheck={false} maxLength={100} className="ps-9"
        aria-label={column ? "Search websites by domain or customer" : "Search websites by domain"} placeholder={column ? "Domain or customer…" : "Domain…"}
        value={asked.query} onChange={(event) => onChange({ ...asked, query: event.target.value }, true)} data-testid="websites-search" />
    </div>
    <NativeSelect aria-label="Status" value={asked.status} onChange={(event) => onChange({ ...asked, status: event.target.value as WebsiteStatusFilter })} data-testid="websites-status-filter">
      {websiteStatusOptions.map((option) => <NativeSelectOption key={option.value} value={option.value}>{option.label}</NativeSelectOption>)}
    </NativeSelect>
    {column && <NativeSelect aria-label="Customer" value={asked.customer} disabled={column.state === "failed"} onChange={(event) => onChange({ ...asked, customer: event.target.value as WebsiteCustomerFilter })} data-testid="websites-customer-filter">
      <NativeSelectOption value="any">Any customer</NativeSelectOption>
      <NativeSelectOption value="none">No customer</NativeSelectOption>
    </NativeSelect>}
    {websiteFilterActive(asked) && <Button type="button" variant="ghost" onClick={onClear} data-testid="websites-clear">Clear</Button>}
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

// make: a reseller's button, or its limit, in place of an admin's button.
function NoWebsites({ canCreate, canMove, restricted, make }: { canCreate: boolean; canMove: boolean; restricted: boolean; make?: ReactNode }) {
  const hostName = useHostName();
  return <Empty className={`${panel} border-dashed py-12`} data-testid="websites-empty">
    <EmptyHeader>
      <EmptyMedia variant="icon"><Globe aria-hidden="true" /></EmptyMedia>
      <EmptyTitle><h2 className="text-sm font-medium">No websites yet</h2></EmptyTitle>
      <EmptyDescription>{make ? "Create a WordPress, PHP or app website, for yourself or for one of your customers."
        : canCreate ? "Create a WordPress, PHP or app website, or move one here."
        : nextStepFor(restricted, "This sign-in cannot create websites.", `${onlyYourHostCan("add a website to your login", hostName)} ${contactHost(hostName)}`)}</EmptyDescription>
    </EmptyHeader>
    {(canCreate || canMove) && <EmptyContent className="flex-row flex-wrap justify-center gap-2">
      {make ?? (canCreate && <Link to="/websites/new" className={linkButton("default")} data-testid="new-website-link"><Plus aria-hidden="true" />New website</Link>)}
      {canMove && <Link to="/websites/move" className={linkButton("outline")} data-testid="empty-move-website"><ArrowRightLeft aria-hidden="true" />Move a website here</Link>}
    </EmptyContent>}
  </Empty>;
}

// The search and filters left nothing. It says what was asked, that the
// websites are still there, and offers the way back.
function NoMatch({ filter, total, onClear }: { filter: WebsiteListFilter; total: number; onClear: () => void }) {
  return <Empty className={`${panel} border-dashed py-12`} data-testid="websites-no-match">
    <EmptyHeader>
      <EmptyMedia variant="icon"><SearchX aria-hidden="true" /></EmptyMedia>
      <EmptyTitle><h2 className="text-sm font-medium">No website matches</h2></EmptyTitle>
      <EmptyDescription className="wrap-anywhere">{total === 1 ? "The only website does not match" : `None of the ${total} websites matches`} {websiteFilterWords(filter)}.</EmptyDescription>
    </EmptyHeader>
    <EmptyContent><Button type="button" variant="outline" onClick={onClear} data-testid="websites-clear-empty">Clear search and filters</Button></EmptyContent>
  </Empty>;
}

// Who can open the website: each customer login as a link to it on the
// Customers screen, or "No customer" in plain words. More than two names
// are counted; that link shows them all there.
function CustomerCell({ site, column }: { site: Website; column: CustomerColumn }) {
  // A name stays in one piece unless it is longer than the column can spare.
  const link = "inline-block max-w-40 align-bottom break-words text-primary underline-offset-4 hover:underline";
  const plain = "whitespace-nowrap text-muted-foreground";
  if (column.state === "reading") return <span className={plain}>Reading…</span>;
  if (column.state === "failed") return <span className={plain}>Could not be read</span>;
  const names = column.whose.get(site.account_id) ?? [];
  if (names.length === 0) return <span className={plain}>{customerLabel(names)}</span>;
  const { shown, more } = customerNames(names);
  return <span>
    {shown.map((name, index) => <span key={name}>{index > 0 && " and "}<Link to="/customers" search={{ q: name }} className={link} translate="no" data-testid="website-customer-link"><bdi>{name}</bdi><span className="sr-only">, customer of {site.domain}</span></Link></span>)}
    {more > 0 && <> and <Link to="/customers" search={{ q: site.domain }} className={`${link} whitespace-nowrap`} data-testid="website-customer-more">{more} more<span className="sr-only"> customers of {site.domain}</span></Link></>}
  </span>;
}

// A running move, above the table: it has no row until it is copied (the
// list names copied websites only), so one line says where it is, with the
// move's own page.
function ArrivingMove({ line }: { line: MoveLine }) {
  return <div className={`${panel} flex flex-wrap items-center justify-between gap-x-3 gap-y-2 p-3 text-sm`} data-testid="website-move-arriving" data-job={line.id}>
    <span className="flex min-w-0 flex-1 basis-64 items-start gap-2">
      <LoaderCircle className="mt-0.5 size-4 shrink-0 text-primary motion-safe:animate-spin" aria-hidden="true" />
      <span className="min-w-0 wrap-anywhere text-foreground" data-testid="website-move-arriving-text">{arrivingText(line)}</span>
    </span>
    <Link to="/websites/move/$jobId" params={{ jobId: line.id }} className={linkButton("outline", "", "sm")} data-testid="website-move-arriving-link">
      Open the move<span className="sr-only">: {line.title}</span><ArrowRight className="rtl:rotate-180" aria-hidden="true" data-icon="inline-end" />
    </Link>
  </div>;
}

// Under a row's status: the website is being moved in, and the link to its move.
function RowMove({ line, domain }: { line: RowMark; domain: string }) {
  return <span className="flex min-w-0 flex-col gap-0.5 text-xs @min-[62rem]:max-w-56" data-testid="website-move" data-state={line.state}>
    <span className="flex min-w-0 items-start gap-1.5">
      <ArrowRightLeft className="mt-0.5 size-3 shrink-0 text-primary" aria-hidden="true" />
      <span className="min-w-0 wrap-anywhere text-foreground" data-testid="website-move-text">{rowMoveText(line)}</span>
    </span>
    <Link to="/websites/move/$jobId" params={{ jobId: line.id }} className="w-fit text-primary underline underline-offset-4 hover:decoration-2" data-testid="website-move-link">
      Open the move<span className="sr-only"> of {domain}</span>
    </Link>
  </span>;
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

// The admin's row actions (lib/website-rows.ts): view as the website's
// customer, give it a login, suspend after the Settings tab's own question,
// resume. A change sends the row's revision; the server's answer becomes
// the row, and the outcome or the problem shows above the list, with a way
// to read the list again. A customer, and an admin viewing as one, gets
// only the entries that open pages.
function useRowActions(sites: Website[] | undefined, replace: (sites: Website[]) => void, reread: () => void, customers: RowCustomers) {
  const shell = useShell();
  const { viewer } = shell;
  const { text: said, announcer } = useAnnouncer();
  const change = useChange<"state" | "view-as">(announcer);
  // The answer's warning when a suspension's reason could not be kept: the
  // website is suspended, and this says what its customer sees.
  const [warning, setWarning] = useState("");
  // The website the suspend question is about; it stays while the dialog closes.
  const [suspending, setSuspending] = useState<Website>();
  const [asking, setAsking] = useState(false);
  // Which row the last change was for, so the problem can name it.
  const [target, setTarget] = useState<{ id: string; domain: string; state: "suspended" | "active" }>();
  const latest = useRef(sites);
  latest.current = sites;
  const access: RowAccess = {
    restricted: viewer.restricted,
    // Viewing as a customer needs the logins, to know whose website it is.
    viewAs: viewer.can("POST /api/v1/session/view-as") && viewer.can(customersRoute),
    giveLogin: viewer.can("POST /api/v1/session/customers") && viewer.can(customersRoute),
    changeState: viewer.can("POST /api/v1/websites/sites/{account_id}/state"),
  };
  const setState = (site: Website, state: "suspended" | "active", body: { reason?: string } = {}) => {
    setTarget({ id: site.account_id, domain: site.domain, state });
    setWarning("");
    void change.run("state", stateFailed(state), () => setWebsiteState(site, state, body), (next) => {
      replace(replaceRow(latest.current ?? [], next));
      setWarning(next.suspension_warning ?? "");
      return next.suspension_warning ? "" : stateDone(next.domain, next.state, next.suspension?.reason);
    });
  };
  const viewAs = (username: string) => void change.run("view-as", viewAsFailed(username), () => shell.viewAs(username), () => "");
  const busyId = change.busy === "state" ? target?.id : undefined;
  const toAction = (site: Website, entry: RowEntry): MenuAction => {
    const base = { label: entry.label, group: entry.group, testId: entry.testId };
    if (entry.href) return { ...base, href: entry.href };
    if (entry.to) return { ...base, to: entry.to, params: entry.params, search: entry.search };
    if (entry.viewAs) { const username = entry.viewAs; return { ...base, disabled: Boolean(change.busy), onClick: () => viewAs(username) }; }
    const state = entry.state ?? "active";
    const busy = busyId === site.account_id;
    return { ...base, label: busy ? (state === "suspended" ? "Suspending…" : "Resuming…") : entry.label, disabled: Boolean(change.busy),
      onClick: () => { if (state === "suspended") { setSuspending(site); setAsking(true); } else setState(site, state); } };
  };
  const actionsOf = (site: Website) => rowEntries(site, access, customers).map((entry) => toAction(site, entry));
  const failure = change.failed("state");
  const viewAsProblem = change.failed("view-as");
  const notice = <>
    <div className="sr-only" role="status" aria-live="polite" data-testid="row-action-announcer">{said}</div>
    {change.busy === "state" && target && <div className="text-sm text-muted-foreground" role="status" data-testid="row-action-busy">{target.state === "suspended" ? `Suspending ${target.domain}…` : `Resuming ${target.domain}…`}</div>}
    <Outcome text={change.said("state")} testId="row-action-outcome" />
    {warning && change.busy !== "state" && <ReasonWarning text={warning} testId="row-action-warning" />}
    {failure && target && <ProblemAlert testId="row-action-problem" problem={{ ...failure, what: rowProblemWhat(failure.what, target.domain, target.state) }}
      retryLabel="Read the list again" onRetry={() => { change.reset(); reread(); }} />}
    {viewAsProblem && <ProblemAlert testId="row-action-problem" problem={viewAsProblem} />}
  </>;
  const dialog = suspending ? <SuspendDialog open={asking} onOpenChange={setAsking} domain={suspending.domain} onConfirm={(body) => setState(suspending, "suspended", body)} /> : null;
  return { actionsOf, notice, dialog, busyId };
}

// A table while there is room for its columns. In a narrower container each
// row becomes a card: the header row is hidden and each cell shows its column
// name from data-label.
const stacked = "@max-[62rem]:block";
const stackedCell = `${stacked} @max-[62rem]:grid @max-[62rem]:grid-cols-[6rem_minmax(0,1fr)] @max-[62rem]:items-center @max-[62rem]:gap-x-3 @max-[62rem]:px-0 @max-[62rem]:py-1 @max-[62rem]:before:content-[attr(data-label)] @max-[62rem]:before:text-muted-foreground`;

// The Certificate column says "No certificate", not "yet", while
// certificates are not set up on this server (certificatesOffOn, the rule
// Home and Domains and SSL use).
function SiteTable({ sites, column, actionsOf, busyId, moves }: { sites: Website[]; column: CustomerColumn | undefined; actionsOf: (site: Website) => MenuAction[]; busyId?: string; moves: ReadonlyMap<string, RowMark> }) {
  const certificatesOff = certificatesOffOn(sites);
  const now = new Date();
  return <div className={`${panel} @container`}>
    {/* Focusable so a keyboard can scroll it if the table is ever wider than the panel. */}
    <div className="overflow-x-auto p-2 @max-[62rem]:p-3" role="region" aria-label="Your websites" tabIndex={0}>
      <table className={`w-full caption-bottom text-sm ${stacked}`} data-testid="websites-table">
        <caption className="sr-only">Your websites, newest first</caption>
        <TableHeader className="@max-[62rem]:hidden">
          <TableRow className="hover:bg-transparent">
            <TableHead scope="col">Website</TableHead>
            {column && <TableHead scope="col">Customer</TableHead>}
            <TableHead scope="col">Status</TableHead>
            <TableHead scope="col">Certificate</TableHead>
            <TableHead scope="col">PHP</TableHead>
            <TableHead scope="col">Type</TableHead>
            <TableHead scope="col">Disk</TableHead>
            <TableHead scope="col" className="text-end"><span className="sr-only">Actions</span></TableHead>
          </TableRow>
        </TableHeader>
        <tbody className={`${stacked} @max-[62rem]:flex @max-[62rem]:flex-col @max-[62rem]:gap-3`}>
          {sites.map((site) => <TableRow key={site.account_id} data-testid="website-row" data-domain={site.domain} data-account-id={site.account_id} aria-busy={busyId === site.account_id || undefined}
            className={`${stacked} @max-[62rem]:relative @max-[62rem]:rounded-lg @max-[62rem]:border @max-[62rem]:border-border @max-[62rem]:p-3 @max-[62rem]:hover:bg-transparent`}>
            {/* In the table the name keeps room for about 18 letters (24 once the panel is wider), so the
                Customer column does not squeeze a short domain onto two lines. */}
            <th scope="row" className={`px-3 py-2 text-start align-middle font-medium text-foreground @min-[62rem]:min-w-40 @min-[66rem]:min-w-52 ${stacked} @max-[62rem]:px-0 @max-[62rem]:pt-0 @max-[62rem]:pe-10 @max-[62rem]:pb-2`}>
              <Link to="/websites/sites/$accountId" params={{ accountId: site.account_id }} className="wrap-anywhere text-primary underline-offset-4 hover:underline" translate="no" data-testid="website-name-link">{site.domain}</Link>
              <OtherDomains site={site} />
            </th>
            {/* Straight after the name, so a stacked row (a phone) shows the customer under it. */}
            {column && <TableCell data-label="Customer" className={`${stackedCell} whitespace-normal`} data-testid="website-customer"
              data-customers={column.state === "ready" ? customerLabel(column.whose.get(site.account_id) ?? []) : column.state}><CustomerCell site={site} column={column} /></TableCell>}
            <TableCell data-label="Status" className={`${stackedCell} whitespace-normal`}>
              <span className="flex min-w-0 flex-col gap-1">
                <StatusBadge state={site.state} />
                {/* Which website is at its limit, without opening each. */}
                {site.at_limit?.cpu && <span data-testid="website-at-cpu-limit"><StatusLight fact={{ tone: "attention", text: "At its CPU limit in the last hour" }} /></span>}
                {site.at_limit?.memory && <span data-testid="website-at-memory-limit"><StatusLight fact={{ tone: "attention", text: "Out of memory in the last hour" }} /></span>}
                {site.at_limit?.server_memory && <span data-testid="website-server-out-of-memory"><StatusLight fact={{ tone: "attention", text: "Server ran out of memory in the last hour" }} /></span>}
                {/* The reason under the status, held to the column's width so the table does not grow. */}
                {site.state === "suspended" && site.suspension?.reason && <SuspensionReason reason={site.suspension.reason} className="text-xs text-muted-foreground @min-[62rem]:max-w-56" testId="website-suspension-reason" />}
                {moves.has(site.account_id) && <RowMove line={moves.get(site.account_id)!} domain={site.domain} />}
              </span>
            </TableCell>
            <TableCell data-label="Certificate" className={`${stackedCell} whitespace-normal`} data-testid="website-https" data-https={site.https.on ? "on" : "off"}>
              {site.state === "partly_deleted" ? <span className="text-muted-foreground">None</span> : <StatusLight fact={certificateFact(site.https, now, certificatesOff)} />}
            </TableCell>
            <TableCell data-label="PHP" className={`${stackedCell} tabular-nums`} data-testid="website-php">{site.php_version || <span className="text-muted-foreground">Not reported</span>}</TableCell>
            <TableCell data-label="Type" className={stackedCell} data-testid="website-type">{site.kind === "php" ? "PHP website" : site.app ? site.app.name
              : <span>WordPress <span className="text-muted-foreground tabular-nums" data-testid="website-wordpress">{site.wordpress_version}</span></span>}</TableCell>
            <TableCell data-label="Disk" className={`${stackedCell} whitespace-normal`} data-testid="website-usage">{site.usage
              ? <span className="flex flex-col gap-1" title={`Traffic: ${trafficText(site.usage)}`}><DiskMeter usage={site.usage} /></span>
              : <span className="text-muted-foreground">Not reported</span>}</TableCell>
            <TableCell className={`text-end ${stacked} @max-[62rem]:absolute @max-[62rem]:end-2 @max-[62rem]:top-2 @max-[62rem]:p-0`}>
              <ActionMenu label={`Actions for ${site.domain}`} testId="website-actions" actions={actionsOf(site)} />
            </TableCell>
          </TableRow>)}
        </tbody>
      </table>
    </div>
  </div>;
}

// ---- The website's Settings ---------------------------------------------------

// Suspending takes the website offline at once, so it asks first; Resume
// undoes it. It is not the same as turning a customer's sign-in off, and
// the dialog says which this is. The website's Settings and the Websites
// list's row menu ask the same question with this one dialog. It asks for
// the reason the customer reads (optional); with current set it is "Change
// the reason" of a suspended website instead, which applies the suspension
// again with the new reason, and an emptied field removes it. The field
// says what is wrong before anything is sent; onConfirm gets what to send
// (reasonBody in lib/suspend-reason).
export function SuspendDialog({ open, onOpenChange, domain, onConfirm, current }: { open: boolean; onOpenChange: (open: boolean) => void; domain: string; onConfirm: (body: { reason?: string }) => void; current?: string }) {
  const { viewer } = useShell();
  const ids = useId();
  const changing = current !== undefined;
  const [reason, setReason] = useState("");
  const fieldRef = useRef<HTMLInputElement>(null);
  // Each opening starts from the reason the website has now.
  useEffect(() => { if (open) setReason(current ?? ""); }, [open, current]);
  // Over the limit, a line break or a control character shows at once,
  // before anything is sent; the count is always there.
  const problem = reasonProblem(reason);
  const shown = problem;
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (problem) { fieldRef.current?.focus(); return; }
    onOpenChange(false);
    onConfirm(reasonBody(reason, changing));
  };
  return <Dialog open={open} onOpenChange={onOpenChange}>
    <DialogContent className="sm:max-w-md" showCloseButton={false} initialFocus={fieldRef} data-testid="suspend-website-dialog" data-mode={changing ? "change" : "suspend"}>
      <form className="contents" onSubmit={submit} noValidate>
        <DialogHeader>
          <DialogTitle className="wrap-anywhere leading-snug">{changing ? <>Change the reason for <bdi translate="no">{domain}</bdi></> : <>Suspend <bdi translate="no">{domain}</bdi>?</>}</DialogTitle>
          <DialogDescription className="text-start">{changing
            ? "The website stays suspended. Its customer sees the new reason at once."
            : "Visitors see an error page at once. Its PHP, cron jobs and open SFTP sessions stop, and its hosting account cannot sign in. Nothing is deleted; Resume brings it back."}</DialogDescription>
        </DialogHeader>
        <Field data-invalid={shown ? true : undefined} className="min-w-0">
          <FieldLabel htmlFor={`${ids}-reason`}>{reasonLabel}</FieldLabel>
          <Input id={`${ids}-reason`} ref={fieldRef} type="text" dir="auto" autoComplete="off" enterKeyHint="done" value={reason} onChange={(event) => setReason(event.target.value)}
            aria-invalid={shown ? true : undefined} aria-describedby={`${ids}-reason-hint ${ids}-reason-count${shown ? ` ${ids}-reason-error` : ""}`} data-testid="suspend-reason" />
          <FieldDescription id={`${ids}-reason-hint`} className="wrap-anywhere">{changing ? changeReasonHint : reasonHint}</FieldDescription>
          <div id={`${ids}-reason-count`} className="text-xs text-muted-foreground tabular-nums" data-testid="suspend-reason-count">{reasonCount(reason)}</div>
          {shown && <FieldError id={`${ids}-reason-error`} className="wrap-anywhere" data-testid="suspend-reason-error">{shown}</FieldError>}
        </Field>
        {!changing && <div className="text-sm text-muted-foreground" data-testid="suspend-login-note">
          A customer login that can open this website keeps working: the customer can still sign in to the panel and read or download the files, but not change them.
          {!viewer.restricted && viewer.can(customersRoute) && <> To stop the sign-in too, turn it off on <Link to="/customers" search={{ q: domain }} className="text-primary underline underline-offset-4 hover:decoration-2" data-testid="suspend-customers-link">Customers</Link>.</>}
        </div>}
        <DialogFooter>
          <DialogClose render={<Button type="button" variant="outline" />} data-testid="cancel-suspend">{changing ? "Keep the reason" : "Keep it live"}</DialogClose>
          <Button type="submit" variant={changing ? "default" : "destructive"} aria-disabled={problem ? true : undefined} data-testid="confirm-suspend">{changing ? "Save the reason" : "Suspend website"}</Button>
        </DialogFooter>
      </form>
    </DialogContent>
  </Dialog>;
}

// The answer's warning when a state change was made but not all that goes
// with it: a suspension's reason could not be kept, or the website's
// mailboxes do not follow yet. The text says which; a warning mark, not the
// done mark.
export function ReasonWarning({ text, testId }: { text: string; testId: string }) {
  return <Alert variant="warning" role="alert" data-testid={testId}>
    <TriangleAlert aria-hidden="true" />
    <AlertTitle>The change was made, but not all of it</AlertTitle>
    <AlertDescription className="wrap-anywhere">{text}</AlertDescription>
  </Alert>;
}

// The websites' tabs import it from here.
export { BusyButton };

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

// A suspended website's row on Settings: since when, and the reason its
// customer reads, or that none was given.
function SuspendedState({ suspension }: { suspension?: WebsiteSuspension }) {
  return <span className="flex min-w-0 flex-col gap-1" data-testid="suspended-state">
    <span>{adminSuspendedState(suspension ? dateLabel(suspension.suspended_at) : undefined)}</span>
    {suspension?.reason
      ? <SuspensionReason reason={suspension.reason} className="text-foreground" testId="settings-suspension-reason" />
      : <span data-testid="settings-no-reason">{noReasonGiven}</span>}
    {suspension?.suspended_by && <span className="text-xs wrap-anywhere" data-testid="suspended-by">{suspendedBy(suspension.suspended_by)}</span>}
  </span>;
}

// The Settings tab: PHP version, PHP settings, Limits, then Suspend and Delete. The folder notice
// shows only when the website's folder was changed from inside the hosting
// account.
export function SiteActions(props: SiteActionsProps & { onPlanChanged?: SiteActionsProps["onChanged"] }) {
  const { site, onPatch, onReload, announcer } = props;
  const s = useSiteActions(props);
  const { viewer } = useShell();
  const hostName = useHostName();
  // Each part shows only when the viewer may use its route.
  const can = {
    folder: viewer.can("POST /api/v1/websites/sites/{account_id}/folder"),
    php: viewer.can("POST /api/v1/websites/sites/{account_id}/php"),
    // Installing a PHP version changes the server: admins only.
    install: viewer.can("POST /api/v1/websites/php-versions"),
    // The website's PHP settings: the admin changes them, a customer
    // those the admin allows.
    phpSettings: viewer.can(phpSettingsRoutes.read),
    // An app in a container takes the place of a PHP website's own files.
    container: site.kind === "php" && viewer.can(containerRoutes.read),
    // Limits are part of the hosting account's plan: admins only.
    limits: viewer.can("POST /api/v1/accounts/{id}/plan"),
    // Putting a website on a plan: admins only in the panel.
    plan: viewer.can(readPlansRoute) && viewer.can(setPlanRoute),
    state: viewer.can("POST /api/v1/websites/sites/{account_id}/state"),
    delete: viewer.can("POST /api/v1/websites/sites/{account_id}/delete"),
  };
  const ids = useId();
  const confirmRef = useRef<HTMLInputElement>(null);
  const [suspending, setSuspending] = useState(false);
  // The dialog to change the reason of the suspended website.
  const [changingReason, setChangingReason] = useState(false);
  const folderRef = useRef<HTMLDivElement>(null);
  // The button that was pressed is gone once the folder is used.
  useEffect(() => { if (s.last === "folder" && !s.folder) folderRef.current?.focus(); }, [s.last, s.folder]);
  const busy = Boolean(s.busy);
  // A PHP install belongs to the server, so it still applies after the account is gone.
  const notice = (name: SiteAction) => s.partly && name !== "install" ? "" : s.said(name);
  const outcome = (name: SiteAction) => <Outcome text={notice(name)} testId="site-action-outcome" />;
  const failed = (name: SiteAction) => {
    const problem = s.failed(name);
    return problem ? <ProblemAlert problem={problem} testId="site-action-problem" retryLabel="Reload this website" onRetry={() => { s.reset(); onReload(); }} /> : null;
  };
  const sectionClass = `${panel} flex flex-col p-4 md:p-6`;
  const canChangeState = site.state === "active" || s.suspended;

  return <>
    {can.folder && (s.folder || notice("folder")) && <section className={`${sectionClass} gap-3`} data-busy={s.busy ?? ""}>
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

    {can.phpSettings && !s.partly && <PhpSettingsSection site={site} onChanged={({ revision }) => onPatch({ revision })} onReload={onReload} announcer={announcer} />}

    {can.container && !s.partly && <ContainerSection site={site} announcer={announcer} />}

    {can.plan && !s.partly && <PlanSection site={site} onChanged={props.onPlanChanged ?? props.onChanged} onReload={onReload} announcer={announcer} />}

    {/* Discard the account's open form and its outcome when only the database remains.
        New limits can part the website from its plan, or bring it back, and only the
        server compares them: the website is read again. */}
    {can.limits && <LimitsSection key={s.partly ? "deleted" : "account"} site={site} onChanged={({ revision, limits }) => { onPatch({ revision, limits }); if (site.plan) onReload(); }} onReload={onReload} announcer={announcer} />}

    {(can.state || can.delete) && <section className={`${sectionClass} divide-y divide-border`} aria-label={can.state && can.delete ? "Suspend or delete" : can.state ? "Suspend" : "Delete"} data-testid="site-manage" data-busy={s.busy ?? ""}>
      {can.state && <div data-testid="site-action-state">
        <SettingRow title={s.suspended ? "Resume website" : "Suspend website"} state={s.suspended ? <SuspendedState suspension={site.suspension} />
          : canChangeState ? "Visitors see an error page. Nothing is deleted."
          : s.partly ? "The hosting account is already deleted."
          : viewer.restricted ? `The hosting account needs a check first. ${onlyYourHostCan("check it", hostName)}`
          : <span className="flex flex-col gap-1" data-testid="state-needs-check">
            <span>The hosting account needs a check first. Until then it cannot be suspended or resumed.</span>
            {/* The service's name and its log stay under Technical details. */}
            <details>
              <summary className="w-fit cursor-pointer underline-offset-4 hover:text-foreground hover:underline">Technical details</summary>
              <span className="mt-1 block">The Panel helper logs the step that needs a check. On the server: <code translate="no" className="font-mono text-xs wrap-anywhere">journalctl -u sifruno-broker</code></span>
            </details>
          </span>}>
          {canChangeState && <BusyButton variant="outline" busy={s.busy === "state"} busyLabel={s.suspended ? "Resuming…" : "Suspending…"} disabled={busy} onClick={s.suspended ? () => s.toggleState() : () => setSuspending(true)} data-testid="change-state">
            {s.suspended ? "Resume website" : "Suspend website"}
          </BusyButton>}
          {s.suspended && <BusyButton variant="outline" busy={s.busy === "reason"} busyLabel="Saving the reason…" disabled={busy} onClick={() => setChangingReason(true)} data-testid="change-reason">Change the reason</BusyButton>}
          {s.suspended && <BusyButton variant="ghost" busy={s.busy === "resuspend"} busyLabel="Applying…" disabled={busy} title="For a suspended website that still answers visitors" onClick={s.reapplySuspension} data-testid="reapply-suspension">Apply suspension again</BusyButton>}
        </SettingRow>
        <div className="flex flex-col gap-3 pb-4 empty:hidden">
          {outcome("state")}{failed("state")}{outcome("reason")}{failed("reason")}{outcome("resuspend")}{failed("resuspend")}
          {site.suspension_warning && !busy && <ReasonWarning text={site.suspension_warning} testId="site-action-warning" />}
        </div>
      </div>}
      {can.delete && <div data-testid="site-action-delete">
        <SettingRow title="Delete website" state={<span data-testid="delete-website-hint">{s.partly ? "Its database is still on this server. Delete again to remove it." : "Removes its files, its database and its hosting account. Cannot be undone."}</span>}>
          <Button variant="destructive" disabled={busy} onClick={() => s.setDialog(true)} data-testid="delete-website">Delete website…</Button>
        </SettingRow>
      </div>}

      <SuspendDialog open={suspending} onOpenChange={setSuspending} domain={site.domain} onConfirm={s.toggleState} />
      <SuspendDialog open={changingReason} onOpenChange={setChangingReason} domain={site.domain} current={site.suspension?.reason ?? ""} onConfirm={s.changeReason} />

      {can.delete && <DeleteWebsite site={site} s={s} confirmRef={confirmRef} />}
    </section>}
  </>;
}
