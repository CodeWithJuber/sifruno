import { SiteApiError, siteRequest, validSession } from "./sites-api";

// The signed-in sessions (GET /api/v1/session/sessions) and their sign-outs.
// An admin's own session reads every admin's sessions (Security); a
// customer's own session reads its own login's only, at most four (its
// Account page, account/own-sessions.tsx). expires_at is the hard limit: 12
// hours, or 7 days for "Keep me signed in on this device". A session ends
// sooner after idle_seconds (kept: kept_idle_seconds) unused.
// username: in an admin's list, the admin whose session it is; absent for a
// session begun with the access key.
export interface AccessSession { id: string; created_at: string; expires_at: string; current: boolean; kept_signed_in: boolean; username?: string }
export interface AccessInventory { items: AccessSession[]; capacity: 1024; idle_seconds: 1800; kept_idle_seconds: 86400 }
export interface OwnInventory { items: AccessSession[]; capacity: 4; idle_seconds: 1800; kept_idle_seconds: 86400 }
const hardLimit = { normal: 12 * 3600_000, kept: 7 * 24 * 3600_000 };
export interface Revocation { revoked_count: number }

const object = (value: unknown): value is Record<string, unknown> => typeof value === "object" && value !== null && !Array.isArray(value);
const exact = (value: Record<string, unknown>, fields: string[]) => Object.keys(value).length === fields.length && fields.every((field) => Object.hasOwn(value, field));
const handle = (value: unknown): value is string => typeof value === "string" && /^[a-f0-9]{32}$/.test(value);
const isoDate = (value: unknown): value is string => typeof value === "string" && /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}Z$/.test(value) && Number.isFinite(Date.parse(value)) && new Date(value).toISOString() === value.replace(/Z$/, ".000Z");

export function validAccessSession(value: unknown): value is AccessSession {
  const fields = ["id", "created_at", "expires_at", "current", "kept_signed_in"];
  return object(value) && (exact(value, fields) || (exact(value, [...fields, "username"]) && typeof value.username === "string" && /^[a-z][a-z0-9._-]{2,31}$/.test(value.username))) && handle(value.id) && isoDate(value.created_at) && isoDate(value.expires_at) && typeof value.kept_signed_in === "boolean" && Date.parse(value.expires_at) - Date.parse(value.created_at) === (value.kept_signed_in ? hardLimit.kept : hardLimit.normal) && typeof value.current === "boolean";
}
// One list with its capacity: 1 to capacity sessions, unique handles, and
// exactly one is this browser's.
function validInventory(value: unknown, capacity: number): boolean {
  return object(value) && exact(value, ["items", "capacity", "idle_seconds", "kept_idle_seconds"]) && value.capacity === capacity && value.idle_seconds === 1800 && value.kept_idle_seconds === 86400 && Array.isArray(value.items) && value.items.length >= 1 && value.items.length <= capacity && value.items.every(validAccessSession) && new Set(value.items.map((item) => item.id)).size === value.items.length && value.items.filter((item) => item.current).length === 1;
}
export function validAccessInventory(value: unknown): value is AccessInventory {
  return validInventory(value, 1024);
}
// A customer's own list: its login holds at most four sessions.
export function validOwnInventory(value: unknown): value is OwnInventory {
  return validInventory(value, 4);
}
export function validRevocation(value: unknown): value is Revocation {
  return object(value) && exact(value, ["revoked_count"]) && Number.isSafeInteger(value.revoked_count) && (value.revoked_count as number) >= 0 && (value.revoked_count as number) <= 1023;
}

export const sessionsRoute = "GET /api/v1/session/sessions";
export const revokeRoute = "POST /api/v1/session/sessions/{id}/revoke";
export const revokeOthersRoute = "POST /api/v1/session/revoke-others";

export const getAccessSession = () => siteRequest("/api/v1/session", validSession, { unauthenticatedSession: true });
export const loginAccessSession = (accessKey: string) => siteRequest("/api/v1/session/login", validSession, { method: "POST", body: { access_key: accessKey } });
export const logoutAccessSession = (csrf: string) => siteRequest("/api/v1/session/logout", validSession, { method: "POST", csrf, body: {} });
export const getAccessInventory = () => siteRequest("/api/v1/session/sessions", validAccessInventory);
export const getOwnInventory = () => siteRequest("/api/v1/session/sessions", validOwnInventory);
export function revokeAccessSession(id: string, csrf: string) {
  if (!handle(id)) throw new SiteApiError(400, "invalid_session", "The selected session is invalid. Refresh the session list.");
  return siteRequest(`/api/v1/session/sessions/${id}/revoke`, (value): value is Revocation => validRevocation(value) && value.revoked_count === 1, { method: "POST", csrf, body: {} });
}
export const revokeOtherAccessSessions = (csrf: string) => siteRequest("/api/v1/session/revoke-others", validRevocation, { method: "POST", csrf, body: {} });
