import type { Problem } from "@/components/problem-alert";
import { sessionNames } from "./people";
import { hostLabel } from "./your-host";

// "Where you are signed in" on a customer's Account page
// (account/own-sessions.tsx): who reads which part, the rows and their
// words, and what to say when a request fails. Pure pieces, so node tests
// check them without a browser. The list itself comes from
// GET /api/v1/session/sessions, which answers a customer's own session with
// its own login's sessions only (internal/operator/sessions.go).

// The routes the section uses, as the server's customer table names them.
export const ownSessionRoutes = {
  list: "GET /api/v1/session/sessions",
  revoke: "POST /api/v1/session/sessions/{id}/revoke",
  revokeOthers: "POST /api/v1/session/revoke-others",
} as const;

// What the Account page shows about sessions, by who reads it:
// - "customer": the customer's own list, with Sign out;
// - "customer-without-list": a customer whose panel does not let it read
//   the list (the customer table refuses the route), so the page says how
//   to sign out everywhere else without it and sends no request;
// - "admin": one line, since an admin's sessions are on Security;
// - "view-as": an admin viewing as a customer: one line, no list and no
//   buttons, because the customer's sessions are the customer's own.
export type OwnSessionsMode = "customer" | "customer-without-list" | "admin" | "view-as";

export function ownSessionsMode(session: { role?: string; view_as?: string }, can: (route: string) => boolean): OwnSessionsMode {
  if (session.view_as) return "view-as";
  if (session.role !== "customer") return "admin";
  return can(ownSessionRoutes.list) && can(ownSessionRoutes.revoke) && can(ownSessionRoutes.revokeOthers) ? "customer" : "customer-without-list";
}

interface ListedSession { id: string; created_at: string; expires_at: string; current: boolean; kept_signed_in: boolean }

export interface OwnSessionRow {
  id: string;
  current: boolean;
  // "This browser", or "Signed in" and when, unique in the list.
  name: string;
  started: string;
  kept: boolean;
  // How long it lasts unused ("30 minutes"), and when it ends at the latest.
  idle: string;
  endsBy: string;
}

// A length of idle time in words: "30 minutes", "1 hour", "1 day".
export function idleWords(seconds: number): string {
  const unit = (count: number, word: string) => `${count} ${word}${count === 1 ? "" : "s"}`;
  if (!Number.isSafeInteger(seconds) || seconds <= 0) return "a while";
  if (seconds % 86400 === 0) return unit(seconds / 86400, "day");
  if (seconds % 3600 === 0) return unit(seconds / 3600, "hour");
  return unit(Math.max(1, Math.round(seconds / 60)), "minute");
}

// The rows: this browser first, then the newest. format writes a time the
// way the panel does (formatDateTime), so a row is named as on Security.
export function ownSessionRows(inventory: { items: readonly ListedSession[]; idle_seconds: number; kept_idle_seconds: number }, format: (iso: string) => string): OwnSessionRow[] {
  const names = sessionNames(inventory.items, format);
  return [...inventory.items]
    .sort((a, b) => Number(b.current) - Number(a.current) || Date.parse(b.created_at) - Date.parse(a.created_at) || a.id.localeCompare(b.id))
    .map((item) => ({
      id: item.id, current: item.current, name: names.get(item.id) ?? "Session", started: item.created_at, kept: item.kept_signed_in,
      idle: idleWords(item.kept_signed_in ? inventory.kept_idle_seconds : inventory.idle_seconds), endsBy: item.expires_at,
    }));
}

// What a sign-out did, in one sentence for the success notice. name is the
// row's name ("Signed in 11 Dec 2026, 09:12").
export function signedOutNotice(kind: "one" | "others", count: number, name = ""): string {
  if (count === 0) return kind === "one" ? "That session had already ended. This browser stays signed in." : "No other browser was signed in. This browser stays signed in.";
  if (kind === "one") return `Signed out the session ${name.replace(/^Signed in /, "from ")}. This browser stays signed in.`;
  return `Signed out ${count === 1 ? "1 other session" : `${count} other sessions`}. This browser stays signed in.`;
}

// The confirmation's words for a sign-out.
export function confirmWords(kind: "one" | "others", count: number, name = ""): { title: string; body: string; keep: string; go: string } {
  return kind === "one"
    ? { title: "Sign out this session?", body: `The browser ${name.replace(/^Signed in /, "signed in ")} must sign in again. This browser stays signed in.`, keep: "Keep it signed in", go: "Sign it out" }
    : { title: "Sign out everywhere else?", body: `${count === 1 ? "The other browser" : `The ${count} other browsers`} where you are signed in must sign in again. This browser stays signed in.`, keep: "Keep them signed in", go: count === 1 ? "Sign it out" : "Sign them out" };
}

// The panel's request client throws an error with the HTTP status (0 when
// no answer came) and the server's error code.
function codeOf(failure: unknown): { status: number; code: string } {
  if (failure instanceof Error) {
    const { status, code } = failure as Error & { status?: unknown; code?: unknown };
    return { status: typeof status === "number" ? status : 0, code: typeof code === "string" ? code : failure.name };
  }
  return { status: 0, code: "unknown error" };
}

// What went wrong, in the panel's three parts, for a customer: its next
// step is one its own login can take, and otherwise its host, by its name
// when the admin set one. what is the action that failed ("Your sessions
// could not be shown").
export function ownSessionsProblem(failure: unknown, what: string, hostName?: string): Problem {
  const { status, code } = codeOf(failure);
  const technical = `HTTP ${status || "none"} (${code})`;
  const host = hostLabel(hostName);
  const keepsFailing = `Reload the page, then try again. If it keeps failing, contact ${host}.`;
  const at = (why: string, next: string): Problem => ({ what, why, next, technical, status });
  if (status === 401 && code === "login_disabled") return at("Sign-in is off for your login, or your login was removed, so this browser was signed out.", `Ask ${host} to turn sign-in on again or to send you a new setup link.`);
  if (status === 401) return at("Your session ended: it was signed out from another browser, or it was unused for too long.", "Reload the page and sign in again.");
  if (status === 404) return at("That session had already ended: it was signed out elsewhere, or it ran out of time.", "Nothing else changed. The list is read again.");
  if (status === 409 && code === "current_session") return at("That is this browser's own session.", "To sign out here, use Sign out at the foot of the menu.");
  if (status === 403 && (code === "customer_not_allowed" || code === "admin_only")) return at("This panel does not let your login see or end its sessions.", `Change your password to sign out everywhere else. If you need this list, contact ${host}.`);
  if (status === 403) return at("The panel did not accept the request from this page.", "Reload the page, then try again.");
  if (status === 429) return at("Too many requests in a short time.", "Wait a minute, then try again.");
  if (status === 0 && code === "connection_failed") return at("The panel did not answer.", "Check that this device is online, then try again.");
  if (status === 0 && code === "invalid_response") return at("The panel's answer could not be read.", keepsFailing);
  if (status === 0) return at("Something unexpected went wrong in the panel.", keepsFailing);
  return at("The panel could not answer this request.", keepsFailing);
}
