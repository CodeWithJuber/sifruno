// Moving several hosting accounts from one cPanel server, as one list: the
// selection, the combined review, the line each account shows while the
// list runs, the report, and what this browser keeps between visits. No
// server and no React, and only type imports, so the node tests load it
// alone.
//
// What the server allows decides the shape (internal/wizard, base 12def30):
// - one website job at a time, for the whole server (runner.go:74
//   maxRunning = 1; a second start is refused with "Another website is
//   being created right now", runner.go:237);
// - each move ends its own connection to the old server: the last step
//   removes the key and drops the WHM login (migrate.go:500 calls
//   removeKey, migrate.go:1223; whmsource/sessions.go:125 Finish). The next account needs a new
//   connection, so the admin signs in to WHM again for it; the page does
//   not keep the login to do it for them;
// - the server keeps the newest 50 jobs that did not succeed (job.go:163),
//   so a list holds at most 50 accounts and the report reads each back.
import type { SourceAccount } from "./migration-api";
import type { MovePhp, PhpChoice } from "./migration-php";
import type { WebsiteJob } from "./wordpress-api";

export const maxQueue = 50;

const plural = (n: number, one: string, many = `${one}s`) => `${n} ${n === 1 ? one : many}`;

// ---- The list: a filter, ticks and a count --------------------------------------

// Whether an account matches what the person typed: its name or its main
// domain holds the text, letters in any case. A plain substring test, in
// one pass: never a regular expression built from what was typed.
export function matchesAccount(account: Pick<SourceAccount, "user" | "domain">, query: string): boolean {
  const q = query.trim().toLowerCase();
  if (!q) return true;
  return account.user.toLowerCase().includes(q) || account.domain.toLowerCase().includes(q);
}

export function filterAccounts<T extends Pick<SourceAccount, "user" | "domain">>(accounts: readonly T[], query: string): T[] {
  return accounts.filter((a) => matchesAccount(a, query));
}

// "Select all shown" ticks every shown account, or unticks them when all
// are ticked; ticks on accounts the filter hides stay as they are. The
// order is the old server's list order.
export function toggleShown(accounts: readonly Pick<SourceAccount, "user">[], selected: readonly string[], shown: readonly Pick<SourceAccount, "user">[]): string[] {
  const shownUsers = new Set(shown.map((a) => a.user));
  const all = shown.length > 0 && shown.every((a) => selected.includes(a.user));
  const next = new Set(selected);
  for (const user of shownUsers) { if (all) next.delete(user); else next.add(user); }
  return accounts.map((a) => a.user).filter((user) => next.has(user));
}

// The state of "Select all shown": ticked, partly ticked or not.
export function shownState(selected: readonly string[], shown: readonly Pick<SourceAccount, "user">[]): "all" | "some" | "none" {
  const n = shown.filter((a) => selected.includes(a.user)).length;
  return n === 0 ? "none" : n === shown.length ? "all" : "some";
}

// The line beside the list: how many are shown and how many ticked.
export function listCount(total: number, shown: number, selected: number): string {
  const showing = shown === total ? plural(total, "hosting account") : `${shown} of ${plural(total, "hosting account")} shown`;
  return selected ? `${showing}, ${selected} selected` : showing;
}

// Why the list's button cannot start a review yet, or undefined.
export function selectionProblem(selected: number): string | undefined {
  if (selected === 0) return "Tick at least one hosting account.";
  if (selected > maxQueue) return `Select at most ${maxQueue} at a time. The server keeps the record of the newest ${maxQueue} moves, and the report reads each one back.`;
  return undefined;
}

// ---- The review: cannot be moved, needs a choice, ready -------------------------

export interface CannotMove { user: string; domain: string; why: string }
export interface QueueReview { cannot: CannotMove[]; choose: SourceAccount[]; ready: SourceAccount[] }

export const needsChoice = (plan: MovePhp | undefined): plan is MovePhp => Boolean(plan && !plan.php_installed);

// The selection in three groups, each in the old server's order: those
// that cannot be moved, with the server's reason, which the list leaves
// out; those whose PHP version this server does not have, which need a
// choice; and the ready ones.
export function reviewSelection(accounts: readonly SourceAccount[], selected: readonly string[]): QueueReview {
  const out: QueueReview = { cannot: [], choose: [], ready: [] };
  const picked = new Set(selected);
  for (const a of accounts) {
    if (!picked.has(a.user)) continue;
    picked.delete(a.user);
    if (a.problem) out.cannot.push({ user: a.user, domain: a.domain, why: a.problem });
    else if (needsChoice(a.php_plan)) out.choose.push(a);
    else out.ready.push(a);
  }
  for (const user of picked) out.cannot.push({ user, domain: "", why: "The old server no longer lists this hosting account." });
  return out;
}

// The PHP choice a start sends: nothing when the version is installed (or
// the server did not say), else the person's choice, "nearest" only when
// there is a nearest version. Same rule as migration-php.ts phpChoiceFor.
export function startChoice(plan: MovePhp | undefined, choice: PhpChoice | undefined): PhpChoice | undefined {
  if (!needsChoice(plan)) return undefined;
  return choice === "nearest" && plan.php_nearest ? "nearest" : "install";
}

// What the review says is not carried, before anything is copied. Email
// and DNS stay on the old server for every account (internal/hostaccounts
// README, Migration: "Mail and DNS stay on the old server"). An account
// moved with another PHP version changes. The rest (other domains, some
// cron lines, database users the server cannot make) is known only when
// each copy reads its account, so the review says that and the report
// lists it.
export function notCarriedBefore(choose: readonly SourceAccount[], choices: Readonly<Record<string, PhpChoice>>): string[] {
  const lines = ["Email and DNS stay on the old server for every website: mail keeps arriving there, and nothing changes in DNS until you change it."];
  for (const a of choose) {
    const plan = a.php_plan!;
    if (startChoice(plan, choices[a.user]) === "nearest") lines.push(`${a.domain} runs PHP ${plan.php_nearest} here instead of PHP ${plan.php}, and may not work the same.`);
  }
  lines.push("What each account holds that cannot move as it is (other domains, some cron lines, some database users) is read when its copy starts. The report lists it for each website.");
  return lines;
}

export function reviewTitle(r: QueueReview): string {
  const moving = r.choose.length + r.ready.length;
  return moving === 0 ? "None of the selected accounts can be moved" : `Move ${plural(moving, "website")} from the old server`;
}

// ---- The list while it runs ------------------------------------------------------

// What the page keeps of each account: the waiting ones, the ones it left
// out and why, and the move's job once it started. copying, copied and
// failed come from the job, which the server keeps.
export type QueueState = "waiting" | "skipped" | "stopped" | "refused";
export interface QueueItem { user: string; domain: string; php?: PhpChoice; job?: string; state: QueueState; why?: string }
export interface MoveQueue { host: string; address: string; ssh_port: string; started: string; items: QueueItem[]; stopping: boolean }

// A job read back from the server, or "missing" when the server no longer
// has it.
export type JobRead = WebsiteJob | "missing";

// A move still holds the server's one job slot while its copy, its first
// comparison or its key step runs.
export const copyRunning = (job: Pick<WebsiteJob, "state" | "steps">) => job.state === "running" || job.steps.some((s) => s.state === "running");

export type LineState = "waiting" | "copying" | "copied" | "failed" | "skipped" | "stopped" | "unknown";
export interface QueueLine { state: LineState; label: string; detail: string; tone: "info" | "success" | "warning" | "danger" | "neutral" }

export function queueLine(item: QueueItem, job: JobRead | undefined, current = false): QueueLine {
  if (item.job) {
    if (job === "missing") return { state: "unknown", label: "Not known", detail: "The server no longer keeps this move's record (it keeps the newest 50).", tone: "warning" };
    if (!job) return { state: "unknown", label: "Reading…", detail: "", tone: "neutral" };
    if (copyRunning(job)) {
      const at = job.steps.findIndex((s) => s.state === "running" || s.state === "pending");
      const step = job.steps[at >= 0 ? at : job.steps.length - 1];
      return { state: "copying", label: "Copying", detail: at >= 0 ? `Step ${at + 1} of ${job.steps.length}: ${step.title}` : "Finishing", tone: "info" };
    }
    if (job.state === "succeeded") return { state: "copied", label: "Copied", detail: "Ready for its last steps.", tone: "success" };
    return { state: "failed", label: "Failed", detail: job.error?.why || job.error?.what || "The move stopped.", tone: "danger" };
  }
  switch (item.state) {
    case "skipped": return { state: "skipped", label: "Left out", detail: item.why ?? "", tone: "neutral" };
    case "stopped": return { state: "stopped", label: "Not started", detail: "You pressed Stop.", tone: "neutral" };
    case "refused": return { state: "failed", label: "Not started", detail: item.why ?? "The server refused to start it.", tone: "danger" };
    default: return { state: "waiting", label: current ? "Next" : "Waiting", detail: "", tone: "neutral" };
  }
}

// The account the list starts next, or -1: the first waiting one, unless
// Stop was pressed.
export function nextIndex(q: Pick<MoveQueue, "items" | "stopping">): number {
  return q.stopping ? -1 : q.items.findIndex((i) => i.state === "waiting" && !i.job);
}

// The account whose move holds the server's job slot now, or -1.
export function runningIndex(q: Pick<MoveQueue, "items">, jobs: Readonly<Record<string, JobRead>>): number {
  return q.items.findIndex((i) => {
    const job = i.job ? jobs[i.job] : undefined;
    return Boolean(job && job !== "missing" && copyRunning(job));
  });
}

// The list is over when nothing runs and nothing waits (or Stop was pressed),
// and every started move was read back.
export function queueOver(q: MoveQueue, jobs: Readonly<Record<string, JobRead>>): boolean {
  if (runningIndex(q, jobs) >= 0) return false;
  if (q.items.some((i) => i.job && !jobs[i.job])) return false;
  return nextIndex(q) < 0;
}

// Stop: the running move finishes, no other starts. Waiting accounts
// become "not started".
export function stopQueue(q: MoveQueue): MoveQueue {
  return { ...q, stopping: true, items: q.items.map((i) => i.state === "waiting" && !i.job ? { ...i, state: "stopped" } : i) };
}

export function countLines(q: MoveQueue, jobs: Readonly<Record<string, JobRead>>): Record<LineState, number> {
  const out: Record<LineState, number> = { waiting: 0, copying: 0, copied: 0, failed: 0, skipped: 0, stopped: 0, unknown: 0 };
  for (const item of q.items) out[queueLine(item, item.job ? jobs[item.job] : undefined).state]++;
  return out;
}

// The report's heading: green only when every account was copied; any
// account left behind makes it a warning that says what was left.
export function queueSummary(q: MoveQueue, jobs: Readonly<Record<string, JobRead>>): { tone: "success" | "warning"; title: string; left: string } {
  const c = countLines(q, jobs);
  const total = q.items.length;
  const left = [c.failed && `${c.failed} failed`, c.skipped && `${c.skipped} left out`, c.stopped && `${c.stopped} not started`, c.unknown && `${c.unknown} not known`].filter(Boolean).join(", ");
  if (c.copied === total) return { tone: "success", title: total === 1 ? "The website was copied." : `All ${total} websites were copied.`, left: "" };
  return { tone: "warning", title: `${c.copied} of ${plural(total, "website")} copied.`, left: left ? `${left[0].toUpperCase()}${left.slice(1)}.` : "" };
}

// The report's "Not carried", first: what each copied or failed move's own
// record says it left out or changed (the job's notes), by account.
export function reportNotCarried(q: MoveQueue, jobs: Readonly<Record<string, JobRead>>): { user: string; domain: string; notes: string[] }[] {
  const out: { user: string; domain: string; notes: string[] }[] = [];
  for (const item of q.items) {
    const job = item.job ? jobs[item.job] : undefined;
    if (!job || job === "missing" || !job.migration || job.migration.notes.length === 0) continue;
    out.push({ user: item.user, domain: job.domain || item.domain, notes: job.migration.notes });
  }
  return out;
}

// ---- A new connection for the next account ---------------------------------------

// Before the next account starts on a new connection, the account is
// checked against the list WHM just sent: gone, or with a reason it cannot
// move now, it is left out; its PHP may be installed by now (an earlier
// account installed it), and then nothing is asked.
export function checkBeforeStart(item: QueueItem, accounts: readonly SourceAccount[]): { skip: string } | { php: PhpChoice | undefined } {
  const a = accounts.find((x) => x.user === item.user);
  if (!a) return { skip: "The old server no longer lists this hosting account." };
  if (a.problem) return { skip: a.problem };
  return { php: startChoice(a.php_plan, item.php) };
}

// The old server's SSH key on a new connection is the one the admin
// confirmed for the first account of this list: the same server answered,
// so the list confirms it again without asking. Any other key stops and
// asks, as the first connection did.
export function sameHostKey(confirmed: string, offered: string | undefined): boolean {
  return Boolean(confirmed) && confirmed === offered;
}

// ---- What this browser keeps ---------------------------------------------------------

// The list lives in this browser's storage so a reload or a closed tab can
// pick it up: the old server's name, WHM address and SSH port, and per account its
// name, main domain, PHP choice, the move's job id once started, and why it
// was left out. Never the WHM login, never a fingerprint: storeQueue copies
// only these fields.
export const queueStorageKey = "sifruno.move-queue.v1";

export function storeQueue(q: MoveQueue): string {
  return JSON.stringify({
    host: q.host, address: q.address, ssh_port: q.ssh_port, started: q.started, stopping: q.stopping,
    items: q.items.map((i) => ({ user: i.user, domain: i.domain, state: i.state, ...(i.php ? { php: i.php } : {}), ...(i.job ? { job: i.job } : {}), ...(i.why ? { why: i.why } : {}) })),
  });
}

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const text = (v: unknown, max: number): v is string => typeof v === "string" && v.length <= max;
const states: readonly string[] = ["waiting", "skipped", "stopped", "refused"];

// readQueue reads what storeQueue wrote; anything else (another version, a
// hand-edited value) is undefined, and the page starts afresh.
export function readQueue(raw: string | null): MoveQueue | undefined {
  if (!raw || raw.length > 200_000) return undefined;
  let v: unknown;
  try { v = JSON.parse(raw); } catch { return undefined; }
  if (!object(v) || !text(v.host, 253) || !v.host || !text(v.address, 2048) || /\s/.test(v.address) || !text(v.ssh_port, 5) || !/^(?:[1-9][0-9]{0,4})?$/.test(v.ssh_port) || !text(v.started, 40) || !Number.isFinite(Date.parse(v.started)) || typeof v.stopping !== "boolean") return undefined;
  if (!Array.isArray(v.items) || v.items.length === 0 || v.items.length > maxQueue) return undefined;
  const items: QueueItem[] = [];
  for (const i of v.items) {
    if (!object(i) || !text(i.user, 32) || !/^[a-z][a-z0-9_]{2,31}$/.test(i.user) || !text(i.domain, 253) || !states.includes(String(i.state))) return undefined;
    if (!(i.php === undefined || i.php === "install" || i.php === "nearest") || !(i.job === undefined || (text(i.job, 32) && /^[a-f0-9]{32}$/.test(i.job))) || !(i.why === undefined || text(i.why, 1000))) return undefined;
    items.push({ user: i.user, domain: i.domain, state: i.state as QueueState, ...(i.php ? { php: i.php as PhpChoice } : {}), ...(i.job ? { job: i.job as string } : {}), ...(i.why ? { why: i.why as string } : {}) });
  }
  return { host: v.host, address: v.address, ssh_port: v.ssh_port, started: v.started, stopping: v.stopping, items };
}

// After a reload, a move this browser started but did not get to note (the
// page closed between the start and its answer) is found in the server's
// list of moves: same old server, same account, started after the list.
export function adoptJobs(q: MoveQueue, jobs: readonly WebsiteJob[]): MoveQueue {
  const started = Date.parse(q.started);
  const taken = new Set(q.items.map((i) => i.job).filter(Boolean));
  let changed = false;
  const items = q.items.map((i) => {
    if (i.job || i.state !== "waiting") return i;
    const found = jobs.find((j) => j.kind === "migration" && j.migration && !taken.has(j.id) && j.migration.source_host === q.host && j.migration.source_user === i.user && Date.parse(j.created_at) >= started);
    if (!found) return i;
    taken.add(found.id); changed = true;
    return { ...i, job: found.id };
  });
  return changed ? { ...q, items } : q;
}

// What a reload could and could not rebuild, said plainly on return.
export function resumeNote(q: MoveQueue): string {
  const started = q.items.filter((i) => i.job).length;
  const waiting = q.items.filter((i) => !i.job && i.state === "waiting").length;
  const parts = [started ? `${plural(started, "move")} read back from the server.` : "No move had started yet."];
  if (waiting) parts.push(`The ${waiting === 1 ? "account" : `${waiting} accounts`} still waiting ${waiting === 1 ? "was" : "were"} kept by this browser only, with ${waiting === 1 ? "its" : "their"} PHP choice; the server does not know ${waiting === 1 ? "it" : "them"} yet. Sign in to WHM again to go on.`);
  return parts.join(" ");
}
