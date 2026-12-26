import type { Problem } from "@/components/problem-alert";
import { AuthError, request } from "./auth-api";

// The admins of this panel (Security, Admins): who they are, adding one with
// a one-time setup link, and resetting or removing one. Every change carries
// the acting admin's own password and code, or its passkey's answer; an open
// browser is not enough. The link is in the answer that made it and nowhere
// else: the page holds it in memory until the person closes it.

export interface AdminLogin { username: string; setup: "done" | "pending" | "expired"; setup_expires_at: string | null; created_at: string }
export interface AdminList { items: AdminLogin[]; capacity: number }
export interface AdminSetupLink extends AdminLogin { setup_link: string }

// How the acting admin confirms a change.
export type Confirmation = { current_password: string; totp_code: string } | { ceremony: string; credential: Record<string, unknown> };

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const text = (v: unknown): v is string => typeof v === "string";
const exact = (v: ObjectValue, fields: readonly string[]) => Object.keys(v).length === fields.length && fields.every((field) => Object.hasOwn(v, field));
const timestamp = (v: unknown): v is string => text(v) && /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})$/.test(v) && Number.isFinite(Date.parse(v));
export const validAdminName = (v: unknown): v is string => text(v) && /^[a-z][a-z0-9._-]{2,31}$/.test(v);

// The server's rule for a username, for the form to say before it is sent.
export function checkAdminName(value: string, admins: readonly string[]): string | undefined {
  if (!value.trim()) return "Enter the username they will sign in with.";
  if (!validAdminName(value)) return "Use 3 to 32 lowercase letters, digits, dots, dashes or underscores, starting with a letter.";
  return admins.includes(value) ? "An admin already has this username. Choose another one." : undefined;
}

// ---- Reading the server's answers ---------------------------------------------

const fields = ["username", "setup", "setup_expires_at", "created_at"] as const;
const shape = (v: ObjectValue) => validAdminName(v.username) && timestamp(v.created_at)
  && (v.setup === "done" ? v.setup_expires_at === null : (v.setup === "pending" || v.setup === "expired") && timestamp(v.setup_expires_at));
export const validAdmin = (v: unknown): v is AdminLogin => object(v) && exact(v, fields) && shape(v);
export const validAdminLink = (v: unknown): v is AdminSetupLink => object(v) && exact(v, [...fields, "setup_link"]) && shape(v) && v.setup === "pending"
  && text(v.setup_link) && /^(https?:\/\/[^\s/?#@]+)?\/setup#[A-Za-z0-9_-]{43}$/.test(v.setup_link);
export const validAdminList = (v: unknown): v is AdminList => object(v) && exact(v, ["items", "capacity"]) && Array.isArray(v.items) && Number.isSafeInteger(v.capacity)
  && v.items.length <= (v.capacity as number) && v.items.every(validAdmin) && new Set(v.items.map((item: AdminLogin) => item.username)).size === v.items.length;

// ---- Requests -------------------------------------------------------------------

const base = "/api/v1/session/admins";
export const listAdmins = () => request(base, validAdminList);

type Action = "add" | "setup-link" | "reset-sign-in" | "remove";
const change = <T extends AdminLogin>(action: Action, valid: (v: unknown) => v is T, csrf: string, username: string, confirmation: Confirmation) => {
  if (!validAdminName(username)) return Promise.reject(new AuthError(422, "invalid_username", "That is not an admin's username."));
  // An answer about another admin is not this change's answer.
  return request(`${base}/${username}/${action}`, (v): v is T => valid(v) && v.username === username, { method: "POST", body: confirmation, csrf });
};
export const addAdmin = (csrf: string, username: string, confirmation: Confirmation) => change("add", validAdminLink, csrf, username, confirmation);
export const newAdminLink = (csrf: string, username: string, confirmation: Confirmation) => change("setup-link", validAdminLink, csrf, username, confirmation);
export const resetAdmin = (csrf: string, username: string, confirmation: Confirmation) => change("reset-sign-in", validAdminLink, csrf, username, confirmation);
export const removeAdmin = (csrf: string, username: string, confirmation: Confirmation) => change("remove", validAdmin, csrf, username, confirmation);

// ---- When it does not work --------------------------------------------------------

// What each change is called when it was not made.
export const notDone: Readonly<Record<Action, string>> = {
  add: "The admin was not added",
  "setup-link": "No new link was made",
  "reset-sign-in": "The sign-in was not reset",
  remove: "The admin was not removed",
};

// What the person does when no answer came: the change may have been made,
// and its link is lost with the answer.
const lostNext: Readonly<Record<Action, (username: string) => string>> = {
  add: (u) => `Reload the page. If ${u} is on the list, make a new setup link for them; if not, add them again.`,
  "setup-link": (u) => `Reload the page and make another link for ${u}. Any link you sent before may have stopped working.`,
  "reset-sign-in": (u) => `Reload the page. If ${u} is waiting for setup, their sign-in was reset: make a new setup link for them.`,
  remove: (u) => `Reload the page to see whether ${u} is still on the list.`,
};

// The next step for each refusal. The server's sentence is the why, except
// where it already holds the step.
const steps: Readonly<Record<string, { why?: string; next: string }>> = {
  invalid_credentials: { next: "Enter your own password and the newest code from your app, then try again." },
  rate_limited: { why: "Too many tries for your login.", next: "Wait a minute, then try again with a new code." },
  passkey_expired: { next: "Try again with your passkey, or use your password and code." },
  passkey_blocked: { next: "Use your password and code." },
  passkeys_unavailable: { next: "Use your password and code." },
  username_taken: { next: "Enter another username, then try again." },
  admin_limit: { why: "This panel already has the most admins it keeps.", next: "Remove one that is no longer needed, then try again." },
  admin_ready: { why: "They have finished setting up since this page was read, and can sign in.", next: "Reload the page. If they cannot sign in, reset their sign-in." },
  admin_waiting: { why: "They are waiting to set up already, so there is nothing to reset.", next: "Reload the page. If they need another link, make a new one." },
  admin_not_found: { why: "They are not on the list of admins any more.", next: "Reload the page." },
  own_login: { why: "This is your own login. Only another admin can remove you or reset your sign-in.", next: "Change your own password, authenticator app and passkeys on Account." },
  admin_sign_in_required: { why: "You signed in with the server's access key, which has no password or code to confirm this with.", next: "Sign in with your admin username, then try again." },
  login_changed: { why: "Your own login changed while this was being checked, so nothing was saved.", next: "Reload the page, then try again." },
  unauthorized: { why: "Your session has ended.", next: "Reload the page and sign in again." },
  operator_unavailable: { why: "The change could not be saved on the server, so nothing changed.", next: "Try again in a minute. If it keeps failing, check the server's disk and the Sifruno service log." },
};

// Whether nobody can say if the change was made: no answer came, or one
// that did not come from the panel's own checks.
export const outcomeUnknown = (error: unknown): boolean => !(error instanceof AuthError) || error.status === 0 || (error.status >= 500 && error.code === "request_failed");

export function adminProblem(error: unknown, action: Action, username: string): Problem {
  const technical = error instanceof AuthError ? `HTTP ${error.status || "none"} (${error.code})` : error instanceof Error ? error.name : "unknown error";
  const status = error instanceof AuthError ? error.status : 0;
  if (outcomeUnknown(error)) return { what: "It is not known whether the change was made", why: "The panel's answer did not arrive.", next: lostNext[action](username), technical, status };
  const { code, message } = error as AuthError;
  const step = Object.hasOwn(steps, code) ? steps[code] : undefined;
  return { what: notDone[action], why: step?.why ?? message, next: step?.next ?? "Reload the page and try again. If it keeps failing, check the Sifruno service log.", technical, status };
}

export function listProblem(error: unknown): Problem {
  const status = error instanceof AuthError ? error.status : 0;
  return { what: "The admins could not be loaded", why: error instanceof AuthError ? error.message : "Something unexpected went wrong in the panel.",
    next: status === 401 ? "Sign in again." : "Try again. If it keeps failing, check the Sifruno service.", technical: error instanceof AuthError ? `HTTP ${status || "none"} (${error.code})` : error instanceof Error ? error.name : "unknown error", status };
}

// ---- Words ------------------------------------------------------------------------

export function adminState(a: AdminLogin): { label: string; tone: "ready" | "waiting" | "attention" } {
  if (a.setup === "done") return { label: "Can sign in", tone: "ready" };
  return a.setup === "pending" ? { label: "Waiting for setup", tone: "waiting" } : { label: "Setup link expired", tone: "attention" };
}

// The other admins whose setup link still works. Removing or resetting one
// admin ends those too: the server cannot know who has seen a link.
export const waitingAdmins = (admins: readonly AdminLogin[], except: string): string[] =>
  admins.filter((a) => a.setup === "pending" && a.username !== except).map((a) => a.username);
export const linksEndToo = "Other admins are waiting to set up, and their setup links stop working too. Make a new one for each you still want:";

// What the remove dialog says about API tokens. They belong to the panel,
// and it keeps no record of who made one, so it names those there are.
// names: undefined when the list could not be read.
export function tokensStay(names: readonly string[] | undefined): string {
  const rule = "API tokens belong to the panel, not to a person, and the panel does not record who made one.";
  if (names === undefined) return `${rule} Any token they know keeps working until you revoke it.`;
  if (names.length === 0) return `${rule} There are none now.`;
  return `${rule} ${names.length === 1 ? "This one keeps" : `These ${names.length} keep`} working until you revoke ${names.length === 1 ? "it" : "them"}:`;
}
