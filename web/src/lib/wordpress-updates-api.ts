// Client for "Check for updates" on a WordPress website's Overview:
// GET /api/v1/websites/sites/{account_id}/wordpress-updates, which asks
// wordpress.org, through WP-CLI running as the website's own user, which
// parts of its WordPress have a newer version (internal/api/
// website_wordpress_updates.go). It changes nothing. This module reads the
// answer strictly and says what went wrong when there is none.

export interface WordPressUpdate { name: string; version: string; update_version: string }
export interface WordPressUpdates {
  version: string;
  core: WordPressUpdate[];
  plugins: WordPressUpdate[];
  themes: WordPressUpdate[];
  // When the server asked, RFC 3339 in UTC.
  checked_at: string;
}

export const wordPressUpdatesRoute = "GET /api/v1/websites/sites/{account_id}/wordpress-updates";
// Updating: a job that backs the website up first (startWordPressUpdate in site-backups-api.ts).
export const wordPressUpdateRoute = "POST /api/v1/websites/sites/{account_id}/wordpress-updates";

// Whether the website's panel has the section for this viewer: on a WordPress
// website that runs, for a login with the route, and for a customer's as far
// as the website's plan has it (wordpress_updates in lib/plans-api.ts).
export function canCheckWordPress(site: { kind: string; state: string }, viewer: { can: (route: string) => boolean }, toolsOff: readonly string[]): boolean {
  return site.kind === "wordpress" && site.state === "active" && viewer.can(wordPressUpdatesRoute) && !toolsOff.includes("wordpress_updates");
}

// The server waits up to 4 minutes for WP-CLI; this leaves room for a slow
// network.
export const checkTimeoutMs = 4.5 * 60 * 1000;
// The broker keeps at most this many entries per list.
const maxItems = 500;

// ---- Reading the server's answer ----------------------------------------------

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const text = (v: unknown): v is string => typeof v === "string";
const validVersion = (v: unknown): v is string => text(v) && /^[0-9]+\.[0-9]+(\.[0-9]+)?([-.][A-Za-z0-9]+)?$/.test(v);
const validSlug = (v: unknown): v is string => text(v) && /^[a-z0-9][a-z0-9._-]{0,99}$/.test(v);

function parseList(v: unknown): WordPressUpdate[] | undefined {
  if (!Array.isArray(v) || v.length > maxItems) return undefined;
  const out: WordPressUpdate[] = [];
  for (const item of v) {
    if (!object(item) || !validSlug(item.name) || !validVersion(item.version) || !validVersion(item.update_version) || item.version === item.update_version) return undefined;
    out.push({ name: item.name, version: item.version, update_version: item.update_version });
  }
  return out;
}

export function parseWordPressUpdates(v: unknown): WordPressUpdates | undefined {
  if (!object(v) || !validVersion(v.version) || !text(v.checked_at) || !/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/.test(v.checked_at)) return undefined;
  const core = parseList(v.core), plugins = parseList(v.plugins), themes = parseList(v.themes);
  if (!core || !plugins || !themes || core.some((c) => c.name !== "wordpress")) return undefined;
  return { version: v.version, core, plugins, themes, checked_at: v.checked_at };
}

// ---- What the screen says ------------------------------------------------------

export const checkingLabel = "Checking with wordpress.org. This can take a minute.";

// How many parts have an update, in words: "Up to date", "1 update available", "4 updates available".
export function updatesSummary(u: Pick<WordPressUpdates, "core" | "plugins" | "themes">): string {
  // A newer core is one update however many versions wordpress.org offers.
  const count = (u.core.length > 0 ? 1 : 0) + u.plugins.length + u.themes.length;
  return count === 0 ? "Up to date" : count === 1 ? "1 update available" : `${count} updates available`;
}

// Compares two version numbers part by part as numbers ("6.10" after "6.9");
// a part that is not a number counts as 0.
export function compareVersions(a: string, b: string): number {
  const pa = a.split(/[.-]/), pb = b.split(/[.-]/);
  for (let i = 0; i < Math.max(pa.length, pb.length); i++) {
    const d = (Number.parseInt(pa[i] ?? "0", 10) || 0) - (Number.parseInt(pb[i] ?? "0", 10) || 0);
    if (d !== 0) return d;
  }
  return 0;
}

// The newest core version on offer, whatever order the server listed them in.
export const newestCore = (u: Pick<WordPressUpdates, "core">): WordPressUpdate | undefined =>
  u.core.reduce<WordPressUpdate | undefined>((best, c) => !best || compareVersions(c.update_version, best.update_version) > 0 ? c : best, undefined);

// ---- Updating ------------------------------------------------------------------

// What "Update all" sends: every part the check listed, by name.
export const updateParts = (u: Pick<WordPressUpdates, "core" | "plugins" | "themes">) =>
  ({ core: u.core.length > 0, plugins: u.plugins.map((p) => p.name), themes: u.themes.map((t) => t.name) });

// The parts in words, for the confirm dialog: "WordPress 6.8.1, 2 plugins and 1 theme".
export function updateList(u: Pick<WordPressUpdates, "core" | "plugins" | "themes">): string {
  const core = newestCore(u);
  const n = (count: number, one: string) => count === 0 ? "" : `${count} ${one}${count === 1 ? "" : "s"}`;
  const parts = [core ? `WordPress ${core.update_version}` : "", n(u.plugins.length, "plugin"), n(u.themes.length, "theme")].filter(Boolean);
  return parts.length < 2 ? parts.join("") : `${parts.slice(0, -1).join(", ")} and ${parts[parts.length - 1]}`;
}

// How the website comes back after an update that broke it: on the Backups
// page, or through the host where this login cannot restore there (a plan
// without Backups). host is the screen's words for the host (hostLabel in
// lib/your-host.ts).
export function afterUpdateWords(canRestore: boolean, host: string): { dialog: string; failed: string; lost: string; follow: string } {
  return canRestore ? {
    dialog: "If the home page stops answering afterwards, the panel says so, and the backup taken just before can be restored on the Backups page.",
    failed: "The backup taken just before the update is listed first on the Backups page. Restore it there to put the website back as it was.",
    lost: "Open the website to check it, then check for updates again. The backup taken just before the update is on the Backups page.",
    follow: "The update keeps running on the server. Open the Backups page to see when it ends.",
  } : {
    dialog: `If the home page stops answering afterwards, the panel says so, and ${host} can restore the backup taken just before.`,
    failed: `The website's plan does not include restoring backups. Ask ${host} to restore the one taken just before the update.`,
    lost: `Open the website to check it, then check for updates again. If it does not work, ask ${host} to restore the backup taken just before the update.`,
    follow: "The update keeps running on the server. Wait a few minutes, reload the page, then check for updates again to see what is left.",
  };
}

export const updatingLabel = "Backing up the website, then updating WordPress. This can take several minutes.";

// ---- Errors -------------------------------------------------------------------

export const whatFailed = "The website was not checked for WordPress updates.";
const versions = "Reload the page. If it happens again, the panel and the server may be different versions.";

// The same shape as the websites area's other errors (problemFrom in
// websites/state.ts): what happened, why, the next step, and the request.
export class WordPressUpdatesApiError extends Error {
  readonly status: number;
  readonly why: string;
  readonly next: string;
  readonly technical: string;
  readonly customerNext: string | undefined;
  constructor(status: number, why: string, next: string, technical: string, customerNext?: string) {
    super(whatFailed);
    this.name = "WordPressUpdatesApiError";
    this.status = status; this.why = why; this.next = next; this.technical = technical; this.customerNext = customerNext;
  }
}

function serverText(v: unknown, limit = 600): string {
  return text(v) ? v.replace(/\p{Cc}+/gu, " ").trim().slice(0, limit) : "";
}

// A refusal's own sentence (4xx) already ends with what to do, and so does one
// that hands the step to whoever runs the server, so no second step follows;
// the steps here stand in when the server sent none. customerNext is the step
// a customer's own login can do; undefined means next suits both.
function explain(status: number, detail: string): { why: string; next: string; customerNext?: string } {
  if (/\bwhoever runs this server\b/i.test(detail)) return { why: detail, next: "" };
  switch (status) {
    case 401: return { why: "Your sign-in has ended.", next: "Sign in again, then check again." };
    case 403: return detail ? { why: detail, next: "" } : { why: "The panel refused the request because the session did not match.", next: "Reload the page, sign in if asked, and try again." };
    case 404: return { why: detail || "That website was not found.", next: "Go back to Websites and choose it again. If it is not listed, it was removed." };
    case 409: return detail ? { why: detail, next: "" } : { why: "The website cannot be checked now.", next: "Reload the page to see the website as it is now." };
    case 422: return detail ? { why: detail, next: "" } : { why: "WordPress could not finish the update check.", next: "Try again in a few minutes. The technical details show what WordPress said." };
    case 429: return detail ? { why: detail, next: "" } : { why: "Too many checks in a short time.", next: "Wait a minute, then check again." };
    case 503: return { why: detail || "A part of the server that this needs is not available right now.", next: "Try again in a minute. If it keeps failing, check the Sifruno services on this server.", customerNext: "Try again in a minute." };
    default: return { why: detail || `The server answered with an error (HTTP ${status}).`, next: "Try again. If it keeps failing, check the Sifruno service log.", customerNext: "Try again." };
  }
}

// ---- The request --------------------------------------------------------------

export async function checkWordPressUpdates(accountId: string, options: { signal?: AbortSignal; timeoutMs?: number } = {}): Promise<WordPressUpdates> {
  if (!/^[a-f0-9]{32}$/.test(accountId)) throw new WordPressUpdatesApiError(0, "The address does not name a website.", "Go back to Websites and choose the website there.", "account id in the address is not 32 lowercase hex characters; nothing was sent");
  const url = `/api/v1/websites/sites/${accountId}/wordpress-updates`;
  const where = `GET ${url}`;
  const timeoutMs = options.timeoutMs ?? checkTimeoutMs;
  const minutes = Math.round(timeoutMs / 60000);
  const controller = new AbortController();
  let timedOut = false;
  const timer = setTimeout(() => { timedOut = true; controller.abort(); }, timeoutMs);
  const cancel = () => controller.abort();
  if (options.signal?.aborted) controller.abort();
  options.signal?.addEventListener("abort", cancel, { once: true });
  try {
    let response: Response;
    try {
      response = await fetch(url, { method: "GET", credentials: "same-origin", cache: "no-store", signal: controller.signal, headers: { Accept: "application/json" } });
    } catch {
      if (timedOut) throw new WordPressUpdatesApiError(0, `The server did not answer within ${minutes} minutes.`, "Try again later. If it keeps happening, check the server's load and its connection to wordpress.org.", `${where}: no answer within ${minutes} min`, "Try again later.");
      const cancelled = Boolean(options.signal?.aborted);
      throw new WordPressUpdatesApiError(0, cancelled ? "The check was cancelled." : "The panel could not reach its server.", "Check that Sifruno is running and this computer is online, then try again.", `${where}: ${cancelled ? "cancelled" : "network error"}`, "Check that this computer is online, then try again.");
    }
    const value: unknown = await response.json().catch(() => undefined);
    if (!response.ok) {
      const problem = object(value) ? value : {};
      const title = serverText(problem.title, 100);
      const detail = serverText(problem.detail, 900);
      // Huma lists the error's technical parts after the sentence.
      const said = Array.isArray(problem.errors) ? problem.errors.map((e) => object(e) ? serverText(e.message, 600) : "").filter(Boolean).join("; ") : "";
      const { why, next, customerNext } = explain(response.status, detail);
      throw new WordPressUpdatesApiError(response.status, why, next, `${where} returned HTTP ${response.status}${title ? ` (${title})` : ""}${said ? `; ${said}` : ""}`, customerNext);
    }
    const updates = parseWordPressUpdates(value);
    if (!updates) throw new WordPressUpdatesApiError(0, "The server's answer was not in the form the panel expects.", versions, `${where}: response did not match the wordpress-updates contract`, "Reload the page and try again.");
    return updates;
  } finally {
    clearTimeout(timer);
    options.signal?.removeEventListener("abort", cancel);
  }
}
