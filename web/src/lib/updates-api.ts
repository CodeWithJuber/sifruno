import { validSession } from "./sites-api";

// Client for the Updates page (GET and POST /api/v1/updates, admins only).
// The server says which Sifruno this panel is, which release GitHub calls
// the latest, and how the running or last update went; it asks GitHub and
// the account service itself. The checks here mirror the server's answer
// so a page never shows a half-read one; the server stays the authority.

export type LatestState = "found" | "none" | "unreachable" | "limited" | "unreadable";
export type RunState = "running" | "succeeded" | "failed" | "interrupted";

export interface Installed { version: string; release: boolean; commit?: string }
export interface LatestRelease { state: LatestState; tag?: string; published_at?: string; notes_url?: string; installable: boolean; checked_at: string; detail?: string }
export interface UpdateRun { state: RunState; tag: string; started_at?: string; finished_at?: string; exit_status?: number; log?: string }
export interface UpdatesReport { installed: Installed; latest: LatestRelease | null; update_available: boolean; release_installable: boolean; can_update: boolean; run: UpdateRun | null; can_start_helper?: boolean; run_problem?: string }

export const readTimeoutMs = 25000;
export const startTimeoutMs = 60000;
// While an update runs the page asks every few seconds; the panel restarts
// on the way, and the page keeps asking for this long before it says so.
export const pollIntervalMs = 3000;
export const restartPatienceMs = 10 * 60 * 1000;
// With no update on the page, how long it waits for a Panel helper that does
// not answer before it says so and stops asking by itself.
export const helperPatienceMs = 3 * 60 * 1000;
// A finished update is announced for this long after it ended; later it is
// a line under the release.
export const recentMs = 60 * 60 * 1000;

export const releasesPage = "https://github.com/CodeWithJuber/sifruno/releases";
// install.sh's exit status (WENT_BACK) of an update that failed and put the
// release from before it back.
export const wentBackStatus = 20;
export const updateLogPath = "/var/lib/sifruno-update/update.log";
export const updateDocs = "docs/installation.md, Update Sifruno";

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const text = (v: unknown): v is string => typeof v === "string";
const flag = (v: unknown): v is boolean => typeof v === "boolean";
const timestamp = (v: unknown): v is string => text(v) && /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})$/.test(v) && Number.isFinite(Date.parse(v));
const printable = (v: unknown, max: number): v is string => text(v) && v.length <= max && !/[\p{Cc}\p{Cf}]/u.test(v);
// Only the keys the server sends, plus huma's "$schema" link, which is
// never fetched.
const keysWithin = (v: ObjectValue, allowed: readonly string[]) => Object.keys(v).every((key) => allowed.includes(key) || (key === "$schema" && text(v[key])));

export const isReleaseTag = (v: unknown): v is string => text(v) && /^v\d{1,4}\.\d{1,4}\.\d{1,4}$/.test(v);
// What the server lets the page show as a tag: plain characters.
const plainTag = (v: unknown): v is string => text(v) && /^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$/.test(v);
const notesURL = (v: unknown): v is string => text(v) && (v === releasesPage || (v.startsWith(`${releasesPage}/tag/`) && plainTag(v.slice(releasesPage.length + 5))));

// ---- Reading the server's answer --------------------------------------------

function parseInstalled(v: unknown): Installed | undefined {
  if (!object(v) || !keysWithin(v, ["version", "release", "commit"]) || !printable(v.version, 80) || !v.version || !flag(v.release)) return undefined;
  if (v.release && !isReleaseTag(v.version)) return undefined;
  if (v.commit !== undefined && !printable(v.commit, 64)) return undefined;
  return { version: v.version, release: v.release, ...(v.commit !== undefined ? { commit: v.commit as string } : {}) };
}

const latestStates: readonly LatestState[] = ["found", "none", "unreachable", "limited", "unreadable"];

function parseLatest(v: unknown): LatestRelease | null | undefined {
  if (v === null) return null;
  if (!object(v) || !keysWithin(v, ["state", "tag", "published_at", "notes_url", "installable", "checked_at", "detail"])) return undefined;
  if (!latestStates.includes(v.state as LatestState) || !flag(v.installable) || !timestamp(v.checked_at)) return undefined;
  if (v.detail !== undefined && !printable(v.detail, 600)) return undefined;
  const found = v.state === "found";
  if (found ? !plainTag(v.tag) || !timestamp(v.published_at) || !notesURL(v.notes_url) || v.installable !== isReleaseTag(v.tag)
    : v.tag !== undefined || v.published_at !== undefined || v.notes_url !== undefined || v.installable) return undefined;
  return {
    state: v.state as LatestState, installable: v.installable, checked_at: v.checked_at,
    ...(found ? { tag: v.tag as string, published_at: v.published_at as string, notes_url: v.notes_url as string } : {}),
    ...(v.detail !== undefined ? { detail: v.detail as string } : {}),
  };
}

const runStates: readonly RunState[] = ["running", "succeeded", "failed", "interrupted"];

function parseRun(v: unknown): UpdateRun | null | undefined {
  if (v === null) return null;
  if (!object(v) || !keysWithin(v, ["state", "tag", "started_at", "finished_at", "exit_status", "log"])) return undefined;
  if (!runStates.includes(v.state as RunState) || !(v.tag === "" || isReleaseTag(v.tag))) return undefined;
  if (v.started_at !== undefined && !timestamp(v.started_at)) return undefined;
  if (v.finished_at !== undefined && !timestamp(v.finished_at)) return undefined;
  if (v.exit_status !== undefined && !(Number.isSafeInteger(v.exit_status) && (v.exit_status as number) > 0 && (v.exit_status as number) < 256)) return undefined;
  if (v.log !== undefined && !(text(v.log) && v.log.length <= 16384)) return undefined;
  return {
    state: v.state as RunState, tag: v.tag as string,
    ...(v.started_at !== undefined ? { started_at: v.started_at as string } : {}),
    ...(v.finished_at !== undefined ? { finished_at: v.finished_at as string } : {}),
    ...(v.exit_status !== undefined ? { exit_status: v.exit_status as number } : {}),
    ...(v.log !== undefined ? { log: v.log as string } : {}),
  };
}

export function parseUpdatesReport(v: unknown): UpdatesReport | undefined {
  if (!object(v) || !keysWithin(v, ["installed", "latest", "update_available", "release_installable", "can_update", "run", "can_start_helper", "run_problem"])) return undefined;
  if (!Object.hasOwn(v, "latest") || !Object.hasOwn(v, "run")) return undefined;
  const installed = parseInstalled(v.installed);
  const latest = parseLatest(v.latest);
  const run = parseRun(v.run);
  if (!installed || latest === undefined || run === undefined || !flag(v.update_available) || !flag(v.release_installable) || !flag(v.can_update)) return undefined;
  if (v.run_problem !== undefined && !printable(v.run_problem, 600)) return undefined;
  if (v.can_start_helper !== undefined && !flag(v.can_start_helper)) return undefined;
  // Only a found, installable release can be an update.
  if (v.update_available && !(latest?.state === "found" && latest.installable)) return undefined;
  // A development build is never told a release is an update; a release can
  // replace it, as a separate action, and a release install has no such action.
  if (v.update_available && !installed.release) return undefined;
  if (v.release_installable && !(latest?.state === "found" && latest.installable && !installed.release && !v.update_available)) return undefined;
  return { installed, latest, update_available: v.update_available, release_installable: v.release_installable, can_update: v.can_update, run, ...(v.can_start_helper ? { can_start_helper: true } : {}), ...(v.run_problem !== undefined ? { run_problem: v.run_problem as string } : {}) };
}

// ---- What the page says -----------------------------------------------------

// The installed Sifruno in a sentence: a release by its tag, a development
// build as such.
export function installedSentence(installed: Installed): string {
  if (installed.release) return `Sifruno ${installed.version} is installed`;
  if (installed.version === "unknown") return "This Sifruno build does not say which version it is";
  return "A development build of Sifruno is installed";
}

export interface Problem { what: string; why: string; next: string; technical: string; status: number }

// What the page says about the latest release, from GitHub's answer.
export type ReleaseView =
  | { kind: "available"; tag: string }
  // A development build: Sifruno cannot tell whether this release is newer
  // or older, so it is no update; installing it is its own action.
  | { kind: "replaceable"; tag: string }
  | { kind: "current"; tag: string }
  | { kind: "not-installable"; tag: string }
  | { kind: "none" }
  | { kind: "not-checked" }
  | { kind: "problem"; problem: Problem };

export function releaseView(report: UpdatesReport): ReleaseView {
  const latest = report.latest;
  if (!latest) return { kind: "not-checked" };
  const technical = `GitHub's latest release: ${latest.state}${latest.detail ? `, ${latest.detail}` : ""}; checked ${latest.checked_at}`;
  switch (latest.state) {
    case "found":
      if (!latest.installable) return { kind: "not-installable", tag: latest.tag ?? "" };
      if (report.release_installable) return { kind: "replaceable", tag: latest.tag ?? "" };
      return report.update_available ? { kind: "available", tag: latest.tag ?? "" } : { kind: "current", tag: latest.tag ?? "" };
    case "none": return { kind: "none" };
    case "unreachable": return { kind: "problem", problem: { what: "The panel could not ask GitHub for the latest release", why: "GitHub did not answer this server in time, or the server could not connect to it.", next: "Check that this server can reach api.github.com over HTTPS (port 443), then press Check again.", technical, status: 0 } };
    case "limited": return { kind: "problem", problem: { what: "GitHub did not say which release is the latest", why: "GitHub limits how often one address may ask, and this server has asked too often in the last hour.", next: "Wait until the limit resets (under Technical details), then press Check again.", technical, status: 0 } };
    case "unreadable": return { kind: "problem", problem: { what: "GitHub's answer about the latest release could not be read", why: "GitHub answered, but not with a published release the panel can read.", next: `Press Check again in a few minutes. If it keeps happening, see ${releasesPage}.`, technical, status: 0 } };
  }
}

// What the page says about the running or last update. Quiet: nothing to
// announce (none ran, or it ended long ago, or what failed has since been
// installed another way); it is still listed under the release.
export type RunView =
  | { kind: "quiet" }
  | { kind: "running"; tag: string; startedAt?: string }
  | { kind: "succeeded"; tag: string; finishedAt?: string; panelBehind: boolean }
  // wentBack: the release that did not work here, when the server took it back by itself.
  | { kind: "problem"; problem: Problem; wentBack?: string };

// Whether release a is newer than release b, both as vMAJOR.MINOR.PATCH.
function newerRelease(a: string, b: string): boolean {
  const parts = (tag: string) => /^v(\d+)\.(\d+)\.(\d+)$/.exec(tag)?.slice(1).map(Number);
  const x = parts(a), y = parts(b);
  if (!x || !y) return false;
  const i = x.findIndex((n, at) => n !== y[at]);
  return i >= 0 && x[i]! > y[i]!;
}

export function runView(report: UpdatesReport, now: Date = new Date(), watched = false): RunView {
  const run = report.run;
  if (!run) return { kind: "quiet" };
  const target = run.tag ? `Sifruno ${run.tag}` : "the new release";
  const installedNow = report.installed.version === run.tag;
  // A later release was installed on the server since: what went wrong before is over.
  if ((run.state === "failed" || run.state === "interrupted") && newerRelease(report.installed.version, run.tag)) return { kind: "quiet" };
  const recent = watched || (run.finished_at !== undefined && now.getTime() - Date.parse(run.finished_at) < recentMs);
  const technical = [run.exit_status !== undefined ? `exit status ${run.exit_status}` : "", run.log ? `Last lines of ${updateLogPath}:\n${run.log}` : `${updateLogPath} has no output yet.`].filter(Boolean).join("\n");
  switch (run.state) {
    case "running": return { kind: "running", tag: run.tag, ...(run.started_at ? { startedAt: run.started_at } : {}) };
    case "succeeded": return recent || !installedNow ? { kind: "succeeded", tag: run.tag, ...(run.finished_at ? { finishedAt: run.finished_at } : {}), panelBehind: !installedNow } : { kind: "quiet" };
    case "failed":
      // The panel is the new release, but the update ended before its last
      // step. Later it is a line under the release: it may have been finished
      // on the server since.
      if (installedNow) return recent ? { kind: "problem", problem: { what: `The update to ${target} stopped before it finished`, why: `The panel runs ${target}, but the update ended${run.exit_status !== undefined ? ` with exit status ${run.exit_status}` : ""} before its last step, so a part of the server may still be on the release from before.`, next: `If you have finished it on the server since, there is nothing to do. Otherwise read the output under Technical details, fix what it names, and update from the command line (${updateDocs}).`, technical, status: 0 } } : { kind: "quiet" };
      if (run.exit_status === wentBackStatus && report.installed.release) return { kind: "problem", wentBack: run.tag, problem: { what: `The update to ${target} did not work, so this server went back to ${report.installed.version}`, why: "The new release could not be put in place or did not start, and the update put the release from before it back by itself. Websites kept running, and your customers, settings and websites are as they were.", next: "There is nothing you need to do now. Report the output under Technical details to Sifruno, and wait for the next release before you update again.", technical, status: 0 } };
      return { kind: "problem", problem: { what: `The update to ${target} failed`, why: `The update stopped${run.exit_status !== undefined ? ` with exit status ${run.exit_status}` : ""} before it finished. This panel still runs ${report.installed.release ? `Sifruno ${report.installed.version}` : "the build it ran before"}.`, next: `Read the output under Technical details and fix what it names, then press Update now again, or update from the command line (${updateDocs}).`, technical, status: 0 } };
    case "interrupted":
      if (installedNow) return { kind: "quiet" };
      return { kind: "problem", problem: { what: `The update to ${target} did not finish`, why: "It stopped without writing its result: the server restarted while it ran, or it ran for more than an hour.", next: `Check the installed version above, then press Update now to try again. What it printed is in ${updateLogPath} on the server.`, technical, status: 0 } };
  }
}

// The panel answered, but the Panel helper did not tell it whether an update
// runs: an update restarts the helper, and after the server itself restarts
// the panel is there before the helper.
export const helperSilent = (report: UpdatesReport | undefined) => report !== undefined && report.can_update && report.run_problem !== undefined;

// Whether the page asks again by itself: while an update runs, and while it
// cannot tell.
export const watching = (report: UpdatesReport | undefined) => report?.run?.state === "running" || helperSilent(report);

// What the page goes on with: an answer that cannot tell how the update goes
// does not end the one the page is watching.
export const keepRun = (before: UpdatesReport | undefined, now: UpdatesReport): UpdatesReport =>
  helperSilent(now) && before?.run?.state === "running" ? { ...now, run: before.run } : now;

// A start the server refused because an update already runs on this server
// (409 with update_running), started by an earlier press, in another tab or
// on the command line. The page follows that update instead of saying this
// one did not start. The other refusals with 409 are about the release.
export const alreadyRunning = (error: unknown) => error instanceof UpdatesApiError && error.status === 409 && error.code === "update_running";

// The server's clock and this computer's can differ by a little.
const clockSlackMs = 2 * 60 * 1000;

// Whether an answer shows the update the page follows since a 409 at since:
// it runs, or it ended after that moment. Until then the page keeps asking
// and offers no Update now.
export function followed(report: UpdatesReport | undefined, since: Date): boolean {
  const run = report?.run;
  if (!run) return false;
  if (run.state === "running") return true;
  return run.finished_at !== undefined && Date.parse(run.finished_at) >= since.getTime() - clockSlackMs;
}

// What the page says when the update it follows has not shown for too long.
export function followProblem(since: Date): Problem {
  return {
    what: "The running update has not shown here for 10 minutes",
    why: "The server said an update was already running, but the panel has not been able to tell how it goes since then.",
    next: `On the server, run systemctl status sifruno-update and read ${updateLogPath}, then press Ask again.`,
    technical: `POST ${updatesURL} returned HTTP 409 at ${since.toISOString()}; GET ${updatesURL} has shown no update since`, status: 0,
  };
}

// What an admin runs as root when the helper stays silent and no update is on
// the page. reset-failed first: systemd refuses to start a unit that failed
// too often, which is how a helper that cannot start ends.
export const helperCommands = {
  restart: "systemctl reset-failed sifruno-broker; systemctl restart sifruno-broker",
  log: "journalctl -u sifruno-broker -n 20 --no-pager",
} as const;

// What the page says once it has waited long enough for the helper.
export function helperProblem(report: UpdatesReport, since: Date): Problem {
  const updating = report.run?.state === "running";
  return {
    what: updating ? "The Panel helper has not answered for 10 minutes" : "The Panel helper does not answer",
    why: updating ? "The update restarted it, and it has not come back, so the panel cannot tell how the update went." : "The panel needs it to update the server and to tell whether an update is running.",
    next: updating ? `On the server, look at the Panel helper with the command under Technical details and read ${updateLogPath}, then press Ask again.` : "Start it again as said below.",
    technical: `systemctl status sifruno-broker\nGET ${updatesURL}: no answer from the Panel helper since ${since.toISOString()}`, status: 0,
  };
}

// ---- Errors -----------------------------------------------------------------

export type Operation = "read" | "start" | "helper";

export const whatFailed: Record<Operation, string> = {
  read: "The update information could not be loaded",
  start: "The update did not start",
  helper: "The Panel helper was not started",
};

// A change that was sent, but whose answer never came.
const unconfirmed: Record<Operation, string> = {
  read: whatFailed.read,
  start: "The panel could not confirm that the update started",
  helper: "The panel could not confirm that it starts the Panel helper",
};

// message is what happened; why and next are shown under it; technical goes
// under "Technical details".
export class UpdatesApiError extends Error {
  readonly status: number;
  readonly why: string;
  readonly next: string;
  readonly technical: string;
  // The server's error code, when it sent one.
  readonly code: string;
  constructor(status: number, what: string, why: string, next: string, technical: string, code = "") {
    super(what);
    this.name = "UpdatesApiError";
    this.status = status; this.why = why; this.next = next; this.technical = technical; this.code = code;
  }
}

export function problemFrom(error: unknown, what: string): Problem {
  if (error instanceof UpdatesApiError) return { what: error.message, why: error.why, next: error.next, technical: error.technical, status: error.status };
  return { what, why: "Something unexpected went wrong in the panel.", next: "Reload the page and try again.", technical: error instanceof Error ? error.name : "unknown error", status: 0 };
}

function serverText(v: unknown, limit: number): string {
  return text(v) ? v.replace(/\p{Cc}+/gu, " ").trim().slice(0, limit) : "";
}

const lookAgain = "Reload the page to see the update as it is now.";

function explain(operation: Operation, status: number, code: string, detail: string): { why: string; next: string; internal?: string } {
  const start = operation === "start";
  switch (status) {
    case 401: return { why: "Your sign-in has ended.", next: start ? "Sign in again, then press Update now again." : "Sign in again to see the updates." };
    case 403: return code === "customer_not_allowed" || code === "token_not_allowed"
      ? { why: "Only the server's admins can see and start updates.", next: "Sign in as an admin of this server." }
      : { why: detail || "The panel refused the request because the session or page origin did not match.", next: "Reload the page, sign in if asked, and try again." };
    case 409: return { why: detail || "The update could not start now.", next: operation === "helper" ? "Reload the page to see how it is now." : lookAgain };
    case 422: return { why: detail || "The server did not accept the release to install.", next: start ? `${lookAgain} If it happens again, update from the command line (${updateDocs}).` : lookAgain };
    case 429: return { why: "Too many requests in a short time.", next: "Wait a minute, then try again." };
    case 503: return { why: detail || "A part of the server that this needs is not available right now.", ...(detail ? {} : { internal: "no detail from the server; HTTP 503 here usually means the account service is not running" }), next: start ? lookAgain : "Try again in a minute. If it keeps failing, check the Sifruno services on this server." };
    default: return { why: detail || `The server answered with an error (HTTP ${status}).`, next: start ? lookAgain : "Try again. If it keeps failing, check the Sifruno service log." };
  }
}

const unexpected = (operation: Operation, where: string) => new UpdatesApiError(0, whatFailed[operation],
  "The server's answer was not in the form the panel expects.",
  operation === "start" ? lookAgain : "Reload the page. If it happens again, the panel and the server may be different versions.",
  `${where}: response did not match the updates contract`);

// ---- Requests ---------------------------------------------------------------

interface RequestOptions { method?: "GET" | "POST"; body?: unknown; csrf?: string; timeoutMs: number; signal?: AbortSignal }

async function request(operation: Operation, url: string, options: RequestOptions): Promise<unknown> {
  const method = options.method ?? "GET";
  const where = `${method} ${url}`;
  const sent = method === "POST" && Boolean(options.csrf);
  const controller = new AbortController();
  let timedOut = false;
  const timer = setTimeout(() => { timedOut = true; controller.abort(); }, options.timeoutMs);
  const cancel = () => controller.abort();
  if (options.signal?.aborted) controller.abort();
  options.signal?.addEventListener("abort", cancel, { once: true });
  try {
    let response: Response;
    try {
      response = await fetch(url, {
        method, credentials: "same-origin", cache: "no-store", signal: controller.signal,
        headers: { Accept: "application/json", ...(method === "POST" ? { "Content-Type": "application/json" } : {}), ...(options.csrf ? { "X-CSRF-Token": options.csrf } : {}) },
        ...(options.body !== undefined ? { body: JSON.stringify(options.body) } : {}),
      });
    } catch {
      const seconds = Math.round(options.timeoutMs / 1000);
      const what = sent ? unconfirmed[operation] : whatFailed[operation];
      if (timedOut) throw new UpdatesApiError(0, what, `The server did not answer within ${seconds} seconds.`, sent ? lookAgain : "Try again. If it keeps happening, check the server's load.", `${where}: no answer within ${seconds} s`);
      const cancelled = Boolean(options.signal?.aborted);
      throw new UpdatesApiError(0, what, cancelled ? "The request was cancelled." : "The panel could not reach its server.", sent ? lookAgain : "Check that Sifruno is running and this computer is online, then try again.", `${where}: ${cancelled ? "cancelled" : "network error"}`);
    }
    const value: unknown = await response.json().catch(() => undefined);
    if (!response.ok) {
      const problem = object(value) ? value : {};
      const code = text(problem.error) && /^[a-z_]+$/.test(problem.error) ? problem.error : "";
      const first = Array.isArray(problem.errors) && object(problem.errors[0]) ? serverText(problem.errors[0].message, 300) : "";
      const { why, next, internal } = explain(operation, response.status, code, serverText(problem.detail, 900));
      throw new UpdatesApiError(response.status, whatFailed[operation], why, next, `${where} returned HTTP ${response.status}${code ? ` (${code})` : ""}${first ? `; ${first}` : ""}${internal ? `; ${internal}` : ""}`, code);
    }
    return value;
  } finally {
    clearTimeout(timer);
    options.signal?.removeEventListener("abort", cancel);
  }
}

export const updatesURL = "/api/v1/updates";

// refresh asks GitHub again (Check again); the server still answers from
// what it kept when it asked less than 30 seconds ago.
export async function getUpdates(options: { refresh?: boolean; signal?: AbortSignal } = {}): Promise<UpdatesReport> {
  const url = options.refresh ? `${updatesURL}?refresh=true` : updatesURL;
  const report = parseUpdatesReport(await request("read", url, { timeoutMs: readTimeoutMs, signal: options.signal }));
  if (!report) throw unexpected("read", `GET ${url}`);
  return report;
}

// The session's CSRF token, read before a change is sent.
async function sessionToken(operation: Operation, next: string, signal?: AbortSignal): Promise<string> {
  const ended = (technical: string) => new UpdatesApiError(401, whatFailed[operation], "Your sign-in has ended.", next, technical);
  let session: unknown;
  try {
    session = await request(operation, "/api/v1/session", { timeoutMs: readTimeoutMs, signal });
  } catch (error) {
    if (error instanceof UpdatesApiError && error.status === 401) throw ended("GET /api/v1/session returned HTTP 401; nothing was sent");
    throw error;
  }
  if (!validSession(session) || !session.authenticated) throw ended("GET /api/v1/session: not signed in; nothing was sent");
  return session.csrf_token;
}

// Starts the update to tag, which must be the latest release the page
// showed. replaceDevelopmentBuild says, as its own explicit choice, that the
// release replaces a development build and may be older than it; the server
// refuses a development build without it. Nothing has been sent when the tag
// or the session check fails.
export async function startUpdate(tag: string, options: { signal?: AbortSignal; replaceDevelopmentBuild?: boolean } = {}): Promise<UpdatesReport> {
  if (!isReleaseTag(tag)) throw new UpdatesApiError(422, whatFailed.start, "The release to install is not a version number such as v1.2.3.", lookAgain, "not sent: the tag failed the panel's check");
  const csrf = await sessionToken("start", "Sign in again, then press Update now again.", options.signal);
  const report = parseUpdatesReport(await request("start", updatesURL, { method: "POST", body: options.replaceDevelopmentBuild ? { tag, replace_development_build: true } : { tag }, csrf, timeoutMs: startTimeoutMs, signal: options.signal }));
  if (!report) throw unexpected("start", `POST ${updatesURL}`);
  return report;
}

export const helperURL = `${updatesURL}/helper`;

// Restarts the panel, and with it a Panel helper that is stopped. The panel
// has no root rights, so it cannot start the helper alone: it stops itself,
// and systemd starts both.
export async function startHelper(options: { signal?: AbortSignal } = {}): Promise<void> {
  const csrf = await sessionToken("helper", "Sign in again, then press Start the Panel helper again.", options.signal);
  const answer = await request("helper", helperURL, { method: "POST", body: {}, csrf, timeoutMs: readTimeoutMs, signal: options.signal });
  if (!object(answer) || answer.restarting !== true) throw unexpected("helper", `POST ${helperURL}`);
}
