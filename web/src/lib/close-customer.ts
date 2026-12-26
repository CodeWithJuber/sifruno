import { backupFailedProblem, backupProgress, progressText } from "./delete-website";
import type { BackupsNow, JobSeen } from "./delete-website";
import { customersUnder, resellerStays } from "./resellers";
import { customerLabel } from "./website-customers";

// Closing a customer, from the Customers page: for each of the customer's
// websites the admin keeps it or deletes it, then one typed confirmation,
// then the run: the backups asked for, each delete one at a time, and the
// login removed last. Pure pieces, so node tests check the order, the stops
// and Try again without a browser; customers/CloseCustomer.tsx draws them.
//
// There is no server route that closes a customer. The run is the panel's
// existing requests, one after another, and nothing is kept on the server
// between them:
//  - POST /api/v1/websites/sites/{account_id}/backups (internal/api/backups.go
//    back-up-website, 202 {running}), then GET …/backups until the job's
//    own result is there (delete-website.ts backupProgress);
//  - POST /api/v1/websites/sites/{account_id}/delete (internal/api/websites.go
//    delete-website, internal/wizard/remove.go RemoveSite), with the
//    website's domain as confirm_domain;
//  - POST /api/v1/session/customers/{username}/delete
//    (internal/operator/customer_admin.go deleteCustomer), last.
// What happens to a deleted website's files, databases and backups is said
// only by delete-website.ts (deleteLists, afterDeleteBackups); this file
// adds no sentence of its own about it.

// ---- Who sees it ----------------------------------------------------------------

export const removeLoginRoute = "POST /api/v1/session/customers/{username}/delete";
export const deleteRoute = "POST /api/v1/websites/sites/{account_id}/delete";
export const readBackupsRoute = "GET /api/v1/websites/sites/{account_id}/backups";
export const startBackupRoute = "POST /api/v1/websites/sites/{account_id}/backups";
const customersRoute = "GET /api/v1/session/customers";

// An admin's own session only (not a customer, not an admin viewing as
// one), and only with the routes to read the logins and remove one.
export function canCloseCustomer(viewer: { restricted: boolean; can: (route: string) => boolean }): boolean {
  return !viewer.restricted && viewer.can(removeLoginRoute) && viewer.can(customersRoute);
}

// ---- The customer's websites ----------------------------------------------------

interface ListedSite { account_id: string; domain: string; state: string; revision?: number }
interface ListedLogin { username: string; websites: readonly string[]; under?: string }

export type Choice = "keep" | "delete";

// One website of the customer, as the dialog lists it. others: the other
// customer logins that open it, in name order. revision: the hosting
// account's, as the page read it.
export interface Row { id: string; domain: string; state: string; revision?: number; others: string[] }

// The customer's websites in domain order, and how many it was given that
// the websites list does not have (deleted since). fallback: the websites
// to list when the login itself is no longer on the list.
export function rowsFor(username: string, logins: readonly ListedLogin[], siteOf: (id: string) => ListedSite | undefined, fallback: readonly string[] = []): { rows: Row[]; missing: number } {
  const login = logins.find((item) => item.username === username);
  const ids = [...new Set(login ? login.websites : fallback)];
  const rows: Row[] = [];
  for (const id of ids) {
    const site = siteOf(id);
    if (!site) continue;
    const others = logins.filter((login) => login.username !== username && login.websites.includes(id)).map((login) => login.username).sort((a, b) => a.localeCompare(b));
    rows.push({ id, domain: site.domain, state: site.state, ...(site.revision !== undefined ? { revision: site.revision } : {}), others });
  }
  rows.sort((a, b) => a.domain.localeCompare(b.domain));
  return { rows, missing: ids.length - rows.length };
}

// Every website starts as "keep". A delete cannot be undone, and the panel
// cannot know which websites a leaving customer takes with them (a moved
// domain, a site handed to someone else); so the admin chooses Delete for
// each one on purpose. A shared website gets a note saying why it matters.
export const defaultChoice = (): Choice => "keep";

export function defaultChoices(rows: readonly Row[]): Map<string, Choice> {
  return new Map(rows.map((row) => [row.id, defaultChoice()]));
}

// Beside a website another customer login also opens.
export function sharedNote(others: readonly string[]): string {
  if (others.length === 0) return "";
  return `Also opened by ${customerLabel(others)}. Deleting it takes it from ${others.length === 1 ? "them" : "each of them"} too, so it is kept unless you choose Delete.`;
}

// The other customer logins that open a website once this login is gone:
// the "logins" deleteLists names under Stays.
export const loginsAfter = (row: Pick<Row, "others">) => [...row.others];

// ---- The plan --------------------------------------------------------------------

export type Step =
  | { kind: "backup"; id: string; domain: string }
  | { kind: "delete"; id: string; domain: string }
  | { kind: "login"; username: string };

// The safe order: every backup asked for first, then each delete, one at a
// time, then the login last. Websites in the order the dialog lists them.
export function planClose(username: string, rows: readonly Row[], choices: ReadonlyMap<string, Choice>, backUp: ReadonlySet<string>): Step[] {
  const deleting = rows.filter((row) => choices.get(row.id) === "delete");
  return [
    ...deleting.filter((row) => backUp.has(row.id)).map((row): Step => ({ kind: "backup", id: row.id, domain: row.domain })),
    ...deleting.map((row): Step => ({ kind: "delete", id: row.id, domain: row.domain })),
    { kind: "login", username },
  ];
}

export function stepLabel(step: Step): string {
  switch (step.kind) {
    case "backup": return `Back up ${step.domain}`;
    case "delete": return `Delete ${step.domain}`;
    case "login": return `Remove the login ${step.username}`;
  }
}

export const websitesCount = (n: number) => n === 1 ? "1 website" : `${n} websites`;

// ---- Words of the question --------------------------------------------------------

export const dialogTitle = (username: string) => `Close ${username}?`;
export const dialogDescription = (websites: number) =>
  websites === 0 ? "They have no websites here, so the panel only removes their login." : "Choose what happens to each of their websites. The panel then removes their login, last.";
export const noWebsites = "This login has no websites on this server";
export const missingLine = (n: number) => `${n === 1 ? "1 website given to this login is" : `${n} websites given to this login are`} no longer on the server.`;
// The short dialog's words for a website already partly deleted
// (websites/DeleteWebsite.tsx).
export const partlyLine = "This removes its database. It cannot be undone.";

export function confirmLabel(deletes: number): string {
  return deletes === 0 ? "Remove login" : `Delete ${websitesCount(deletes)} and remove login`;
}

export function confirmHeading(deletes: number): string {
  return deletes === 0 ? "No website is deleted" : `${deletes === 1 ? "This website is" : `These ${deletes} websites are`} deleted`;
}

// Why one typed name is enough: the delete route itself needs each
// website's domain; the panel sends it.
export function domainsLine(deletes: number): string {
  if (deletes === 0) return "";
  return deletes === 1
    ? "Deleting a website needs its domain as confirmation. After this one confirmation, the panel sends the domain for you."
    : "Deleting a website needs its domain as confirmation. After this one confirmation, the panel sends each domain for you.";
}

export function orderLine(backups: number, deletes: number): string {
  if (deletes === 0) return "The panel removes the login only. Every website stays as it is.";
  const parts = [backups ? (backups === 1 ? "the backup you asked for" : "the backups you asked for") : "", deletes === 1 ? "the website" : "each website, one at a time", "the login last"].filter(Boolean);
  return `In this order: ${parts.slice(0, -1).join(", then ")}, then ${parts[parts.length - 1]}. If a step is refused, or the panel cannot tell whether it happened, it stops there and does not remove the login.`;
}

// The login's own words (Customers.tsx, Remove login).
export const loginGoesLine = (username: string, people = 0) => `Then the login ${username} is removed: the customer is signed out and cannot sign in again.${people === 0 ? "" : people === 1 ? " So is the 1 person who signs in for them too." : ` So are the ${people} people who sign in for them too.`}`;

export const leaveLine = "Stop, or leaving the page, ends the run after the step being sent. Steps already sent cannot be undone; the rest are not sent. Nothing is kept on the server to finish later.";

export const confirmFieldLabel = (username: string) => `Type ${username} to confirm`;
export const confirmHint = "Their sign-in name, in full.";
export function confirmProblem(typed: string, username: string): string {
  if (typed === "") return `Type ${username} to confirm.`;
  return typed === username ? "" : `That is not ${username}. Type the sign-in name exactly as it is shown.`;
}

// Kept websites: what stays and who can still open it. stateText: the
// website's state as the page shows it (website-view.ts stateFact), the only
// thing the page knows of it; whether visitors reach it is not known here.
export const keptState = (stateText: string) => `Stays as it is: ${stateText}.`;
export function keptWho(row: Pick<Row, "others">, username: string, loginRemoved: boolean): string {
  if (!loginRemoved) return row.others.length === 0 ? `${username} can still open it.` : `${customerLabel([username, ...row.others].sort((a, b) => a.localeCompare(b)))} can still open it.`;
  return row.others.length === 0 ? "No customer login can open it now." : `${customerLabel(row.others)} can still open it.`;
}

// ---- Telling the answers apart ------------------------------------------------------

export interface Problem { what: string; why: string; next: string; technical: string; status: number }

// Any of the panel's API errors (websites-api, customers-api,
// site-backups-api) as a Problem: they all carry status, why, next and
// technical, with the message as what happened.
export function problemOf(error: unknown, what: string): Problem {
  if (error instanceof Error && typeof (error as { status?: unknown }).status === "number" && typeof (error as { why?: unknown }).why === "string") {
    const e = error as Error & { status: number; why: string; next?: string; technical?: string };
    return { what: e.message || what, why: e.why, next: e.next ?? "", technical: e.technical ?? "", status: e.status };
  }
  if (error instanceof Error && error.message) return { what, why: error.message, next: "", technical: error.name, status: 0 };
  return { what, why: "Something unexpected went wrong in the panel.", next: "", technical: "unknown error", status: 0 };
}

// refused: the server said no (or nothing was sent), so the step did not
// happen. partly: a delete that removed part of the website (the hosting
// account first), then failed; the server lists what went and what is left.
// unknown: the panel cannot tell whether it happened.
export type Kind = "refused" | "partly" | "unknown";

// Read in the handlers and clients, not guessed:
//  - status 0 is the client's own: a lost or late answer, or one it cannot
//    read. Its technical starts with the request; a POST was sent, so its
//    outcome is unknown. A failure before the POST (reading the session for
//    its CSRF token, a value the panel's checks refused) sent nothing.
//  - 500, 502, 504: no clear answer.
//  - A delete's RemoveFailure.Why with "Removed before that: …" (remove.go
//    RemoveSite) means part of the website went: partly, whatever the
//    status (websiteRemoveError maps the failed step's reason to 409, 422
//    or 503).
//  - 503 from delete-website (websiteRemoveError) otherwise: "… Nothing was
//    removed." is the server's own account; "cannot tell" and "May still be
//    on the server" are not, nor is the bare "could not delete the website"
//    without a RemoveFailure.
//  - 503 from the login route (operator_unavailable) says "nothing changed".
//  - 503 from the backup start comes before any job starts (backupSite,
//    backupReadySite, backupStartError); Try again reads the backups first
//    anyway, so a job that did start is waited for, not started twice.
//  - Every other status is the server's no.
export function outcomeKind(step: Step["kind"], problem: Pick<Problem, "status" | "why" | "technical">): Kind {
  const { status, why, technical } = problem;
  if (status === 0) return /^POST /.test(technical) ? "unknown" : "refused";
  if (step === "delete" && /Removed before that:/.test(why)) return "partly";
  if (status >= 500 && status !== 503) return "unknown";
  if (status !== 503) return "refused";
  if (step === "delete") {
    if (/cannot tell|May still be on the server/.test(why)) return "unknown";
    return /nothing was removed/i.test(why) ? "refused" : "unknown";
  }
  if (step === "login") return /nothing changed/i.test(why) ? "refused" : "unknown";
  return "refused";
}

// ---- The run ------------------------------------------------------------------------

export type Outcome =
  // checked: the answer was lost, and a later read showed it happened.
  | { result: "done"; checked?: boolean; detail?: string }
  // Not on the server any more when it was read again, and not known to be
  // by this run.
  | { result: "gone" }
  // ran: a backup that started and ended failed (not a no from the server).
  | { result: "refused"; problem: Problem; ran?: boolean }
  // A delete that removed part of the website, then failed.
  | { result: "partly"; problem: Problem }
  // Not sent: a check the panel makes before it could not be made.
  | { result: "blocked"; problem: Problem }
  // Not sent: the login is a reseller with customers, and stays.
  | { result: "stays"; problem: Problem }
  // job: the backup the server said it started (to follow it on Try again);
  // at: when the request was sent, by this browser's clock.
  | { result: "unknown"; problem: Problem; job?: JobSeen; at?: string };

export type Outcomes = readonly (Outcome | undefined)[];

export const isDone = (outcome: Outcome | undefined) => outcome?.result === "done" || outcome?.result === "gone";

// The first step not done: where a run, or Try again, starts.
export function firstOpen(outcomes: Outcomes, total: number): number {
  for (let i = 0; i < total; i += 1) if (!isDone(outcomes[i])) return i;
  return total;
}

// ---- What changed since the page read it ------------------------------------------

// Who opens a website is the panel's own list of logins: giving a website to
// another login does not change the website's revision
// (customer_admin.go setCustomerWebsites), so the delete's revision check
// does not catch it. Before it sends the first backup or delete, and again
// before the first delete when backups ran in between, the run reads the
// websites and logins again. A website chosen for deletion that is not as
// the admin saw it stops the run before anything more is sent, and the
// admin chooses again with the websites as they are now. A change made in
// the moment between that read and the delete cannot be seen by the page.
export interface Change { id: string; domain: string; what: string[]; now: string }

export interface Fresh { sites: readonly ListedSite[]; logins: readonly ListedLogin[] }

// stateText: a state in the page's words (website-view.ts stateFact).
export function changesFor(username: string, rows: readonly Row[], steps: readonly Step[], outcomes: Outcomes, fresh: Fresh, stateText: (state: string) => string): Change[] {
  const login = fresh.logins.find((item) => item.username === username);
  const changes: Change[] = [];
  steps.forEach((step, i) => {
    if (step.kind !== "delete" || isDone(outcomes[i])) return;
    const site = fresh.sites.find((item) => item.account_id === step.id);
    const row = rows.find((item) => item.id === step.id);
    // Not on the server any more: Try again's reconcile says so.
    if (!site || !row) return;
    const others = fresh.logins.filter((item) => item.username !== username && item.websites.includes(step.id)).map((item) => item.username).sort((a, b) => a.localeCompare(b));
    const added = others.filter((name) => !row.others.includes(name));
    const what: string[] = [];
    if (login && !login.websites.includes(step.id)) what.push(`It is no longer given to ${username}.`);
    if (added.length) what.push(`It is now also opened by ${customerLabel(added)}.`);
    if (site.state !== row.state) what.push(`Its state is now ${stateText(site.state)} (it was ${stateText(row.state)}).`);
    if (what.length === 0 && site.revision !== undefined && row.revision !== undefined && site.revision !== row.revision) what.push("It was changed after the page read it.");
    if (what.length === 0) return;
    changes.push({ id: step.id, domain: step.domain, what, now: `Now: ${stateText(site.state)}. Other customer logins that open it: ${others.length ? customerLabel(others) : "none"}.` });
  });
  return changes;
}

// A reseller that got customers since the page read it: the server would
// refuse to remove its login, but only after its websites were deleted. So the
// same read stops the run, in the words that the page has for it.
export function staysFor(username: string, logins: readonly ListedLogin[]): Problem | undefined {
  const names = customersUnder(username, logins);
  if (names.length === 0) return undefined;
  const words = resellerStays(username, names);
  return { what: words.title, why: words.text, next: words.next, technical: `GET /api/v1/session/customers, read again before this step, lists ${names.length} under ${username}; the step was not sent`, status: 409 };
}

export const changedTitle = "Nothing more was sent: a website chosen for deletion changed since the page read it.";
export const changedNext = "Choose again for each website, as it is now, and type the sign-in name again. Steps already done stay done and are not sent again.";
export const checkLine = "Just before it sends the first delete, the panel reads the logins and websites again and stops if a website to delete was given to another login or changed. A change made in the moment between that read and the delete cannot be seen.";
export const typedReset = "The choices changed, so type the sign-in name again.";

// ---- The run -------------------------------------------------------------------------

export interface CloseDeps {
  startBackup: (id: string) => Promise<JobSeen>;
  // The website's backups (GET …/backups); undefined when this viewer may
  // not read them.
  readBackups?: (id: string) => Promise<BackupsNow>;
  // Deletes the website with its domain as confirmation; answers the
  // server's account of what it removed.
  deleteSite: (id: string) => Promise<{ detail: string }>;
  removeLogin: () => Promise<void>;
  // Reads the websites and logins again: why the login stays (staysFor), or
  // what changed for the websites still to delete (changesFor). Throws when
  // they cannot be read.
  check?: (outcomes: Outcomes) => Promise<Change[] | Problem>;
  // Whether the website, or the login, is still on the server's list, read
  // again. Throws when it cannot be read.
  listed?: (step: Step) => Promise<boolean>;
  sleep: (ms: number) => Promise<void>;
  stopped: () => boolean;
  now: () => Date;
  pollMs: number;
  onStep?: (index: number) => void;
  onOutcome?: (index: number, outcome: Outcome) => void;
}

export interface CloseEnd {
  outcomes: (Outcome | undefined)[];
  // The step the run stopped at (refused, unknown, or Stop pressed before
  // it was sent); undefined when every step is done.
  at?: number;
  // Stop was pressed: the step at "at" was not sent.
  stopped: boolean;
  // Websites to delete that changed: nothing at "at" or after was sent.
  changes?: Change[];
}

// Reads that may fail in a row while a backup is followed, or waited for,
// before the panel stops counting on them.
export const readFailuresAllowed = 3;

const watchStopped = (domain: string): Problem => ({
  what: `The panel stopped following the backup of ${domain}.`,
  why: "You pressed Stop while it ran. A backup already started keeps running on the server; its result shows on the website's Backups tab.",
  next: "", technical: "", status: 0,
});

// Waits while a job runs for the website. read: the last read; failed: the
// reads kept failing, so whether a job runs is not known.
async function untilIdle(id: string, deps: CloseDeps): Promise<{ read?: BackupsNow; failed?: Problem; stopped: boolean }> {
  if (!deps.readBackups) return { stopped: false };
  let failures = 0;
  for (;;) {
    let read: BackupsNow;
    try { read = await deps.readBackups(id); } catch (error) {
      failures += 1;
      if (failures >= readFailuresAllowed) return { failed: problemOf(error, "The backups could not be loaded."), stopped: false };
      if (deps.stopped()) return { stopped: true };
      await deps.sleep(deps.pollMs);
      continue;
    }
    failures = 0;
    if (!read.running) return { read, stopped: false };
    if (deps.stopped()) return { read, stopped: true };
    await deps.sleep(deps.pollMs);
  }
}

// Follows a backup the server started until its own result says how it
// ended (backupProgress, as the Delete website dialog does).
async function follow(step: Extract<Step, { kind: "backup" }>, job: JobSeen, at: string, deps: CloseDeps): Promise<Outcome> {
  if (!deps.readBackups) return { result: "unknown", job, at, problem: { what: `The panel cannot follow the backup of ${step.domain}.`, why: "This session may not read the website's backups.", next: "", technical: `${readBackupsRoute} is not allowed for this session`, status: 0 } };
  let failures = 0;
  let last: Problem | undefined;
  for (;;) {
    if (deps.stopped()) return { result: "unknown", job, at, problem: watchStopped(step.domain) };
    await deps.sleep(deps.pollMs);
    let read: BackupsNow;
    try { read = await deps.readBackups(step.id); failures = 0; } catch (error) {
      failures += 1;
      last = problemOf(error, "The backups could not be loaded.");
      if (failures >= readFailuresAllowed) return { result: "unknown", job, at, problem: { ...last, what: `The panel could not check the backup of ${step.domain}.` } };
      continue;
    }
    const progress = backupProgress(read, job);
    if (progress.kind === "running") continue;
    if (progress.kind === "done") return { result: "done" };
    if (progress.kind === "failed") return { result: "refused", ran: true, problem: backupFailedProblem(progress.result) };
    return { result: "unknown", job, at, problem: { what: `The panel could not tell how the backup of ${step.domain} ended.`, why: progressText(progress), next: "", technical: "", status: 0 } };
  }
}

// A backup an earlier attempt may have started: the job the server named,
// or, when the answer was lost, a backup that began after the request was
// sent (two minutes' grace for the server's clock).
function earlierBackup(read: BackupsNow, before: Outcome | undefined): Outcome | undefined {
  if (before?.result !== "unknown") return undefined;
  if (before.job) {
    const progress = backupProgress(read, before.job);
    if (progress.kind === "done") return { result: "done", checked: true };
    if (progress.kind === "failed") return { result: "refused", ran: true, problem: backupFailedProblem(progress.result) };
    return undefined;
  }
  const last = read.last_backup;
  if (before.at && last && last.kind === "backup" && last.status === "succeeded" && Date.parse(last.started_at) >= Date.parse(before.at) - 120000) return { result: "done", checked: true };
  return undefined;
}

async function backupStep(step: Extract<Step, { kind: "backup" }>, before: Outcome | undefined, deps: CloseDeps): Promise<Outcome | "stopped"> {
  // A job running now (an earlier attempt's, or another) is waited for.
  const idle = await untilIdle(step.id, deps);
  if (idle.stopped) {
    if (before?.result === "unknown") return { ...before, problem: watchStopped(step.domain) };
    return "stopped";
  }
  // An earlier attempt's backup that cannot be checked is not started again.
  if (idle.failed && before?.result === "unknown") return { ...before, problem: { ...idle.failed, what: `The panel could not check whether the earlier backup of ${step.domain} is still running, so it did not start another.` } };
  if (idle.read) { const earlier = earlierBackup(idle.read, before); if (earlier) return earlier; }
  if (deps.stopped()) return "stopped";
  const at = deps.now().toISOString();
  let job: JobSeen;
  try { job = await deps.startBackup(step.id); } catch (error) {
    const problem = problemOf(error, `The backup of ${step.domain} did not start.`);
    return outcomeKind("backup", problem) === "unknown" ? { result: "unknown", problem, at } : { result: "refused", problem };
  }
  return follow(step, job, at, deps);
}

// A 404 for a website or login: read the list again. Not there: done, when
// this run sent the step before and its answer was lost (the first request
// did it), else gone (someone else did). undefined: still there, or the
// list could not be read; the 404 stands as the server's no.
async function absentAfter404(step: Step, before: Outcome | undefined, deps: CloseDeps): Promise<Outcome | undefined> {
  if (!deps.listed) return undefined;
  try {
    if (await deps.listed(step)) return undefined;
  } catch { return undefined; }
  return before?.result === "unknown" ? { result: "done", checked: true } : { result: "gone" };
}

async function deleteStep(step: Extract<Step, { kind: "delete" }>, before: Outcome | undefined, deps: CloseDeps): Promise<Outcome | "stopped"> {
  // The server's delete does not wait for a running backup, restore or
  // restore test; the panel does (deleteWaits). When it cannot read whether
  // one runs, it does not send the delete.
  const idle = await untilIdle(step.id, deps);
  if (idle.stopped || deps.stopped()) return "stopped";
  if (idle.failed) return { result: "blocked", problem: { ...idle.failed, what: `The panel could not read whether a backup or restore of ${step.domain} is running, so it did not send the delete.` } };
  try {
    const done = await deps.deleteSite(step.id);
    return { result: "done", detail: done.detail };
  } catch (error) {
    const problem = problemOf(error, `${step.domain} was not deleted.`);
    if (problem.status === 404) { const absent = await absentAfter404(step, before, deps); if (absent) return absent; }
    const kind = outcomeKind("delete", problem);
    return kind === "unknown" ? { result: "unknown", problem, at: deps.now().toISOString() } : kind === "partly" ? { result: "partly", problem: { ...problem, what: `${step.domain} was only partly deleted.` } } : { result: "refused", problem };
  }
}

async function loginStep(step: Extract<Step, { kind: "login" }>, before: Outcome | undefined, deps: CloseDeps): Promise<Outcome> {
  try {
    await deps.removeLogin();
    return { result: "done" };
  } catch (error) {
    const problem = problemOf(error, `The login ${step.username} was not removed.`);
    if (problem.status === 404) { const absent = await absentAfter404(step, before, deps); if (absent) return absent; }
    return outcomeKind("login", problem) === "unknown" ? { result: "unknown", problem, at: deps.now().toISOString() } : { result: "refused", problem };
  }
}

// One step after another, from the first not done. A step done before is
// never sent again. The run stops at the first step not done, at a change
// in a website still to delete, and at Stop (between steps, or while it
// waits for a backup); the login is removed only when every step before it
// is done.
export async function runClose(steps: readonly Step[], before: Outcomes, deps: CloseDeps): Promise<CloseEnd> {
  const outcomes: (Outcome | undefined)[] = steps.map((_, i) => before[i]);
  let checked = false;
  let backupSince = false;
  for (let index = 0; index < steps.length; index += 1) {
    if (isDone(outcomes[index])) continue;
    if (deps.stopped()) return { outcomes, at: index, stopped: true };
    deps.onStep?.(index);
    const step = steps[index];
    if (step.kind !== "login" && deps.check && (!checked || (step.kind === "delete" && backupSince))) {
      let changes: Change[] | Problem;
      try { changes = await deps.check(outcomes); } catch (error) {
        const outcome: Outcome = { result: "blocked", problem: { ...problemOf(error, "The websites and logins could not be read."), what: `The panel could not read the websites and logins again before “${stepLabel(step)}”, so it sent nothing more.` } };
        outcomes[index] = outcome;
        deps.onOutcome?.(index, outcome);
        return { outcomes, at: index, stopped: false };
      }
      if (!Array.isArray(changes)) {
        const outcome: Outcome = { result: "stays", problem: changes };
        outcomes[index] = outcome;
        deps.onOutcome?.(index, outcome);
        return { outcomes, at: index, stopped: false };
      }
      checked = true;
      backupSince = false;
      if (changes.length) return { outcomes, at: index, stopped: false, changes };
      if (deps.stopped()) return { outcomes, at: index, stopped: true };
    }
    const outcome = step.kind === "backup" ? await backupStep(step, outcomes[index], deps)
      : step.kind === "delete" ? await deleteStep(step, outcomes[index], deps)
      : await loginStep(step, outcomes[index], deps);
    if (step.kind === "backup") backupSince = true;
    if (outcome === "stopped") return { outcomes, at: index, stopped: true };
    outcomes[index] = outcome;
    deps.onOutcome?.(index, outcome);
    if (!isDone(outcome)) return { outcomes, at: index, stopped: false };
  }
  return { outcomes, stopped: false };
}

// ---- Try again ------------------------------------------------------------------------

// Before Try again sends anything, the websites and the logins are read
// again, and each step not done is set by what the server has now:
//  - a website no longer listed: its delete is done if its last answer was
//    lost (it happened), else gone; a backup of it is gone too;
//  - the login no longer listed: likewise;
//  - an answer that was lost is kept, so the run knows the step was sent:
//    it waits for that backup, or takes its result, before starting
//    another, and a delete or login sent again that answers 404 counts as
//    done once a read confirms it is gone;
//  - any other step not done is cleared, to be sent again (the run first
//    checks that the websites to delete are as the admin chose them).
export function reconcile(steps: readonly Step[], outcomes: Outcomes, fresh: { siteIds: ReadonlySet<string>; usernames: ReadonlySet<string> }): (Outcome | undefined)[] {
  return steps.map((step, i) => {
    const outcome = outcomes[i];
    if (isDone(outcome)) return outcome;
    const present = step.kind === "login" ? fresh.usernames.has(step.username) : fresh.siteIds.has(step.id);
    if (!present) {
      if (step.kind !== "backup" && outcome?.result === "unknown") return { result: "done", checked: true };
      return { result: "gone" };
    }
    if (outcome?.result === "unknown") return outcome;
    return undefined;
  });
}

// ---- The report -------------------------------------------------------------------------

export function outcomeWord(outcome: Outcome | undefined, sent: boolean): string {
  if (!outcome) return sent ? "Running…" : "Not sent";
  switch (outcome.result) {
    case "done": return outcome.checked ? "Done (seen when read again)" : "Done";
    case "gone": return "Already gone when read again";
    case "refused": return outcome.ran ? "Failed" : "Refused";
    case "partly": return "Partly deleted";
    case "blocked": return "Not sent (could not check)";
    case "stays": return "Not sent";
    case "unknown": return "Not known";
  }
}

export type Stop = Extract<Outcome, { result: "refused" | "partly" | "blocked" | "stays" | "unknown" }>;

export function kindLine(outcome: Stop): string {
  switch (outcome.result) {
    case "refused": return outcome.ran ? "Failed: the backup ran and did not succeed." : "Refused: the server said no, and why.";
    case "partly": return "Partly deleted: the server removed part of the website, then a later step failed.";
    case "blocked": return "Not sent: the panel could not check that it was safe to send.";
    case "stays": return "Not sent: a reseller's login cannot be removed while it has customers.";
    case "unknown": return "Not known: the panel cannot tell whether this step happened.";
  }
}

// What to do at a stop. A refusal's own next step stays where it is about
// the session or too many requests; Try again re-reads, so "reload" is not
// needed.
export function stopNext(outcome: Stop, step: Step): string {
  const label = stepLabel(step);
  switch (outcome.result) {
    case "unknown": return `Press Try again: the panel first reads the websites and logins again, to see whether “${label}” happened, and does not send again a step that is done.`;
    case "partly": return `Press Try again: the panel reads the websites and logins again and shows ${step.kind === "delete" ? step.domain : "the website"} as it is now, so you choose again whether to delete what is left of it. The login is removed only after that.`;
    case "blocked": return `Try again in a minute: the panel checks again before it sends “${label}”. Nothing already done is sent again.`;
    case "stays": return outcome.problem.next;
    case "refused": {
      const own = [401, 403, 429].includes(outcome.problem.status) && outcome.problem.next ? `${outcome.problem.next} ` : "";
      return `${own}Put right what the message says, then press Try again: it reads the websites and logins again and continues from “${label}”. Nothing already done is sent again.`;
    }
  }
}

export const stoppedNext = (step: Step) => `Press Try again to continue from “${stepLabel(step)}”. Nothing already done is sent again.`;

export interface Deleted { id: string; domain: string; detail?: string }

export interface Report {
  finished: boolean;
  title: string;
  summary: string;
  deleted: Deleted[];
  // Partly deleted by this run: some of it removed, the rest still there.
  partly: { id: string; domain: string }[];
  notDeleted: { id: string; domain: string }[];
  // The login is gone: removed by this run, or already gone (loginGone).
  loginRemoved: boolean;
  loginGone: boolean;
}

// earlier: websites deleted by an earlier run of this dialog, before the
// admin chose again.
export function reportOf(username: string, steps: readonly Step[], end: CloseEnd, kept: number, earlier: readonly Deleted[] = []): Report {
  const deletes = steps.map((step, i) => ({ step, outcome: end.outcomes[i] })).filter((x): x is { step: Extract<Step, { kind: "delete" }>; outcome: Outcome | undefined } => x.step.kind === "delete");
  const deleted: Deleted[] = [...earlier, ...deletes.filter((x) => isDone(x.outcome)).map((x) => ({ id: x.step.id, domain: x.step.domain, ...(x.outcome?.result === "done" && x.outcome.detail ? { detail: x.outcome.detail } : {}) }))];
  const partly = deletes.filter((x) => x.outcome?.result === "partly").map((x) => ({ id: x.step.id, domain: x.step.domain }));
  const notDeleted = deletes.filter((x) => !isDone(x.outcome) && x.outcome?.result !== "partly").map((x) => ({ id: x.step.id, domain: x.step.domain }));
  const last = end.outcomes[steps.length - 1];
  const loginRemoved = isDone(last);
  const loginGone = last?.result === "gone";
  const finished = end.at === undefined;
  const parts = [
    deleted.length ? `deleted ${websitesCount(deleted.length)}` : "",
    kept ? `kept ${websitesCount(kept)}` : "",
  ].filter(Boolean);
  if (finished) {
    const login = loginGone ? `${username}'s login was already removed` : `removed ${username}'s login`;
    // A user name is never capitalised.
    const head = parts.length ? `${parts.join(" and ").replace(/^./, (ch) => ch.toUpperCase())}, and ${login}.` : loginGone ? `The login ${username} was already removed.` : `Removed ${username}'s login.`;
    return { finished, title: `Closed ${username}`, summary: head, deleted, partly, notDeleted, loginRemoved, loginGone };
  }
  const done = [
    deleted.length ? `Deleted ${websitesCount(deleted.length)} so far.` : "",
    partly.length ? `${websitesCount(partly.length)} partly deleted.` : "",
    deleted.length || partly.length ? "" : "No website was deleted.",
  ].filter(Boolean).join(" ");
  const at = end.outcomes[end.at ?? 0];
  const why = end.changes?.length ? "A website chosen for deletion changed since the page read it, so nothing more was sent."
    : end.stopped ? "You pressed Stop."
    : at?.result === "unknown" ? "The panel could not tell whether the last step happened."
    : at?.result === "partly" ? "A website was only partly deleted."
    : at?.result === "blocked" ? "The panel could not check that the next step was safe to send, so it did not send it."
    : at?.result === "stays" ? `${username} is a reseller with customers, so nothing more was sent.`
    : at?.result === "refused" && at.ran ? "A backup failed."
    : "A step was refused.";
  return {
    finished, title: `${username} is not closed yet`,
    summary: `${why} ${done} ${notDeleted.length ? `${websitesCount(notDeleted.length)} still to delete. ` : ""}The login ${username} was not removed.`,
    deleted, partly, notDeleted, loginRemoved, loginGone,
  };
}

// The page's line after the dialog closes.
export function noticeOf(report: Report): { text: string; tone: "done" | "partial" } {
  return { text: report.summary, tone: report.finished ? "done" : "partial" };
}
