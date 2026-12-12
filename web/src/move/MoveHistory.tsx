import { useCallback, useEffect, useState } from "react";
import { Link } from "@tanstack/react-router";
import { ArrowRight, CircleCheck, CircleDashed, CircleMinus, CircleSlash, CircleX, Info, LoaderCircle } from "lucide-react";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { buttonVariants } from "@/components/ui/button";
import { Skeleton } from "@/components/ui/skeleton";
import { ProblemAlert } from "@/components/problem-alert";
import type { Problem } from "@/components/problem-alert";
import { dateLabel } from "@/lib/api";
import { emptyHistory, historyLead, historyLines, historyReadProblem, recentMovesPollMs, rereadDelay, serverBusy, slotMove, slotNote, withExtras } from "@/lib/move-history";
import type { MoveLine, MoveProblem, MoveState, RecentJob } from "@/lib/move-history";
import { parseJobList, readTimeoutMs, request, WordPressApiError } from "@/lib/wordpress-api";
import { useShell } from "@/shell/context";

// Move a website here's recent moves: the moves among the server's recent
// website jobs, each with its state in plain words, when it started (the
// reader's clock) and one link to its own page; and, at the top of the
// page, that the server makes one website at a time while it is busy. The
// words live in lib/move-history.ts.

// ---- Reading the server's recent jobs -------------------------------------------

// The server's recent website jobs (GET /api/v1/websites/jobs, the newest
// 20 of every kind), for this list and for the Websites list's mark on a
// website being moved in. Read when the page opens, on the header's
// Refresh and on Try again, and again every 5 seconds while the server
// still works on a website (lib/move-history.ts serverBusy), so a running
// move's step and its end show without a reload. A read that fails keeps
// the last answer, which the list then marks as what the last read found,
// and reads again by itself, less often while it keeps failing (at most a
// minute apart), except after a sign-in ended.
// It lives here, not in move-state.ts, because the Websites list uses it:
// move-state.ts brings the move screens' API clients and New website with it.

// The list as wordpress-api.ts reads it, with the two fields its reader
// leaves out (lib/move-history.ts withExtras): when a website was deleted
// since, and a move's domain known from its start.
const jobsURL = "/api/v1/websites/jobs";
async function readRecentJobs(signal: AbortSignal): Promise<RecentJob[]> {
  const raw = await request("list", jobsURL, { timeoutMs: readTimeoutMs, signal });
  const jobs = parseJobList(raw);
  if (!jobs) throw new WordPressApiError(0, "The recent moves could not be read.", "The server's answer was not in the form the panel expects.", "Reload the page. If it happens again, the panel and the server may be different versions.", `GET ${jobsURL}: response did not match the website job contract`);
  return withExtras(raw, jobs);
}

const problemOf = (error: unknown): Problem => error instanceof WordPressApiError
  ? { what: error.message, why: error.detail, next: error.next, technical: error.technical, status: error.status }
  : { what: "The recent moves could not be read.", why: "Something unexpected went wrong in the panel.", next: "Reload the page and try again.", technical: error instanceof Error ? error.name : "unknown error", status: 0 };

export function useRecentMoves(enabled: boolean) {
  const { revision } = useShell();
  const [jobs, setJobs] = useState<RecentJob[]>();
  const [problem, setProblem] = useState<Problem>();
  const [loading, setLoading] = useState(enabled);
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    // Not read (a customer, or an admin viewing as one): nothing of an
    // earlier read is kept, since the screen may stay open across the switch.
    if (!enabled) { setJobs(undefined); setProblem(undefined); setLoading(false); return; }
    let live = true;
    let timer: number | undefined;
    let failures = 0;
    const controller = new AbortController();
    const read = async () => {
      try {
        const next = await readRecentJobs(controller.signal);
        if (!live) return;
        failures = 0;
        setJobs(next); setProblem(undefined);
        if (serverBusy(next)) timer = window.setTimeout(() => void read(), recentMovesPollMs);
      } catch (error) {
        if (!live) return;
        const p = problemOf(error);
        setProblem(p);
        failures += 1;
        const wait = rereadDelay(p.status, failures);
        if (wait > 0) timer = window.setTimeout(() => void read(), wait);
      } finally {
        if (live) setLoading(false);
      }
    };
    setLoading(true);
    void read();
    return () => { live = false; window.clearTimeout(timer); controller.abort(); };
  }, [enabled, revision, attempt]);
  const retry = useCallback(() => setAttempt((n) => n + 1), []);
  return { jobs, problem, loading, retry };
}

type Recent = ReturnType<typeof useRecentMoves>;

// ---- The list ------------------------------------------------------------------------

const icons: Record<MoveState, typeof CircleCheck> = { running: LoaderCircle, finishing: LoaderCircle, comparing: LoaderCircle, copied: CircleCheck, ready: CircleCheck, removed: CircleSlash, failed: CircleX, stopped: CircleMinus };
const spinning = "text-primary motion-safe:animate-spin";
const iconTone: Record<MoveState, string> = { running: spinning, finishing: spinning, comparing: spinning, copied: "text-success", ready: "text-success", removed: "text-muted-foreground", failed: "text-destructive", stopped: "text-warning" };
// A line from the last answer while the list could not be read again: no spinner.
const staleIcon = (state: MoveState) => state === "failed" || state === "stopped" ? icons[state] : CircleDashed;
const badges: Record<MoveLine["tone"], "secondary" | "success" | "warning" | "destructive"> = { info: "secondary", success: "success", warning: "warning", danger: "destructive" };

// The server is making or moving a website now: a new move would be
// refused until it ends. Said above the choice of where the website is,
// where a person starts one, with a link to the move that holds it. Not
// said from an answer the list could not read again.
export function MoveBusyNote({ jobs }: { jobs: RecentJob[] | undefined }) {
  const note = jobs ? slotNote(jobs) : "";
  if (!note) return null;
  const holder = slotMove(jobs ?? []);
  return <Alert variant="info" data-testid="move-busy">
    <Info aria-hidden="true" />
    <AlertDescription className="flex flex-col gap-2">
      <div>{note}</div>
      {holder && <div><Link to="/websites/move/$jobId" params={{ jobId: holder.id }} className={buttonVariants({ size: "sm", variant: "outline" })} data-testid="move-busy-open">
        Open the move<span className="sr-only">: {holder.title}</span><ArrowRight className="rtl:rotate-180" aria-hidden="true" data-icon="inline-end" />
      </Link></div>}
    </AlertDescription>
  </Alert>;
}

// A failed or stopped move's problem in the panel's words: what, why, the
// next step, and the step and ids under Technical details. Not an alert
// role: a list read on load must not announce every old failure.
function LineProblem({ problem, stopped }: { problem: MoveProblem; stopped: boolean }) {
  return <div className={`flex min-w-0 flex-col gap-1 rounded-lg border p-3 ${stopped ? "border-warning/40 bg-warning-surface" : "border-destructive/40 bg-destructive-surface"}`} data-testid="move-history-problem">
    <span className={`font-medium wrap-anywhere ${stopped ? "text-warning" : "text-destructive"}`}>{problem.what}</span>
    {problem.why && <span className="wrap-anywhere text-foreground">{problem.why}</span>}
    <span className="wrap-anywhere text-foreground"><span className="font-medium">Next step:</span> {problem.next}</span>
    {problem.technical && <details className="text-xs">
      <summary className="w-fit cursor-pointer text-muted-foreground underline-offset-4 hover:text-foreground hover:underline">Technical details</summary>
      <div translate="no" className="mt-2 rounded-lg border border-border bg-card p-3 font-mono text-xs wrap-anywhere whitespace-pre-wrap text-foreground">{problem.technical}</div>
    </details>}
  </div>;
}

function HistoryLine({ line }: { line: MoveLine }) {
  const Icon = line.stale ? staleIcon(line.state) : icons[line.state];
  const tone = line.stale ? (line.state === "failed" || line.state === "stopped" ? iconTone[line.state] : "text-warning") : iconTone[line.state];
  return <li className="flex min-w-0 items-start gap-3 p-3 text-sm" data-testid="move-history-line" data-job={line.id} data-state={line.state} data-stale={line.stale ? "true" : undefined}>
    <Icon className={`mt-0.5 size-4 shrink-0 ${tone}`} aria-hidden="true" />
    <div className="flex min-w-0 flex-1 flex-col gap-1">
      <div className="flex min-w-0 flex-wrap items-center justify-between gap-x-3 gap-y-1">
        <span className="min-w-0 font-medium wrap-anywhere text-foreground" data-testid="move-history-name">
          {line.domain ? <bdi translate="no">{line.domain}</bdi> : <>Hosting account <code translate="no">{line.account}</code></>}
        </span>
        <Badge variant={badges[line.tone]} data-testid="move-history-state">{line.label}</Badge>
      </div>
      <span className="wrap-anywhere text-muted-foreground" data-testid="move-history-origin">{line.origin}</span>
      {line.nameNote && <span className="text-muted-foreground" data-testid="move-history-name-note">{line.nameNote}</span>}
      {line.detail && <span className="wrap-anywhere text-foreground" data-testid="move-history-detail">{line.detail}</span>}
      {line.problem && <LineProblem problem={line.problem} stopped={line.state === "stopped"} />}
      <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-2">
        <span className="text-xs text-muted-foreground" data-testid="move-history-when">Started <time dateTime={line.started}>{dateLabel(line.started)}</time></span>
        <Link to="/websites/move/$jobId" params={{ jobId: line.id }} className={buttonVariants({ size: "sm", variant: line.state === "copied" ? "default" : "outline" })} data-testid="move-history-open">
          {line.open}<span className="sr-only">: {line.title}</span><ArrowRight className="rtl:rotate-180" aria-hidden="true" data-icon="inline-end" />
        </Link>
      </div>
    </div>
  </li>;
}

export function MoveHistory({ recent }: { recent: Recent }) {
  const { jobs, problem, loading, retry } = recent;
  const lines = jobs ? historyLines(jobs, problem) : [];
  const empty = jobs ? emptyHistory(jobs.length) : undefined;
  return <section className="flex flex-col gap-3" aria-labelledby="move-history-heading" aria-busy={loading && !jobs ? true : undefined} data-testid="move-history">
    <div className="flex flex-col gap-1">
      <h2 id="move-history-heading">Recent moves</h2>
      <p className="text-sm" data-testid="move-history-lead">{historyLead()}</p>
    </div>
    {problem && <ProblemAlert problem={historyReadProblem(problem)} onRetry={retry} retrying={loading} testId="move-history-read-problem" />}
    {!jobs && loading && <div className="flex flex-col gap-2" data-testid="move-history-loading"><span className="sr-only">Reading the recent moves</span><Skeleton className="h-16 w-full" /><Skeleton className="h-16 w-full" /></div>}
    {jobs && lines.length === 0 && empty && <div className="flex flex-col gap-1 rounded-lg border border-dashed border-border p-4 text-sm" data-testid="move-history-empty">
      <span className="font-medium text-foreground">{empty.title}</span>
      <span className="text-muted-foreground">{empty.text}</span>
    </div>}
    {lines.length > 0 && <ol role="list" aria-label="Recent moves" className="flex flex-col divide-y divide-border rounded-lg border border-border bg-card" data-testid="move-history-lines">
      {lines.map((line) => <HistoryLine key={line.id} line={line} />)}
    </ol>}
  </section>;
}
