// Client for AI assistants (Settings): whether one may connect to the panel at
// /mcp, and what a person gives it to connect with. An API token is never part
// of this: the example has a placeholder where it goes.

export const settingURL = "/api/v1/mcp";
export const readRoute = "GET /api/v1/mcp";
export const saveRoute = "POST /api/v1/mcp";
// The Settings section that has the switch.
export const assistantsSection = "ai-assistants";

export interface AssistantsSetting { on: boolean; revision: number }

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);

export function parseSetting(v: unknown): AssistantsSetting | undefined {
  return object(v) && typeof v.on === "boolean" && Number.isSafeInteger(v.revision) && (v.revision as number) >= 0 ? { on: v.on, revision: v.revision as number } : undefined;
}

// ---- Connecting ---------------------------------------------------------------

export const tokenPlaceholder = "PASTE_YOUR_API_TOKEN_HERE";

export interface Connection {
  address: string;
  // The file an assistant reads, in the form Claude Code and Cursor share.
  example: string;
  // Opened over plain http: only programs on the server itself reach it there.
  localOnly: boolean;
}

// The address is the one this page was opened at, which is one that works.
export function connection(origin: string): Connection {
  const address = `${origin}/mcp`;
  return {
    address,
    example: JSON.stringify({ mcpServers: { sifruno: { type: "http", url: address, headers: { Authorization: `Bearer ${tokenPlaceholder}` } } } }, null, 2),
    localOnly: !origin.startsWith("https://"),
  };
}

// What an assistant can read, by the access of the token it is given: the
// tools of internal/api/mcp_tools.go. In the order to try them.
export const accessChoices: readonly { scope: "look" | "websites" | "admin"; label: string; reads: string; also: string }[] = [
  { scope: "look", label: "Look only", reads: "Disk and memory, whether an update is available, and each website's domain, state and why it needs a look.", also: "The token can do nothing else anywhere. Start with this one." },
  { scope: "websites", label: "Websites only", reads: "The list of websites, and each one's versions, certificate, disk space, traffic and last backup.", also: "Outside the assistant, this token can also create, suspend and delete websites." },
  { scope: "admin", label: "Full admin access", reads: "All of that, each website's backups and error log, and the server's health, but not whether an update is available.", also: "Outside the assistant, this token can change nearly everything on this server. Use it only on a computer you trust." },
];

// ---- Errors -------------------------------------------------------------------

export type Operation = "read" | "save";
export const whatFailed: Record<Operation, string> = {
  read: "Whether AI assistants may connect could not be loaded.",
  save: "The AI assistants setting was not changed.",
};

export class AssistantsError extends Error {
  readonly status: number;
  readonly why: string;
  readonly next: string;
  readonly technical: string;
  readonly stale: boolean;
  constructor(operation: Operation, status: number, why: string, next: string, technical: string) {
    super(whatFailed[operation]);
    this.name = "AssistantsError";
    this.status = status; this.why = why; this.next = next; this.technical = technical;
    this.stale = operation === "save" && status === 409;
  }
}

const serverText = (v: unknown): string => typeof v === "string" ? v.replace(/\p{Cc}+/gu, " ").trim().slice(0, 900) : "";

// The server's own sentence for these routes says why and what to do, so there
// is no second next step after it.
function explain(status: number, detail: string): { why: string; next: string } {
  if (status === 401) return { why: "Your sign-in has ended.", next: "Sign in again, then open this page again." };
  if (status === 429) return { why: "Too many requests in a short time.", next: "Wait a minute, then try again." };
  if (detail) return { why: detail, next: "" };
  if (status === 403) return { why: "The panel refused the request: the session or the page's origin did not match.", next: "Reload the page, sign in as an admin if asked, and try again." };
  return { why: `The server answered with an error (HTTP ${status}).`, next: "Try again. If it keeps failing, check the Sifruno service log." };
}

// ---- Requests -----------------------------------------------------------------

export const timeoutMs = 20000;

async function request(operation: Operation, route: string, init: RequestInit, signal?: AbortSignal): Promise<AssistantsSetting> {
  const controller = new AbortController();
  let timedOut = false;
  const timer = setTimeout(() => { timedOut = true; controller.abort(); }, timeoutMs);
  const cancel = () => controller.abort();
  if (signal?.aborted) controller.abort();
  signal?.addEventListener("abort", cancel, { once: true });
  try {
    const response = await fetch(settingURL, { ...init, credentials: "same-origin", cache: "no-store", signal: controller.signal });
    const value: unknown = await response.json().catch((error: unknown) => { if (controller.signal.aborted) throw error; return undefined; });
    if (!response.ok) {
      const { why, next } = explain(response.status, object(value) ? serverText(value.detail) : "");
      const first = object(value) && Array.isArray(value.errors) && object(value.errors[0]) ? serverText(value.errors[0].message) : "";
      throw new AssistantsError(operation, response.status, why, next, `${route} returned HTTP ${response.status}${first ? `; ${first}` : ""}`);
    }
    const setting = parseSetting(value);
    if (!setting) throw new AssistantsError(operation, 0, "The server's answer was not in the form the panel expects.", "Reload the page. If it happens again, the panel and the server may be different versions.", `${route}: response did not match the AI assistants contract`);
    return setting;
  } catch (error) {
    if (error instanceof AssistantsError) throw error;
    const seconds = Math.round(timeoutMs / 1000);
    const why = timedOut ? `The server did not answer within ${seconds} seconds.` : signal?.aborted ? "The request was cancelled." : "The panel could not reach its server.";
    throw new AssistantsError(operation, 0, why, "Check that Sifruno is running and this computer is online, then try again.", `${route}: ${timedOut ? `no answer within ${seconds} s` : signal?.aborted ? "cancelled" : "network error"}`);
  } finally {
    clearTimeout(timer);
    signal?.removeEventListener("abort", cancel);
  }
}

export function getSetting(options: { signal?: AbortSignal } = {}): Promise<AssistantsSetting> {
  return request("read", readRoute, { method: "GET", headers: { Accept: "application/json" } }, options.signal);
}

export function saveSetting(on: boolean, expectedRevision: number, csrf: string): Promise<AssistantsSetting> {
  return request("save", saveRoute, { method: "POST", headers: { Accept: "application/json", "Content-Type": "application/json", "X-CSRF-Token": csrf }, body: JSON.stringify({ on, expected_revision: expectedRevision }) });
}
