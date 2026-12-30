import { useCallback, useEffect, useState } from "react";
import { Link } from "@tanstack/react-router";
import { ChevronRight, Info } from "lucide-react";
import { SectionHeader } from "@/components/section-header";
import { StatusLight } from "@/components/ui/status-light";
import type { StatusTone } from "@/components/ui/status-light";
import { Skeleton } from "@/components/ui/skeleton";
import { ProblemAlert } from "@/components/problem-alert";
import type { Problem } from "@/components/problem-alert";
import { dateLabel } from "@/lib/api";
import { emptyHistory, historyLead, historyLines, historyReadProblem, recentMovesPollMs, rereadDelay, serverBusy, slotMove, slotNote, withExtras } from "@/lib/move-history";
import type { MoveLine, RecentJob } from "@/lib/move-history";
import { parseJobList, readTimeoutMs, request, WordPressApiError } from "@/lib/wordpress-api";
import { useShell } from "@/shell/context";

// Move a website here's recent moves: the moves among the server's recent
// website jobs, each with its state in plain words, when it started (the
// reader's clock) and one link to its own page; and, by the choice where a
// move starts, that the server is busy with another website. The words live
// in lib/move-history.ts.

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

const rowLink = "inline-flex items-center gap-1 text-sm font-medium text-primary underline-offset-4 hover:underline pointer-coarse:min-h-11";
const tones: Record<MoveLine["tone"], StatusTone> = { info: "info", success: "success", warning: "warning", danger: "danger" };

// The server is making or moving a website now: a new move would be
// refused until it ends. One plain line by the choice of where the website
// is, where a person starts one, with a link to the move that holds it. Not
// said from an answer the list could not read again.
export function MoveBusyNote({ jobs }: { jobs: RecentJob[] | undefined }) {
  const note = jobs ? slotNote(jobs) : "";
  if (!note) return null;
  const holder = slotMove(jobs ?? []);
  return <div className="flex items-start gap-2 text-sm text-foreground" data-testid="move-busy">
    <Info className="size-4 shrink-0 translate-y-0.5 text-muted-foreground" aria-hidden="true" />
    <p className="min-w-0">{note}{holder && <>{" "}<Link to="/websites/move/$jobId" params={{ jobId: holder.id }} className="font-medium text-primary underline underline-offset-4" data-testid="move-busy-open">
      Open the move<span className="sr-only">: {holder.title}</span>
    </Link></>}</p>
  </div>;
}

// One move: its name, state and link, then what it is at. A move that
// failed or stopped says what happened and what to do; why, and the
// technical words, are on its own page.
function HistoryLine({ line }: { line: MoveLine }) {
  const detail = line.problem && !line.stale ? "" : line.detail;
  // On a phone the link comes after the words; from the sm width up it sits
  // at the end of the name's line.
  return <li className="grid min-w-0 grid-cols-1 items-start gap-x-4 gap-y-1 px-4 py-3 text-sm sm:grid-cols-[minmax(0,1fr)_auto] md:px-6" data-testid="move-history-line" data-job={line.id} data-state={line.state} data-stale={line.stale ? "true" : undefined}>
    <div className="flex min-w-0 flex-col gap-1">
      <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
        <span className="min-w-0 font-medium wrap-anywhere text-foreground" data-testid="move-history-name">
          {line.domain ? <bdi translate="no">{line.domain}</bdi> : <>Hosting account <span translate="no">{line.account}</span></>}
        </span>
        <span data-testid="move-history-state"><StatusLight tone={tones[line.tone]} label={line.label} /></span>
      </div>
      {line.problem && <p className="wrap-anywhere text-foreground" data-testid="move-history-problem">{line.problem.what} {line.problem.next}</p>}
      {detail && <p className="wrap-anywhere text-foreground" data-testid="move-history-detail">{detail}</p>}
      <p className="text-xs wrap-anywhere text-muted-foreground">
        <span data-testid="move-history-origin">{line.origin}</span> · <span data-testid="move-history-when"><time dateTime={line.started}>{dateLabel(line.started)}</time></span>
        {line.nameNote && <> · <span data-testid="move-history-name-note">{line.nameNote}</span></>}
      </p>
    </div>
    <Link to="/websites/move/$jobId" params={{ jobId: line.id }} className={`${rowLink} justify-self-start`} data-testid="move-history-open">
      {line.open}<span className="sr-only">: {line.title}</span><ChevronRight className="size-4 shrink-0 rtl:rotate-180" aria-hidden="true" />
    </Link>
  </li>;
}

export function MoveHistory({ recent }: { recent: Recent }) {
  const { jobs, problem, loading, retry } = recent;
  const lines = jobs ? historyLines(jobs, problem) : [];
  const empty = jobs ? emptyHistory(jobs.length) : undefined;
  const lead = historyLead(jobs?.length ?? 0);
  return <section className="flex flex-col gap-3" aria-labelledby="move-history-heading" aria-busy={loading && !jobs ? true : undefined} data-testid="move-history">
    <SectionHeader id="move-history-heading" title="Recent moves">{lines.length > 0 && lead ? <p data-testid="move-history-lead">{lead}</p> : null}</SectionHeader>
    {problem && <ProblemAlert problem={historyReadProblem(problem)} onRetry={retry} retrying={loading} testId="move-history-read-problem" />}
    {!jobs && loading && <div className="flex flex-col gap-2" data-testid="move-history-loading"><span className="sr-only">Reading the recent moves</span><Skeleton className="h-16 w-full" /><Skeleton className="h-16 w-full" /></div>}
    {jobs && lines.length === 0 && empty && <p className="text-sm text-muted-foreground" data-testid="move-history-empty">{empty.title} {empty.text}</p>}
    {lines.length > 0 && <ol role="list" aria-label="Recent moves" className="flex flex-col divide-y divide-border rounded-lg border border-border bg-card" data-testid="move-history-lines">
      {lines.map((line) => <HistoryLine key={line.id} line={line} />)}
    </ol>}
  </section>;
}
