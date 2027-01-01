import { formatDateTime, formatNumber, formatRelative } from "@/lib/format";
import { t, tn } from "@/lib/i18n";

// Previews of pull requests, in a website's Deploy from Git: what the server
// says of them (internal/api/website_git_previews.go) and the words for it.
// websites/GitPreviews.tsx draws it; the request is in site-git.ts.

export interface PreviewProblem { detail: string; technical: string; since: string }
export interface GitPull { number: number; branch: string }
const states = ["making", "updating", "ready", "failed", "suspended", "removing"] as const;
export type PreviewState = (typeof states)[number];
export interface GitPreview extends GitPull {
  state: PreviewState; url: string; secure: boolean; commit: string;
  // The commit whose files it has, and since when; "" before the first.
  live: string; subject: string; updated: string;
  submodules: number; lfs: boolean; links: number; problem?: PreviewProblem;
}
// A pull request whose preview was removed before it: by age, or by hand.
export interface EndedPull extends GitPull { why: "age" | "hand" }
export interface GitPreviews {
  available: boolean; unavailable: string; on: boolean; minutes: number; days: number; most: number; daily: number;
  // The server's address is inside a private network.
  private: boolean;
  user: string; password: string; checked: string; problem?: PreviewProblem; list: GitPreview[]; waiting: GitPull[];
  // When the next of those waiting can be made, when the day's limit is why.
  until: string; ended: EndedPull[];
  // For an admin: addresses of previews that are on no website's list.
  unknown: string[];
}

const object = (v: unknown): v is Record<string, unknown> => typeof v === "object" && v !== null && !Array.isArray(v);
const text = (v: unknown): v is string => typeof v === "string";
const count = (v: unknown): v is number => typeof v === "number" && Number.isSafeInteger(v) && v >= 0;
const moment = (v: unknown): v is string => text(v) && !Number.isNaN(Date.parse(v));
const maybe = (v: unknown): string | undefined => v === undefined ? "" : text(v) ? v : undefined;
const commitID = (v: unknown): v is string => text(v) && /^[0-9a-f]{40}$/.test(v);
// The address becomes a link, so it must be the plain address of a host.
const address = (v: unknown, secure: boolean): v is string => text(v) && (secure ? /^https:\/\/[a-z0-9.-]+\/$/ : /^http:\/\/[a-z0-9.-]+\/$/).test(v);

function parseProblem(v: unknown): PreviewProblem | undefined {
  return object(v) && text(v.detail) && v.detail !== "" && text(v.technical) && moment(v.since) ? { detail: v.detail, technical: v.technical, since: v.since } : undefined;
}

function parsePull(v: unknown): GitPull | undefined {
  return object(v) && count(v.number) && v.number > 0 && text(v.branch) && v.branch !== "" ? { number: v.number, branch: v.branch } : undefined;
}

function parseEnded(v: unknown): EndedPull | undefined {
  const pull = parsePull(v);
  return pull && object(v) && (v.why === "age" || v.why === "hand") ? { ...pull, why: v.why } : undefined;
}

function parsePreview(v: unknown): GitPreview | undefined {
  const pull = parsePull(v);
  if (!pull || !object(v)) return undefined;
  const state = states.find((s) => s === v.state);
  const updated = maybe(v.updated);
  const problem = v.problem === undefined ? undefined : parseProblem(v.problem);
  if (!state || typeof v.secure !== "boolean" || !address(v.url, v.secure) || !commitID(v.commit) || (v.live !== "" && !commitID(v.live)) || !text(v.subject)) return undefined;
  if (updated === undefined || (updated !== "" && !moment(updated)) || !count(v.submodules) || !count(v.links) || typeof v.lfs !== "boolean" || (v.problem !== undefined && !problem)) return undefined;
  return { ...pull, state, url: v.url, secure: v.secure, commit: v.commit, live: v.live as string, subject: v.subject, updated, submodules: v.submodules, lfs: v.lfs, links: v.links, ...(problem ? { problem } : {}) };
}

const all = <T,>(v: unknown, parse: (one: unknown) => T | undefined): T[] | undefined => {
  if (!Array.isArray(v)) return undefined;
  const out = v.map(parse);
  return out.includes(undefined) ? undefined : out as T[];
};

export function parseGitPreviews(v: unknown): GitPreviews | undefined {
  if (!object(v) || typeof v.available !== "boolean" || typeof v.on !== "boolean" || !count(v.minutes) || !count(v.days) || !count(v.most) || !count(v.daily) || typeof v.private !== "boolean") return undefined;
  const [unavailable, user, password, checked, until] = [maybe(v.unavailable), maybe(v.user), maybe(v.password), maybe(v.checked), maybe(v.until)];
  const list = all(v.list, parsePreview);
  const waiting = all(v.waiting, parsePull);
  const ended = all(v.ended, parseEnded);
  const unknown = all(v.unknown, (one) => text(one) && one !== "" ? one : undefined);
  const problem = v.problem === undefined ? undefined : parseProblem(v.problem);
  if (unavailable === undefined || user === undefined || password === undefined || checked === undefined || (checked !== "" && !moment(checked)) || until === undefined || (until !== "" && !moment(until)) || !list || !waiting || !ended || !unknown) return undefined;
  if ((v.problem !== undefined && !problem) || (v.on && (user === "" || password === ""))) return undefined;
  return { available: v.available, unavailable, on: v.on, minutes: v.minutes, days: v.days, most: v.most, daily: v.daily, private: v.private, user, password, checked, list, waiting, until, ended, unknown, ...(problem ? { problem } : {}) };
}

// Whether the panel is at work on them, so the page looks again soon.
export const previewsMoving = (p: GitPreviews) => (p.on && p.checked === "" && !p.problem) || p.list.some((one) => one.state === "making" || one.state === "updating" || one.state === "removing");

// canSwitch: whether the reader has the switch beside these words.
export function previewsHint(p: GitPreviews, suspended = false, canSwitch = true): string {
  if (!p.on) return t("Each open pull request from a branch of this repository gets a copy of the website's files at an address of its own, behind a password. Pull requests from other people's copies of the repository (forks) never do.");
  if (suspended) return t("This website is suspended, and its previews with it. They come back when it is resumed.");
  const ends = [t("A preview goes when its branch is deleted, or after {days} days without a new commit.", { days: formatNumber(p.days) }), canSwitch ? t("Turning this off removes them all.") : ""].filter(Boolean).join(" ");
  if (p.checked === "" && p.problem) return ends;
  if (p.checked === "") return `${t("The panel looks at the repository now.")} ${ends}`;
  return `${t("Last looked at the repository {when}. The panel looks every {minutes} minutes.", { when: formatRelative(p.checked), minutes: formatNumber(p.minutes) })} ${ends}`;
}

export const noPreviews = () => t("No pull request from a branch of this repository is open. A new one is here a few minutes after it is opened.");

export function previewStateWords(p: GitPreview): { tone: "success" | "warning" | "danger" | "neutral"; label: string } {
  switch (p.state) {
    case "ready": return { tone: "success", label: t("Ready") };
    case "making": return { tone: "neutral", label: t("Being made") };
    case "updating": return { tone: "neutral", label: t("Being updated") };
    case "suspended": return { tone: "neutral", label: t("Suspended") };
    case "removing": return { tone: "neutral", label: t("Being removed") };
    default: return p.live ? { tone: "warning", label: t("Not up to date") } : { tone: "danger", label: t("Not made") };
  }
}

// What a preview does not have of its branch. A gap nobody is told of looks
// like a fault of the code.
export function previewLeftOut(p: GitPreview): string {
  const out: string[] = [];
  if (p.submodules > 0) out.push(tn(p.submodules, "{n} submodule is not in it.", "{n} submodules are not in it."));
  if (p.lfs) out.push(t("Large files in Git LFS are not in it."));
  if (p.links > 0) out.push(tn(p.links, "{n} link of the repository is not in it.", "{n} links of the repository are not in it."));
  return out.join(" ");
}

export const previewProblem = (p: GitPreview & { problem: PreviewProblem }, why: string) => ({
  what: p.state === "removing" ? t("The preview of pull request {number} could not be removed", { number: p.number })
    : p.live ? t("The preview of pull request {number} could not be updated", { number: p.number })
    : t("The preview of pull request {number} could not be made", { number: p.number }),
  why: `${why} ${t("The panel goes on trying by itself.")}`, next: "", technical: [`${t("Since")} ${formatDateTime(p.problem.since)}`, p.problem.technical].filter(Boolean).join("\n"), status: 0,
});

const pulls = (list: readonly GitPull[]) => list.map((one) => `#${one.number} (${one.branch})`).join(", ");

export function previewsWaiting(p: GitPreviews): string {
  const which = pulls(p.waiting);
  if (p.until !== "") return t("Waiting: {which}. A website gets at most {daily} new previews in 24 hours. The next one can be made from {when}.", { which, daily: formatNumber(p.daily), when: formatDateTime(p.until) });
  return t("Waiting for room: {which}. A website has at most {most} previews at once, and the server has a limit too. Close a pull request and delete its branch to make room.", { which, most: formatNumber(p.most) });
}

// previewsEnded: a pull request that is still there and has no preview any
// more. Without it the page would say that none is open.
export function previewsEnded(p: GitPreviews): string[] {
  const [age, hand] = [p.ended.filter((one) => one.why === "age"), p.ended.filter((one) => one.why === "hand")];
  return [
    age.length > 0 ? t("Removed after {days} days without a new commit: {which}. The next commit on a branch brings its preview back.", { days: formatNumber(p.days), which: pulls(age) }) : "",
    hand.length > 0 ? t("Somebody deleted the hosting account of the preview: {which}. The next commit on a branch brings its preview back.", { which: pulls(hand) }) : "",
  ].filter(Boolean);
}

// previewsUnknown: the panel's list was lost, or an older one came back.
export const previewsUnknown = (p: GitPreviews) => p.unknown.length === 0 ? undefined : {
  what: t("Some previews belong to no website"),
  why: t("These hosting accounts look like previews, but no website's list has them, so the panel does not update, remove or back them up: {which}. The list was lost, or an older one came back.", { which: p.unknown.join(", ") }),
  next: t("Delete them under Hosting accounts."), technical: "", status: 0,
};

export const previewsPrivate = () => t("This server's address is inside a private network, so previews open only there and get no certificate. Their addresses start with http://, and the password is not protected on the way.");
