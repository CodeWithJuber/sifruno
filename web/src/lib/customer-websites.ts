import { reasonBody, reasonProblem, trimReason } from "./suspend-reason";
import { customerLabel } from "./website-customers";

// Suspending or resuming all of one customer's websites at once, from the
// Customers page: which websites are offered and which are ticked first,
// what is sent for each, the run with Stop, and every sentence the dialog
// and its report say. Pure pieces, so node tests check them without a
// browser; customers/CustomerWebsites.tsx draws them.
//
// There is no route that changes several websites. The work is one request
// per website, one after another, with the website's own state route
// (POST /api/v1/websites/sites/{account_id}/state, internal/api/websites.go
// set-website-state), each with the revision the page read.

// ---- Who sees it ----------------------------------------------------------------

export const stateRoute = "POST /api/v1/websites/sites/{account_id}/state";
export const customersRoute = "GET /api/v1/session/customers";

// Only an admin's own session: not a customer, not an admin viewing as one,
// and only with both routes allowed.
export function canChangeCustomerWebsites(viewer: { restricted: boolean; can: (route: string) => boolean }): boolean {
  return !viewer.restricted && viewer.can(stateRoute) && viewer.can(customersRoute);
}

// ---- What is offered ------------------------------------------------------------

export type Job = "suspend" | "resume";

interface ListedSite { account_id: string; domain: string; state: string; revision: number; suspension?: { reason: string; suspended_at: string } }
interface ListedLogin { username: string; websites: readonly string[] }

// One website of the customer, as the dialog lists it.
//  change:  the job changes it (live for Suspend, suspended for Resume);
//  already: it is already what the job makes it;
//  other:   neither live nor suspended (needs review, partly deleted), so
//           the job leaves it.
export interface Offer {
  id: string;
  domain: string;
  state: string;
  group: "change" | "already" | "other";
  // The other customer logins that open it, in name order.
  others: string[];
  // A suspended website's reason ("" when none was given) and since when.
  reason?: string;
  since?: string;
}

const target = (job: Job) => job === "suspend" ? "suspended" : "active";
const source = (job: Job) => job === "suspend" ? "active" : "suspended";

// The customer's websites for the job, in domain order, and how many it
// was given that the websites list does not have (deleted since).
export function offersFor(job: Job, username: string, logins: readonly ListedLogin[], siteOf: (id: string) => ListedSite | undefined): { offers: Offer[]; missing: number } {
  const ids = [...new Set(logins.find((login) => login.username === username)?.websites ?? [])];
  const offers: Offer[] = [];
  for (const id of ids) {
    const site = siteOf(id);
    if (!site) continue;
    const others = logins.filter((login) => login.username !== username && login.websites.includes(id)).map((login) => login.username).sort((a, b) => a.localeCompare(b));
    const group = site.state === source(job) ? "change" : site.state === target(job) ? "already" : "other";
    offers.push({
      id, domain: site.domain, state: site.state, group, others,
      ...(site.state === "suspended" ? { reason: site.suspension?.reason ?? "", ...(site.suspension ? { since: site.suspension.suspended_at } : {}) } : {}),
    });
  }
  offers.sort((a, b) => a.domain.localeCompare(b.domain));
  return { offers, missing: ids.length - offers.length };
}

// Which of the two jobs a customer's row offers: Suspend when one of its
// websites is live, Resume when one is suspended; the number each would
// change.
export function jobsFor(username: string, logins: readonly ListedLogin[], siteOf: (id: string) => ListedSite | undefined): { suspend: number; resume: number } {
  const ids = new Set(logins.find((login) => login.username === username)?.websites ?? []);
  let suspend = 0, resume = 0;
  for (const id of ids) {
    const state = siteOf(id)?.state;
    if (state === "active") suspend += 1;
    else if (state === "suspended") resume += 1;
  }
  return { suspend, resume };
}

// Ticked when the dialog opens: every website the job changes, except, for
// Suspend, one another customer login also opens (suspending it takes it
// from them too, so the admin ticks it knowingly). Resuming a shared one
// gives it back to them as well, so it stays ticked.
export function defaultTicks(job: Job, offers: readonly Offer[]): Set<string> {
  return new Set(offers.filter((offer) => offer.group === "change" && (job === "resume" || offer.others.length === 0)).map((offer) => offer.id));
}

// Suspending a suspended website with a reason applies the suspension
// again and replaces the reason; since when stays (internal/api/websites.go
// keepSuspension). So the already-suspended ones can be given the new
// reason, by choice, and only a reason that is not empty: an empty one
// would remove the reason they have.
export function canGiveReasonAgain(job: Job, raw: string): boolean {
  return job === "suspend" && trimReason(raw) !== "" && reasonProblem(raw) === "";
}

// Whether a website's box can be ticked: one the job changes always; one
// already suspended only while "Also give this reason…" is on.
export function tickable(job: Job, offer: Offer, alsoAgain: boolean): boolean {
  if (offer.group === "change") return true;
  return offer.group === "already" && job === "suspend" && alsoAgain;
}

// The already-suspended websites "Also give this reason…" ticks: the ones
// no other customer login opens (those stay for the admin to tick).
export function againTicks(offers: readonly Offer[]): string[] {
  return offers.filter((offer) => offer.group === "already" && offer.others.length === 0).map((offer) => offer.id);
}

// ---- What is sent -----------------------------------------------------------------

export interface Step {
  id: string;
  domain: string;
  state: "suspended" | "active";
  // The reason sent, from reasonBody: left out when none is given to a
  // live website (as the per-website dialog does), never with a resume.
  reason?: string;
  // A suspended website given the new reason (the suspension is applied again).
  again: boolean;
}

// One step per ticked website, in the order the dialog lists them. Only
// websites that can be ticked are sent, and an already-suspended one only
// with a reason (canGiveReasonAgain).
export function planFor(job: Job, offers: readonly Offer[], ticked: ReadonlySet<string>, raw: string, alsoAgain: boolean): Step[] {
  const again = alsoAgain && canGiveReasonAgain(job, raw);
  const steps: Step[] = [];
  for (const offer of offers) {
    if (!ticked.has(offer.id) || !tickable(job, offer, again)) continue;
    if (job === "resume") { steps.push({ id: offer.id, domain: offer.domain, state: "active", again: false }); continue; }
    const repeat = offer.group === "already";
    steps.push({ id: offer.id, domain: offer.domain, state: "suspended", ...reasonBody(raw, repeat), again: repeat });
  }
  return steps;
}

// What stops the run from starting, in the words the dialog shows; "" when
// it can start.
export function planProblem(job: Job, steps: readonly Step[], raw: string): string {
  if (job === "suspend") { const wrong = reasonProblem(raw); if (wrong) return wrong; }
  if (steps.length === 0) return `Tick at least one website to ${job}.`;
  return "";
}

// ---- Words of the dialog ------------------------------------------------------------

export const websitesCount = (n: number) => n === 1 ? "1 website" : `${n} websites`;
const verb = (job: Job) => job === "suspend" ? "Suspend" : "Resume";

// The row menu's item: it names the websites, not the customer, because
// the customer keeps its sign-in.
export function menuLabel(job: Job, changeable: number): string {
  return `${verb(job)} ${changeable === 1 ? "website" : "websites"}…`;
}

// "Suspend alice's websites?"; "website" when the customer has one.
export function dialogTitle(job: Job, username: string, listed: number): string {
  return `${verb(job)} ${username}'s ${listed === 1 ? "website" : "websites"}?`;
}

export function dialogDescription(job: Job): string {
  return job === "suspend"
    ? "Each website you tick goes offline at once: visitors get an error page, and its PHP, cron jobs and SFTP stop. Nothing is deleted; Resume brings it back."
    : "Each website you tick serves its visitors again at once, and its reason is removed.";
}

// The one line that tells this job from turning sign-in off.
export function signInLine(job: Job, username: string, signInOff: boolean): string {
  if (job === "resume") return signInOff
    ? `Sign-in stays off: ${username} still cannot sign in. Turn on sign-in, in this row's menu, is a separate step.`
    : "This does not change sign-in.";
  return signInOff
    ? `Sign-in is already off for ${username}, so they cannot read the reason until you turn it on again.`
    : `This suspends websites, not the sign-in: ${username} can still sign in and read your reason. Turn off sign-in, in this row's menu, is the other control.`;
}

// "Suspend 3 websites", the button that starts the run.
export function confirmLabel(job: Job, n: number): string {
  return `${verb(job)} ${websitesCount(n)}`;
}

// Beside a website another customer login also opens.
export function sharedNote(job: Job, others: readonly string[]): string {
  if (others.length === 0) return "";
  const who = customerLabel(others);
  return job === "suspend"
    ? `Also opened by ${who}: suspending it takes it from ${others.length === 1 ? "them" : "each of them"} too, so it is not ticked.`
    : `Also opened by ${who}: resuming it gives it back to ${others.length === 1 ? "them" : "each of them"} too.`;
}

// The heading over the websites the job does not change.
export function alreadyHeading(job: Job, n: number): string {
  if (job === "suspend") return n === 1 ? "Already suspended, so left out" : `Already suspended (${n}), so left out`;
  return n === 1 ? "Already live" : `Already live (${n})`;
}

export function againLabel(n: number): string {
  return n === 1 ? "Also give this reason to the website already suspended" : `Also give this reason to the ${n} websites already suspended`;
}

export function againHint(raw: string): string {
  if (trimReason(raw) === "") return "Write a reason first. Without one, the websites already suspended keep the reason they have.";
  return "They stay suspended since the same day; their customer sees this reason instead of the one before.";
}

// Why a website that is neither live nor suspended is left out.
export function otherNote(state: string): string {
  if (state === "partly_deleted") return "Left out: its hosting account is already deleted.";
  if (state === "recovery_required") return "Left out: it needs review first. Open the website to see why.";
  return "Left out: its state is unknown. Open the website to see why.";
}

// A suspended website's line in the list: since when, written by the
// panel's date formatter (passed in).
export function suspendedSince(offer: Pick<Offer, "since">, format: (iso: string) => string): string {
  return offer.since ? `Suspended since ${format(offer.since)}` : "Suspended";
}

// Whether the websites Resume lists were suspended for different reasons
// (no reason counts as one): then the dialog says so, so none is resumed
// by mistake with the others.
export function reasonsDiffer(offers: readonly Offer[]): boolean {
  return new Set(offers.filter((offer) => offer.group === "change" && offer.state === "suspended").map((offer) => offer.reason ?? "")).size > 1;
}

export const reasonsDifferWords = "These websites were not all suspended for the same reason. Read each reason before you resume them.";

// The list a website count says beside the reason: "2 of 5 ticked".
export function tickedLine(ticked: number, offered: number): string {
  return offered === 1 ? (ticked === 1 ? "Ticked" : "Not ticked") : `${ticked} of ${offered} ticked`;
}

// ---- The run ------------------------------------------------------------------------

export interface Problem { what: string; why: string; next: string; technical: string; status: number }

export type Result =
  | { id: string; domain: string; result: "done"; warning?: string }
  | { id: string; domain: string; result: "failed"; problem: Problem }
  // The server answered 409: the website changed after the page read it, or
  // was busy. It was read again once and nothing was sent again.
  | { id: string; domain: string; result: "changed"; problem: Problem; now?: string };

export interface RunEnd {
  results: Result[];
  untried: Step[];
  // Why the rest was not tried, when a failure stopped it (haltReason).
  halted?: string;
  // Stop was pressed.
  stopped: boolean;
}

// What one step needs from the page: send it (the state route, which
// answers the website as it is now, with suspension_warning when the reason
// could not be kept), read a website again, and turn an error into a
// Problem.
export interface RunDeps<T> {
  send: (step: Step) => Promise<{ state: string; suspension_warning?: string; site: T }>;
  reread: (id: string) => Promise<{ state: string }>;
  problemOf: (error: unknown, step: Step) => Problem;
  stopped: () => boolean;
  onStep?: (index: number) => void;
  onResult?: (results: readonly Result[], site?: T) => void;
}

// Whether a failure stops the rest: the next websites would meet the same
// wall. An ended sign-in, the server's part that does the work not
// answering (503: the account service, or the panel cannot keep reasons),
// or a lost connection or timeout (the change may still finish). A refusal
// of one website does not: the others are tried.
export function stopsTheRun(problem: Pick<Problem, "status" | "technical">): boolean {
  if (problem.status === 401 || problem.status === 503) return true;
  return problem.status === 0 && /network error|no answer within/.test(problem.technical);
}

export function haltReason(problem: Pick<Problem, "status">): string {
  if (problem.status === 401) return "your sign-in ended";
  if (problem.status === 503) return "the part of the server that does this is not answering";
  return "the panel lost its connection to the server";
}

// The state in a person's words, for the report.
function stateWords(state: string): string {
  switch (state) {
    case "active": return "live";
    case "suspended": return "suspended";
    case "recovery_required": return "waiting for review";
    case "partly_deleted": return "partly deleted";
    default: return "in a state the panel does not know";
  }
}

// What the report says about a website that answered 409, after reading it
// again: what it is now. Nothing is sent again.
export function changedNow(job: Job, now: string | undefined): string {
  if (now === undefined) return "The panel could not read it again, so it does not know what it is now. Nothing was sent again.";
  if (now === target(job)) return `Read again just now: it is ${stateWords(now)} already, by another change. Nothing was sent again.`;
  return `Read again just now: it is ${stateWords(now)}. Nothing was sent again.`;
}

export function changedNext(job: Job): string {
  return `Open ${menuLabel(job, 2)} again: it lists the websites as they are now.`;
}

// One request per step, one after another. Stop takes effect between
// steps: the request in flight finishes and no more is sent.
export async function runSteps<T>(job: Job, steps: readonly Step[], deps: RunDeps<T>): Promise<RunEnd> {
  const results: Result[] = [];
  let halted: string | undefined;
  for (let index = 0; index < steps.length; index += 1) {
    if (deps.stopped() || halted) return { results, untried: steps.slice(index), halted, stopped: !halted };
    deps.onStep?.(index);
    const step = steps[index];
    let site: T | undefined;
    try {
      const answer = await deps.send(step);
      site = answer.site;
      results.push(answer.suspension_warning ? { id: step.id, domain: step.domain, result: "done", warning: answer.suspension_warning } : { id: step.id, domain: step.domain, result: "done" });
    } catch (error) {
      const problem = deps.problemOf(error, step);
      if (problem.status === 409) {
        let now: string | undefined;
        try { now = (await deps.reread(step.id)).state; } catch { now = undefined; }
        results.push({ id: step.id, domain: step.domain, result: "changed", problem, now });
      } else {
        results.push({ id: step.id, domain: step.domain, result: "failed", problem });
        if (stopsTheRun(problem)) halted = haltReason(problem);
      }
    }
    deps.onResult?.([...results], site);
  }
  return { results, untried: [], halted, stopped: false };
}

// ---- The report ---------------------------------------------------------------------

// "Suspending 2 of 5": index is the website being sent, from 0.
export function progressLine(job: Job, index: number, total: number): string {
  return `${job === "suspend" ? "Suspending" : "Resuming"} ${index + 1} of ${total}`;
}

export interface Tally { total: number; done: number; notDone: number; untried: number; warnings: number; halted?: string }

export function tallyOf(end: RunEnd, total: number): Tally {
  const done = end.results.filter((r) => r.result === "done");
  return { total, done: done.length, notDone: end.results.length - done.length, untried: end.untried.length, warnings: done.filter((r) => r.result === "done" && r.warning).length, ...(end.halted ? { halted: end.halted } : {}) };
}

// done: everything was done as asked; partial: something was not, or the
// reason could not be kept somewhere; none: nothing was done.
export function runTone(t: Tally): "done" | "partial" | "none" {
  if (t.done === 0) return "none";
  return t.done === t.total && t.warnings === 0 ? "done" : "partial";
}

// The report's first line, also the page's notice after the dialog closes.
export function runSummary(job: Job, username: string, t: Tally): string {
  const past = job === "suspend" ? "Suspended" : "Resumed";
  const low = past.toLowerCase();
  const head = t.done === t.total
    ? t.total === 1 ? `${past} ${username}'s website.` : `${past} all ${t.total} of ${username}'s websites.`
    : t.done === 0 ? `No website of ${username} was ${low}.` : `${past} ${t.done} of ${username}'s ${t.total} websites.`;
  const notDone = t.notDone ? ` ${t.notDone === 1 ? "1 was" : `${t.notDone} were`} not ${low}; ${t.notDone === 1 ? "it is" : "each is"} listed below with why.` : "";
  const untried = t.untried ? ` ${t.untried === 1 ? "1 was" : `${t.untried} were`} not tried because ${t.halted ?? "you pressed Stop"}.` : "";
  const warned = t.warnings ? ` ${t.warnings === 1 ? "1 is" : `${t.warnings} are`} suspended without the reason you gave.` : "";
  return `${head}${notDone}${untried}${warned}`;
}

// The title of the finished dialog.
export function reportTitle(job: Job, t: Tally): string {
  const past = job === "suspend" ? "Suspended" : "Resumed";
  if (runTone(t) === "done") return t.total === 1 ? `${past} the website` : `${past} all ${t.total}`;
  return `${past} ${t.done} of ${t.total}`;
}

// The websites as the page shows them after a run: each changed one
// replaced by the server's answer, the rest as they were.
export function mergeSites<T extends { account_id: string }>(sites: readonly T[], changed: readonly T[]): T[] {
  if (changed.length === 0) return [...sites];
  const byId = new Map(changed.map((site) => [site.account_id, site]));
  return sites.map((site) => byId.get(site.account_id) ?? site);
}
