import { useCallback, useEffect, useRef } from "react";
import type { ReactNode } from "react";
import { Link, useNavigate } from "@tanstack/react-router";
import { ArrowLeft, LoaderCircle } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
import { Badge } from "@/components/ui/badge";
import { Button, buttonVariants } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { useLoginActions } from "@/customers/actions";
import { inlineLink, Mine, panel } from "@/customers/common";
import { ActivityLink, LastSignIn, RecentActivity } from "@/customers/CustomerActivity";
import { LoginMenu, tones } from "@/customers/LoginMenu";
import { useCustomers } from "@/customers/model";
import type { CustomersModel } from "@/customers/model";
import { usePageTitle } from "@/hooks/use-product-name";
import { loginState } from "@/lib/customers-api";
import type { CustomerLogin } from "@/lib/customers-api";
import { formatDateTime } from "@/lib/format";
import { loginWebsites, websitesCount } from "@/lib/people";
import { customersUnder, resellerLine } from "@/lib/resellers";
import { DiskMeter } from "@/SiteTools";
import { useShell } from "@/shell/context";
import { StatusBadge } from "@/WebsitesPage";

// One customer's page, for an admin (/customers/logins/<username>): its name,
// email and sign-in, its websites, the people who sign in for it and, for a
// reseller, its customers. Every action of its row on Customers is here too,
// with the same dialogs (actions.tsx). The logins and the websites are read
// apart, and so are its last sign-in and its newest changes
// (CustomerActivity.tsx), so one failed read leaves the rest of the page
// usable.

export function CustomerPage({ username }: { username: string }) {
  return <Mine value={false}><Page username={username} /></Mine>;
}

const toList = <Link to="/customers" className={buttonVariants({ variant: "outline", size: "sm" })} data-testid="back-to-customers">
  <ArrowLeft aria-hidden="true" data-icon="inline-start" className="rtl:rotate-180" />Back to Customers
</Link>;

function Page({ username }: { username: string }) {
  const model = useCustomers(false, "customer");
  const { list, loading, problem, busy } = model;
  const login = list?.items.find((item) => item.username === username);
  const head = useRef<HTMLDivElement>(null);
  const heading = useRef<HTMLHeadingElement>(null);
  const navigate = useNavigate();
  const actionsButton = useCallback(() => head.current?.querySelector<HTMLElement>('[data-testid="login-actions"]') ?? null, []);
  const actions = useLoginActions(model, {
    mine: false, home: heading, actionsButton, onePage: true,
    onShowCustomers: (reseller) => void navigate({ to: "/customers", search: { q: `under ${reseller}` } }),
  });
  usePageTitle("Customer", username);
  // Arriving, start at the customer's name.
  useEffect(() => { heading.current?.focus({ preventScroll: true }); }, []);

  // The list was read and has no such login. A person a customer added is
  // not one: it signs in for that customer.
  const gone = Boolean(list) && !login;
  const owner = gone ? list?.items.find((item) => item.people.some((person) => person.username === username)) : undefined;
  const state = login && loginState(login);
  const { onViewAs } = actions.offered;

  return <div className="flex w-full flex-col gap-4" data-testid="customer-page">
    <div ref={head} className="flex min-w-0 flex-wrap items-center gap-x-4 gap-y-2" data-testid="customer-head">
      <h1 id="page-title" ref={heading} tabIndex={-1} className="min-w-0 wrap-anywhere outline-none">
        {gone ? "No such customer" : <bdi translate="no">{username}</bdi>}
      </h1>
      {state && state.tone !== "ready" && <Badge variant={tones[state.tone]}>{state.label}</Badge>}
      {login && <div className="ms-auto flex items-center gap-2 max-sm:w-full max-sm:justify-between">
        {onViewAs && <Button variant="outline" disabled={Boolean(busy)} onClick={() => onViewAs(login)} data-testid="view-as">
          {busy === login.username && <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" />}View as customer<span className="sr-only"> {login.username}</span>
        </Button>}
        <LoginMenu login={login} disabled={Boolean(busy)} onChange={actions.offered.onChange} onProfile={actions.offered.onProfile && (() => actions.offered.onProfile?.(login))}
          onPeople={actions.offered.onPeople && (() => actions.offered.onPeople?.(login))} onReseller={!login.under && actions.offered.onReseller ? () => actions.offered.onReseller?.(login) : undefined}
          onTurnOn={() => actions.offered.onTurnOn(login)} jobs={actions.offered.jobsOf?.(login)} onJob={(job) => actions.offered.onJob(job, login)} onClose={actions.offered.onClose && (() => actions.offered.onClose?.(login))} />
      </div>}
    </div>
    {actions.notices}
    {problem && <ProblemAlert problem={list ? { ...problem, next: `${problem.next} What is below is from the last successful read.` } : problem} onRetry={model.reloadLogins} retrying={loading} testId="customer-problem" />}
    {!list && loading && <div className="flex flex-col gap-3" aria-busy="true"><span className="sr-only">Loading the customer…</span><Skeleton className="h-32 w-full" /><Skeleton className="h-32 w-full" /></div>}
    {gone && <Part id="unknown" title="Nothing to show" testId="customer-unknown" hideTitle>
      <div className="text-sm wrap-anywhere text-foreground">{owner
        ? <><bdi translate="no">{username}</bdi> is a person who signs in for <Link to="/customers/logins/$username" params={{ username: owner.username }} className={inlineLink}><bdi translate="no">{owner.username}</bdi></Link>.</>
        : <>There is no customer login called <bdi translate="no">{username}</bdi>. It may have been removed, or the address is mistyped.</>}</div>
      <div>{toList}</div>
    </Part>}
    {login && <>
      <Details login={login} changes={model.changes} />
      <Websites login={login} model={model} />
      <People login={login} onManage={actions.offered.onPeople && (() => actions.offered.onPeople?.(login))} />
      <Reseller login={login} logins={list?.items ?? []} />
      <Part id="activity" title="Recent activity" testId="customer-activity" action={<ActivityLink username={login.username} />}>
        <RecentActivity key={login.username} username={login.username} model={model} />
      </Part>
    </>}
    {actions.dialogs}
  </div>;
}

function Part({ id, title, testId, hideTitle, action, children }: { id: string; title: string; testId: string; hideTitle?: boolean; action?: ReactNode; children: ReactNode }) {
  return <section className={`${panel} flex min-w-0 flex-col gap-3 p-4 md:px-6`} aria-labelledby={`customer-${id}`} data-testid={testId}>
    <div className={hideTitle ? "sr-only" : "flex flex-wrap items-center justify-between gap-x-4 gap-y-2"}>
      <h2 id={`customer-${id}`}>{title}</h2>
      {action}
    </div>
    {children}
  </section>;
}

function Details({ login, changes }: { login: CustomerLogin; changes: number }) {
  const state = loginState(login);
  const none = <span className="text-muted-foreground">Not set</span>;
  const rows: [string, string, ReactNode][] = [
    ["name", "Name", login.name ? <bdi translate="no">{login.name}</bdi> : none],
    ["email", "Contact email", login.email ? <bdi translate="no">{login.email}</bdi> : none],
    ["sign-in", "Sign-in", <>{state.label}{login.setup === "pending" && login.setup_expires_at && !login.disabled && <span className="text-muted-foreground tabular-nums"> until <time dateTime={login.setup_expires_at}>{formatDateTime(login.setup_expires_at)}</time></span>}</>],
    ["two-step", "Two-step sign-in", login.setup === "done" ? "Set up" : <span className="text-muted-foreground">Not yet: they set it up with the setup link</span>],
    ["last-sign-in", "Last sign-in", <LastSignIn key={login.username} username={login.username} changes={changes} />],
    ["added", "Login made", <time dateTime={login.created_at} className="tabular-nums">{formatDateTime(login.created_at, "date")}</time>],
  ];
  return <Part id="details" title="Details" testId="customer-details">
    <dl className="m-0 grid min-w-0 gap-x-6 gap-y-3 text-sm sm:grid-cols-2 lg:grid-cols-3">
      {rows.map(([key, label, value]) => <div key={key} className="flex min-w-0 flex-col gap-1" data-testid={`customer-${key}`}>
        <dt className="text-xs text-muted-foreground">{label}</dt>
        <dd className="m-0 min-w-0 wrap-anywhere text-foreground">{value}</dd>
      </div>)}
    </dl>
  </Part>;
}

function Websites({ login, model }: { login: CustomerLogin; model: CustomersModel }) {
  const { sitesRead, sitesProblem, sitesLoading } = model;
  const info = loginWebsites(login.websites, model.siteOf);
  const given = login.websites.length;
  return <Part id="websites" title="Websites" testId="customer-websites">
    {sitesProblem && <ProblemAlert problem={{ ...sitesProblem, next: sitesRead ? `${sitesProblem.next} The websites below are from the last successful read.` : sitesProblem.next }} onRetry={model.reloadSites} retrying={sitesLoading} testId="customer-sites-problem" />}
    {given === 0
      ? <div className="text-sm text-muted-foreground">This login has no website. Change websites, in the menu at the top, gives it one.</div>
      : !sitesRead
        ? sitesProblem
          ? <div className="text-sm text-muted-foreground" data-testid="customer-websites-unread">This login has {websitesCount(given)}; {given === 1 ? "its name" : "their names"} could not be read.</div>
          : <div className="flex flex-col gap-2" aria-busy="true"><span className="sr-only">Loading the websites…</span><Skeleton className="h-10 w-full" /></div>
        : <>
          {info.sites.length > 0 && <ul role="list" className="m-0 flex list-none flex-col divide-y divide-border p-0">
            {info.sites.map(({ id }) => {
              const site = model.siteOf(id)!;
              return <li key={id} className="grid min-w-0 gap-x-4 gap-y-1 py-3 text-sm first:pt-0 last:pb-0 sm:grid-cols-[minmax(0,2fr)_minmax(0,1fr)_minmax(0,1fr)_minmax(0,2fr)] sm:items-center" data-testid="customer-website" data-domain={site.domain}>
                <Link to="/websites/sites/$accountId" params={{ accountId: id }} className="min-w-0 font-medium wrap-anywhere text-primary underline-offset-4 hover:underline"><bdi translate="no">{site.domain}</bdi></Link>
                <span className="min-w-0"><span className="sr-only">State: </span><StatusBadge state={site.state} /></span>
                <span className="min-w-0 wrap-anywhere"><span className="text-muted-foreground">Plan: </span>{site.plan ? <bdi>{site.plan.name}</bdi> : site.state === "partly_deleted" ? "None" : site.plan_unknown ? "Not known" : "Custom"}</span>
                <span className="min-w-0"><span className="text-muted-foreground">Disk: </span>{site.usage ? <DiskMeter usage={site.usage} wrap /> : <span className="text-muted-foreground">Not reported</span>}</span>
              </li>;
            })}
          </ul>}
          {info.missing > 0 && <div className="text-sm text-muted-foreground" data-testid="customer-websites-missing">{websitesCount(info.missing)} given to this login {info.missing === 1 ? "is" : "are"} no longer on this server.</div>}
        </>}
  </Part>;
}

function People({ login, onManage }: { login: CustomerLogin; onManage?: () => void }) {
  return <Part id="people" title="People who sign in" testId="customer-people"
    action={onManage && <Button type="button" variant="outline" size="sm" onClick={onManage} data-testid="manage-people">Manage people</Button>}>
    {login.people.length === 0
      ? <div className="text-sm text-muted-foreground">Only the customer's own login. No one else has been added.</div>
      : <ul role="list" className="m-0 flex list-none flex-col divide-y divide-border p-0">
        {login.people.map((person) => <li key={person.username} className="flex min-w-0 flex-wrap items-baseline gap-x-3 gap-y-1 py-2 text-sm first:pt-0 last:pb-0" data-testid="customer-person" data-username={person.username}>
          <bdi className="min-w-0 font-medium wrap-anywhere text-foreground" translate="no">{person.username}</bdi>
          {person.name && <bdi className="min-w-0 wrap-anywhere text-muted-foreground" translate="no">{person.name}</bdi>}
          <span className="text-muted-foreground">{loginState(person).label}</span>
        </li>)}
      </ul>}
  </Part>;
}

function Reseller({ login, logins }: { login: CustomerLogin; logins: readonly CustomerLogin[] }) {
  const under = customersUnder(login.username, logins);
  const { viewer } = useShell();
  const line = resellerLine(login, logins);
  return <Part id="reseller" title="Reseller" testId="customer-reseller">
    {login.under
      ? <div className="text-sm wrap-anywhere text-foreground">A customer of the reseller <Link to="/customers/logins/$username" params={{ username: login.under }} className={inlineLink}><bdi translate="no">{login.under}</bdi></Link>.</div>
      : !login.reseller
        ? <div className="text-sm text-muted-foreground">Not a reseller: it has no customers of its own.{viewer.restricted ? "" : " The menu at the top can make it one."}</div>
        : <>
          <div className="text-sm wrap-anywhere text-foreground">{line}</div>
          {under.length === 0
            ? <div className="text-sm text-muted-foreground">It has no customers yet.</div>
            : <ul role="list" aria-label="Its customers" className="m-0 flex list-none flex-col gap-1 p-0 text-sm">
              {under.map((name) => <li key={name} data-testid="reseller-customer"><Link to="/customers/logins/$username" params={{ username: name }} className={inlineLink}><bdi translate="no">{name}</bdi></Link></li>)}
            </ul>}
        </>}
  </Part>;
}
