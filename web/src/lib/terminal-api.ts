// Client for terminals on websites: the switch in Settings, and the requests
// of one open terminal. What an open terminal's requests carry (what was typed,
// what was shown) is in no error and no message here.
import type { TypedInput } from "@/lib/terminal-wire";

export const settingURL = "/api/v1/websites/terminals";
export const readRoute = "GET /api/v1/websites/terminals";
export const saveRoute = "POST /api/v1/websites/terminals";
export const openRoute = "POST /api/v1/websites/sites/{account_id}/terminals";
// The Settings section that has the switch.
export const terminalsSection = "terminals";

const siteURL = (accountId: string, rest = "") => `/api/v1/websites/sites/${encodeURIComponent(accountId)}/terminals${rest}`;

export interface TerminalSetting { on: boolean; open: number; revision: number }

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const count = (v: unknown): v is number => Number.isSafeInteger(v) && (v as number) >= 0;

export function parseSetting(v: unknown): TerminalSetting | undefined {
  return object(v) && typeof v.on === "boolean" && count(v.open) && count(v.revision) ? { on: v.on, open: v.open, revision: v.revision } : undefined;
}

// ---- Errors -------------------------------------------------------------------

export type Operation = "read" | "save" | "open" | "show" | "type" | "close";
export const whatFailed: Record<Operation, string> = {
  read: "Whether terminals are turned on could not be loaded.",
  save: "The terminals setting was not changed.",
  open: "The terminal did not open.",
  show: "The terminal could not be shown.",
  type: "What you typed did not reach the terminal, so it was ended.",
  close: "The terminal did not end.",
};

export class TerminalError extends Error {
  readonly status: number;
  readonly why: string;
  readonly next: string;
  readonly technical: string;
  readonly stale: boolean;
  constructor(operation: Operation, status: number, why: string, next: string, technical: string) {
    super(whatFailed[operation]);
    this.name = "TerminalError";
    this.status = status; this.why = why; this.next = next; this.technical = technical;
    this.stale = operation === "save" && status === 409;
  }
}

// Whether no answer came, so it is not known if the server did it.
export const unanswered = (error: unknown): boolean => error instanceof TerminalError && error.status === 0;

const serverText = (v: unknown): string => typeof v === "string" ? v.replace(/\p{Cc}+/gu, " ").trim().slice(0, 900) : "";

// The server's own sentence for these routes says why and what to do, so there
// is no second next step after it.
function explain(status: number, detail: string): { why: string; next: string } {
  if (status === 401) return { why: "Your sign-in has ended.", next: "Sign in again, then open a new terminal." };
  if (status === 429) return { why: "Too many requests in a short time.", next: "Wait a minute, then try again." };
  if (detail) return { why: detail, next: "" };
  if (status === 403) return { why: "The panel refused the request: the session or the page's origin did not match.", next: "Reload the page, sign in as an admin if asked, and try again." };
  return { why: `The server answered with an error (HTTP ${status}).`, next: "Try again. If it keeps failing, check the Sifruno service log." };
}

// ---- Requests -----------------------------------------------------------------

export const timeoutMs = 20000;

interface Sent { method: "GET" | "POST"; url: string; route: string; body?: unknown; csrf?: string; signal?: AbortSignal }

// Sends one request and answers once its headers are there. timed: give up
// after timeoutMs. The stream of a terminal is timed until its headers only.
async function send(operation: Operation, sent: Sent): Promise<Response> {
  const seconds = Math.round(timeoutMs / 1000);
  const controller = new AbortController();
  let timedOut = false;
  const timer = setTimeout(() => { timedOut = true; controller.abort(); }, timeoutMs);
  const cancel = () => controller.abort();
  if (sent.signal?.aborted) controller.abort();
  sent.signal?.addEventListener("abort", cancel, { once: true });
  let response: Response;
  try {
    response = await fetch(sent.url, {
      method: sent.method, credentials: "same-origin", cache: "no-store", signal: controller.signal,
      headers: { Accept: "application/json", ...(sent.method === "POST" ? { "Content-Type": "application/json" } : {}), ...(sent.csrf ? { "X-CSRF-Token": sent.csrf } : {}) },
      ...(sent.body !== undefined ? { body: JSON.stringify(sent.body) } : {}),
    });
  } catch {
    const why = timedOut ? `The server did not answer within ${seconds} seconds.` : sent.signal?.aborted ? "The request was cancelled." : "The panel could not reach its server.";
    throw new TerminalError(operation, 0, why, "Check that Sifruno is running and this computer is online, then try again.", `${sent.route}: ${timedOut ? `no answer within ${seconds} s` : sent.signal?.aborted ? "cancelled" : "network error"}`);
  } finally {
    clearTimeout(timer);
  }
  if (response.ok) return response;
  const value: unknown = await response.json().catch(() => undefined);
  const { why, next } = explain(response.status, object(value) ? serverText(value.detail) : "");
  const first = object(value) && Array.isArray(value.errors) && object(value.errors[0]) ? serverText(value.errors[0].message) : "";
  throw new TerminalError(operation, response.status, why, next, `${sent.route} returned HTTP ${response.status}${first ? `; ${first}` : ""}`);
}

async function answer<T>(operation: Operation, route: string, response: Response, parse: (v: unknown) => T | undefined): Promise<T> {
  const value = parse(await response.json().catch(() => undefined));
  if (value === undefined) throw new TerminalError(operation, 0, "The server's answer was not in the form the panel expects.", "Reload the page. If it happens again, the panel and the server may be different versions.", `${route}: response did not match the terminals contract`);
  return value;
}

export async function getSetting(options: { signal?: AbortSignal } = {}): Promise<TerminalSetting> {
  return answer("read", readRoute, await send("read", { method: "GET", url: settingURL, route: readRoute, signal: options.signal }), parseSetting);
}

export async function saveSetting(on: boolean, expectedRevision: number, csrf: string): Promise<TerminalSetting> {
  return answer("save", saveRoute, await send("save", { method: "POST", url: settingURL, route: saveRoute, csrf, body: { on, expected_revision: expectedRevision } }), parseSetting);
}

export interface TerminalSize { columns: number; rows: number }

// Opens a terminal and answers its id.
export async function openTerminal(accountId: string, size: TerminalSize, csrf: string, signal?: AbortSignal): Promise<string> {
  const response = await send("open", { method: "POST", url: siteURL(accountId), route: openRoute, csrf, body: size, signal });
  return answer("open", openRoute, response, (v) => object(v) && typeof v.id === "string" && /^[a-f0-9]{32}$/.test(v.id) ? v.id : undefined);
}

// The answer that goes on for as long as the terminal is open. It ends when
// signal is aborted, and the terminal with it.
export async function showTerminal(accountId: string, id: string, signal: AbortSignal): Promise<ReadableStreamDefaultReader<Uint8Array>> {
  const route = "GET /api/v1/websites/sites/{account_id}/terminals/{terminal_id}/output";
  const response = await send("show", { method: "GET", url: siteURL(accountId, `/${id}/output`), route, signal });
  if (!response.body) throw new TerminalError("show", 0, "This browser cannot read a terminal's output as it arrives.", "Use a current version of Chrome, Edge, Firefox or Safari.", `${route}: no response body stream`);
  return response.body.getReader();
}

const base64 = (bytes: Uint8Array): string => {
  let text = "";
  for (const byte of bytes) text += String.fromCharCode(byte);
  return btoa(text);
};

export async function typeInTerminal(accountId: string, id: string, input: TypedInput, csrf: string, signal?: AbortSignal): Promise<void> {
  await send("type", { method: "POST", url: siteURL(accountId, `/${id}/input`), route: "POST /api/v1/websites/sites/{account_id}/terminals/{terminal_id}/input", csrf, signal, body: { ...input, data: base64(input.data) } });
}

export async function closeTerminal(accountId: string, id: string, csrf: string): Promise<void> {
  await send("close", { method: "POST", url: siteURL(accountId, `/${id}/close`), route: "POST /api/v1/websites/sites/{account_id}/terminals/{terminal_id}/close", csrf, body: {} });
}

// ---- Why a terminal ended ---------------------------------------------------------

// The reasons are internal/siteterminal's Reasons. A stream that stopped
// without one was cut: the network, or the panel.
const endings: Record<string, string> = {
  exited: "The shell ended.",
  not_started: "The shell could not be started on this website. The server's service log (journalctl -u sifruno-broker) says why.",
  suspended: "The website was suspended, which ends everything that runs on it.",
  deleted: "The website was deleted.",
  time: "A terminal stays open for 8 hours at most.",
  stopping: "The Panel helper on this server restarted.",
  switched_off: "An admin turned terminals off in Settings.",
  signed_out: "The sign-in that opened it has ended.",
  idle: "No key was pressed in it for 15 minutes.",
  closed: "You ended it, and everything that ran in it.",
  left: "Its page was closed.",
  lost: "The panel lost its connection to the Panel helper on this server.",
};
export const endReasons: readonly string[] = Object.keys(endings);

export function endedWords(end: { reason: string; status?: number } | undefined): string {
  if (!end) return "The connection to it was lost, which ends it and everything that runs in it.";
  if (end.reason === "exited" && end.status !== undefined && end.status !== 0) return `The shell ended with exit status ${end.status}.`;
  return Object.hasOwn(endings, end.reason) ? endings[end.reason]! : "The server ended it.";
}

// What the page says when a program stopped taking what was typed. The part
// that it had taken may have done something, so the whole is not to be repeated.
export const droppedWords = "The program in the terminal took nothing for 5 seconds, so the rest of what you typed or pasted was not typed, and what it had not read yet was thrown away. Press Ctrl+C to stop the program, or wait for it. Then see what was done, and paste only the rest.";

// The warning while a terminal is about to end because nothing is typed.
export function quietWords(seconds: number): string {
  const left = seconds > 90 ? `${Math.ceil(seconds / 60)} minutes` : seconds > 45 ? "a minute" : `${seconds} seconds`;
  return `No key was pressed in it for a while. It ends within ${left}, with everything that runs in it, unless you press a key in it.`;
}
