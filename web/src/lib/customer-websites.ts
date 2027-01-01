import { reasonBody, reasonProblem, trimReason } from "./suspend-reason";
import { customerLabel } from "./website-customers";

// Suspending or resuming several websites at once: all of one customer's,
// from the Customers page, or the ones ticked in the Websites list. Which
// websites are offered and which are ticked first, what is sent for each,
// the run with Stop, and every sentence the dialog and its report say. Pure
// pieces, so node tests check them without a browser;
// customers/CustomerWebsites.tsx draws them.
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

// Whose websites they are: a customer login's name, or undefined for those
// ticked in the Websites list, which may be anyone's.
export type Whose = string | undefined;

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
  return offersOf(job, ids, siteOf, (id) => logins.filter((login) => login.username !== username && login.websites.includes(id)).map((login) => login.username).sort((a, b) => a.localeCompare(b)));
}

// The same for any websites. othersOf: the other customer logins that open
// one; none for those the admin ticked one by one in the Websites list.
export function offersOf(job: Job, ids: readonly string[], siteOf: (id: string) => ListedSite | undefined, othersOf: (id: string) => string[] = () => []): { offers: Offer[]; missing: number } {
  const offers: Offer[] = [];
  for (const id of ids) {
    const site = siteOf(id);
    if (!site) continue;
    const others = othersOf(id);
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
export function dialogTitle(job: Job, username: Whose, listed: number): string {
  if (username === undefined) return `${verb(job)} ${listed === 1 ? "this website" : "these websites"}?`;
  return `${verb(job)} ${username}'s ${listed === 1 ? "website" : "websites"}?`;
}

export function dialogDescription(job: Job): string {
  return job === "suspend"
    ? "Each website you tick goes offline at once: visitors get an error page, and its PHP, cron jobs and SFTP stop. Nothing is deleted; Resume brings it back."
    : "Each website you tick serves its visitors again at once, and its reason is removed.";
}

// The one line that tells this job from turning sign-in off.
export function signInLine(job: Job, username: Whose, signInOff: boolean): string {
  if (username === undefined) return job === "suspend" ? "This suspends websites, not sign-ins: their customers can still sign in and read your reason." : "";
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
  // The server refused it: nothing changed.
  | { id: string; domain: string; result: "failed"; problem: Problem }
  // The server answered 409: the website changed after the page read it, or
  // was busy. It was read again once and nothing was sent again.
  | { id: string; domain: string; result: "changed"; problem: Problem; now?: string }
  // The answer did not say whether the change was made (no answer in time,
  // a lost connection, an answer the panel cannot read, or the server's own
  // "cannot tell"). It was read again once; now is what that read found, or
  // a later read of the list (settleEnd), and undefined when none could.
  // want: the state the job makes it ("suspended" or "active").
  | { id: string; domain: string; result: "unknown"; problem: Problem; now?: string; want: string };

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
// could not be kept or its mailboxes do not follow yet), read a website again, and turn an error into a
// Problem.
export interface RunDeps<T> {
  send: (step: Step) => Promise<{ state: string; suspension_warning?: string; site: T }>;
  reread: (id: string) => Promise<{ state: string }>;
  problemOf: (error: unknown, step: Step) => Problem;
  stopped: () => boolean;
  onStep?: (index: number) => void;
  onResult?: (results: readonly Result[], site?: T) => void;
}

// ---- Telling the answers apart ----------------------------------------------------
//
// The state route has no error code, only a status and its words, so these
// are told apart by what the handler and the client actually say:
//  - websites-api.ts gives every lost, timed-out or unreadable answer to a
//    change status 0 and the message notConfirmed ("The panel could not
//    confirm the change."); an error before anything is sent has another one.
//  - internal/api/websites.go answers 503 for four different things:
//    websiteNoAnswer (websiteChangeError's default: the account service did
//    not answer, "cannot tell whether the change was made"), websiteRecovery
//    ("Nothing changed"), websiteReasonNoStore (the panel has no reason store,
//    checked before anything changes) and, from findWebsite before any
//    change, websitesNotSetUp, websitesNoBroker and websitesListRecovery.
// A 503 that is none of the known before-change ones is taken as unknown:
// reading the website again is harmless, a wrong "was not suspended" is not.

export const notConfirmedWhat = "The panel could not confirm the change.";
const reasonNoStoreWords = "cannot keep a suspension's reason";
const recoveryWords = "refuses every other change until someone has checked it";
const beforeChange = /nothing changed|cannot show the websites|refuses to list the websites|are not set up on this server/i;

export type OutcomeKind = "refused" | "unknown" | "noReasonStore";

export function outcomeKind(problem: Pick<Problem, "status" | "what" | "why" | "technical">): OutcomeKind {
  switch (problem.status) {
    case 0:
      return problem.what === notConfirmedWhat || /network error|no answer within|did not match the websites contract/.test(problem.technical) ? "unknown" : "refused";
    case 502: case 504:
      return "unknown";
    case 503:
      if (problem.why.includes(reasonNoStoreWords)) return "noReasonStore";
      return beforeChange.test(problem.why) ? "refused" : "unknown";
    default:
      return "refused";
  }
}

// The words a person reads for each kind. The server's own sentence for an
// unknown 503 or a missing reason store names its internal parts ("account
// service", "suspend-notes") and says "reload", which the run does itself;
// it goes under Technical details.
function explained(job: Job, kind: OutcomeKind, problem: Problem): Problem {
  const said = (p: Problem) => `${p.technical}; the server said: ${p.why}`;
  if (kind === "unknown") return {
    ...problem, what: notConfirmedWhat,
    why: problem.status === 0 ? problem.why : "The server answered that it could not tell whether the change was made.",
    technical: problem.status === 0 ? problem.technical : said(problem),
  };
  if (kind === "noReasonStore") return {
    ...problem,
    why: "This panel cannot keep a suspension's reason, so the server refused the suspension and nothing changed.",
    next: `Empty the reason and open ${menuLabel(job, 2)} again to suspend them without one (the customer then reads no reason), or check the panel's state folder on the server so it can keep suspension reasons (Technical details).`,
    technical: said(problem),
  };
  return problem;
}

// Whether a failure stops the rest: the next websites would meet the same
// wall. An ended sign-in, any 503 (the server cannot change websites now, or
// cannot keep reasons, for every website alike), or an answer that leaves
// the outcome unknown (the admin should look before more is sent). A refusal
// of one website does not: the others are tried.
export function stopsTheRun(problem: Pick<Problem, "status" | "technical"> & Partial<Pick<Problem, "what" | "why">>): boolean {
  if (problem.status === 401 || problem.status === 503) return true;
  return outcomeKind({ what: "", why: "", ...problem }) === "unknown";
}

export function haltReason(problem: Pick<Problem, "status"> & Partial<Pick<Problem, "what" | "why" | "technical">>, domain = ""): string {
  if (problem.status === 401) return "your sign-in ended";
  const kind = outcomeKind({ what: "", why: "", technical: "", ...problem });
  if (kind === "noReasonStore") return "the panel cannot keep a suspension's reason, so each website would be refused the same way";
  if (kind === "unknown") return domain ? `the panel could not tell whether the change to ${domain} was made` : "the panel could not tell whether the last change was made";
  if ((problem.why ?? "").includes(recoveryWords)) return "the server refuses every website change until someone has checked it";
  return "the server cannot change websites right now, and each would get the same answer";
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

// What the report says about a website whose outcome was unknown, after
// reading it again.
export function unknownNow(job: Job, now: string | undefined): string {
  if (now === undefined) return "It could not be checked: open the website to see its state. Nothing was sent again.";
  if (now === target(job)) return `Read again just now: it is ${stateWords(now)} after all. Nothing was sent again.`;
  if (now === source(job)) return `Read again just now: it is still ${stateWords(now)}, so it was not ${job === "suspend" ? "suspended" : "resumed"}. Nothing was sent again.`;
  return `Read again just now: it is ${stateWords(now)}. Nothing was sent again.`;
}

export function unknownNext(job: Job, now: string | undefined): string {
  if (now === undefined) return `Open the website to see its state. If it is still ${stateWords(source(job))}, open ${menuLabel(job, 2)} again.`;
  if (now === target(job)) return job === "suspend" ? "Nothing more to do for it. Open the website to check the reason its customer reads." : "Nothing more to do for it.";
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
      const raw = deps.problemOf(error, step);
      const kind = raw.status === 409 ? "refused" : outcomeKind(raw);
      const problem = explained(job, kind, raw);
      if (raw.status === 409 || kind === "unknown") {
        // Read once to say what it is now; nothing is sent again.
        let now: string | undefined;
        try { now = (await deps.reread(step.id)).state; } catch { now = undefined; }
        results.push(raw.status === 409 ? { id: step.id, domain: step.domain, result: "changed", problem, now } : { id: step.id, domain: step.domain, result: "unknown", problem, now, want: target(job) });
        if (kind === "unknown") halted = haltReason(raw, step.domain);
      } else {
        results.push({ id: step.id, domain: step.domain, result: "failed", problem });
        if (stopsTheRun(raw)) halted = haltReason(raw, step.domain);
      }
    }
    deps.onResult?.([...results], site);
  }
  return { results, untried: [], halted, stopped: false };
}

// A later read (the list read again after the dialog closes) settles a
// website whose outcome was unknown: fresh gives a website only when it was
// read after the run, never the page's copy from before it. The same end
// comes back when nothing changed.
export function settleEnd(end: RunEnd, fresh: (id: string) => { state: string } | undefined): RunEnd {
  let changed = false;
  const results = end.results.map((r) => {
    if (r.result !== "unknown") return r;
    const site = fresh(r.id);
    if (!site || site.state === r.now) return r;
    changed = true;
    return { ...r, now: site.state };
  });
  return changed ? { ...end, results } : end;
}

// ---- The report ---------------------------------------------------------------------

// "Suspending 2 of 5": index is the website being sent, from 0.
export function progressLine(job: Job, index: number, total: number): string {
  return `${job === "suspend" ? "Suspending" : "Resuming"} ${index + 1} of ${total}`;
}

export interface Tally {
  total: number;
  // Done as the server answered.
  done: number;
  // done, and the websites whose outcome was unknown but read again as what
  // the job makes them.
  reached: number;
  // Not changed: refused, changed elsewhere (409), or read again unchanged.
  notDone: number;
  // Outcome unknown and not read again: the panel does not know.
  unchecked: number;
  untried: number;
  warnings: number;
  halted?: string;
}

export function tallyOf(end: RunEnd, total: number): Tally {
  let done = 0, reached = 0, notDone = 0, unchecked = 0, warnings = 0;
  for (const r of end.results) {
    if (r.result === "done") { done += 1; reached += 1; if (r.warning) warnings += 1; }
    else if (r.result === "unknown" && r.now === undefined) unchecked += 1;
    else if (r.result === "unknown" && r.now === r.want) reached += 1;
    else notDone += 1;
  }
  return { total, done, reached, notDone, unchecked, untried: end.untried.length, warnings, ...(end.halted ? { halted: end.halted } : {}) };
}

// done: everything was done as the server answered; partial: something was
// not, was not confirmed, or the reason could not be kept somewhere; none:
// nothing is known to be done.
export function runTone(t: Tally): "done" | "partial" | "none" {
  if (t.reached === 0) return "none";
  return t.done === t.total && t.warnings === 0 ? "done" : "partial";
}

// The report's first line; the page's notice after the dialog closes
// (closed) has no list below it to point to.
// A website whose outcome is unknown is counted by what a read found, and
// never said to be "not suspended" while its state is not known.
export function runSummary(job: Job, username: Whose, t: Tally, closed = false): string {
  const past = job === "suspend" ? "Suspended" : "Resumed";
  const low = past.toLowerCase();
  const state = stateWords(target(job));
  const read = t.reached !== t.done;
  // Ticked in the Websites list, they are nobody's in particular.
  const [one, all, none, some] = username === undefined
    ? ["the website", t.total === 2 ? "both websites" : `all ${t.total} websites`, "No website", `the ${t.total} websites`]
    : [`${username}'s website`, `all ${t.total} of ${username}'s websites`, `No website of ${username}`, `${username}'s ${t.total} websites`];
  const start = (words: string) => username !== undefined && words === one ? words : words[0].toUpperCase() + words.slice(1);
  let head: string;
  if (t.reached === t.total) head = !read
    ? t.total === 1 ? `${past} ${one}.` : `${past} ${all}.`
    : t.total === 1 ? `${start(one)} is ${state} now.` : `${start(all)} are ${state} now.`;
  else if (t.reached === 0) head = t.unchecked ? `${none} is known to be ${state} now.` : `${none} was ${low}.`;
  else head = read ? `${t.reached} of ${some} are ${state} now.` : `${past} ${t.done} of ${some}.`;
  const notDone = t.notDone ? ` ${t.notDone === 1 ? "1 was" : `${t.notDone} were`} not ${low}${closed ? "" : `; ${t.notDone === 1 ? "it is" : "each is"} listed below with why`}.` : "";
  const unchecked = t.unchecked ? ` ${t.unchecked === 1 ? "1 could not be checked: open it to see its state" : `${t.unchecked} could not be checked: open each to see its state`}${closed ? "" : `; ${t.unchecked === 1 ? "it is" : "they are"} listed below`}.` : "";
  const untried = t.untried ? ` ${t.untried === 1 ? "1 was" : `${t.untried} were`} not tried because ${t.halted ?? "you pressed Stop"}.` : "";
  const warned = t.warnings ? ` ${t.warnings === 1 ? "1 needs" : `${t.warnings} need`} a look${closed ? "" : ": what is left to do is listed below"}.` : "";
  return `${head}${notDone}${unchecked}${untried}${warned}`;
}

// The title of the finished dialog.
export function reportTitle(job: Job, t: Tally): string {
  const past = job === "suspend" ? "Suspended" : "Resumed";
  if (runTone(t) === "done") return t.total === 1 ? `${past} the website` : `${past} all ${t.total}`;
  const state = stateWords(target(job));
  if (t.unchecked) return `${t.reached} of ${t.total} known to be ${state}`;
  if (t.reached !== t.done) return `${t.reached} of ${t.total} ${state} now`;
  return `${past} ${t.done} of ${t.total}`;
}

// The report's first line and mark, for the page's notice.
export function outcomeOf(job: Job, username: Whose, end: RunEnd, total: number): { summary: string; tone: "done" | "partial" | "none" } {
  const t = tallyOf(end, total);
  return { summary: runSummary(job, username, t, true), tone: runTone(t) };
}

// The websites as the page shows them after a run: each changed one
// replaced by the server's answer, the rest as they were.
export function mergeSites<T extends { account_id: string }>(sites: readonly T[], changed: readonly T[]): T[] {
  if (changed.length === 0) return [...sites];
  const byId = new Map(changed.map((site) => [site.account_id, site]));
  return sites.map((site) => byId.get(site.account_id) ?? site);
}
