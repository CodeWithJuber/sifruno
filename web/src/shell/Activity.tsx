import { useEffect, useId, useMemo, useRef, useState } from "react";
import { Link } from "@tanstack/react-router";
import { History, LoaderCircle, Search } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
import type { Problem } from "@/components/problem-alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { getActivity, readRoute, whatFailed } from "@/lib/activity-api";
import { ago, countLine, emptyText, matches, noFailuresText, noMatchText, outcome, targets, targetText, technical, what, when, who } from "@/lib/activity-words";
import type { ActivityEntry, Target } from "@/lib/activity-words";
import { listWebsites } from "@/lib/websites-api";
import { useShell } from "@/shell/context";
import { useProblemFrom } from "@/websites/state";

// The record of changes on this panel: who changed what, and when. The
// Activity page shows it above the recovery checkpoints. Only an admin
// reads it (the route is admin-only); for anyone else nothing is drawn and
// nothing is asked. The words are lib/activity-words.ts, the request
// lib/activity-api.ts; this file is layout.

const websitesRoute = "GET /api/v1/websites/sites";

function TargetView({ target }: { target: Target }) {
  if (target.kind === "website") {
    return <Link to="/websites/sites/$accountId" params={{ accountId: target.accountId }} translate="no"
      className="min-w-0 text-primary underline-offset-4 wrap-anywhere hover:underline" data-testid="activity-website">{target.domain}</Link>;
  }
  return <span className="min-w-0 wrap-anywhere" data-testid={target.kind === "named" ? "activity-named" : "activity-website-gone"}>{targetText(target)}</span>;
}

function Entry({ entry, domains, now, focusRef }: { entry: ActivityEntry; domains: ReadonlyMap<string, string> | undefined; now: Date; focusRef?: (el: HTMLLIElement | null) => void }) {
  const result = outcome(entry);
  const about = targets(entry, domains);
  return <li ref={focusRef} tabIndex={focusRef ? -1 : undefined} className="flex min-w-0 flex-col gap-1 border-t border-border py-3 outline-none first:border-t-0 first:pt-0 last:pb-0 focus-visible:ring-2 focus-visible:ring-ring"
    data-testid="activity-entry" data-outcome={result ?? "done"}>
    <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
      <span className="min-w-0 font-medium wrap-anywhere" data-testid="activity-what">{what(entry)}</span>
      {result && <Badge variant="destructive" data-testid="activity-outcome">{result}</Badge>}
    </div>
    {about.length > 0 && <div className="flex min-w-0 flex-wrap gap-x-3 gap-y-1 text-sm">
      {about.map((t) => <TargetView key={`${t.kind}:${"accountId" in t ? t.accountId : t.value}`} target={t} />)}
    </div>}
    <div className="min-w-0 text-xs text-muted-foreground wrap-anywhere">
      <span data-testid="activity-who">{who(entry)}</span> · <time dateTime={entry.at}>{when(entry.at)}</time> ({ago(entry.at, now)})
    </div>
    <details className="text-xs">
      <summary className="w-fit cursor-pointer text-muted-foreground underline-offset-4 hover:text-foreground hover:underline">Technical details</summary>
      <div translate="no" className="mt-2 rounded-lg border border-border bg-muted p-3 font-mono wrap-anywhere whitespace-pre-wrap text-foreground" data-testid="activity-technical">{technical(entry)}</div>
    </details>
  </li>;
}

export function ActivityLog() {
  const ids = useId();
  const { viewer, revision } = useShell();
  const problemFrom = useProblemFrom();
  const allowed = viewer.can(readRoute);
  const canListWebsites = viewer.can(websitesRoute);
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
    if (!allowed) return;
    let live = true;
    const controller = new AbortController();
    olderController.current?.abort();
    setLoading(true);
    setOlder({ busy: false });
    getActivity({ failed: failedOnly, signal: controller.signal }).then(
      (page) => { if (live) { setItems(page.items); setCursor(page.next_cursor); setProblem(undefined); setLoading(false); } },
      (error: unknown) => { if (live) { setProblem(problemFrom(error, whatFailed.read)); setLoading(false); } },
    );
    return () => { live = false; controller.abort(); };
  }, [allowed, failedOnly, revision, attempt, problemFrom]);

  // The websites list, read once, so a website shows by its domain. When
  // it cannot be read, a website shows as "a website" with its id under
  // Technical details.
  useEffect(() => {
    if (!allowed || !canListWebsites) return;
    const controller = new AbortController();
    listWebsites({ signal: controller.signal }).then(
      (sites) => setDomains(new Map(sites.map((s) => [s.account_id, s.domain]))),
      () => undefined,
    );
    return () => controller.abort();
  }, [allowed, canListWebsites]);

  const shown = useMemo(() => (items ?? []).filter((e) => matches(e, typed, domains)), [items, typed, domains]);
  if (!allowed) return null;

  const showOlder = () => {
    if (older.busy || !cursor) return;
    const controller = new AbortController();
    olderController.current = controller;
    setOlder({ busy: true });
    getActivity({ cursor, failed: failedOnly, signal: controller.signal }).then(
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
      (error: unknown) => { if (!controller.signal.aborted) setOlder({ busy: false, problem: problemFrom(error, whatFailed.older) }); },
    );
  };

  const now = new Date();
  const searching = typed.trim() !== "";
  return <section aria-labelledby={`${ids}-heading`} className="flex min-w-0 flex-col gap-4" data-testid="activity-log">
    <div>
      <h2 id={`${ids}-heading`}>Who changed what</h2>
      <div className="mt-1 text-sm text-muted-foreground">Every change made in this panel, by an admin, a customer or an API token, newest first.</div>
    </div>
    <div className="flex min-w-0 flex-col gap-3 sm:flex-row sm:flex-wrap sm:items-end">
      <div className="flex min-w-0 flex-col gap-1.5 sm:w-80">
        <label htmlFor={`${ids}-search`} className="text-sm font-medium">Search the changes shown</label>
        <div className="relative min-w-0">
          <Search className="pointer-events-none absolute start-2.5 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
          <Input id={`${ids}-search`} type="search" className="ps-8" value={typed} onChange={(event) => setTyped(event.target.value)}
            placeholder="Who, what or a domain" autoComplete="off" spellCheck={false} maxLength={200} data-testid="activity-search" />
        </div>
      </div>
      <label className="flex min-h-9 items-center gap-2 text-sm text-foreground pointer-coarse:min-h-11">
        <Checkbox checked={failedOnly} onCheckedChange={(checked) => setFailedOnly(checked)} data-testid="activity-failed-only" />Only what failed
      </label>
    </div>
    {problem && <ProblemAlert problem={problem} onRetry={() => setAttempt((n) => n + 1)} retrying={loading} testId="activity-problem" />}
    {!items && !problem && <div className="flex flex-col gap-3" role="status" aria-label="Loading the record of changes…"><Skeleton className="h-12 w-full" /><Skeleton className="h-12 w-full" /></div>}
    {items && <>
      <div className="text-sm text-muted-foreground" role="status" data-testid="activity-count">{loading ? "Loading…" : countLine(shown.length, items.length, searching)}</div>
      {items.length === 0 ? <Empty className="py-6" data-testid="activity-empty">
        <EmptyHeader>
          <EmptyMedia variant="icon"><History aria-hidden="true" /></EmptyMedia>
          <EmptyTitle><h3>{failedOnly ? "Nothing failed" : "No changes yet"}</h3></EmptyTitle>
          <EmptyDescription>{failedOnly ? noFailuresText : emptyText}</EmptyDescription>
        </EmptyHeader>
      </Empty> : shown.length === 0 ? <p className="text-sm text-foreground" data-testid="activity-no-match">{noMatchText}</p>
        : <ul role="list" className="flex min-w-0 flex-col rounded-lg border border-border bg-card p-4" aria-label="Changes, newest first" data-testid="activity-list">
          {shown.map((entry) => <Entry key={entry.id} entry={entry} domains={domains} now={now}
            focusRef={focusId.current === entry.id ? (el) => { if (el && focusId.current === entry.id) { focusId.current = undefined; el.focus(); } } : undefined} />)}
        </ul>}
      {older.problem && <ProblemAlert problem={older.problem} onRetry={showOlder} retrying={older.busy} testId="activity-older-problem" />}
      {cursor && <Button variant="outline" className="w-fit" disabled={older.busy} focusableWhenDisabled onClick={showOlder} data-testid="activity-older">
        {older.busy && <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" />}Show older
      </Button>}
    </>}
  </section>;
}
