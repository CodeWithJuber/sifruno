// Client for "WordPress admin" on a WordPress website: one press opens its
// wp-admin signed in, without a WordPress password
// (internal/api/website_wordpress_login.go). The server answers with a link on
// the website's own address that works once, within a minute, or with the
// WordPress administrators to choose from. What the link carries after its "#"
// is the sign-in itself: it goes into the new tab's address and nowhere else,
// never into an error, a message or storage.

export const wordPressLoginRoute = "POST /api/v1/websites/sites/{account_id}/wordpress-login";
// The server waits up to 3 minutes for WordPress and for the one-time page.
export const openTimeoutMs = 3.5 * 60 * 1000;
// The Panel helper lists at most this many administrators.
const maxAdministrators = 100;

export interface WordPressAdministrator { id: number; login: string }
export type WordPressSignIn =
  | { kind: "link"; url: string; login: string }
  | { kind: "choose"; administrators: WordPressAdministrator[]; more: boolean };

// The website fields that say whether its WordPress admin opens signed in.
export interface WordPressSite { account_id: string; domain: string; kind?: string; state?: string; plan?: { tools_off?: readonly string[] } }

// Whether the panel signs this viewer in. Where it does not (another app, a
// plan that leaves it out, a login without the route), the link goes to
// WordPress's own sign-in page, as it stands.
export function opensSignedIn(site: WordPressSite, viewer: { restricted: boolean; can: (route: string) => boolean }): boolean {
  return site.kind === "wordpress" && site.state !== "partly_deleted" && viewer.can(wordPressLoginRoute)
    && !(viewer.restricted && site.plan?.tools_off?.includes("wordpress"));
}

// ---- Reading the server's answer ----------------------------------------------

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const text = (v: unknown): v is string => typeof v === "string";
const link = /^https?:\/\/[a-z0-9.-]+\/sifruno-login-[a-f0-9]{32}\.php#[A-Za-z0-9_-]{43}$/;
// WordPress allows 60 characters; a name is shown as text.
const loginName = (v: unknown): v is string => text(v) && v.length > 0 && v.length <= 240 && !/\p{Cc}/u.test(v);

export function parseWordPressSignIn(v: unknown): WordPressSignIn | undefined {
  if (!object(v)) return undefined;
  if (v.url !== undefined) return text(v.url) && link.test(v.url) && loginName(v.login) && v.administrators === undefined ? { kind: "link", url: v.url, login: v.login } : undefined;
  if (!Array.isArray(v.administrators) || v.administrators.length < 2 || v.administrators.length > maxAdministrators) return undefined;
  const administrators: WordPressAdministrator[] = [];
  for (const item of v.administrators as unknown[]) {
    if (!object(item) || !Number.isSafeInteger(item.id) || (item.id as number) < 1 || !loginName(item.login)) return undefined;
    administrators.push({ id: item.id as number, login: item.login });
  }
  return { kind: "choose", administrators, more: v.more_administrators === true };
}

// ---- Errors -------------------------------------------------------------------

export const whatFailed = "WordPress admin did not open.";

// The same shape as the websites area's other errors (problemFrom in
// websites/state.ts). customerNext is the step a customer's own login can
// do; undefined means next suits both.
export class WordPressLoginError extends Error {
  readonly status: number;
  readonly why: string;
  readonly next: string;
  readonly customerNext: string | undefined;
  readonly technical: string;
  constructor(status: number, why: string, next: string, technical: string, customerNext?: string) {
    super(whatFailed);
    this.name = "WordPressLoginError";
    this.status = status; this.why = why; this.next = next; this.technical = technical; this.customerNext = customerNext;
  }
}

const serverText = (v: unknown, limit = 900): string => text(v) ? v.replace(/\p{Cc}+/gu, " ").trim().slice(0, limit) : "";

// The server's own sentence for this route says why and what to do, so no
// second step follows it; the words here stand in when it sent none.
function explain(status: number, detail: string): [why: string, next: string, customerNext?: string] {
  if (status === 401) return ["Your sign-in has ended.", "Sign in again, then press WordPress admin again."];
  if (detail) return [detail, ""];
  if (status === 403) return ["The panel refused the request because the session did not match.", "Reload the page, sign in if asked, and try again."];
  if (status === 404) return ["That website was not found.", "Go back to Websites and choose it again. If it is not listed, it was removed."];
  if (status === 429) return ["Too many requests in a short time.", "Wait a minute, then try again."];
  return [`The server answered with an error (HTTP ${status}).`, "Try again. If it keeps failing, check the Sifruno service log.", "Try again."];
}

// ---- The request --------------------------------------------------------------

// Asks for the sign-in. userId names one of an earlier answer's
// administrators; left out, the only one there is.
export async function openWordPressAdmin(accountId: string, csrf: string, userId?: number, options: { signal?: AbortSignal; timeoutMs?: number } = {}): Promise<WordPressSignIn> {
  if (!/^[a-f0-9]{32}$/.test(accountId)) throw new WordPressLoginError(0, "The address does not name a website.", "Go back to Websites and choose the website there.", "account id is not 32 lowercase hex characters; nothing was sent");
  const url = `/api/v1/websites/sites/${accountId}/wordpress-login`;
  const where = `POST ${url}`;
  const timeoutMs = options.timeoutMs ?? openTimeoutMs;
  const controller = new AbortController();
  let timedOut = false;
  const timer = setTimeout(() => { timedOut = true; controller.abort(); }, timeoutMs);
  const cancel = () => controller.abort();
  if (options.signal?.aborted) controller.abort();
  options.signal?.addEventListener("abort", cancel, { once: true });
  try {
    let response: Response;
    try {
      response = await fetch(url, {
        method: "POST", credentials: "same-origin", cache: "no-store", signal: controller.signal,
        headers: { Accept: "application/json", "Content-Type": "application/json", "X-CSRF-Token": csrf },
        body: JSON.stringify(userId === undefined ? {} : { user_id: userId }),
      });
    } catch {
      const cancelled = !timedOut && Boolean(options.signal?.aborted);
      const why = timedOut ? "The server did not answer in time." : cancelled ? "The request was cancelled." : "The panel could not reach its server.";
      throw new WordPressLoginError(0, why, timedOut ? "Try again in a few minutes. If it keeps happening, check the server's load." : "Check that Sifruno is running and this computer is online, then try again.",
        `${where}: ${timedOut ? `no answer within ${Math.round(timeoutMs / 1000)} s` : cancelled ? "cancelled" : "network error"}`, timedOut ? "Try again in a few minutes." : "Check that this computer is online, then try again.");
    }
    const value: unknown = await response.json().catch(() => undefined);
    if (!response.ok) {
      const problem = object(value) ? value : {};
      const said = Array.isArray(problem.errors) ? (problem.errors as unknown[]).slice(0, 3).map((item) => object(item) ? serverText(item.message, 600) : "").filter(Boolean).join("; ") : "";
      const [why, next, customerNext] = explain(response.status, serverText(problem.detail));
      throw new WordPressLoginError(response.status, why, next, `${where} returned HTTP ${response.status}${said ? `; ${said}` : ""}`, customerNext);
    }
    const signIn = parseWordPressSignIn(value);
    // What came is not repeated: it may hold a sign-in.
    if (!signIn) throw new WordPressLoginError(0, "The server's answer was not in the form the panel expects.", "Reload the page. If it happens again, the panel and the server may be different versions.", `${where}: response did not match the wordpress-login contract`, "Reload the page and try again.");
    return signIn;
  } finally {
    clearTimeout(timer);
    options.signal?.removeEventListener("abort", cancel);
  }
}
