// AI help (GET and POST /api/v1/ai-help, its models, and a website's preview
// and send). An admin's own session only. The key is sent once and never
// read back. The server checks every field, makes the text that is sent and
// words its own refusals; here they are shown. Pure pieces and the requests;
// no React.

export interface AIHelp {
  on: boolean; kind: string; address: string; model: string; key_saved: boolean;
  service: string; local: boolean; revision: number;
}
export interface Preview { id: string; text: string; lines: number; service: string; model: string; local: boolean }
export interface Answer { answer: string; cut: boolean }

export const settingsURL = "/api/v1/ai-help";
export const modelsURL = "/api/v1/ai-help/models";
export const previewURL = (accountId: string) => `${settingsURL}/websites/${encodeURIComponent(accountId)}/preview`;
export const sendURL = (accountId: string) => `${settingsURL}/websites/${encodeURIComponent(accountId)}/send`;
export const readRoute = "GET /api/v1/ai-help";

export type Kind = "claude" | "other";
export const kindChoices: readonly { value: Kind; label: string }[] = [
  { value: "claude", label: "Claude (Anthropic)" },
  { value: "other", label: "Another service" },
];

export interface Values { kind: Kind | ""; address: string; key: string; model: string }

export function valuesOf(saved: AIHelp): Values {
  return { kind: saved.kind === "claude" || saved.kind === "other" ? saved.kind : "", address: saved.address, key: "", model: saved.model };
}

// The saved key goes only to the service and address it was saved for (the
// server's rule), so another one needs a key of its own.
export function sameService(v: Values, saved: AIHelp): boolean {
  if (!saved.on || v.kind !== saved.kind) return false;
  const address = (a: string) => a.trim().toLowerCase().replace(/\/+$/, "").replace(/\/v1$/, "");
  return v.kind === "claude" || address(v.address) === address(saved.address);
}

export type Field = "kind" | "address" | "key" | "model";

// What is missing before anything is sent; without a model for Load models.
export function problems(v: Values, saved: AIHelp, withModel: boolean): Partial<Record<Field, string>> {
  const out: Partial<Record<Field, string>> = {};
  if (!v.kind) out.kind = "Choose a service.";
  if (v.kind === "other" && !v.address.trim()) out.address = "Enter the service's address, such as https://ai.example.com.";
  if (v.kind === "claude" && !v.key && !(saved.key_saved && sameService(v, saved))) out.key = "Enter the key from your Anthropic account.";
  if (withModel && !v.model) out.model = "Press Load models, then pick one.";
  return out;
}

// The key only when one was typed.
export function connectionBody(v: Values) {
  return { kind: v.kind, ...(v.kind === "other" ? { address: v.address.trim() } : {}), ...(v.key ? { key: v.key } : {}) };
}
export const saveBody = (v: Values, revision: number) => ({ ...connectionBody(v), model: v.model, expected_revision: revision });

// Where the text goes, in one sentence.
export function destinationLine(p: Pick<Preview, "local">): string {
  return p.local ? "This text stays on this server: the service's address is this server's own." : "This text leaves your server.";
}

// ---- Reading the answers ------------------------------------------------------

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const text = (v: unknown, max = 2048): v is string => typeof v === "string" && v.length <= max;

export function parseSettings(v: unknown): AIHelp | undefined {
  if (!object(v) || typeof v.on !== "boolean" || typeof v.key_saved !== "boolean" || typeof v.local !== "boolean" || !Number.isSafeInteger(v.revision)) return undefined;
  if (!text(v.kind) || !text(v.address) || !text(v.model) || !text(v.service)) return undefined;
  return { on: v.on, kind: v.kind, address: v.address, model: v.model, key_saved: v.key_saved, service: v.service, local: v.local, revision: v.revision as number };
}

export function parseModels(v: unknown): string[] | undefined {
  return object(v) && Array.isArray(v.models) && v.models.every((m) => text(m)) ? v.models as string[] : undefined;
}

export function parsePreview(v: unknown): Preview | undefined {
  if (!object(v) || !text(v.id, 64) || !text(v.text, 64 << 10) || !Number.isSafeInteger(v.lines) || !text(v.service) || !text(v.model) || typeof v.local !== "boolean") return undefined;
  return { id: v.id, text: v.text, lines: v.lines as number, service: v.service, model: v.model, local: v.local };
}

export function parseAnswer(v: unknown): Answer | undefined {
  return object(v) && text(v.answer, 64 << 10) && typeof v.cut === "boolean" ? { answer: v.answer, cut: v.cut } : undefined;
}

// ---- Errors and requests --------------------------------------------------------

export const whatFailed = {
  read: "AI help could not be loaded",
  save: "The AI help settings were not saved",
  off: "AI help was not turned off",
  models: "The list of models could not be loaded",
  preview: "The text could not be prepared",
  send: "The errors were not explained",
} as const;
export type Operation = keyof typeof whatFailed;

// message is what happened; why and next are shown under it (the server's own
// sentences carry both); technical goes under "Technical details".
export class AIHelpError extends Error {
  readonly status: number;
  readonly why: string;
  readonly next: string;
  readonly technical: string;
  readonly field?: string;
  constructor(status: number, what: string, why: string, next: string, technical: string, field?: string) {
    super(what);
    this.name = "AIHelpError";
    this.status = status; this.why = why; this.next = next; this.technical = technical;
    if (field) this.field = field;
  }
}

function serverText(v: unknown, limit: number): string {
  return typeof v === "string" ? v.replace(/\p{Cc}+/gu, " ").trim().slice(0, limit) : "";
}

// A send waits up to 60 seconds for the model, so the panel is given longer.
export const timeoutMs = 75000;

async function request<T>(operation: Operation, parse: (v: unknown) => T | undefined, options: { url: string; body?: unknown; csrf?: string; signal?: AbortSignal }): Promise<T> {
  const method = options.body === undefined ? "GET" : "POST";
  const where = `${method} ${options.url}`;
  const what = whatFailed[operation];
  if (method === "POST" && !options.csrf) throw new AIHelpError(401, what, "Your sign-in has ended.", "Sign in again, then try again.", "not sent: no session");
  const lost = (why: string, technical: string) => new AIHelpError(0, what, why,
    operation === "save" || operation === "off" ? "Reload the page to see what is saved." : "Check that Sifruno is running and this computer is online, then try again.", `${where}: ${technical}`);
  const signals = [AbortSignal.timeout(timeoutMs), ...(options.signal ? [options.signal] : [])];
  let response: Response;
  try {
    response = await fetch(options.url, {
      method, credentials: "same-origin", cache: "no-store", signal: AbortSignal.any(signals),
      headers: { Accept: "application/json", ...(method === "POST" ? { "Content-Type": "application/json", "X-CSRF-Token": options.csrf! } : {}) },
      ...(method === "POST" ? { body: JSON.stringify(options.body) } : {}),
    });
  } catch {
    throw lost("The panel could not reach its server, or it did not answer in time.", "network error");
  }
  const value: unknown = await response.json().catch(() => undefined);
  if (!response.ok) {
    const problem = object(value) ? value : {};
    const code = typeof problem.error === "string" && /^[a-z_]+$/.test(problem.error) ? problem.error : "";
    const first = Array.isArray(problem.errors) && object(problem.errors[0]) ? problem.errors[0] : {};
    const detail = serverText(problem.detail, 900);
    const signedOut = response.status === 401;
    const location = serverText(first.location, 40);
    const technical = serverText(first.message, 600);
    throw new AIHelpError(response.status, what,
      signedOut ? "Your sign-in has ended." : detail || `The server answered with an error (HTTP ${response.status}).`,
      signedOut ? "Sign in again, then try again." : detail ? "" : "Try again. If it keeps failing, check the Sifruno service log.",
      `${where} returned HTTP ${response.status}${code ? ` (${code})` : ""}${technical ? `; ${technical}` : ""}`,
      location.startsWith("body.") ? location.slice(5) : undefined);
  }
  const state = parse(value);
  if (state === undefined) throw lost("The server's answer was not in the form the panel expects.", "response did not match the contract");
  return state;
}

export const getSettings = (options: { signal?: AbortSignal } = {}) => request("read", parseSettings, { url: settingsURL, signal: options.signal });
export const loadModels = (v: Values, csrf: string) => request("models", parseModels, { url: modelsURL, body: connectionBody(v), csrf });
export const saveSettings = (v: Values, revision: number, csrf: string) => request("save", parseSettings, { url: settingsURL, body: saveBody(v, revision), csrf });
export const turnOff = (revision: number, csrf: string) => request("off", parseSettings, { url: settingsURL, body: { off: true, expected_revision: revision }, csrf });
export const preview = (accountId: string, csrf: string, signal?: AbortSignal) => request("preview", parsePreview, { url: previewURL(accountId), body: {}, csrf, signal });
export const send = (accountId: string, id: string, csrf: string) => request("send", parseAnswer, { url: sendURL(accountId), body: { id }, csrf });
