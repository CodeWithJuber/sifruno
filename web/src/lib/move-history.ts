// The admin's recent moves: which of the server's recent website jobs are
// moves, each one's line in plain words (Move a website here's list), what
// the page says about the server's limits, and which websites of the
// Websites list are being moved in. No server and no React; the node tests
// load it with move-queue.ts and move-page.ts.
//
// What the server allows decides the words (internal/wizard, base e1e99cb):
// - one website job runs at a time, for the whole server (runner.go
//   maxRunning = 1), so a move started while another website is made or
//   moved is refused;
// - the server keeps the newest 50 jobs that did not succeed and up to 2000
//   that succeeded, and its list (GET /api/v1/websites/jobs) answers only
//   the newest 20 of every kind (job.go maxJobs, maxSucceeded, maxListed).
//   So this is the recent moves, never every move ever made;
// - the Websites list names only websites whose job succeeded
//   (internal/api/websites.go listWebsites), so a running move has no row
//   until it is copied.
import type { WebsiteJob } from "./wordpress-api";
import { holdsSlot, restartWhat } from "./move-queue";
import { failureTechnical, moveStatus, problemBody } from "./move-page";

// How many jobs the server's list answers at most (job.go maxListed).
export const listedJobs = 20;

// Where a move is, for a person: copying; copied but finishing its last
// step (the key) or comparing; copied and waiting for the admin; marked
// ready for Cutover; failed; or stopped by a panel restart.
export type MoveState = "running" | "finishing" | "comparing" | "copied" | "ready" | "failed" | "stopped";
export interface MoveProblem { what: string; why: string; next: string; technical: string }
export interface MoveLine {
  id: string;
  // The move's own page, the one Home's "See what happened" opens.
  to: string;
  // Empty only while the move reads the old server.
  domain: string;
  // The hosting account's name, which the website keeps here.
  account: string;
  // The old server's name, or "a cPanel backup file", in the server's words.
  from: string;
  title: string;
  origin: string;
  // Said under the name when it has no domain: why not.
  nameNote: string;
  state: MoveState;
  label: string;
  detail: string;
  tone: "info" | "success" | "warning" | "danger";
  // The step a running move is at (1-based) and how many there are; 0 when it is not running.
  step: number;
  steps: number;
  // When the move started (RFC 3339), for the page to show on the reader's clock.
  started: string;
  // The words of the one link to the move's page.
  open: string;
  problem?: MoveProblem;
  // The website's hosting account here, once it is copied; "" before.
  accountId: string;
  // The move still works on the server: it copies, compares, or ends its last step.
  busy: boolean;
}

const archive = "a cPanel backup file";
// The server says the same restart words for every website job (job.go
// restartWhat, restartWhy, restartNext: "being created", "the job", "create
// it again"); a move's line says them for a move. The server's own words
// stay under Technical details.
const restartWords = {
  what: "The panel restarted while this website was being moved.",
  why: "The panel stopped before the move ended, so it does not know how far the last step got.",
  next: "Check Websites and Accounts, remove what was left, then start the move again.",
};
const comparingNow = (job: WebsiteJob) => Boolean(job.migration?.verify?.running) || job.steps.some((s) => s.name === "verify" && s.state === "running");

// One move's line, or undefined for a website the wizard creates.
export function moveLine(job: WebsiteJob): MoveLine | undefined {
  const m = job.migration;
  if (job.kind !== "migration" || !m) return undefined;
  const account = m.source_user || job.username;
  const from = m.source_host;
  const base = {
    id: job.id, to: `/websites/move/${job.id}`, domain: job.domain, account, from,
    title: job.domain || (account ? `Hosting account ${account}` : "A website"),
    origin: job.domain && account ? `From ${from}, hosting account ${account}` : `From ${from}`,
    nameNote: job.domain ? "" : job.state === "running" ? "Its domain shows once the website has been read." : "It stopped before the website's domain was read.",
    started: job.created_at, accountId: job.result?.account_id ?? "", step: 0, steps: job.steps.length,
    busy: holdsSlot(job) || comparingNow(job),
  };
  if (job.state === "running") {
    const at = job.steps.findIndex((s) => s.state === "running" || s.state === "pending");
    return { ...base, state: "running", label: "Copying", tone: "info", open: "Open the move", step: at + 1,
      detail: at >= 0 ? `Step ${at + 1} of ${job.steps.length}: ${job.steps[at].title}` : "Finishing" };
  }
  if (job.state === "failed") {
    const stopped = job.error?.what === restartWhat;
    const what = job.error?.what || "The website was not moved.";
    const problem: MoveProblem = stopped ? { ...restartWords, technical: failureTechnical(job.id, job.error) }
      : { what, why: problemBody(what, job.error?.why ?? ""), next: job.error?.next || "Start again from Move a website here.", technical: failureTechnical(job.id, job.error) };
    return { ...base, state: stopped ? "stopped" : "failed", label: stopped ? "Stopped" : "Failed", tone: stopped ? "warning" : "danger", open: "See what happened", problem,
      detail: !holdsSlot(job) ? "" : from === archive ? "The server is still deleting the uploaded backup file." : "The server is still removing its key from the old server." };
  }
  if (comparingNow(job)) return { ...base, state: "comparing", label: "Comparing", tone: "info", open: "Open the move", detail: "Comparing the copy with the old website." };
  if (holdsSlot(job)) return { ...base, state: "finishing", label: "Finishing", tone: "info", open: "Open the move",
    detail: from === archive ? "Copied. Its last step deletes the uploaded backup file." : "Copied. Its last step removes the move's key from the old server." };
  if (m.gate === "ready") return { ...base, state: "ready", label: "Ready for Cutover", tone: "success", open: "Open the move", detail: moveStatus(job, m.gate) };
  return { ...base, state: "copied", label: "Copied", tone: "success", open: "Its last steps", detail: moveStatus(job, m.gate) };
}

// The moves among the server's recent jobs, newest first.
export function recentMoves(jobs: readonly WebsiteJob[]): MoveLine[] {
  return jobs.flatMap((job) => moveLine(job) ?? []).sort((a, b) => Date.parse(b.started) - Date.parse(a.started));
}

export const underWay = (line: Pick<MoveLine, "busy">) => line.busy;

// Whether the server still works on a website: the page reads its list
// again until it is done.
export function serverBusy(jobs: readonly WebsiteJob[]): boolean {
  return jobs.some((job) => holdsSlot(job) || comparingNow(job));
}

// The move that holds the server's one slot now, if a move holds it.
export function slotMove(jobs: readonly WebsiteJob[]): MoveLine | undefined {
  const holder = jobs.find((job) => holdsSlot(job));
  return holder ? moveLine(holder) : undefined;
}

// What the page says while the server's one slot is taken: by a move, or by
// a website being created. "" when it is free.
export function slotNote(jobs: readonly WebsiteJob[]): string {
  const holder = jobs.find((job) => holdsSlot(job));
  if (!holder) return "";
  return holder.kind === "migration"
    ? "This server moves or creates one website at a time, so a new move can start once this one has ended."
    : "A website is being created on this server right now. It makes one website at a time, so a new move can start once that has ended.";
}

// The line under the list's heading: recent, not every move ever made.
export function historyLead(): string {
  return `Moves under way and the latest ones, from the ${listedJobs} most recent websites created or moved on this server; an older move is not listed.`;
}

// The list has no move. With fewer than 20 jobs answered nothing older was
// left out; with 20, an older move may exist.
export function emptyHistory(jobCount: number): { title: string; text: string } {
  return { title: "No recent moves", text: jobCount >= listedJobs
    ? `None of the ${listedJobs} most recent websites created or moved on this server was a move; an older move is not listed. Moves you start below are listed here.`
    : "Moves you start below are listed here while they run and after they end." };
}

export interface ReadProblem { what: string; why: string; next: string; technical: string; status: number }

// A read of the list that failed, on Move a website here: the rest of the
// page still works.
export function historyReadProblem(p: ReadProblem): ReadProblem {
  return { what: "The recent moves could not be read.", why: p.why, technical: p.technical, status: p.status,
    next: p.status === 401 ? "Sign in again. A move that is running goes on on the server." : "Press Try again in a moment. A move that is running goes on on the server, and you can still start a move below." };
}

// The same, on the Websites list: every website is still listed.
export function movesReadProblem(p: ReadProblem): ReadProblem {
  return { what: "Moves in progress could not be read.", why: p.why, technical: p.technical, status: p.status,
    next: p.status === 401 ? "Sign in again." : "Press Try again. Every website is still listed; only the mark on a website being moved here is missing." };
}

// ---- The Websites list ------------------------------------------------------------

// A website is being moved in from the start of its move until it is
// marked ready for Cutover (as Get started counts it): its row says so once
// it is copied. A running move has no row yet (the list names only copied
// websites), so it is said above the table instead of a made-up row. The
// newest move of a website speaks for it.
const movingIn: readonly MoveState[] = ["finishing", "comparing", "copied"];
export function movesIntoWebsites(sites: readonly { account_id: string }[], jobs: readonly WebsiteJob[]): { rows: Map<string, MoveLine>; arriving: MoveLine[] } {
  const listed = new Set(sites.map((s) => s.account_id));
  const seen = new Set<string>();
  const rows = new Map<string, MoveLine>();
  const lines = recentMoves(jobs);
  for (const line of lines) {
    if (!line.accountId || !listed.has(line.accountId) || seen.has(line.accountId)) continue;
    seen.add(line.accountId);
    if (movingIn.includes(line.state)) rows.set(line.accountId, line);
  }
  return { rows, arriving: lines.filter((l) => l.state === "running") };
}

// The one line above the table for a move with no row yet.
export function arrivingText(line: MoveLine): string {
  const name = line.domain || `hosting account ${line.account}`;
  const where = line.step > 0 ? `step ${line.step} of ${line.steps}` : "finishing";
  return `Moving ${name} here from ${line.from}: ${where}. It is listed below once it is copied.`;
}

// What a website's row says while it is being moved in.
export function rowMoveText(line: MoveLine): string {
  if (line.state === "finishing") return "Being moved here. Copied; its last step is running.";
  return `Being moved here. ${line.detail}`;
}
