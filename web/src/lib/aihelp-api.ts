// AI help (GET and POST /api/v1/ai-help, its models, a website's preview and
// send, whose answer may suggest a change, and whether AI help may raise a
// website's PHP limits by itself). An admin's own session only. The key is
// sent once and never read back. The server checks every field, makes the text that is sent and
// words its own refusals; here they are shown. Pure pieces and the requests;
// no React.

export interface AIHelp {
  on: boolean; kind: string; address: string; model: string; key_saved: boolean;
  service: string; local: boolean; revision: number;
  // The websites where AI help may raise PHP limits by itself. A save here
  // ends that on all of them.
  automatic: { account_id: string; domain: string }[];
}
export interface Preview { id: string; text: string; lines: number; service: string; model: string; local: boolean }
export interface Answer { answer: string; cut: boolean; suggestions: Suggestion[] }

// A change the model suggested and the server checked against the website.
// Nothing is changed until a person asks the website's own route for it, with
// this revision. settings is the whole set the php-settings route takes.
export const limitNames = ["memory_limit", "max_execution_time", "max_input_time", "upload_max_filesize", "post_max_size", "max_input_vars"] as const;
export type LimitName = (typeof limitNames)[number];
export type Suggestion =
  | { setting: "php_version"; from: string; to: string; revision: number }
  | { setting: LimitName; from: string; to: string; revision: number; settings: { name: LimitName; value: string }[] };

// The card's words are ours: only the setting's listed name and two checked
// values come from the server.
export function suggestionTitle(s: Pick<Suggestion, "setting" | "from" | "to">): string {
  return `Suggested change: ${s.setting === "php_version" ? "PHP version" : s.setting} from ${s.from} to ${s.to}`;
}

// ---- AI help by itself -----------------------------------------------------------

// What a website's page shows of it: where the log lines would go, whether it
// is on, why it stopped, and each limit with how far it may be raised.
export interface AutomaticEvent { said: string; at: string }
export interface AutomaticLimit {
  name: LimitName;
  // What the website has; "" when it is not known or is no limit.
  now: string;
  // The admin's highest value, while it is on or the last time it was; "" for
  // a limit left alone.
  ceiling: string;
  // The highest ceiling that can be set here; "" when it cannot be raised.
  most: string;
}
export interface Automatic {
  ai_help_on: boolean; service: string; local: boolean; ai_help_revision: number;
  on: boolean; since: string; by: string;
  stopped?: AutomaticEvent; last?: AutomaticEvent;
  limits: AutomaticLimit[];
  every_minutes: number; asks_a_day: number; asked_today: number;
}

export const automaticTitle = "Let AI help raise PHP limits by itself";

// What an admin agrees to by turning it on. lead comes first and alone: from
// then on nobody reads the lines before they are sent.
export function agreement(a: Pick<Automatic, "local" | "asks_a_day">): { lead: (service: string) => string; points: string[] } {
  return {
    lead: (service) => `From now on, when this website's error log says that PHP hit one of the limits below, the panel sends those new lines to ${service}${a.local ? ", on this server," : ""} without anyone reading them first. It may then raise that limit, up to the ceiling you set, with nobody pressing a button.`,
    points: [
      "The lines are cleaned the same way as for Explain these errors: secrets, addresses and names are taken out. This can miss something.",
      `There are at most ${a.asks_a_day} requests a day for this website. A paid service charges for each one, whether or not a limit is raised, and the limit under AI spending in Settings does not count them: set one with the service.`,
      "At most one limit is raised a day. Each raise is shown here and in Activity, and sent as an alert if you set alerts up. Nothing else is changed, the PHP version included.",
      "A visitor who can make this website write to its error log can cause those requests, and raises up to your ceilings. Set no ceiling higher than you would accept from a stranger.",
      "It ends when you turn it off, when anyone changes this website's PHP settings, and when the AI help settings are saved again.",
    ],
  };
}

// Who turned it on, for "on since": a session opened with the access key has
// no name.
export const turnedOnBy = (a: Pick<Automatic, "by">) => a.by ? `admin ${a.by}` : "a session with the server's access key";

export const settingsURL = "/api/v1/ai-help";
export const modelsURL = "/api/v1/ai-help/models";
export const previewURL = (accountId: string) => `${settingsURL}/websites/${encodeURIComponent(accountId)}/preview`;
export const sendURL = (accountId: string) => `${settingsURL}/websites/${encodeURIComponent(accountId)}/send`;
export const automaticURL = (accountId: string) => `${settingsURL}/websites/${encodeURIComponent(accountId)}/automatic`;
export const readRoute = "GET /api/v1/ai-help";
export const automaticRoute = "POST /api/v1/ai-help/websites/{account_id}/automatic";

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

// The key only when one was typed. An empty one is sent when a key is saved
// for some other service: the server then asks for a key or for none, and
// another service may need none.
export function connectionBody(v: Values, saved: AIHelp) {
  const none = v.kind === "other" && saved.key_saved && !sameService(v, saved);
  return { kind: v.kind, ...(v.kind === "other" ? { address: v.address.trim() } : {}), ...(v.key || none ? { key: v.key } : {}) };
}
export const saveBody = (v: Values, saved: AIHelp) => ({ ...connectionBody(v, saved), model: v.model, expected_revision: saved.revision });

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
  if (!Array.isArray(v.automatic)) return undefined;
  const automatic: AIHelp["automatic"] = [];
  for (const site of v.automatic) {
    if (!object(site) || !text(site.account_id) || !/^[a-f0-9]{32}$/.test(site.account_id) || !text(site.domain, 255)) return undefined;
    automatic.push({ account_id: site.account_id, domain: site.domain });
  }
  return { on: v.on, kind: v.kind, address: v.address, model: v.model, key_saved: v.key_saved, service: v.service, local: v.local, revision: v.revision as number, automatic };
}

export function parseModels(v: unknown): string[] | undefined {
  return object(v) && Array.isArray(v.models) && v.models.every((m) => text(m)) ? v.models as string[] : undefined;
}

export function parsePreview(v: unknown): Preview | undefined {
  if (!object(v) || !text(v.id, 64) || !text(v.text, 64 << 10) || !Number.isSafeInteger(v.lines) || !text(v.service) || !text(v.model) || typeof v.local !== "boolean") return undefined;
  return { id: v.id, text: v.text, lines: v.lines as number, service: v.service, model: v.model, local: v.local };
}

const isLimit = (v: unknown): v is LimitName => (limitNames as readonly unknown[]).includes(v);
const amount = /^[1-9][0-9]{0,6}[KMGkmg]?$/;
const version = /^[1-9]\.[0-9]$/;

const count = (v: unknown): v is number => Number.isSafeInteger(v) && (v as number) >= 0;

function parseEvent(v: unknown): AutomaticEvent | undefined {
  return object(v) && text(v.said, 600) && text(v.at, 40) && !Number.isNaN(Date.parse(v.at)) ? { said: v.said, at: v.at } : undefined;
}

export function parseAutomatic(v: unknown): Automatic | undefined {
  if (!object(v) || typeof v.ai_help_on !== "boolean" || typeof v.local !== "boolean" || typeof v.on !== "boolean" || !text(v.service, 300) || !count(v.ai_help_revision)) return undefined;
  if (!count(v.every_minutes) || !count(v.asks_a_day) || !count(v.asked_today) || !Array.isArray(v.limits) || v.limits.length > limitNames.length) return undefined;
  const since = v.since ?? "", by = v.by ?? "";
  if (!text(since, 40) || !text(by, 300) || (v.on && Number.isNaN(Date.parse(since)))) return undefined;
  const stopped = v.stopped === undefined ? undefined : parseEvent(v.stopped), last = v.last === undefined ? undefined : parseEvent(v.last);
  if ((v.stopped !== undefined && !stopped) || (v.last !== undefined && !last)) return undefined;
  const limits: AutomaticLimit[] = [];
  const value = (x: unknown): x is string => x === "" || (text(x, 16) && amount.test(x));
  for (const item of v.limits) {
    if (!object(item) || !isLimit(item.name) || !value(item.now) || !value(item.ceiling) || !value(item.most) || limits.some((l) => l.name === item.name)) return undefined;
    limits.push({ name: item.name, now: item.now, ceiling: item.ceiling, most: item.most });
  }
  return {
    ai_help_on: v.ai_help_on, service: v.service, local: v.local, ai_help_revision: v.ai_help_revision, on: v.on, since, by, limits,
    every_minutes: v.every_minutes, asks_a_day: v.asks_a_day, asked_today: v.asked_today, ...(stopped ? { stopped } : {}), ...(last ? { last } : {}),
  };
}

function parseSuggestion(v: unknown): Suggestion | undefined {
  if (!object(v) || !text(v.from, 16) || !text(v.to, 16) || !Number.isSafeInteger(v.revision) || (v.revision as number) < 1) return undefined;
  const { from, to } = v, revision = v.revision as number;
  if (v.setting === "php_version") return version.test(from) && version.test(to) ? { setting: v.setting, from, to, revision } : undefined;
  if (!isLimit(v.setting) || !amount.test(from) || !amount.test(to) || !Array.isArray(v.settings) || v.settings.length > limitNames.length) return undefined;
  const settings: { name: LimitName; value: string }[] = [];
  for (const item of v.settings) {
    if (!object(item) || !isLimit(item.name) || !text(item.value, 16) || !amount.test(item.value)) return undefined;
    settings.push({ name: item.name, value: item.value });
  }
  // The set sent makes the change the card names.
  if (!settings.some((s) => s.name === v.setting && s.value === to)) return undefined;
  return { setting: v.setting, from, to, revision, settings };
}

export function parseAnswer(v: unknown): Answer | undefined {
  if (!object(v) || !text(v.answer, 64 << 10) || typeof v.cut !== "boolean" || !Array.isArray(v.suggestions) || v.suggestions.length > 3) return undefined;
  const suggestions = v.suggestions.map(parseSuggestion);
  return suggestions.every((s): s is Suggestion => s !== undefined) ? { answer: v.answer, cut: v.cut, suggestions } : undefined;
}

// ---- Errors and requests --------------------------------------------------------

export const whatFailed = {
  read: "AI help could not be loaded",
  save: "The AI help settings were not saved",
  off: "AI help was not turned off",
  models: "The list of models could not be loaded",
  preview: "The text could not be prepared",
  send: "The errors were not explained",
  automatic: "What AI help may do by itself could not be loaded",
  automaticOn: "AI help was not allowed to raise limits by itself",
  automaticOff: "AI help was not stopped from raising limits by itself",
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
  // The server's message for each field it refused, by the field's name.
  readonly fields: Readonly<Record<string, string>>;
  constructor(status: number, what: string, why: string, next: string, technical: string, field?: string, fields: Record<string, string> = {}) {
    super(what);
    this.name = "AIHelpError";
    this.status = status; this.why = why; this.next = next; this.technical = technical;
    if (field) this.field = field;
    this.fields = fields;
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
    operation === "save" || operation === "off" || operation === "automaticOn" || operation === "automaticOff" ? "Reload the page to see what is saved." : "Check that Sifruno is running and this computer is online, then try again.", `${where}: ${technical}`);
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
    const fields: Record<string, string> = {};
    for (const item of Array.isArray(problem.errors) ? problem.errors.slice(0, 10) : []) {
      const at = object(item) ? serverText(item.location, 40) : "";
      if (at.startsWith("body.")) fields[at.slice(5)] = serverText((item as ObjectValue).message, 600);
    }
    throw new AIHelpError(response.status, what,
      signedOut ? "Your sign-in has ended." : detail || `The server answered with an error (HTTP ${response.status}).`,
      signedOut ? "Sign in again, then try again." : detail ? "" : "Try again. If it keeps failing, check the Sifruno service log.",
      `${where} returned HTTP ${response.status}${code ? ` (${code})` : ""}${technical ? `; ${technical}` : ""}`,
      location.startsWith("body.") ? location.slice(5) : undefined, fields);
  }
  const state = parse(value);
  if (state === undefined) throw lost("The server's answer was not in the form the panel expects.", "response did not match the contract");
  return state;
}

export const getSettings = (options: { signal?: AbortSignal } = {}) => request("read", parseSettings, { url: settingsURL, signal: options.signal });
export const loadModels = (v: Values, saved: AIHelp, csrf: string) => request("models", parseModels, { url: modelsURL, body: connectionBody(v, saved), csrf });
export const saveSettings = (v: Values, saved: AIHelp, csrf: string) => request("save", parseSettings, { url: settingsURL, body: saveBody(v, saved), csrf });
export const turnOff = (revision: number, csrf: string) => request("off", parseSettings, { url: settingsURL, body: { off: true, expected_revision: revision }, csrf });
export const preview = (accountId: string, csrf: string, signal?: AbortSignal) => request("preview", parsePreview, { url: previewURL(accountId), body: {}, csrf, signal });
export const send = (accountId: string, id: string, csrf: string) => request("send", parseAnswer, { url: sendURL(accountId), body: { id }, csrf });
export const getAutomatic = (accountId: string, options: { signal?: AbortSignal } = {}) => request("automatic", parseAutomatic, { url: automaticURL(accountId), signal: options.signal });
// The revision is the one of the AI help settings whose service was shown:
// the server refuses an agreement to another one.
export const turnOnAutomatic = (accountId: string, ceilings: Partial<Record<LimitName, string>>, aiHelpRevision: number, csrf: string) =>
  request("automaticOn", parseAutomatic, { url: automaticURL(accountId), body: { on: true, ai_help_revision: aiHelpRevision, ...ceilings }, csrf });
export const turnOffAutomatic = (accountId: string, csrf: string) => request("automaticOff", parseAutomatic, { url: automaticURL(accountId), body: { on: false }, csrf });
