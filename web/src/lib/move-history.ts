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
//   the newest 20 of every kind, failed ones and websites deleted since
//   included (job.go maxJobs, maxSucceeded, maxListed). So this is the
//   recent moves, never every move ever made;
// - the Websites list names only websites whose job succeeded
//   (internal/api/websites.go listWebsites), so a running move has no row
//   until it is copied; once it has one, the row carries its move, read
//   from the move's own record (websites.go WebsiteMove), however old;
// - a move runs inside the panel (migrate.go starts it in the panel's own
//   process), so a panel restart stops it: the server then saves it as
//   failed with its restart words (job.go interrupted);
// - a move that fails is saved with its failed step, the later steps
//   skipped and its error while it still says "running"; it says "failed"
//   only once the server has removed what it made here (runner.go fail,
//   undo, up to 3 minutes).
import type { WebsiteMove } from "./websites-api";
import type { WebsiteJob } from "./wordpress-api";
import { holdsSlot, readDelay, restartWhat } from "./move-queue";
import { failureTechnical, moveStatus, problemBody, undoing } from "./move-page";

// How many jobs the server's list answers at most (job.go maxListed).
export const listedJobs = 20;
// How often the page reads the list again while the server still works on
// a website.
export const recentMovesPollMs = 5000;

// ---- What the panel's job reader leaves out ----------------------------------------

// Two fields of the server's job that wordpress-api.ts's reader does not
// keep, and the list needs: when the website the job made was deleted
// (job.go RemovedAt, "" if it was not), and the domain of a website moved
// from another Linux server, known from the start (migrate.go SourceSite,
// "" for the other kinds of move).
export interface JobExtras { removed_at: string; source_site: string }
export type RecentJob = WebsiteJob & JobExtras;

const isObject = (v: unknown): v is Record<string, unknown> => typeof v === "object" && v !== null && !Array.isArray(v);
const dateText = (v: unknown): v is string => typeof v === "string" && v.length <= 64 && Number.isFinite(Date.parse(v));
const domainText = (v: unknown): v is string => typeof v === "string" && v.length <= 253 && /^[a-z0-9](?:[a-z0-9.-]*[a-z0-9])?$/.test(v);

// The jobs as read, each with its extras from the same answer (raw is the
// whole { jobs: [...] } body). An entry for another job, or a value that is
// not a date or a domain, gives "".
export function withExtras(raw: unknown, jobs: readonly WebsiteJob[]): RecentJob[] {
  const entries = isObject(raw) && Array.isArray(raw.jobs) ? raw.jobs : [];
  return jobs.map((job, i) => {
    const entry: unknown = entries[i];
    const own = isObject(entry) && entry.id === job.id ? entry : {};
    const migration = isObject(own.migration) ? own.migration : {};
    return { ...job, removed_at: dateText(own.removed_at) ? own.removed_at : "", source_site: domainText(migration.source_site) ? migration.source_site : "" };
  });
}

type ListedJob = WebsiteJob & Partial<JobExtras>;

// ---- One move's line --------------------------------------------------------------

// Where a move is, for a person: copying; copied but finishing its last
// step (the key) or comparing; copied and waiting for the admin; marked
// ready for Cutover; its website deleted since; failed; or stopped by a
// panel restart.
export type MoveState = "running" | "finishing" | "comparing" | "copied" | "ready" | "removed" | "failed" | "stopped";
export interface MoveProblem { what: string; why: string; next: string; technical: string }
export interface MoveLine {
  id: string;
  // The move's own page, the one Home's "See what happened" opens.
  to: string;
  // Empty only while the move reads the old server and its domain is not known.
  domain: string;
  // The hosting account's name here: the move makes it, with the old account's name.
  account: string;
  // The old server's name, or "a cPanel (or DirectAdmin) backup file", in the server's words.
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
  // The move still works on the server: it copies, compares, ends its last
  // step, or removes what a failed move made.
  busy: boolean;
  // What the last read found, shown while the list could not be read again.
  stale?: boolean;
}

// The server's name for a move from an uploaded file, "a cPanel backup file"
// and the like. A server's name has no spaces.
export const fromBackupFile = (sourceHost: string) => /^a \S+ backup file$/.test(sourceHost);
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
const comparingText = "Comparing the copy with the old website.";

function failure(job: WebsiteJob): MoveProblem {
  if (job.error?.what === restartWhat) return { ...restartWords, technical: failureTechnical(job.id, job.error) };
  const what = job.error?.what || "The website was not moved.";
  return { what, why: problemBody(what, job.error?.why ?? ""), next: job.error?.next || "Start again from Move a website here.", technical: failureTechnical(job.id, job.error) };
}

// One move's line, or undefined for a website the wizard creates.
export function moveLine(job: ListedJob): MoveLine | undefined {
  const m = job.migration;
  if (job.kind !== "migration" || !m) return undefined;
  const account = m.source_user || job.username;
  const from = m.source_host;
  const domain = job.domain || job.source_site || "";
  const failing = undoing(job);
  const base = {
    id: job.id, to: `/websites/move/${job.id}`, domain, account, from,
    title: domain || (account ? `Hosting account ${account}` : "A website"),
    // The account is the one the move makes here; a cPanel move keeps the old account's name for it.
    origin: domain && account ? `From ${from} into hosting account ${account}` : `From ${from}`,
    nameNote: domain ? "" : job.state === "running" && !failing ? "Its domain shows once the website has been read." : "It stopped before the website's domain was read.",
    started: job.created_at, accountId: job.result?.account_id ?? "", step: 0, steps: job.steps.length,
    busy: holdsSlot(job) || comparingNow(job),
  };
  // Failed, while the server still removes what the move made here.
  if (failing) return { ...base, state: "failed", label: "Failed", tone: "danger", open: "See what happened", problem: failure(job), detail: "The server is removing what the move made here." };
  if (job.state === "running") {
    const at = job.steps.findIndex((s) => s.state === "running" || s.state === "pending");
    return { ...base, state: "running", label: "Copying", tone: "info", open: "Open the move", step: at + 1,
      detail: at >= 0 ? `Step ${at + 1} of ${job.steps.length}: ${job.steps[at].title}` : "Finishing" };
  }
  if (job.state === "failed") {
    const stopped = job.error?.what === restartWhat;
    return { ...base, state: stopped ? "stopped" : "failed", label: stopped ? "Stopped" : "Failed", tone: stopped ? "warning" : "danger", open: "See what happened", problem: failure(job),
      detail: !holdsSlot(job) ? "" : fromBackupFile(from) ? "The server is still deleting the uploaded backup file." : "The server is still removing its key from the old server." };
  }
  // The website was deleted from its page since: the server refuses the
  // move's last steps now (migrate.go migrationJob answers 409).
  if (job.removed_at) return { ...base, state: "removed", label: "Website deleted", tone: "info", open: "Open the move",
    detail: "The website was deleted from this server after the move, so its last steps no longer apply." };
  if (comparingNow(job)) return { ...base, state: "comparing", label: "Comparing", tone: "info", open: "Open the move", detail: comparingText };
  if (holdsSlot(job)) return { ...base, state: "finishing", label: "Finishing", tone: "info", open: "Open the move",
    detail: fromBackupFile(from) ? "Copied. Its last step deletes the uploaded backup file." : "Copied. Its last step removes the move's key from the old server." };
  if (m.gate === "ready") return { ...base, state: "ready", label: "Ready for Cutover", tone: "success", open: "Open the move", detail: moveStatus(job, m.gate) };
  return { ...base, state: "copied", label: "Copied", tone: "success", open: "Its last steps", detail: moveStatus(job, m.gate) };
}

// The moves among the server's recent jobs, newest first.
export function recentMoves(jobs: readonly ListedJob[]): MoveLine[] {
  return jobs.flatMap((job) => moveLine(job) ?? []).sort((a, b) => Date.parse(b.started) - Date.parse(a.started));
}

export const underWay = (line: Pick<MoveLine, "busy">) => line.busy;

// After a read that failed, a move that was under way may have gone on, or
// stopped if the panel restarted: its line says it is what the last read
// found, with no spinner. A failure stays a failure; only what the server
// was still doing is old. A move that had ended is as it was.
export function staleLine(line: MoveLine): MoveLine {
  if (!line.busy) return line;
  const detail = `When last read: ${line.detail || line.label}`;
  return line.state === "failed" || line.state === "stopped" ? { ...line, stale: true, detail } : { ...line, stale: true, label: "Not known now", tone: "warning", detail };
}

// The list's lines: the last answer, marked stale while a read failed.
export function historyLines(jobs: readonly ListedJob[], problem: unknown): MoveLine[] {
  const lines = recentMoves(jobs);
  return problem ? lines.map(staleLine) : lines;
}

// Whether the server still works on a website: the page reads its list
// again until it is done.
export function serverBusy(jobs: readonly WebsiteJob[]): boolean {
  return jobs.some((job) => holdsSlot(job) || comparingNow(job));
}

// After a read that failed: when the page reads again by itself, in ms,
// never sooner than while a move runs and twice as long after each failure
// (move-queue.ts readDelay), at most a minute. 0 after a sign-in ended:
// only signing in again helps.
export function rereadDelay(status: number, failures: number): number {
  return status === 401 ? 0 : Math.max(recentMovesPollMs, readDelay(failures));
}

// The move that holds the server's one slot now, if a move holds it.
export function slotMove(jobs: readonly ListedJob[]): MoveLine | undefined {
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

// The line under the list's heading: recent, not every move ever made. The
// server's 20 are attempts of every kind, not 20 websites.
export function historyLead(): string {
  return `Moves under way and recent ones, among the server's ${listedJobs} newest attempts to create or move a website (failed ones included). An older move is not listed.`;
}

// The list has no move. With fewer than 20 jobs answered nothing older was
// left out; with 20, an older move may exist.
export function emptyHistory(jobCount: number): { title: string; text: string } {
  return { title: "No recent moves", text: jobCount >= listedJobs
    ? `None of the server's ${listedJobs} newest attempts to create or move a website was a move, so an older move is not listed. Moves you start below are listed here.`
    : "Moves you start below are listed here while they run and after they end." };
}

export interface ReadProblem { what: string; why: string; next: string; technical: string; status: number }

// What a read that failed means for a move, by its status:
// - 401: the panel answered, so a move that runs goes on; signing in again helps;
// - 0: the panel did not answer, often because it restarted, and a restart
//   stops a move that ran;
// - 503: the server's website creation is not set up (internal/api
//   wordpress.go), so no move can start (migrations.go answers 503 too).
const lostConnection = "If the panel restarted, a move that was running has stopped.";
const notSetUp = "Moves cannot start on this server until website creation is set up.";
const byItself = "the page also tries again by itself";

// A read of the list that failed, on Move a website here.
export function historyReadProblem(p: ReadProblem): ReadProblem {
  const next = p.status === 401 ? "Sign in again. A move that is running goes on on the server."
    : p.status === 0 ? `${lostConnection} Press Try again to see where each move is; ${byItself}.`
    : p.status === 503 ? `${notSetUp} The page tries again by itself; press Try again once it is.`
    : `Press Try again; ${byItself}. A move that is running goes on on the server.`;
  return { what: "The recent moves could not be read.", why: p.why, technical: p.technical, status: p.status, next };
}

// The same, on the Websites list: every website is still listed.
export function movesReadProblem(p: ReadProblem): ReadProblem {
  const next = p.status === 401 ? "Sign in again."
    : p.status === 0 ? `${lostConnection} Press Try again to see where it is; ${byItself}. Every website is still listed.`
    : p.status === 503 ? `${notSetUp} Every website is still listed.`
    : `Press Try again; ${byItself}. Every website is still listed; only a move that is still copying is not shown.`;
  // Each row keeps the mark its website came with: only a move still being
  // copied, which has no row yet, is missing.
  return { what: "Moves still being copied could not be read.", why: p.why, technical: p.technical, status: p.status, next };
}

// ---- The Websites list ------------------------------------------------------------

// A website is being moved in from the start of its move until it is
// marked ready for Cutover (as Get started counts it). Once it is copied
// its row says so, from the move the website carries itself (websites.go
// WebsiteMove, read from the move's own record), so a website whose move
// is older than the server's newest 20 jobs is marked too. A running move
// has no row yet (the list names only copied websites), so it is said
// above the table instead of a made-up row: that line alone comes from the
// server's jobs. A partly deleted website (its hosting account is gone,
// websites.go partlyDeletedWebsite) is not being moved in.
const movingIn: readonly MoveState[] = ["finishing", "comparing", "copied"];
type ListedWebsite = { account_id: string; state?: string; move?: WebsiteMove };
// What a row shows of its move: the link, where it is and the words.
export type RowMark = Pick<MoveLine, "id" | "to" | "state" | "detail" | "busy">;

// A website's mark, in the words of its move's own line (moveLine), or
// undefined when it is not being moved in.
export function siteMoveLine(site: ListedWebsite): RowMark | undefined {
  const m = site.move;
  if (!m || site.state === "partly_deleted" || !movingIn.includes(m.state)) return undefined;
  const base = { id: m.job_id, to: `/websites/move/${m.job_id}`, state: m.state, busy: m.state !== "copied" };
  if (m.state === "comparing") return { ...base, detail: comparingText };
  // A finishing row says its last step runs (rowMoveText); which step it
  // is, the move's own page says.
  if (m.state === "finishing") return { ...base, detail: "" };
  return { ...base, detail: moveStatus({ state: "succeeded", steps: [], error: null }, m.gate) };
}

export function movesIntoWebsites(sites: readonly ListedWebsite[], jobs: readonly ListedJob[]): { rows: Map<string, RowMark>; arriving: MoveLine[] } {
  const rows = new Map<string, RowMark>();
  for (const site of sites) {
    const mark = siteMoveLine(site);
    if (mark && !rows.has(site.account_id)) rows.set(site.account_id, mark);
  }
  // A move the websites were read after is listed already: not said twice.
  const listed = new Set(sites.flatMap((site) => site.move ? [site.move.job_id] : []));
  return { rows, arriving: recentMoves(jobs).filter((l) => l.state === "running" && !listed.has(l.id)) };
}

// What the Websites list shows of the moves: nothing for a customer or an
// admin viewing as one (the list may stay open with the admin's last answer
// in memory). While the jobs could not be read, each row still has the mark
// that came with the websites; only the line of a running move is missing
// (its problem says so), since an old answer would show a move that may
// have ended.
export function websiteMoves(readsMoves: boolean, sites: readonly ListedWebsite[] | undefined, jobs: readonly ListedJob[] | undefined, problem: unknown): { rows: Map<string, RowMark>; arriving: MoveLine[] } {
  if (!readsMoves || !sites) return { rows: new Map(), arriving: [] };
  return movesIntoWebsites(sites, problem || !jobs ? [] : jobs);
}

// The moves of the rows that still compare the copy or end their last
// step: their marks change soon, so each of these moves is read again on
// its own (moveStillChanging), not the whole list, which costs the server
// far more to answer. Each move once, in one order.
export function busyRowMoves(rows: ReadonlyMap<string, RowMark>): string[] {
  return [...new Set([...rows.values()].filter(underWay).map((mark) => mark.id))].sort();
}

// Whether a move read on its own would still give its website's row a
// comparing or finishing mark, by the server's rule (websites.go
// websiteMove): its comparison runs, a step runs, or its key step has not
// ended. Once it would not, the list is read again for the row's new mark.
export function moveStillChanging(job: Pick<WebsiteJob, "kind" | "steps" | "migration">): boolean {
  if (job.kind !== "migration" || !job.migration) return false;
  if (job.migration.verify?.running) return true;
  return job.steps.some((s) => s.state === "running" || (s.name === "key" && s.state !== "done" && s.state !== "failed"));
}

// The one line above the table for a move with no row yet.
export function arrivingText(line: MoveLine): string {
  const name = line.domain || `hosting account ${line.account}`;
  const where = line.step > 0 ? `step ${line.step} of ${line.steps}` : "finishing";
  return `Moving ${name} here from ${line.from}: ${where}. It is listed below once it is copied.`;
}

// What a website's row says while it is being moved in.
export function rowMoveText(line: Pick<MoveLine, "state" | "detail">): string {
  if (line.state === "finishing") return "Being moved here. Copied; its last step is running.";
  return `Being moved here. ${line.detail}`;
}
