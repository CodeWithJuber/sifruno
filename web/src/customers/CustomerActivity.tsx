import { useEffect, useMemo, useRef } from "react";
import { Link } from "@tanstack/react-router";
import { ProblemAlert } from "@/components/problem-alert";
import { RetryButton } from "@/components/retry-button";
import { buttonVariants } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import type { CustomersModel } from "@/customers/model";
import { getActivity, whatFailed } from "@/lib/activity-api";
import { ago, emptyWords, signedIn, when } from "@/lib/activity-words";
import { EntryDays } from "@/shell/Activity";
import { useRead } from "@/websites/state";

// What the panel's two records say about one customer, for its page: its last
// sign-in and its newest changes. Each is read apart from the rest of the
// page. The rows and the words are the Activity page's (shell/Activity.tsx).
// Key both by the username: a read belongs to one customer.

export const recentChanges = 10;

// A read of one record, again a moment after a change made on this page, so
// what was just done is in it.
function useCustomerRecord(username: string, signIns: boolean, limit: number, changes: number) {
  const read = useRead(undefined, (signal) => getActivity({ customer: username, signIns, limit, signal }), signIns ? whatFailed.readSignIns : whatFailed.read);
  const { retry } = read;
  const seen = useRef(changes);
  useEffect(() => {
    if (seen.current === changes) return;
    const timer = window.setTimeout(() => { seen.current = changes; void retry(); }, 300);
    return () => window.clearTimeout(timer);
  }, [changes, retry]);
  return read;
}

// The last time its own login or one of its people signed in, as the record
// of sign-ins has it. That record has an end, so no entry is not "never".
export function LastSignIn({ username, changes }: { username: string; changes: number }) {
  const { data, problem, loading, retry } = useCustomerRecord(username, true, 1, changes);
  const last = data?.items[0];
  const person = last && signedIn(last) !== username ? signedIn(last) : "";
  return <div className="flex flex-col items-start gap-1">
    {last ? <span><time dateTime={last.at} title={ago(last.at, new Date())} className="tabular-nums">{when(last.at)}</time>{person && <span className="text-muted-foreground">, by <bdi translate="no">{person}</bdi></span>}</span>
      : data ? <span className="text-muted-foreground">Not in the record</span>
        : !problem && <span aria-busy="true"><span className="sr-only">Reading…</span><Skeleton className="h-4 w-32" /></span>}
    {problem && <>
      <span role="status" className="text-muted-foreground" data-testid="customer-last-sign-in-problem">{data ? "It could not be read again. " : "Could not be read. "}{problem.why}</span>
      <RetryButton onRetry={retry} retrying={loading} />
    </>}
  </div>;
}

export function ActivityLink({ username }: { username: string }) {
  return <Link to="/activity" search={{ customer: username }} className={buttonVariants({ variant: "outline", size: "sm" })} data-testid="customer-all-activity">All activity<span className="sr-only"> of {username}</span></Link>;
}

export function RecentActivity({ username, model }: { username: string; model: CustomersModel }) {
  const { data, problem, loading, retry } = useCustomerRecord(username, false, recentChanges, model.changes);
  const { sites, sitesRead } = model;
  const domains = useMemo(() => sitesRead ? new Map(sites.map((site) => [site.account_id, site.domain])) : undefined, [sites, sitesRead]);
  return <>
    {problem && <ProblemAlert problem={data ? { ...problem, next: `${problem.next} What is below is from the last successful read.` } : problem} onRetry={retry} retrying={loading} testId="customer-activity-problem" />}
    {!data ? !problem && <div className="flex flex-col gap-2" aria-busy="true"><span className="sr-only">Loading the recent activity…</span><Skeleton className="h-10 w-full" /><Skeleton className="h-10 w-full" /></div>
      : data.items.length === 0 ? <div className="text-sm text-muted-foreground" data-testid="customer-activity-empty">{emptyWords("changes", false, true)[1]}</div>
        : <EntryDays record="changes" entries={data.items} domains={domains} now={new Date()} />}
  </>;
}
