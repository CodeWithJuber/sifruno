import { Fragment, useCallback, useEffect, useId, useMemo, useRef, useState } from "react";
import type { FormEvent, MouseEvent, ReactNode } from "react";
import { Link, useNavigate, useRouterState } from "@tanstack/react-router";
import { cn } from "cn";
import { ArrowRightLeft, CircleCheck, ExternalLink, LoaderCircle, Plus, Search, StickyNote, TriangleAlert } from "lucide-react";
import { Disclosure } from "@/components/disclosure";
import { PageActions } from "@/components/page-actions";
import { ProblemAlert } from "@/components/problem-alert";
import { RowGroup, RowItem, RowLink, RowMenu, RowSeparator } from "@/components/row-menu";
import { SettingRow, SettingRows } from "@/components/setting-row";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button, buttonVariants } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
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
import { trafficUse } from "@/lib/site-tools-api";
import { copyLines } from "@/lib/test-copy";
import { listWebsites, phpEndNote, phpLabel, setWebsiteState } from "@/lib/websites-api";
import { getWebsiteJob, WordPressApiError } from "@/lib/wordpress-api";
import { phpSettingsRoutes } from "@/lib/php-settings-api";
import { containerRoutes } from "@/lib/website-container";
import type { Website, WebsiteNote, WebsiteSuspension } from "@/lib/websites-api";
import { noNote, noteChanged, noteNotKnown, notePreview, noteSaved, notesNotKnown, withNote } from "@/lib/website-note";
import {
  certificateFact, customerNames, filterWebsites, noWebsiteFilter, searchFromRows, sortWebsites, stateFact, websitePlanOptions, websiteFilterActive, websiteFilterWords,
  websiteListFilter, websiteListSearch, websitesCaption, websitesCountText, websiteSortOptions, websiteStatusOptions,
} from "@/lib/website-view";
import type { Fact, Tone, WebsiteCustomerFilter, WebsiteListFilter, WebsiteSort, WebsiteStatusFilter } from "@/lib/website-view";
import { replaceRow, rowEntries, rowProblemWhat, stateDone, stateFailed, viewAsFailed } from "@/lib/website-rows";
import type { RowAccess, RowCustomers, RowEntry } from "@/lib/website-rows";
import { canTick, tickedOf, tickShown } from "@/lib/several-websites";
import { contactHost, nextStepFor, onlyYourHostCan } from "@/lib/your-host";
import { useRecentMoves } from "@/move/MoveHistory";
import { useShell } from "@/shell/context";
import { useWordPressAdminClick } from "@/shell/use-wordpress-admin";
import { DiskRow, LimitsRow } from "@/websites/LimitsSection";
import { PlanRow } from "@/websites/PlanSection";
import { readPlansRoute, setPlanRoute } from "@/lib/plans-api";
import { ContainerSection } from "@/websites/ContainerSection";
import { PhpSettingsRows } from "@/websites/PhpSettingsSection";
import { BusyButton } from "@/websites/busy-button";
import { DeleteWebsite } from "@/websites/DeleteWebsite";
import { MakeButton, OwnJobs, useMaking } from "@/websites/MakeWebsites";
import { NoteDialog, noteRoute, NoteText } from "@/websites/NoteDialog";
import { DownloadList, TickBox, useSeveral } from "@/websites/SeveralWebsites";
import type { Several } from "@/websites/SeveralWebsites";
import { useSiteActions } from "@/websites/use-site-actions";
import type { SiteAction, SiteActionsProps } from "@/websites/use-site-actions";
import { problemFrom, useAnnouncer, useChange, useHostName, useRead } from "@/websites/state";
import type { Problem } from "@/websites/state";
import { DiskMeter } from "./SiteTools";
// The busy ring a working button shows, as on the wizard's screens.
import "./new-website.css";
import { useLanguage } from "@/hooks/use-language";
import { t, tn } from "@/lib/i18n";

// A sentence kept as data; it is translated where it is drawn.
const msg = <Text extends string>(text: Text): Text => text;

// Websites: the list of WordPress and PHP websites, and the parts a
// website's page (WebsiteLayout) shares with it: status lights, the row
// action menu, problems and the Settings page's actions. Sizes, colours and
// corners are the design system's (docs/design-system.md).

export { problemFrom, useRead };
export type { Problem };

export const panel = "rounded-lg border border-border bg-card";
// A link drawn as a button. cn() merges the variant's classes the way the
// Button component does, so a class passed here wins over the variant's.
export const linkButton = (variant: "default" | "secondary" | "outline" | "ghost", className = "", size: "sm" | "default" = "default") =>
  cn(buttonVariants({ variant, size, className }));

// ---- Shared parts -------------------------------------------------------------

// A change that worked: one line with a check, where the change was made.
export function Outcome({ text, testId }: { text: string; testId: string }) {
  if (!text) return null;
  return <div className="flex items-start gap-2 text-sm text-foreground" data-testid={testId}><CircleCheck className="size-4 shrink-0 translate-y-0.5 text-success" aria-hidden="true" />{text}</div>;
}

const tones: Record<Tone, StatusTone> = { ok: "success", attention: "warning", problem: "danger", neutral: "neutral" };

// A Fact as the panel's status light (components/ui/status-light), with
// the time of the event it reports after it, isolated so a
// right-to-left page does not reorder it. The light's own `at` means
// "checked at", which is not what a backup's time is.
export function StatusLight({ fact, testId, className = "" }: { fact: Pick<Fact, "tone" | "text" | "when">; testId?: string; className?: string }) {
  return <span className={cn("inline-flex min-w-0 flex-wrap items-baseline gap-x-1", className)} data-testid={testId} data-tone={fact.tone}>
    <SharedStatusLight tone={tones[fact.tone]} label={t(fact.text)} />
    {fact.when && <bdi className="whitespace-nowrap text-muted-foreground tabular-nums">{fact.when}</bdi>}
  </span>;
}

// The website's state, as the list and the page's header show it.
export function StatusBadge({ state }: { state: string }) {
  useLanguage();
  return <span data-testid="website-status" data-state={state}><StatusLight fact={stateFact(state)} /></span>;
}

// The admin's reason for a suspension (websites/SuspensionReason.tsx),
// passed on to the screens that took it from here.
export { SuspensionReason };

// External links name the website, so each is distinct for a screen reader,
// and say that they open a new tab. onClick: what a press does instead
// (useWordPressAdminClick).
export function SiteLink({ href, label, domain, variant, testId, size = "default", onClick }: { href: string; label: string; domain: string; variant: "default" | "outline" | "ghost"; testId: string; size?: "sm" | "default"; onClick?: (event: MouseEvent) => void }) {
  return <a href={href} target="_blank" rel="noopener noreferrer" className={linkButton(variant, "", size)} onClick={onClick} data-testid={testId}>
    {label}<span className="sr-only"> {domain} {t("(opens in a new tab)")}</span><ExternalLink data-icon="inline-end" className="rtl:-scale-x-100" aria-hidden="true" />
  </a>;
}

// One row's actions behind one button, so a list shows one control a row.
// An item opens a page of the panel (to, with params), opens an address in a
// new tab (href) or runs an action (onClick). instead: what a press on a link
// does in its place (WordPress admin, signed in).
// group: the heading an item sits under; consecutive items of a group are
// drawn together, and a menu of more than one group names each and puts a
// line between them. disabled: shown, but cannot be chosen (a change on
// its way).
export interface MenuAction { label: string; to?: string; params?: Record<string, string>; search?: Record<string, string | number>; href?: string; instead?: (event: MouseEvent) => void; onClick?: () => void; danger?: boolean; testId?: string; group?: string; disabled?: boolean }

export function ActionMenu({ label, actions, testId }: { label: string; actions: MenuAction[]; testId?: string }) {
  const navigate = useNavigate();
  const groups: { label?: string; actions: MenuAction[] }[] = [];
  if (actions.length === 0) return null;
  for (const action of actions) {
    const last = groups[groups.length - 1];
    if (last && last.label === action.group) last.actions.push(action); else groups.push({ label: action.group, actions: [action] });
  }
  const items = (list: MenuAction[]) => list.map((action) => action.href
    ? <RowLink key={action.label} href={action.href} onClick={action.instead} testId={action.testId}>{action.label}</RowLink>
    : <RowItem key={action.label} danger={action.danger} disabled={action.disabled} testId={action.testId}
      onClick={() => { if (action.to) void navigate({ to: action.to, params: action.params, search: action.search }); else action.onClick?.(); }}>{action.label}</RowItem>);
  return <RowMenu label={label} testId={testId}>
    {groups.length > 1 ? groups.map((group, index) => <Fragment key={`${index}-${group.label ?? ""}`}>
      {index > 0 && <RowSeparator />}
      <RowGroup label={group.label}>{items(group.actions)}</RowGroup>
    </Fragment>) : items(actions)}
  </RowMenu>;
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
    // The list this change was made on. A change that waited while the person
    // opened another page must not land in that page's address.
    const from = latest.current.pathname;
    const send = () => {
      const { navigate: go, pathname: now, write: toSearch } = latest.current;
      if (now !== from) return;
      void go({ to: from, search: (prev: Record<string, unknown>) => ({ ...prev, ...toSearch(next) }), replace: true, resetScroll: false });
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
  useLanguage();
  const { viewer } = useShell();
  const { data: sites, problem, loading, retry, replace } = useRead("websites", (signal) => listWebsites({ signal }), t("Your websites could not be loaded."));
  // A customer's login cannot make websites, so it is not offered. A reseller
  // makes some where an admin lets it, up to a number, and sees those being
  // made for it.
  const canCreate = makesWebsites(viewer.session);
  const maker = canCreate && viewer.restricted;
  const making = useMaking(maker, retry);
  const canMove = viewer.can("POST /api/v1/websites/migrations/whm");
  // Only an admin's own session may read the customer logins. A customer,
  // and an admin viewing as one, never asks for them and has no Customer
  // column or filter.
  const showCustomers = !viewer.restricted && viewer.can(customersRoute);
  const customers = useRead(undefined, (signal) => listCustomers({ signal }), t("The customer logins could not be loaded."), showCustomers);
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
  const shown = sites ? sortWebsites(filterWebsites(sites, filter, whose), filter.sort) : [];
  const clear = () => setFilter({ ...noWebsiteFilter, sort: asked.sort });
  const many = Boolean(sites && sites.length >= searchFromRows);
  const several = useSeveral(sites, shown, replace, retry);
  const empty = sites?.length === 0;
  return <div className="flex w-full flex-col gap-4" data-testid="websites-page">
    {(canMove || canCreate) && !empty && <PageActions>
      {canMove && <Link to="/websites/move" className={linkButton("outline")} data-testid="move-website-link">{t("Move a website here")}</Link>}
      {maker ? <MakeButton allowance={making.allowance} failed={making.failed} /> : canCreate && <Link to="/websites/new" className={linkButton("default")} data-testid="new-website-link"><Plus aria-hidden="true" />{t("New website")}</Link>}
    </PageActions>}
    <OwnJobs lines={making.lines} />
    {sites && (many || websiteFilterActive(asked)) && <ListFilter asked={asked} column={column} plans={websitePlanOptions(sites, asked.plan)} onChange={setFilter} onClear={clear} />}
    {/* How many are listed: seen while a search or a filter hides some. */}
    <div className={active && shown.length > 0 && !waiting ? "text-sm text-muted-foreground tabular-nums" : "sr-only"} role="status" data-testid="websites-count">
      {sites ? websitesCountText(shown.length, sites.length, active && !waiting, t) : ""}
    </div>
    {problem && (sites
      ? <ProblemAlert problem={{ ...problem, next: `${problem.next} ${t("The list is from the last successful read.")}` }} onRetry={retry} testId="websites-problem" />
      : <ProblemAlert problem={problem} onRetry={retry} testId="websites-problem" />)}
    {showCustomers && customers.problem && sites && sites.length > 0 && <ProblemAlert testId="website-customers-problem" onRetry={customers.retry} problem={{
      ...customers.problem,
      what: t("The customers of these websites could not be read."),
      next: `${customers.problem.next} ${whose ? t("The Customer column is from the last successful read.") : asked.customer === "none" ? t("Every website is still listed, so the No customer filter is not applied.") : t("Every website is still listed.")}`,
    }} />}
    {readsMoves && sites && moves.problem && <ProblemAlert testId="website-moves-problem" problem={movesReadProblem(moves.problem)} onRetry={moves.retry} retrying={moves.loading} />}
    {sites?.some((site) => site.note_unknown) && <p className="flex items-start gap-2 text-sm text-foreground" role="status" data-testid="websites-notes-unknown"><TriangleAlert className="mt-0.5 size-4 shrink-0 text-warning" aria-hidden="true" /><span className="min-w-0 wrap-anywhere">{notesNotKnown}</span></p>}
    {into.arriving.map((line) => <ArrivingMove key={line.id} line={line} />)}
    {(!sites && loading || sites && waiting) && <ListLoading />}
    {sites && sites.length === 0 && <NoWebsites canCreate={canCreate} canMove={canMove} restricted={viewer.restricted} make={maker ? <MakeButton allowance={making.allowance} failed={making.failed} /> : undefined} />}
    {sites && sites.length > 0 && !waiting && shown.length === 0 && <NoMatch filter={filter} total={sites.length} onClear={clear} />}
    {rows.notice}
    {several.notice}
    {sites && !waiting && shown.length > 0 && <SiteTable sites={shown} sort={filter.sort} query={filter.query} column={column} actionsOf={rows.actionsOf} busyId={rows.busyId} moves={into.rows} several={several.offered && many ? several : undefined} />}
    {many && several.bar}
    {many && !waiting && shown.length > 0 && <DownloadList sites={shown} customers={!column ? "none" : whose ?? "unknown"} />}
    {rows.dialog}
  </div>;
}

// The search box, the filters and the order. The Customer filter is the admin's; while
// the customers could not be read it cannot be answered, and the problem
// above the list says so. plans: none when the list has no two to tell apart.
function ListFilter({ asked, column, plans, onChange, onClear }: { asked: WebsiteListFilter; column: CustomerColumn | undefined; plans: readonly { value: string; label: string }[]; onChange: (next: WebsiteListFilter, typing?: boolean) => void; onClear: () => void }) {
  useLanguage();
  return <div className="flex flex-wrap items-center gap-2" role="search" aria-label={t("Find a website")} data-testid="websites-filter">
    <div className="relative min-w-0 grow basis-64">
      <Search className="pointer-events-none absolute start-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
      <Input type="search" name="website-search" autoComplete="off" autoCapitalize="none" spellCheck={false} maxLength={100} className="ps-9"
        aria-label={column ? t("Search websites by domain, hosting account, customer or note") : t("Search websites by domain")} placeholder={column ? t("Domain, account, customer or note…") : t("Domain…")}
        value={asked.query} onChange={(event) => onChange({ ...asked, query: event.target.value }, true)} data-testid="websites-search" />
    </div>
    <NativeSelect aria-label={t("Status")} value={asked.status} onChange={(event) => onChange({ ...asked, status: event.target.value as WebsiteStatusFilter })} data-testid="websites-status-filter">
      {websiteStatusOptions.map((option) => <NativeSelectOption key={option.value} value={option.value}>{t(option.label)}</NativeSelectOption>)}
    </NativeSelect>
    {column && <NativeSelect aria-label={t("Customer")} value={asked.customer} disabled={column.state === "failed"} onChange={(event) => onChange({ ...asked, customer: event.target.value as WebsiteCustomerFilter })} data-testid="websites-customer-filter">
      <NativeSelectOption value="any">{t("Any customer")}</NativeSelectOption>
      <NativeSelectOption value="none">{t("No customer")}</NativeSelectOption>
    </NativeSelect>}
    {plans.length > 0 && <NativeSelect aria-label={t("Plan")} className="max-w-full" value={plans.find((option) => option.value.toLowerCase() === asked.plan.toLowerCase())?.value ?? ""} onChange={(event) => onChange({ ...asked, plan: event.target.value })} data-testid="websites-plan-filter">
      {plans.map((option) => <NativeSelectOption key={option.value} value={option.value}>{option.label === "Any plan" || option.label === "Custom, no plan" ? t(option.label) : option.label}</NativeSelectOption>)}
    </NativeSelect>}
    <NativeSelect aria-label={t("Order")} value={asked.sort} onChange={(event) => onChange({ ...asked, sort: event.target.value as WebsiteSort })} data-testid="websites-sort">
      {websiteSortOptions.map((option) => <NativeSelectOption key={option.value} value={option.value}>{t(option.label)}</NativeSelectOption>)}
    </NativeSelect>
    {websiteFilterActive(asked) && <Button type="button" variant="ghost" onClick={onClear} data-testid="websites-clear">{t("Clear")}</Button>}
  </div>;
}

// A placeholder in the list's shape. Not a live region: "loading" is not
// worth announcing; the busy region and its hidden text say it.
function ListLoading() {
  useLanguage();
  return <div className={`${panel} flex flex-col gap-3 p-4`} aria-busy="true" data-testid="websites-loading">
    <span className="sr-only">{t("Loading websites")}</span>
    {[0, 1, 2].map((row) => <Skeleton key={row} className="h-10 w-full" />)}
  </div>;
}

// make: a reseller's button, or its limit, in place of an admin's button.
function NoWebsites({ canCreate, canMove, restricted, make }: { canCreate: boolean; canMove: boolean; restricted: boolean; make?: ReactNode }) {
  useLanguage();
  const hostName = useHostName();
  return <Empty className={panel} data-testid="websites-empty">
    <EmptyHeader>
      <EmptyTitle level={2}>{t("No websites yet")}</EmptyTitle>
      <EmptyDescription>{make ? t("Create a WordPress, PHP or app website, for yourself or for one of your customers.")
        : canCreate ? t("Create a WordPress, PHP or app website, or move one here.")
        : nextStepFor(restricted, t("This sign-in cannot create websites."), hostName ? `${t("Only {name} (your host) can add a website to your login.", { name: hostName })} ${t("Contact {name} (your host).", { name: hostName })}` : `${t("Only your host can add a website to your login.")} ${t("Contact your host.")}`)}</EmptyDescription>
    </EmptyHeader>
    {(canCreate || canMove) && <EmptyContent className="flex-row flex-wrap gap-2">
      {make ?? (canCreate && <Link to="/websites/new" className={linkButton("default")} data-testid="new-website-link"><Plus aria-hidden="true" />{t("New website")}</Link>)}
      {canMove && <Link to="/websites/move" className={linkButton("outline")} data-testid="empty-move-website">{t("Move a website here")}</Link>}
    </EmptyContent>}
  </Empty>;
}

// The search and filters left nothing. It says what was asked, that the
// websites are still there, and offers the way back.
function NoMatch({ filter, total, onClear }: { filter: WebsiteListFilter; total: number; onClear: () => void }) {
  useLanguage();
  return <Empty className={panel} data-testid="websites-no-match">
    <EmptyHeader>
      <EmptyTitle level={2}>{t("No website matches")}</EmptyTitle>
      <EmptyDescription className="wrap-anywhere">{total === 1 ? t("The only website does not match {what}.", { what: websiteFilterWords(filter, t) }) : t("None of the {n} websites matches {what}.", { n: total, what: websiteFilterWords(filter, t) })}</EmptyDescription>
    </EmptyHeader>
    <EmptyContent><Button type="button" variant="outline" onClick={onClear} data-testid="websites-clear-empty">{t("Clear search and filters")}</Button></EmptyContent>
  </Empty>;
}

// Who can open the website: each customer login as a link to it on the
// Customers screen, or "No customer" in plain words. More than two names
// are counted; that link shows them all there.
function CustomerCell({ site, column }: { site: Website; column: CustomerColumn }) {
  useLanguage();
  // A name stays in one piece unless it is longer than the column can spare.
  const link = "inline-block max-w-40 align-bottom break-words text-primary underline-offset-4 hover:underline";
  const plain = "whitespace-nowrap text-muted-foreground";
  if (column.state === "reading") return <span className={plain}>{t("Reading…")}</span>;
  if (column.state === "failed") return <span className={plain}>{t("Could not be read")}</span>;
  const names = column.whose.get(site.account_id) ?? [];
  if (names.length === 0) return <span className={plain}>{t("No customer")}</span>;
  const { shown, more } = customerNames(names);
  return <span className="bidi-page">
    {shown.map((name, index) => <span key={name}>{index > 0 && ` ${t("and")} `}<Link to="/customers" search={{ q: name }} className={link} translate="no" data-testid="website-customer-link"><bdi>{name}</bdi><span className="sr-only">, {t("customer of {domain}", { domain: site.domain })}</span></Link></span>)}
    {more > 0 && <> {t("and")} <Link to="/customers" search={{ q: site.domain }} className={`${link} whitespace-nowrap`} data-testid="website-customer-more">{t("{n} more", { n: more })}<span className="sr-only">: {site.domain}</span></Link></>}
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
    <Link to="/websites/move/$jobId" params={{ jobId: line.id }} className="font-medium text-primary underline-offset-4 hover:underline" data-testid="website-move-arriving-link">
      {t("Open the move")}<span className="sr-only">: {line.title}</span>
    </Link>
  </div>;
}

// Under a row's status: the website is being moved in, and the link to its move.
function RowMove({ line, domain }: { line: RowMark; domain: string }) {
  return <span className="flex min-w-0 flex-col gap-0.5 text-xs @min-[42rem]:max-w-56" data-testid="website-move" data-state={line.state}>
    <span className="flex min-w-0 items-start gap-1.5">
      <ArrowRightLeft className="mt-0.5 size-3 shrink-0 text-primary" aria-hidden="true" />
      <span className="min-w-0 wrap-anywhere text-foreground" data-testid="website-move-text">{rowMoveText(line)}</span>
    </span>
    <Link to="/websites/move/$jobId" params={{ jobId: line.id }} className="w-fit text-primary underline underline-offset-4 hover:decoration-2" data-testid="website-move-link">
      {t("Open the move")}<span className="sr-only">: {domain}</span>
    </Link>
  </span>;
}

// The website's other domains and redirects under its name, when it has any.
function OtherDomains({ site }: { site: Website }) {
  if (site.aliases.length === 0 && site.redirect_count === 0) return null;
  const parts = [
    ...(site.aliases.length ? [t("Also {domains}", { domains: site.aliases.map((alias) => alias.name).join(", ") })] : []),
    ...(site.redirect_count ? [tn(site.redirect_count, "1 redirect", "{n} redirects")] : []),
  ];
  return <span className="bidi-page mt-1 block text-xs font-normal wrap-anywhere text-muted-foreground" data-testid="website-other-domains">{parts.join(" · ")}</span>;
}

// The admin's own note of the website, under its name: as much of it as a
// list has room for. The row's menu has the whole of it, to read and change.
function RowNote({ note, query }: { note: WebsiteNote; query: string }) {
  return <span className="mt-1 flex min-w-0 items-start gap-1.5 text-xs font-normal text-foreground @min-[42rem]:max-w-72" data-testid="website-note">
    <StickyNote className="mt-0.5 size-3 shrink-0 text-muted-foreground" aria-hidden="true" />
    <span className="min-w-0 wrap-anywhere"><span className="sr-only">{t("Note:")} </span><bdi dir="auto" data-testid="website-note-text">{notePreview(note.text, query)}</bdi></span>
  </span>;
}

// The admin's row actions (lib/website-rows.ts): view as the website's
// customer, give it a login, write a note of it, suspend after the Settings
// page's own question, resume. A change sends the row's revision; the server's answer becomes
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
  // The website whose note is open; it stays while the dialog closes.
  const [noting, setNoting] = useState<Website>();
  const [noteOpen, setNoteOpen] = useState(false);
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
    note: viewer.can(noteRoute),
  };
  const setState = (site: Website, state: "suspended" | "active", body: { reason?: string } = {}) => {
    setTarget({ id: site.account_id, domain: site.domain, state });
    setWarning("");
    void change.run("state", stateFailed(state, t), () => setWebsiteState(site, state, body), (next) => {
      replace(replaceRow(latest.current ?? [], next));
      setWarning(next.suspension_warning ?? "");
      return next.suspension_warning ? "" : stateDone(next.domain, next.state, next.suspension?.reason, t);
    });
  };
  const viewAs = (username: string, accountId: string) => void change.run("view-as", viewAsFailed(username, t), () => shell.viewAs(username, accountId), () => "");
  const busyId = change.busy === "state" ? target?.id : undefined;
  const wordPressClick = useWordPressAdminClick();
  const toAction = (site: Website, entry: RowEntry): MenuAction => {
    const groups = { Open: t("Open"), Customer: t("Customer"), Change: t("Change") };
    const base = { label: t(entry.label), group: entry.group && groups[entry.group], testId: entry.testId };
    if (entry.href) return { ...base, href: entry.href, instead: entry.id === "open-admin" ? wordPressClick(site, entry.href) : undefined };
    if (entry.to) return { ...base, to: entry.to, params: entry.params, search: entry.search };
    if (entry.viewAs) { const username = entry.viewAs; return { ...base, disabled: Boolean(change.busy), onClick: () => viewAs(username, site.account_id) }; }
    if (entry.note) return { ...base, onClick: () => { setNoting(site); setNoteOpen(true); } };
    const state = entry.state ?? "active";
    const busy = busyId === site.account_id;
    return { ...base, label: busy ? (state === "suspended" ? t("Suspending…") : t("Resuming…")) : t(entry.label), disabled: Boolean(change.busy),
      onClick: () => { if (state === "suspended") { setSuspending(site); setAsking(true); } else setState(site, state); } };
  };
  const actionsOf = (site: Website) => rowEntries(site, access, customers).map((entry) => toAction(site, entry));
  const failure = change.failed("state");
  const viewAsProblem = change.failed("view-as");
  const notice = <>
    <div className="sr-only" role="status" aria-live="polite" data-testid="row-action-announcer">{said}</div>
    {change.busy === "state" && target && <div className="text-sm text-muted-foreground" role="status" data-testid="row-action-busy">{target.state === "suspended" ? t("Suspending {domain}…", { domain: target.domain }) : t("Resuming {domain}…", { domain: target.domain })}</div>}
    <Outcome text={change.said("state")} testId="row-action-outcome" />
    {warning && change.busy !== "state" && <ReasonWarning text={warning} testId="row-action-warning" />}
    {failure && target && <ProblemAlert testId="row-action-problem" problem={{ ...failure, what: rowProblemWhat(failure.what, target.domain, target.state, t) }}
      retryLabel={msg("Read the list again")} onReload={() => { change.reset(); reread(); }} />}
    {viewAsProblem && <ProblemAlert testId="row-action-problem" problem={viewAsProblem} />}
  </>;
  const noteKept = (site: Website, note: WebsiteNote | undefined, saved: boolean) => {
    replace((latest.current ?? []).map((row) => row.account_id === site.account_id ? withNote(row, note) : row));
    if (saved) announcer.say("status", noteSaved(site.domain, note));
  };
  const dialog = <>
    {suspending && <SuspendDialog open={asking} onOpenChange={setAsking} domain={suspending.domain} onConfirm={(body) => setState(suspending, "suspended", body)} />}
    {noting && <NoteDialog open={noteOpen} onOpenChange={setNoteOpen} site={noting} onSaved={(note, saved) => noteKept(noting, note, saved)} />}
  </>;
  return { actionsOf, notice, dialog, busyId };
}

// The list of websites, each with the way into its own panel. A table while
// there is room for it; the plan and the PHP version come with more room. On
// a phone each row is the name with its menu, then what is worth seeing in a
// list: the state, whose it is, the disk space. The certificate shows only
// when something is wrong with it. With several, an admin's list has a box on
// each row, and one over them all (websites/SeveralWebsites.tsx).
const stacked = "@max-[42rem]:block";
const stackedCell = "@max-[42rem]:flex @max-[42rem]:min-w-0 @max-[42rem]:items-baseline @max-[42rem]:gap-x-2 @max-[42rem]:p-0";
const stackedLabel = "@max-[42rem]:before:content-[attr(data-label)] @max-[42rem]:before:text-muted-foreground";
const wide = "@max-[62rem]:hidden";

// The certificate under the state: what is wrong, or, for a screen reader
// only, that HTTPS is on. It says "No certificate", not "yet", while
// certificates are not set up on this server (certificatesOffOn, the rule
// Home and Domains and SSL use).
function HttpsLine({ fact, on }: { fact: Fact; on: boolean }) {
  useLanguage();
  return <span className={fact.tone === "ok" ? "sr-only" : undefined} data-testid="website-https" data-https={on ? "on" : "off"}>
    {fact.tone === "ok" ? fact.when ? `${t(fact.text)} ${fact.when}` : t("HTTPS is on") : <StatusLight fact={fact} />}
  </span>;
}

// What runs on the website, under its name.
// With account: the hosting account's name too, as a host looks it up.
function TypeLine({ site, account }: { site: Website; account?: boolean }) {
  useLanguage();
  return <span className="bidi-page mt-0.5 block text-xs font-normal text-muted-foreground" data-testid="website-type">{site.kind === "php" ? t("PHP website") : site.app ? site.app.name
    : <bdi>WordPress <span className="tabular-nums" data-testid="website-wordpress">{site.wordpress_version}</span></bdi>}
    {account && site.state !== "partly_deleted" && <> · {t("account")} <bdi translate="no" data-testid="website-account">{site.username}</bdi></>}</span>;
}

function SiteTable({ sites, sort, query, column, actionsOf, busyId, moves, several }: { sites: Website[]; sort: WebsiteSort; query: string; column: CustomerColumn | undefined; actionsOf: (site: Website) => MenuAction[]; busyId?: string; moves: ReadonlyMap<string, RowMark>; several?: Several }) {
  useLanguage();
  const certificatesOff = certificatesOffOn(sites);
  const now = new Date();
  // An admin's list names each website's plan; a customer's does when one is on a plan.
  const plans = Boolean(column) || sites.some((site) => site.plan);
  const ticked = several ? tickedOf(sites, several.ticked) : "none";
  return <div className={`${panel} @container overflow-hidden`}>
    {/* Focusable so a keyboard can scroll it if the table is ever wider than the panel. */}
    <div className="overflow-x-auto focus-visible:-outline-offset-2" role="region" aria-label={t("Your websites")} tabIndex={0}>
      <table className={`w-full caption-bottom text-sm ${stacked}`} data-testid="websites-table">
        <caption className="sr-only">{websitesCaption(sort, t)}</caption>
        <TableHeader className="@max-[42rem]:hidden">
          <TableRow className="hover:bg-transparent">
            {several && <TableHead scope="col" className="w-8 pe-0"><TickBox label={t("Tick every website in this list")} checked={ticked === "all"} some={ticked === "some"} testId="tick-all"
              onChange={(on) => several.setTicked(tickShown(sites, several.ticked, on))} /></TableHead>}
            <TableHead scope="col">{t("Website")}</TableHead>
            {column && <TableHead scope="col">{t("Customer")}</TableHead>}
            {plans && <TableHead scope="col" className={wide}>{t("Plan")}</TableHead>}
            <TableHead scope="col">{t("Status")}</TableHead>
            <TableHead scope="col" className={sort === "php" ? undefined : wide}>PHP</TableHead>
            <TableHead scope="col">{t("Disk")}</TableHead>
            <TableHead scope="col"><span className="sr-only">{t("Panel and actions")}</span></TableHead>
          </TableRow>
        </TableHeader>
        {/* A control that takes the focus stays clear of the bar at the bottom of the screen. */}
        <tbody className={cn(stacked, "[&_tr:last-child]:border-0", several && several.ticked.size > 0 && "[&_a]:scroll-mb-40 [&_button]:scroll-mb-40")}>
          {sites.map((site) => {
            const https = certificateFact(site.https, now, certificatesOff);
            const gone = site.state === "partly_deleted";
            return <TableRow key={site.account_id} data-testid="website-row" data-domain={site.domain} data-account-id={site.account_id} aria-busy={busyId === site.account_id || undefined} data-state={several && canTick(site) && several.ticked.has(site.account_id) ? "selected" : undefined}
              className="@max-[42rem]:relative @max-[42rem]:flex @max-[42rem]:flex-wrap @max-[42rem]:items-baseline @max-[42rem]:gap-x-4 @max-[42rem]:gap-y-1 @max-[42rem]:px-4 @max-[42rem]:py-3 @max-[42rem]:hover:bg-transparent">
              {several && <TableCell className="w-8 pe-0 @max-[42rem]:absolute @max-[42rem]:start-4 @max-[42rem]:top-3 @max-[42rem]:p-0">{canTick(site) && <TickBox label={t("Tick {domain}", { domain: site.domain })} checked={several.ticked.has(site.account_id)} testId="tick-website"
                onChange={(on) => several.setTicked(tickShown([site], several.ticked, on))} />}</TableCell>}
              {/* In the table the name keeps room for about 18 letters, so the Customer column does not squeeze a short domain onto two lines. */}
              <th scope="row" className={cn("px-3 py-3 text-start align-middle font-medium text-foreground @min-[42rem]:min-w-44 @max-[42rem]:min-h-7 @max-[42rem]:basis-full @max-[42rem]:p-0 @max-[42rem]:pe-10", several && "@max-[42rem]:ps-8")}>
                <Link to="/websites/sites/$accountId" params={{ accountId: site.account_id }} className="wrap-anywhere text-primary underline-offset-4 hover:underline" translate="no" data-testid="website-name-link">{site.domain}</Link>
                <TypeLine site={site} account={Boolean(column)} />
                <OtherDomains site={site} />
                {!gone && copyLines(site).map((line) => <span key={line} className="mt-1 block text-xs font-normal wrap-anywhere text-muted-foreground" data-testid="website-copy-line">{line}</span>)}
                {column && site.note && <RowNote note={site.note} query={query} />}
              </th>
              {column && <TableCell data-label={t("Customer")} className={`${stackedCell} ${stackedLabel} whitespace-normal @max-[42rem]:order-1`} data-testid="website-customer"
                data-customers={column.state === "ready" ? customerLabel(column.whose.get(site.account_id) ?? []) : column.state}><CustomerCell site={site} column={column} /></TableCell>}
              {plans && <TableCell className={`${wide} max-w-40 min-w-24 whitespace-normal wrap-break-word`} data-testid="website-plan">{site.plan ? <bdi>{site.plan.name}</bdi>
                : <span className="text-muted-foreground">{gone ? t("None") : site.plan_unknown ? t("Not known") : t("Custom")}</span>}</TableCell>}
              <TableCell className={`${stackedCell} whitespace-normal`}>
                <span className="flex min-w-0 flex-col gap-1">
                  <StatusBadge state={site.state} />
                  {!gone && <HttpsLine fact={https} on={site.https.on} />}
                  {/* Which website is at its limit, without opening each. */}
                  {site.at_limit?.cpu && <span data-testid="website-at-cpu-limit"><StatusLight fact={{ tone: "attention", text: msg("At its CPU limit in the last hour") }} /></span>}
                  {site.at_limit?.memory && <span data-testid="website-at-memory-limit"><StatusLight fact={{ tone: "attention", text: msg("Out of memory in the last hour") }} /></span>}
                  {site.at_limit?.server_memory && <span data-testid="website-server-out-of-memory"><StatusLight fact={{ tone: "attention", text: msg("Server ran out of memory in the last hour") }} /></span>}
                  {/* The reason under the status, held to the column's width so the table does not grow. */}
                  {site.state === "suspended" && site.suspension?.reason && <SuspensionReason reason={site.suspension.reason} className="text-xs text-muted-foreground @min-[42rem]:max-w-56" testId="website-suspension-reason" />}
                  {moves.has(site.account_id) && <RowMove line={moves.get(site.account_id)!} domain={site.domain} />}
                </span>
              </TableCell>
              <TableCell data-label="PHP" className={cn("tabular-nums", sort === "php" ? `${stackedCell} ${stackedLabel} @max-[42rem]:order-1` : wide)} data-testid="website-php">{site.php_version || <span className="text-muted-foreground">{t("Not reported")}</span>}</TableCell>
              <TableCell data-label={t("Disk")} className={`${stackedCell} ${stackedLabel} whitespace-normal @max-[42rem]:order-2 @max-[42rem]:basis-full`} data-testid="website-usage">{site.usage
                ? <span title={`${t("Traffic")}: ${trafficUse(site.usage, site.plan?.traffic_gib, t).words}`}><DiskMeter usage={site.usage} />{sort === "traffic" && <span className="mt-1 block text-xs text-muted-foreground tabular-nums" data-testid="website-traffic">{t("Traffic")}: {trafficUse(site.usage, site.plan?.traffic_gib, t).words}</span>}</span>
                : <span className="text-muted-foreground">{t("Not reported")}</span>}</TableCell>
              <TableCell className="@max-[42rem]:order-3 @max-[42rem]:basis-full @max-[42rem]:p-0 @max-[42rem]:pt-2">
                <span className="flex items-center justify-end gap-1">
                  <Link to="/websites/sites/$accountId" params={{ accountId: site.account_id }} className={linkButton("outline", "@max-[42rem]:w-full", "sm")} data-testid="open-panel">{t("Open panel")}<span className="sr-only">: {site.domain}</span></Link>
                  <span className="@max-[42rem]:absolute @max-[42rem]:end-2 @max-[42rem]:top-2"><ActionMenu label={t("Actions for {domain}", { domain: site.domain })} testId="website-actions" actions={actionsOf(site)} /></span>
                </span>
              </TableCell>
            </TableRow>;
          })}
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

// The admin's own note of the website on its Settings: what it says, who
// wrote it, and the dialog that changes it.
function NoteRows({ site, onPatch, announcer }: Pick<SiteActionsProps, "site" | "onPatch" | "announcer">) {
  const [open, setOpen] = useState(false);
  return <SettingRows id="note" className="scroll-mt-20" label="Note" testId="site-note">
    <SettingRow title="Note" testId="site-action-note" state={site.note
      ? <span className="flex min-w-0 flex-col gap-1"><NoteText note={site.note} testId="settings-note" /><span className="text-xs" data-testid="note-changed">{noteChanged(site.note, dateLabel(site.note.changed_at))}</span></span>
      : <span data-testid="settings-no-note">{site.note_unknown ? noteNotKnown : noNote}</span>}>
      <Button variant="outline" onClick={() => setOpen(true)} data-testid="open-note">{site.note ? <>Change<span className="sr-only"> the note</span></> : "Add a note"}</Button>
    </SettingRow>
    <NoteDialog open={open} onOpenChange={setOpen} site={site} onSaved={(note, saved) => {
      onPatch({ note, note_unknown: undefined });
      if (saved) announcer.say("status", noteSaved(site.domain, note));
    }} />
  </SettingRows>;
}

// The Settings page, a card for each job and a row for each setting: PHP; an
// app in a container; the plan, the disk and the other limits; the admin's
// note; then suspend and delete. A row says how it stands and opens its form on press. The
// folder notice shows only when the website's folder was changed from inside
// the hosting account.
// onUsageChanged: the disk limit may have changed, which the page's header
// reads apart.
export function SiteActions(props: SiteActionsProps & { onUsageChanged?: SiteActionsProps["onChanged"] }) {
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
    disk: !viewer.restricted && viewer.can("POST /api/v1/websites/sites/{account_id}/disk"),
    // Putting a website on a plan: admins only in the panel.
    plan: viewer.can(readPlansRoute) && viewer.can(setPlanRoute),
    // The admin's own note: never a customer's, nor an admin's viewing as one.
    note: !viewer.restricted && viewer.can(noteRoute),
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
    return problem ? <ProblemAlert problem={problem} testId="site-action-problem" retryLabel="Reload this website" onReload={() => { s.reset(); onReload(); }} /> : null;
  };
  // The PHP version's form: closed once the change is made.
  const [changingPhp, setChangingPhp] = useState(false);
  const phpSelect = useRef<HTMLSelectElement>(null);
  const installSelect = useRef<HTMLSelectElement>(null);
  // Opened with nothing to change to: the install form is the one to fill, and
  // stays open with its result once there is.
  const [installFirst, setInstallFirst] = useState(false);
  const phpButton = useRef<HTMLButtonElement>(null);
  const phpWasOpen = useRef(false);
  const phpDone = notice("php") !== "";
  useEffect(() => { if (phpDone) setChangingPhp(false); }, [phpDone]);
  const phpInstalled = notice("install") !== "";
  useEffect(() => { if (phpInstalled) phpSelect.current?.focus(); }, [phpInstalled]);
  useEffect(() => { if (changingPhp) (phpSelect.current ?? installSelect.current)?.focus(); else if (phpWasOpen.current) phpButton.current?.focus(); phpWasOpen.current = changingPhp; }, [changingPhp]);
  const canOpenPhp = s.php.kind === "ready" || (can.install && s.install.kind === "ready");
  const usageChanged = props.onUsageChanged ?? props.onChanged;
  const canChangeState = site.state === "active" || s.suspended;

  return <>
    {can.folder && (s.folder || notice("folder")) && <div ref={folderRef} tabIndex={-1} className="flex flex-col gap-3 outline-none" data-testid="site-action-folder" data-kind={s.folder?.kind ?? "done"} data-busy={s.busy ?? ""}>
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
    </div>}

    {(can.php || (can.phpSettings && !s.partly)) && <SettingRows label="PHP" testId="site-actions" data-busy={s.busy ?? ""}>
      {can.php && <SettingRow id="php-version" className="scroll-mt-20" title="PHP version" testId="site-action-php" state={<span data-testid="php-installed">
        {site.php_version ? `PHP ${site.php_version}` : "Not reported"}{s.php.kind === "ready" ? "" : `. ${s.php.why}`}
        {phpEndNote(site.php_version) && <span className="block text-warning" data-testid="php-ended">{phpEndNote(site.php_version)}</span>}
      </span>} below={<>
        {!changingPhp && outcome("php")}
        {changingPhp && <div className="flex flex-col gap-4">
          {s.php.kind === "ready" && <form className="flex flex-wrap items-end gap-2" onSubmit={(event) => { event.preventDefault(); s.changePhp(); }}>
            <div className="flex flex-col gap-2">
              <FieldLabel htmlFor={`${ids}-php`}>New version</FieldLabel>
              <NativeSelect id={`${ids}-php`} ref={phpSelect} className="min-w-32" value={s.chosen} disabled={busy} onChange={(event) => s.setVersion(event.target.value)} data-testid="php-version-select">
                {s.php.versions.map((option) => <NativeSelectOption key={option} value={option}>{phpLabel(option)}</NativeSelectOption>)}
              </NativeSelect>
            </div>
            <BusyButton type="submit" busy={s.busy === "php"} busyLabel="Changing PHP…" disabled={busy} data-testid="change-php">Change PHP version</BusyButton>
            <Button type="button" variant="outline" disabled={busy} onClick={() => { s.reset(); setChangingPhp(false); }} data-testid="cancel-php">Cancel</Button>
          </form>}
          {failed("php")}
          {can.install && s.install.kind === "ready" && <Disclosure label="Install another PHP version on this server" open={installFirst} testId="site-action-install-php">
            <form className="flex flex-wrap items-end gap-2" onSubmit={(event) => { event.preventDefault(); s.installPhp(); }}>
              <div className="flex flex-col gap-2">
                <FieldLabel htmlFor={`${ids}-install`}>Version</FieldLabel>
                <NativeSelect id={`${ids}-install`} ref={installSelect} className="min-w-32" value={s.toInstall} disabled={busy} onChange={(event) => s.setInstallVersion(event.target.value)} data-testid="php-install-select">
                  {s.install.versions.map((option) => <NativeSelectOption key={option} value={option}>{phpLabel(option)}</NativeSelectOption>)}
                </NativeSelect>
              </div>
              <BusyButton type="submit" variant="outline" busy={s.busy === "install"} busyLabel="Installing PHP…" disabled={busy} data-testid="install-php">Install PHP {s.toInstall}</BusyButton>
              {s.php.kind !== "ready" && <Button type="button" variant="outline" disabled={busy} onClick={() => { s.reset(); setChangingPhp(false); }}>Cancel</Button>}
            </form>
            <p>Takes a few minutes. This website keeps its version until you change it.</p>
            {failed("install")}
          </Disclosure>}
          {outcome("install")}
        </div>}
      </>}>
        {canOpenPhp && !changingPhp && <Button ref={phpButton} variant="outline" onClick={() => { s.reset(); setInstallFirst(s.php.kind !== "ready"); setChangingPhp(true); }} data-testid="open-php">{s.php.kind === "ready" ? <>Change<span className="sr-only"> PHP version</span></> : <>Install another<span className="sr-only"> PHP version</span></>}</Button>}
      </SettingRow>}
      {can.phpSettings && !s.partly && <PhpSettingsRows site={site} onChanged={({ revision }) => onPatch({ revision })} onReload={onReload} announcer={announcer} />}
    </SettingRows>}

    {can.container && !s.partly && <ContainerSection site={site} announcer={announcer} />}

    {/* Discard the account's open form and its outcome when only the database remains.
        New limits can part the website from its plan, or bring it back, and only the
        server compares them: the website is read again. */}
    {(can.limits || ((can.plan || can.disk) && !s.partly)) && <SettingRows id="plan" className="scroll-mt-20" label="Plan and limits" testId="site-plan-and-limits">
      {can.plan && !s.partly && <PlanRow site={site} onChanged={usageChanged} onReload={onReload} announcer={announcer} />}
      {can.disk && !s.partly && <DiskRow site={site} onChanged={usageChanged} onReload={onReload} announcer={announcer} />}
      {can.limits && <LimitsRow key={s.partly ? "deleted" : "account"} site={site} onChanged={({ revision, limits }) => { onPatch({ revision, limits }); if (site.plan) onReload(); }} onReload={onReload} announcer={announcer} />}
    </SettingRows>}

    {can.note && <NoteRows site={site} onPatch={onPatch} announcer={announcer} />}

    {(can.state || can.delete) && <SettingRows label={can.state && can.delete ? "Suspend or delete" : can.state ? "Suspend" : "Delete"} id="suspend-or-delete" className="scroll-mt-20" testId="site-manage" data-busy={s.busy ?? ""}>
      {can.state && <SettingRow testId="site-action-state" title={s.suspended ? "Suspended" : "Suspend website"} state={s.suspended ? <SuspendedState suspension={site.suspension} />
        : canChangeState ? "Visitors see an error page. Nothing is deleted."
        : s.partly ? "The hosting account is already deleted."
        : viewer.restricted ? `The hosting account needs a check first. ${onlyYourHostCan("check it", hostName)}`
        : <span data-testid="state-needs-check">The hosting account needs a check first. Until then it cannot be suspended or resumed.</span>} below={<>
        {/* The service's name and its log stay under Technical details. */}
        {!s.suspended && !canChangeState && !s.partly && !viewer.restricted && <Disclosure label="Technical details">
          <p>The Panel helper logs the step that needs a check. On the server: <code translate="no" className="font-mono text-xs wrap-anywhere">journalctl -u sifruno-broker</code></p>
        </Disclosure>}
        <div className="flex flex-col gap-3 empty:hidden">
          {outcome("state")}{failed("state")}{outcome("reason")}{failed("reason")}{outcome("resuspend")}{failed("resuspend")}
          {site.suspension_warning && !busy && <ReasonWarning text={site.suspension_warning} testId="site-action-warning" />}
        </div>
      </>}>
        {canChangeState && <BusyButton variant={s.suspended ? "default" : "outline"} busy={s.busy === "state"} busyLabel={s.suspended ? "Resuming…" : "Suspending…"} disabled={busy} onClick={s.suspended ? () => s.toggleState() : () => setSuspending(true)} data-testid="change-state">
          {s.suspended ? "Resume website" : "Suspend"}{!s.suspended && <span className="sr-only"> website</span>}
        </BusyButton>}
        {s.suspended && <BusyButton variant="outline" busy={s.busy === "reason"} busyLabel="Saving the reason…" disabled={busy} onClick={() => setChangingReason(true)} data-testid="change-reason">Change the reason</BusyButton>}
        {s.suspended && <BusyButton variant="ghost" busy={s.busy === "resuspend"} busyLabel="Applying…" disabled={busy} title="For a suspended website that still answers visitors" onClick={s.reapplySuspension} data-testid="reapply-suspension">Apply suspension again</BusyButton>}
      </SettingRow>}
      {can.delete && <SettingRow testId="site-action-delete" title="Delete website" state={<span data-testid="delete-website-hint">{s.partly ? "Its database is still on this server. Delete again to remove it." : "Removes its files, its database and its hosting account. Cannot be undone."}</span>}>
        <Button variant="destructive" disabled={busy} onClick={() => s.setDialog(true)} data-testid="delete-website">Delete<span className="sr-only"> website</span></Button>
      </SettingRow>}

      <SuspendDialog open={suspending} onOpenChange={setSuspending} domain={site.domain} onConfirm={s.toggleState} />
      <SuspendDialog open={changingReason} onOpenChange={setChangingReason} domain={site.domain} current={site.suspension?.reason ?? ""} onConfirm={s.changeReason} />

      {can.delete && <DeleteWebsite site={site} s={s} confirmRef={confirmRef} />}
    </SettingRows>}
  </>;
}
