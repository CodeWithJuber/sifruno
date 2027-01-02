import { Fragment, useEffect, useId, useMemo, useRef, useState } from "react";
import type { RefObject } from "react";
import { Link } from "@tanstack/react-router";
import { ChevronDown, LoaderCircle, Search } from "lucide-react";
import { Disclosure } from "@/components/disclosure";
import { ProblemAlert } from "@/components/problem-alert";
import type { Problem } from "@/components/problem-alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { getActivity, readRoute, whatFailed } from "@/lib/activity-api";
import {
  aboutCustomerText, ago, byDay, countLine, emptyWords, endOfCustomerText, endText, how, keptText, matches, noMatchText, noSignInMatchText, outcome, repeatText, signInsOfCustomerText,
  signInsEndText, signInsKeptText, skippedText, targets, targetText, technical, timeOf, what, when, whereFrom, who,
} from "@/lib/activity-words";
import type { ActivityEntry, RecordKind, Target } from "@/lib/activity-words";
import { listWebsites } from "@/lib/websites-api";
import { useShell } from "@/shell/context";
import { useProblemFrom } from "@/websites/state";

// The records of this panel: who changed what and when, and who signed in.
// The Activity page shows them above the recovery checkpoints. Only an admin
// reads it (the route is admin-only); for anyone else nothing is drawn and
// nothing is asked. The words are lib/activity-words.ts, the request
// lib/activity-api.ts; this file is layout. With a customer, only what is about
// it is read; its own page (customers/CustomerActivity.tsx) draws the newest
// of that with the same rows (EntryDays).

const websitesRoute = "GET /api/v1/websites/sites";

function TargetView({ target }: { target: Target }) {
  if (target.kind === "website") {
    return <Link to="/websites/sites/$accountId" params={{ accountId: target.accountId }} translate="no"
      className="min-w-0 text-primary underline-offset-4 wrap-anywhere hover:underline" data-testid="activity-website">{target.domain}</Link>;
  }
  if (target.kind === "domain") return <span className="min-w-0 wrap-anywhere" translate="no" data-testid="activity-domain">{target.domain}</span>;
  return <span className="min-w-0 wrap-anywhere" data-testid={target.kind === "named" ? "activity-named" : "activity-website-gone"}>{targetText(target)}</span>;
}

// One change. From the md width up it is one row: when, who (and how many
// times), what was done with how it ended, what it was about, and a button
// for the technical words, which open below the row. On a phone it is two
// lines (the time and what; what it was about and who) with the button at
// their end. A login's changes that were not listed are a quiet line of
// their own.
function Entry({ record, entry, domains, now, focusRef }: { record: RecordKind; entry: ActivityEntry; domains: ReadonlyMap<string, string> | undefined; now: Date; focusRef?: (el: HTMLLIElement | null) => void }) {
  const detailsId = useId();
  const [open, setOpen] = useState(false);
  const result = outcome(entry);
  const signIn = record === "signIns";
  const about = signIn ? [] : targets(entry, domains);
  const repeat = repeatText(entry);
  const skipped = skippedText(entry.skipped, undefined, record);
  return <li ref={focusRef} tabIndex={focusRef ? -1 : undefined} className="flex min-w-0 flex-col gap-1 border-t border-border py-2 outline-none first:border-t-0 first:pt-0 last:pb-0 focus-visible:ring-2 focus-visible:ring-ring"
    data-testid="activity-entry" data-outcome={result ?? "done"}>
    <div className="grid min-w-0 grid-cols-[minmax(0,1fr)_auto] gap-x-2 gap-y-1 md:grid-cols-[4.5rem_minmax(0,1fr)_minmax(0,2fr)_minmax(0,1.5fr)_auto] md:items-baseline md:gap-x-4">
      {/* On a phone each line flows as text, so a long sentence wraps after
          the time instead of dropping below it; from md up the parts are
          the row's cells. */}
      <div className="bidi-page col-start-1 min-w-0 wrap-anywhere md:contents">
        <time dateTime={entry.at} title={`${when(entry.at)} (${ago(entry.at, now)})`} className="me-2 text-sm text-muted-foreground tabular-nums md:order-1 md:me-0" data-testid="activity-time">{timeOf(entry.at)}</time>
        <div className="bidi-page inline md:order-3 md:flex md:min-w-0 md:flex-wrap md:items-center md:gap-x-2 md:gap-y-1">
          <span className="min-w-0 text-sm font-medium wrap-anywhere" data-testid="activity-what">{signIn ? how(entry) : what(entry)}</span>
          {result && <Badge variant="destructive" className="ms-2 align-text-bottom md:ms-0" data-testid="activity-outcome">{result}</Badge>}
        </div>
      </div>
      <div className="bidi-page col-start-1 min-w-0 text-xs text-muted-foreground wrap-anywhere md:contents">
        <div className="bidi-page inline md:order-4 md:flex md:min-w-0 md:flex-wrap md:gap-x-3 md:gap-y-1 md:text-sm md:text-foreground">
          {signIn && <><span className="min-w-0 wrap-anywhere" data-testid="activity-from">{whereFrom(entry.address)}</span><span className="md:hidden" aria-hidden="true">{" · "}</span></>}
          {about.map((t) => <Fragment key={`${t.kind}:${"accountId" in t ? t.accountId : t.kind === "domain" ? t.domain : `${t.label}:${t.value}`}`}>
            <TargetView target={t} /><span className="md:hidden" aria-hidden="true">{" · "}</span>
          </Fragment>)}
        </div>
        <div className="bidi-page inline min-w-0 wrap-anywhere md:order-2 md:block md:text-sm">
          <span data-testid="activity-who">{who(entry)}</span>
          {repeat && <><span aria-hidden="true">{" · "}</span><span className="text-muted-foreground" data-testid="activity-repeat">{repeat}</span></>}
        </div>
      </div>
      <Button type="button" variant="ghost" size="icon-sm" className="col-start-2 row-span-2 row-start-1 self-center text-muted-foreground md:order-5 md:col-start-auto md:row-span-1 md:row-start-auto md:justify-self-end" aria-expanded={open} aria-controls={detailsId}
        onClick={() => setOpen((o) => !o)} data-testid="activity-details-toggle">
        <ChevronDown className={`transition-transform motion-reduce:transition-none ${open ? "rotate-180" : ""}`} aria-hidden="true" /><span className="sr-only">Technical details</span>
      </Button>
    </div>
    {skipped && <div className="text-xs text-muted-foreground wrap-anywhere md:ps-[calc(4.5rem+1rem)]" data-testid="activity-skipped">{skipped}</div>}
    <div id={detailsId} hidden={!open} dir="ltr" translate="no" className="mt-1 rounded-lg border border-border bg-muted p-3 font-mono text-xs wrap-anywhere whitespace-pre-wrap text-foreground" data-testid="activity-technical">{technical(entry)}</div>
  </li>;
}

// Entries under their day, newest first. framed puts each day's in a box of
// its own, for a page that has none around it.
export function EntryDays({ record, entries, domains, now, framed = false, focusId }: { record: RecordKind; entries: readonly ActivityEntry[]; domains: ReadonlyMap<string, string> | undefined; now: Date; framed?: boolean; focusId?: RefObject<number | undefined> }) {
  const ids = useId();
  return <div className="flex min-w-0 flex-col gap-4" data-testid="activity-list">
    {byDay(entries, now).map((day) => <section key={day.key} aria-labelledby={`${ids}-day-${day.key}`} className="flex min-w-0 flex-col gap-2">
      <h3 id={`${ids}-day-${day.key}`} className="text-sm font-semibold text-foreground" data-testid="activity-day">{day.heading}</h3>
      <ul role="list" className={`flex min-w-0 flex-col ${framed ? "rounded-lg border border-border bg-card px-4 py-3 md:px-6" : ""}`} aria-label={`${record === "signIns" ? "Sign-ins" : "Changes"} on ${day.heading}, newest first`}>
        {day.items.map((entry) => <Entry key={entry.id} record={record} entry={entry} domains={domains} now={now}
          focusRef={focusId && focusId.current === entry.id ? (el) => { if (el && focusId.current === entry.id) { focusId.current = undefined; el.focus(); } } : undefined} />)}
      </ul>
    </section>)}
  </div>;
}

// customer, when the page's address names one: only what is about it, and
// onEveryone takes that out of the address.
export function ActivityLog({ customer = "", onEveryone }: { customer?: string; onEveryone: () => void }) {
  const { viewer } = useShell();
  const tabs = useRef<HTMLDivElement>(null);
  if (!viewer.can(readRoute)) return null;
  const showEveryone = () => {
    onEveryone();
    // The button goes away with the filter: on to what it was above.
    tabs.current?.querySelector<HTMLElement>('[role="tab"][aria-selected="true"]')?.focus();
  };
  return <Tabs ref={tabs} defaultValue="changes">
    {customer && <div className="flex min-w-0 flex-wrap items-center gap-x-4 gap-y-2 pb-2 text-sm" data-testid="activity-customer">
      <div className="min-w-0 wrap-anywhere text-foreground">Only what is about the customer <Link to="/customers/logins/$username" params={{ username: customer }} className="text-primary underline underline-offset-4 hover:decoration-2"><bdi translate="no">{customer}</bdi></Link></div>
      <Button type="button" variant="outline" size="sm" onClick={showEveryone} data-testid="activity-everyone">Show everyone</Button>
    </div>}
    <TabsList aria-label="What to show">
      <TabsTrigger value="changes" data-testid="activity-tab-changes">Changes</TabsTrigger>
      <TabsTrigger value="signIns" data-testid="activity-tab-sign-ins">Sign-ins</TabsTrigger>
    </TabsList>
    <TabsContent value="changes" className="pt-4"><ActivityRecord key={customer} record="changes" customer={customer} /></TabsContent>
    <TabsContent value="signIns" className="pt-4"><ActivityRecord key={customer} record="signIns" customer={customer} /></TabsContent>
  </Tabs>;
}

function ActivityRecord({ record, customer }: { record: RecordKind; customer: string }) {
  const signIns = record === "signIns";
  const ids = useId();
  const { viewer, revision } = useShell();
  const problemFrom = useProblemFrom();
  const canListWebsites = viewer.can(websitesRoute) && !signIns;
  const [failedOnly, setFailedOnly] = useState(false);
  const [typed, setTyped] = useState("");
  const [items, setItems] = useState<ActivityEntry[]>();
  const [cursor, setCursor] = useState("");
  const [problem, setProblem] = useState<Problem>();
  const [loading, setLoading] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const [older, setOlder] = useState<{ busy: boolean; problem?: Problem }>({ busy: false });
  const [domains, setDomains] = useState<ReadonlyMap<string, string>>();
  // After "Show older", the first new entry takes focus only when the
  // button went away (nothing older); otherwise focus stays on the button.
  const focusId = useRef<number | undefined>(undefined);
  const olderController = useRef<AbortController | undefined>(undefined);

  // The newest page, again on the header's refresh, on retry and when
  // "Only what failed" changes.
  useEffect(() => {
    let live = true;
    const controller = new AbortController();
    olderController.current?.abort();
    setLoading(true);
    setOlder({ busy: false });
    getActivity({ failed: failedOnly, signIns, customer, signal: controller.signal }).then(
      (page) => { if (live) { setItems(page.items); setCursor(page.next_cursor); setProblem(undefined); setLoading(false); } },
      (error: unknown) => { if (live) { setProblem(problemFrom(error, signIns ? whatFailed.readSignIns : whatFailed.read)); setLoading(false); } },
    );
    return () => { live = false; controller.abort(); };
  }, [signIns, customer, failedOnly, revision, attempt, problemFrom]);

  // The websites list, read once, so a website shows by its domain. When
  // it cannot be read, a website shows as "a website" with its id under
  // Technical details.
  useEffect(() => {
    if (!canListWebsites) return;
    const controller = new AbortController();
    listWebsites({ signal: controller.signal }).then(
      (sites) => setDomains(new Map(sites.map((s) => [s.account_id, s.domain]))),
      () => undefined,
    );
    return () => controller.abort();
  }, [canListWebsites]);

  const shown = useMemo(() => (items ?? []).filter((e) => matches(e, typed, domains, record)), [items, typed, domains, record]);

  const showOlder = () => {
    if (older.busy || !cursor) return;
    const controller = new AbortController();
    olderController.current = controller;
    setOlder({ busy: true });
    getActivity({ cursor, failed: failedOnly, signIns, customer, signal: controller.signal }).then(
      (page) => {
        if (controller.signal.aborted) return;
        if (!page.next_cursor && page.items.length > 0) focusId.current = page.items[0].id;
        setItems((current) => {
          const have = new Set((current ?? []).map((c) => c.id));
          return [...(current ?? []), ...page.items.filter((e) => !have.has(e.id))];
        });
        setCursor(page.next_cursor);
        setOlder({ busy: false });
      },
      (error: unknown) => { if (!controller.signal.aborted) setOlder({ busy: false, problem: problemFrom(error, signIns ? whatFailed.olderSignIns : whatFailed.older) }); },
    );
  };

  const now = new Date();
  const searching = typed.trim() !== "";
  const [emptyTitle, emptyLine] = emptyWords(record, failedOnly, customer !== "");
  return <section aria-labelledby={`${ids}-heading`} className="flex min-w-0 flex-col gap-4" data-testid={signIns ? "activity-sign-ins" : "activity-log"}>
    <div>
      <h2 id={`${ids}-heading`}>{signIns ? "Who signed in" : "Who changed what"}</h2>
      <Disclosure label="What this record keeps" testId="activity-kept">
        {customer && <p>{signIns ? signInsOfCustomerText : aboutCustomerText}</p>}
        {(signIns ? signInsKeptText : keptText).map((line) => <p key={line}>{line}</p>)}
      </Disclosure>
    </div>
    <div className="flex min-w-0 flex-col gap-3 sm:flex-row sm:flex-wrap sm:items-end">
      <div className="flex min-w-0 flex-col gap-1.5 sm:w-80">
        <label htmlFor={`${ids}-search`} className="text-sm font-medium">{signIns ? "Search the sign-ins shown" : "Search the changes shown"}</label>
        <div className="relative min-w-0">
          <Search className="pointer-events-none absolute start-2.5 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
          <Input id={`${ids}-search`} type="search" className="ps-8" value={typed} onChange={(event) => setTyped(event.target.value)}
            placeholder={signIns ? "Who, how or an address" : "Who, what or a domain"} autoComplete="off" spellCheck={false} maxLength={200} data-testid="activity-search" />
        </div>
      </div>
      {!signIns && <label className="flex min-h-9 items-center gap-2 text-sm text-foreground pointer-coarse:min-h-11">
        <Checkbox checked={failedOnly} onCheckedChange={(checked) => setFailedOnly(checked)} data-testid="activity-failed-only" />Only what failed
      </label>}
    </div>
    {problem && <ProblemAlert problem={problem} onRetry={() => setAttempt((n) => n + 1)} retrying={loading} testId="activity-problem" />}
    {!items && !problem && <div className="flex flex-col gap-3" role="status" aria-label={signIns ? "Loading the record of sign-ins…" : "Loading the record of changes…"}><Skeleton className="h-12 w-full" /><Skeleton className="h-12 w-full" /></div>}
    {items && <>
      <div className="text-sm text-muted-foreground" role="status" data-testid="activity-count">{loading ? "Loading…" : countLine(shown.length, items.length, searching, record)}</div>
      {items.length === 0 ? <Empty className="py-6" data-testid="activity-empty">
        <EmptyHeader>
          <EmptyTitle><h3>{emptyTitle}</h3></EmptyTitle>
          <EmptyDescription>{emptyLine}</EmptyDescription>
        </EmptyHeader>
      </Empty> : shown.length === 0 ? <p className="text-sm text-foreground" data-testid="activity-no-match">{signIns ? noSignInMatchText : noMatchText}</p>
        : <EntryDays record={record} entries={shown} domains={domains} now={now} framed focusId={focusId} />}
      {!cursor && items.length > 0 && !loading && <p className="text-sm text-muted-foreground" data-testid="activity-end">{customer ? endOfCustomerText : signIns ? signInsEndText : endText}</p>}
      {older.problem && <ProblemAlert problem={older.problem} onRetry={showOlder} retrying={older.busy} testId="activity-older-problem" />}
      {cursor && <Button variant="outline" className="w-fit" disabled={older.busy} focusableWhenDisabled onClick={showOlder} data-testid="activity-older">
        {older.busy && <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" />}Show older
      </Button>}
    </>}
  </section>;
}
