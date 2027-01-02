import { formatNumber, formatRelative } from "./format";
import { parseGitPreviews } from "./git-previews";
import type { GitPreviews } from "./git-previews";
import { t } from "@/lib/i18n";
import { validSession } from "./sites-api";
import { validAccountId } from "./websites-api";
import { hostLabel } from "./your-host";

// Deploy from Git, on a website's Files page: the website takes its files
// from one branch of a Git repository. The server does the work as the
// website's own user (internal/sitefiles/git.go) and checks every field
// again; this file checks the form with the same rules, sends it, and words
// what a deploy did. websites/SiteGit.tsx draws it.

// ---- What the server says (internal/api/website_git.go) ---------------------------

export interface GitSource { url: string; branch: string; folder: string; into: string }
export interface GitDeploy { commit: string; subject: string; author: string; committed: string; deployed: string; files: number; source: GitSource }
export interface GitRun {
  placed: boolean; added: number; changed: number; removed: number; restored: number;
  taken: number; taken_names: string[]; edited: number; edited_names: string[];
  submodules: number; lfs: boolean;
  // When the deploy stopped: what to send back to replace the named files.
  question: string;
}
// Deploys by the panel itself. checked is "" before its first look since the
// panel started; waiting is a commit that files are in the way of.
export interface GitAutomatic {
  available: boolean; on: boolean; minutes: number; checked: string;
  waiting?: { commit: string; taken: number; edited: number; since: string };
  problem?: { detail: string; technical: string; since: string };
}
export interface SiteGit { connected: boolean; source: GitSource; public_key: string; host_key: string; automatic: GitAutomatic; previews: GitPreviews; last?: GitDeploy }
export interface GitDeployed { git: SiteGit; run: GitRun }

// The routes, as the server's customer table names them (customer-routes.json).
export const gitRoute = (action: "connect" | "deploy" | "automatic" | "previews" | "disconnect") => `POST /api/v1/websites/sites/{account_id}/git/${action}`;

const object = (v: unknown): v is Record<string, unknown> => typeof v === "object" && v !== null && !Array.isArray(v);
const text = (v: unknown): v is string => typeof v === "string";
const count = (v: unknown): v is number => typeof v === "number" && Number.isSafeInteger(v) && v >= 0;
const moment = (v: unknown): v is string => text(v) && !Number.isNaN(Date.parse(v));
const maxNames = 10;
const commitID = (v: unknown): v is string => text(v) && /^[0-9a-f]{40}$/.test(v);

function parseSource(v: unknown): GitSource | undefined {
  if (!object(v) || !text(v.url) || !text(v.branch) || !text(v.folder) || !text(v.into)) return undefined;
  return { url: v.url, branch: v.branch, folder: v.folder, into: v.into };
}

function parseAutomatic(v: unknown): GitAutomatic | undefined {
  if (!object(v) || typeof v.available !== "boolean" || typeof v.on !== "boolean" || !count(v.minutes) || !text(v.checked) || (v.checked !== "" && !moment(v.checked))) return undefined;
  const out: GitAutomatic = { available: v.available, on: v.on, minutes: v.minutes, checked: v.checked };
  if (v.waiting !== undefined) {
    const w = v.waiting;
    if (!object(w) || !commitID(w.commit) || !count(w.taken) || !count(w.edited) || w.taken + w.edited === 0 || !moment(w.since)) return undefined;
    out.waiting = { commit: w.commit, taken: w.taken, edited: w.edited, since: w.since };
  }
  if (v.problem !== undefined) {
    const p = v.problem;
    if (!object(p) || !text(p.detail) || p.detail === "" || !text(p.technical) || !moment(p.since)) return undefined;
    out.problem = { detail: p.detail, technical: p.technical, since: p.since };
  }
  return v.on ? out : { available: out.available, on: false, minutes: out.minutes, checked: "" };
}

export function parseSiteGit(v: unknown): SiteGit | undefined {
  if (!object(v) || typeof v.connected !== "boolean" || !text(v.public_key) || !text(v.host_key)) return undefined;
  const source = parseSource(v.source);
  const automatic = parseAutomatic(v.automatic);
  const previews = parseGitPreviews(v.previews);
  if (!source || !automatic || !previews || (v.connected ? gitSourceProblems(source).any || !v.public_key.startsWith("ssh-") : automatic.on)) return undefined;
  const git: SiteGit = { connected: v.connected, source, public_key: v.public_key, host_key: v.host_key, automatic, previews };
  if (v.last === undefined) return git;
  const l = v.last;
  const from = object(l) ? parseSource(l.source) : undefined;
  if (!object(l) || !from || !commitID(l.commit) || !text(l.subject) || !text(l.author) || !moment(l.committed) || !moment(l.deployed) || !count(l.files)) return undefined;
  return { ...git, last: { commit: l.commit, subject: l.subject, author: l.author, committed: l.committed, deployed: l.deployed, files: l.files, source: from } };
}

const names = (v: unknown, of: number): v is string[] => Array.isArray(v) && v.length === Math.min(of, maxNames) && v.every((n) => text(n) && n !== "");

export function parseGitDeployed(v: unknown): GitDeployed | undefined {
  if (!object(v) || !object(v.run)) return undefined;
  const git = parseSiteGit(v.git);
  const r = v.run;
  if (!git?.connected || typeof r.placed !== "boolean" || typeof r.lfs !== "boolean") return undefined;
  if (!count(r.added) || !count(r.changed) || !count(r.removed) || !count(r.restored) || !count(r.taken) || !count(r.edited) || !count(r.submodules)) return undefined;
  if (!names(r.taken_names, r.taken) || !names(r.edited_names, r.edited)) return undefined;
  const question = r.question === undefined ? "" : r.question;
  if (!text(question) || (r.placed ? !git.last || question !== "" : r.taken + r.edited === 0 || !/^[0-9a-f]{64}$/.test(question))) return undefined;
  return { git, run: { placed: r.placed, added: r.added, changed: r.changed, removed: r.removed, restored: r.restored, taken: r.taken, taken_names: r.taken_names, edited: r.edited, edited_names: r.edited_names, submodules: r.submodules, lfs: r.lfs, question } };
}

// ---- The form's rules (sitefiles.GitAddress, GitBranch, GitInto) -------------------

const encoder = new TextEncoder();
const bytes = (s: string) => encoder.encode(s).length;
const user = /^[A-Za-z0-9_][A-Za-z0-9._-]{0,63}$/;
const label = "[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?";
const hostName = new RegExp(`^(${label}\\.)*${label}$`);
const pathName = /^[A-Za-z0-9._+@~-]+$/;

function repositoryPath(p: string): boolean {
  p = p.replace(/^\//, "").replace(/\/$/, "");
  return p !== "" && p[0] !== "-" && p.split("/").every((n) => n !== "." && n !== ".." && pathName.test(n));
}

// The transport and the server an address names, or undefined when the
// server would refuse it.
export function gitAddress(url: string): { transport: "https" | "ssh"; host: string } | undefined {
  if (url === "" || url.length > 500 || !/^[!-~]+$/.test(url)) return undefined;
  if (!url.includes("://")) {
    const parts = /^([^@]*)@([^:]*):(.*)$/.exec(url);
    if (!parts || !user.test(parts[1]) || !hostName.test(parts[2]) || parts[2].length > 253 || !repositoryPath(parts[3])) return undefined;
    return { transport: "ssh", host: parts[2].toLowerCase() };
  }
  const parts = /^(https|ssh):\/\/(?:([^/@]*)@)?([^/:@]+)(?::([1-9][0-9]{0,4}))?\/([^/?#%].*)$/i.exec(url);
  if (!parts || /[?#%]/.test(url)) return undefined;
  const transport = parts[1].toLowerCase() as "https" | "ssh";
  if (transport === "https" ? parts[2] !== undefined : !user.test(parts[2] ?? "")) return undefined;
  if (!hostName.test(parts[3]) || parts[3].length > 253 || !repositoryPath(parts[5])) return undefined;
  return { transport, host: parts[3].toLowerCase() };
}

// Whether a name can be a branch, by Git's own rules.
function branchName(s: string): boolean {
  if (s === "" || bytes(s) > 200 || s === "@" || s[0] === "-" || s.endsWith(".") || s.includes("..") || s.includes("@{")) return false;
  return s.split("/").every((part) => part !== "" && part[0] !== "." && !part.endsWith(".lock")) && !/[\s\p{C}\p{Z}~^:?*[\\]/u.test(s);
}

const folderPath = (p: string): string[] | undefined => {
  const parts = p.split("/");
  return bytes(p) > 1024 || parts.some((n) => n === "" || n === "." || n === ".." || bytes(n) > 255 || /\p{Cc}/u.test(n)) ? undefined : parts;
};

export interface GitProblems { url?: string; branch?: string; folder?: string; into?: string; any: boolean }

// What is wrong with the form's fields, each in the words shown under it.
export function gitSourceProblems(s: GitSource): GitProblems {
  const p: Omit<GitProblems, "any"> = {};
  if (s.url === "") p.url = "Give the repository's address.";
  else if (/^[a-z]+:\/\/[^/@]*:[^/@]*@/i.test(s.url) || /^https:\/\/[^/]*@/i.test(s.url)) p.url = "Leave the user name, password or token out of the address. For a private repository use its SSH address, such as git@github.com:owner/repository.git.";
  else if (/^http:\/\//i.test(s.url)) p.url = "Use the repository's https:// address. An http:// one is not protected on the way.";
  else if (!gitAddress(s.url)) p.url = "Use the address your Git host shows, such as https://github.com/owner/repository or git@github.com:owner/repository.git.";
  if (s.branch === "") p.branch = "Give the branch's name, such as main.";
  else if (!branchName(s.branch)) p.branch = "That cannot be a branch's name. Copy it as your Git host shows it, such as main.";
  if (s.folder !== "") {
    const folder = folderPath(s.folder);
    if (!folder || folder.some((n) => n.toLowerCase() === ".git")) p.folder = "Give a folder inside the repository, such as public or web/site, or leave this empty.";
  }
  const into = folderPath(s.into);
  if (s.into === "") p.into = "Choose a folder, such as public_html. The home folder itself cannot be used.";
  else if (!into) p.into = "Give a folder in the website's home, such as public_html or public_html/shop.";
  else if (into[0] === ".lsns" || into[0] === ".sifruno-git") p.into = `The server keeps its own files in ${into[0]}. Choose another folder, such as public_html.`;
  return { ...p, any: Object.keys(p).length > 0 };
}

export const blankSource: GitSource = { url: "", branch: "main", folder: "", into: "public_html" };

// A typed form as it is sent: no spaces around a value, and no slash at a
// folder's ends.
export function cleanSource(s: GitSource): GitSource {
  const folder = (v: string) => v.trim().replace(/^\/+|\/+$/g, "");
  return { url: s.url.trim(), branch: s.branch.trim(), folder: folder(s.folder), into: folder(s.into) };
}

export const sameSource = (a: GitSource, b: GitSource) => a.url === b.url && a.branch === b.branch && a.folder === b.folder && a.into === b.into;

// ---- The words ----------------------------------------------------------------------

export const needsKey = (s: GitSource) => gitAddress(s.url)?.transport === "ssh";

// Where the website's key goes on the Git host: the way there in its own
// menus (read on 2026-12-26 in the docs of GitHub, GitLab and Bitbucket).
export function keySteps(s: GitSource): string {
  switch (gitAddress(s.url)?.host) {
    case "github.com": return "On GitHub open the repository, then Settings, Deploy keys, Add deploy key. Paste the key and leave Allow write access unticked. GitHub takes a key for one repository only: when it says that the key is already in use, delete it from the other repository first.";
    case "gitlab.com": return "On GitLab open the project, then Settings, Repository, Deploy keys, Add new key. Paste the key and leave Grant write permissions to this key unticked.";
    case "bitbucket.org": return "On Bitbucket open the repository, then Repository settings, Access keys, Add key. Paste the key and select Add SSH key.";
    default: return "On your Git host open the repository's settings, find its deploy keys (some call them access keys), and add this key. Reading is enough.";
  }
}

export const shortCommit = (commit: string) => commit.slice(0, 7);
const plural = (n: number, one: string, many: string) => `${formatNumber(n)} ${n === 1 ? one : many}`;
const list = (parts: string[]) => parts.length < 2 ? parts.join("") : `${parts.slice(0, -1).join(", ")} and ${parts[parts.length - 1]}`;

// The line after a deploy that put its files in place.
export function deploySummary({ git, run }: GitDeployed): string {
  const commit = git.last ? shortCommit(git.last.commit) : "";
  const parts = [
    run.added > 0 ? `${plural(run.added, "file", "files")} added` : "",
    run.changed > 0 ? `${formatNumber(run.changed)} changed` : "",
    run.removed > 0 ? `${formatNumber(run.removed)} removed` : "",
    run.restored > 0 ? `${plural(run.restored, "missing file", "missing files")} put back` : "",
  ].filter(Boolean);
  const replaced = [
    run.taken > 0 ? `replaced ${plural(run.taken, "file that did not come from Git", "files that did not come from Git")}` : "",
    // One that left the repository too is removed.
    run.edited > 0 ? `replaced or removed ${plural(run.edited, "file that was changed on the website", "files that were changed on the website")}` : "",
  ].filter(Boolean);
  const lines = [parts.length > 0 || replaced.length > 0
    ? `Deployed commit ${commit} to ${git.source.into}${parts.length > 0 ? `: ${list(parts)}` : ""}.`
    : `Nothing to change: ${git.source.into} already has commit ${commit}.`];
  if (replaced.length > 0) lines.push(`It ${list(replaced)}.`);
  return lines.join(" ");
}

// What a deploy left out, or undefined. canFiles: whether the reader has
// SFTP and the file manager, which a customer's plan can leave out.
export function deployLeftOut(run: GitRun, canFiles = true): string | undefined {
  const lines: string[] = [];
  if (run.submodules > 0) lines.push(`${plural(run.submodules, "submodule (another repository inside this one) was", "submodules (other repositories inside this one) were")} left out. ${canFiles ? "Copy those files in with SFTP or the file manager if the website needs them." : "If the website needs them, keep those files in the repository itself."}`);
  if (run.lfs) lines.push("The repository keeps large files in Git LFS, which is not fetched: each of them arrived as a short text file that points to the real one. Upload the real files, or keep them in the repository itself.");
  return lines.length > 0 ? lines.join(" ") : undefined;
}

// The files that stopped a deploy, for the question that follows.
export function inTheWay(run: GitRun): { text: string; names: string[]; more: number }[] {
  const group = (n: number, shown: string[], one: string, many: string) => n > 0 ? [{ text: n === 1 ? one : `${formatNumber(n)} ${many}`, names: shown, more: n - shown.length }] : [];
  return [
    ...group(run.taken, run.taken_names, "1 file is already there and did not come from Git:", "files are already there and did not come from Git:"),
    ...group(run.edited, run.edited_names, "1 file came from Git and was changed on the website since:", "files came from Git and were changed on the website since:"),
  ];
}

// What replacing them does, under their names.
export function replacingMeans(run: GitRun): string {
  const gone = run.edited > 0 ? " A changed file that the repository no longer has is removed." : "";
  return `Replacing them puts the repository's version in their place.${gone} What they hold now is lost, unless a backup has it.`;
}

// Automatic deploys, under their switch.
export function automaticHint(a: GitAutomatic, suspended = false): string {
  if (a.on && suspended) return "This website is suspended, so nothing is deployed. Automatic deploys go on once it is active again.";
  if (!a.on) return `The panel looks at the branch every ${a.minutes} minutes and deploys a new commit by itself. It never replaces a file that did not come from Git, or that was changed on the website: it waits for you instead.`;
  return `${a.checked === "" ? "No look at the branch has finished yet." : `Last looked at the branch ${formatRelative(a.checked)}.`} The panel looks every ${a.minutes} minutes, and less often after a look that took long or failed.`;
}

// In the switch's place when the panel could not read its list of websites
// that deploy by themselves: then none of them does.
export function automaticUnavailable(restricted: boolean, hostName?: string): string {
  const what = "Automatic deploys do not run at the moment, so a new commit needs Deploy now.";
  return restricted ? `${what} Ask ${hostLabel(hostName)} to look at it.` : `${what} The panel could not read its list of the websites that use them: its log on the server says why (journalctl -u sifruno).`;
}

// The new commit that waits for a person, and why.
export function automaticWaits(w: NonNullable<GitAutomatic["waiting"]>): string {
  const why = [
    w.taken > 0 ? `${plural(w.taken, "file is", "files are")} already there and did not come from Git` : "",
    w.edited > 0 ? `${plural(w.edited, "file was", "files were")} changed on the website` : "",
  ].filter(Boolean).join(", and ");
  return `Commit ${shortCommit(w.commit)} was not deployed: ${why}. Press Deploy now to see them and choose.`;
}

// ---- Requests -------------------------------------------------------------------------

export type GitOperation = "read" | "connect" | "deploy" | "automatic" | "previews" | "disconnect";
const whatFailed: Record<GitOperation, string> = {
  read: "The Git settings could not be loaded.",
  connect: "The Git settings were not saved.",
  deploy: "The deploy did not finish.",
  automatic: "Automatic deploys were not changed.",
  previews: "Previews were not changed.",
  disconnect: "Git was not disconnected.",
};
const notConfirmed = "The panel could not confirm the change.";
const seeItNow: Record<GitOperation, string> = {
  read: "Try again.",
  connect: "Reload the page to see the settings as they are now, then try again.",
  deploy: "The deploy may still be running. Wait some minutes, then reload the page: it shows the last deploy that finished.",
  automatic: "Reload the page to see whether they are on, then try again.",
  get previews() { return t("Reload the page to see whether previews are on, then try again."); },
  disconnect: "Reload the page to see the settings as they are now, then try again.",
};

// message is what happened; why says why and, from the server, what to do;
// next is the step when the server gave none; technical goes under
// "Technical details". customerNext is next for a customer's own login
// (problemFrom in websites/state.ts); undefined means next suits both.
export class GitApiError extends Error {
  readonly status: number;
  readonly why: string;
  readonly next: string;
  readonly customerNext: string | undefined;
  readonly technical: string;
  constructor(status: number, what: string, why: string, next: string, technical: string, customerNext?: string) {
    super(what);
    this.name = "GitApiError";
    this.status = status; this.why = why; this.next = next; this.technical = technical; this.customerNext = customerNext;
  }
}

const serverText = (v: unknown, limit: number): string => text(v) ? v.replace(/\p{Cc}+/gu, " ").trim().slice(0, limit) : "";

function refusal(operation: GitOperation, status: number, value: unknown, where: string): GitApiError {
  const body = object(value) ? value : {};
  // What Git itself said comes as a second line of the errors.
  const more = (Array.isArray(body.errors) ? body.errors.slice(0, 3) : []).map((e) => object(e) ? serverText(e.message, 700) : "").filter(Boolean);
  const technical = [`${where} returned HTTP ${status}`, ...more].join("\n");
  const detail = serverText(body.detail, 900) || serverText(body.message, 300);
  if (status === 401) return new GitApiError(status, whatFailed[operation], "Your sign-in has ended.", "Sign in again, then try again.", technical);
  if (detail) return new GitApiError(status, whatFailed[operation], detail, "", technical);
  return new GitApiError(status, whatFailed[operation], `The server answered with an error (HTTP ${status}).`, seeItNow[operation], technical, seeItNow[operation]);
}

const readTimeoutMs = 15_000;
const changeTimeoutMs = 60_000;
// The server ends a deploy by itself after 15 minutes.
const deployTimeoutMs = 16.5 * 60_000;

async function request(operation: GitOperation, url: string, options: { body?: unknown; csrf?: string; timeoutMs: number; signal?: AbortSignal }): Promise<unknown> {
  const sent = options.body !== undefined;
  const where = `${sent ? "POST" : "GET"} ${url}`;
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
        method: sent ? "POST" : "GET", credentials: "same-origin", cache: "no-store", signal: controller.signal,
        headers: { Accept: "application/json", ...(sent ? { "Content-Type": "application/json" } : {}), ...(options.csrf ? { "X-CSRF-Token": options.csrf } : {}) },
        ...(sent ? { body: JSON.stringify(options.body) } : {}),
      });
    } catch {
      const why = timedOut ? "The server did not answer in time." : options.signal?.aborted ? "The request was cancelled." : sent ? "The panel lost its connection to the server before it answered." : "The panel could not reach its server.";
      const online = "Check that this computer is online, then try again.";
      throw new GitApiError(0, sent ? notConfirmed : whatFailed[operation], why, sent ? seeItNow[operation] : "Check that Sifruno is running and this computer is online, then try again.", `${where}: ${timedOut ? "no answer in time" : options.signal?.aborted ? "cancelled" : "network error"}`, sent ? seeItNow[operation] : online);
    }
    const value: unknown = await response.json().catch(() => undefined);
    if (!response.ok) throw refusal(operation, response.status, value, where);
    return value;
  } finally {
    clearTimeout(timer);
    options.signal?.removeEventListener("abort", cancel);
  }
}

const unexpected = (operation: GitOperation, where: string) => new GitApiError(0, operation === "read" ? whatFailed.read : notConfirmed, "The server's answer was not in the form the panel expects.",
  operation === "read" ? "Reload the page. If it happens again, the panel and the server may be different versions." : seeItNow[operation], `${where}: response did not match the Git contract`, operation === "read" ? "Reload the page." : seeItNow[operation]);

function gitURL(operation: GitOperation, accountId: string): string {
  if (!validAccountId(accountId)) throw new GitApiError(404, whatFailed[operation], "This page does not point to a website.", "Go back to Websites and choose the website there.", "account id is not 32 lowercase hex characters; nothing was sent");
  return `/api/v1/websites/sites/${accountId}/git`;
}

async function change(operation: Exclude<GitOperation, "read">, accountId: string, body: unknown, timeoutMs: number, signal?: AbortSignal): Promise<{ value: unknown; where: string }> {
  const url = `${gitURL(operation, accountId)}/${operation}`;
  const session = await request(operation, "/api/v1/session", { timeoutMs: readTimeoutMs, signal });
  if (!validSession(session) || !session.authenticated) throw new GitApiError(401, whatFailed[operation], "Your sign-in has ended.", "Sign in again, then try again.", "GET /api/v1/session: not signed in; nothing was sent");
  return { value: await request(operation, url, { body, csrf: session.csrf_token, timeoutMs, signal }), where: `POST ${url}` };
}

export async function getSiteGit(accountId: string, options: { signal?: AbortSignal } = {}): Promise<SiteGit> {
  const url = gitURL("read", accountId);
  const git = parseSiteGit(await request("read", url, { timeoutMs: readTimeoutMs, signal: options.signal }));
  if (!git) throw unexpected("read", `GET ${url}`);
  return git;
}

export async function connectGit(accountId: string, source: GitSource, options: { signal?: AbortSignal } = {}): Promise<SiteGit> {
  const { value, where } = await change("connect", accountId, source, changeTimeoutMs, options.signal);
  const git = parseSiteGit(value);
  if (!git?.connected) throw unexpected("connect", where);
  return git;
}

// replace is "", or the question of a deploy that stopped: the answer can
// stop too, with a new question, when other files are in the way by then.
export async function deployGit(accountId: string, replace: string, options: { signal?: AbortSignal } = {}): Promise<GitDeployed> {
  const { value, where } = await change("deploy", accountId, { replace }, deployTimeoutMs, options.signal);
  const done = parseGitDeployed(value);
  if (!done) throw unexpected("deploy", where);
  return done;
}

export async function setGitAutomatic(accountId: string, on: boolean, options: { signal?: AbortSignal } = {}): Promise<SiteGit> {
  const { value, where } = await change("automatic", accountId, { on }, changeTimeoutMs, options.signal);
  const git = parseSiteGit(value);
  if (!git || git.automatic.on !== on) throw unexpected("automatic", where);
  return git;
}

export async function setGitPreviews(accountId: string, on: boolean, options: { signal?: AbortSignal } = {}): Promise<SiteGit> {
  const { value, where } = await change("previews", accountId, { on }, changeTimeoutMs, options.signal);
  const git = parseSiteGit(value);
  if (!git || git.previews.on !== on) throw unexpected("previews", where);
  return git;
}

export async function disconnectGit(accountId: string, options: { signal?: AbortSignal } = {}): Promise<SiteGit> {
  const { value, where } = await change("disconnect", accountId, {}, changeTimeoutMs, options.signal);
  const git = parseSiteGit(value);
  if (!git || git.connected) throw unexpected("disconnect", where);
  return git;
}
