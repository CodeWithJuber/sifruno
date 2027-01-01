import { formatNumber } from "./format";
import { validSession } from "./sites-api";
import { validAccountId } from "./websites-api";

// Client for a website's app in a container (the Settings page's "App in a
// container"): a PHP website's domain shows a program from a container image
// in place of public_html. An admin sets it up, stops, starts, changes and
// removes it; the website's customer sees whether it runs, and its log.
//
// A variable's value goes to the server once and never comes back: the page
// knows names only. The checks here catch what is missing; whether an image
// or a command can be used is the server's to say, by field.

export type ContainerState = "" | "running" | "starting" | "failing" | "given_up" | "stopped" | "suspended";
export type ContainerAction = "start" | "stop" | "newest" | "remove";
export type ContainerOperation = "read" | "log" | "set" | ContainerAction;

export interface ContainerStatus {
  state: ContainerState;
  since: string;
  // How often it ended by itself since it was started, and with what the last time.
  restarts: number;
  exit_status: number;
  // Whether something in it listens on the port, and every port in use.
  listens: boolean;
  ports: number[];
}
export interface WebsiteContainer {
  account_id: string;
  // Whether this server takes new apps (install.sh --containers).
  offered: boolean;
  set_up: boolean;
  editable: boolean;
  // Counts the app's own changes; a change sends it back.
  revision: number;
  image: string;
  image_id: string;
  port: number;
  // Empty for a customer, as env_names is.
  command: string;
  env_names: string[];
  // A change that runs now, and the image it is about.
  working: "" | "set" | ContainerAction;
  working_image: string;
  // A change the server could not bring to an end. The next one ends it first.
  unfinished: "" | "set" | ContainerAction;
  status: ContainerStatus;
}
export interface ContainerLine { at: string; text: string }

export const containerRoutes = {
  read: "GET /api/v1/websites/sites/{account_id}/container",
  set: "POST /api/v1/websites/sites/{account_id}/container",
} as const;

// ---- The form -----------------------------------------------------------------

// saved: the server has a value under this name. An empty value then keeps
// it; typing replaces it.
export interface EnvDraft { key: number; name: string; value: string; saved: boolean }
export interface ContainerDraft { image: string; port: string; command: string; env: EnvDraft[] }
export interface ContainerInput { image: string; port: number; command: string; env: { name: string; value?: string }[] }
// env is by the row's key.
export interface ContainerProblems { image?: string; port?: string; command?: string; env: Record<number, string> }

export const maxVariables = 64;

export function draftOf(app: Pick<WebsiteContainer, "set_up" | "image" | "port" | "command" | "env_names">): ContainerDraft {
  if (!app.set_up) return { image: "", port: "", command: "", env: [] };
  return { image: app.image, port: String(app.port), command: app.command, env: app.env_names.map((name, key) => ({ key, name, value: "", saved: true })) };
}

const variableName = /^[A-Za-z_][A-Za-z0-9_]*$/;

// The form as it is sent, with what is missing by its field. rows are the
// keys of the variables in the order they are sent: the server's messages
// name a variable by its place.
export function readDraft(draft: ContainerDraft): { input: ContainerInput; rows: number[]; problems: ContainerProblems; ok: boolean } {
  const problems: ContainerProblems = { env: {} };
  const image = draft.image.trim();
  if (!image) problems.image = "Enter the image to run, such as docker.io/library/node:24-alpine.";
  const port = draft.port.trim();
  if (!/^[1-9][0-9]{0,4}$/.test(port) || Number(port) > 65535) problems.port = "Enter the port the app listens on: a number from 1 to 65535, such as 3000.";
  const env: ContainerInput["env"] = [];
  const rows: number[] = [];
  const seen = new Set<string>();
  for (const row of draft.env) {
    const name = row.name.trim();
    // A row nothing was typed in is left out.
    if (!name && !row.value) continue;
    if (!name) problems.env[row.key] = "Enter the variable's name.";
    else if (!variableName.test(name)) problems.env[row.key] = "A name has letters, digits and _ only, and does not start with a digit.";
    else if (seen.has(name)) problems.env[row.key] = `${name} is in the list twice. Remove one of them.`;
    else if (!row.saved && !row.value) problems.env[row.key] = `Enter a value for ${name}.`;
    seen.add(name);
    rows.push(row.key);
    env.push(row.saved && !row.value ? { name } : { name, value: row.value });
  }
  const ok = !problems.image && !problems.port && Object.keys(problems.env).length === 0;
  return { input: { image, port: ok ? Number(port) : 0, command: draft.command.trim(), env }, rows, problems, ok };
}

// ---- What the page says ---------------------------------------------------------

type Tone = "success" | "warning" | "danger" | "info" | "neutral";

// An app that has just started needs a while before it listens. The server
// gives a new one as long (containerListenTime). The two clocks are not one:
// a computer that is behind does not call an app new for hours.
const listenMs = 90_000;

// The state in words. hint is a line below it, where something needs a look.
export function containerStatus(app: Pick<WebsiteContainer, "port" | "status" | "editable">, now = Date.now()): { tone: Tone; label: string; hint?: string } {
  const { state, restarts, listens, ports, exit_status: exit } = app.status;
  const again = restarts === 1 ? "once" : `${formatNumber(restarts)} times`;
  const ended = `${exit ? ` It ended with status ${exit}.` : ""} Its last lines below may say why.`;
  switch (state) {
    case "running": {
      if (listens) return { tone: "success", label: "Running" };
      if (!ports.length && Math.abs(now - Date.parse(app.status.since)) < listenMs) return { tone: "info", label: "Starting", hint: `The app does not listen on port ${app.port} yet. Until it does, visitors get an error.` };
      const where = ports.length ? ` It listens on ${ports.length === 1 ? "port" : "ports"} ${ports.join(", ")}.` : "";
      return { tone: "warning", label: "Running, but visitors get an error", hint: `Nothing in the app listens on port ${app.port}.${where} Its last lines below may say why.` };
    }
    case "starting": return { tone: "info", label: "Starting" };
    case "failing": return { tone: "danger", label: "Not running: it ends by itself", hint: `The server has started it again ${again}, and goes on trying every few seconds for about half an hour.${ended}` };
    case "given_up": return { tone: "danger", label: "Not running: it ended too often", hint: `The server started it again ${again}, then stopped trying.${ended}${app.editable ? " Press Start to try again." : ""}` };
    case "suspended": return { tone: "neutral", label: "Stopped, because the website is suspended" };
    default: return { tone: "neutral", label: "Stopped: visitors get an error" };
  }
}

// What the server is at, for a change of this page or of another session.
export function workingText(working: WebsiteContainer["working"], image: string): string {
  const leave = "It goes on when you leave this page.";
  switch (working) {
    case "set": return `Downloading ${image || "the image"} and starting the app. This takes some minutes. ${leave}`;
    case "newest": return `Looking for a newer version of ${image || "the image"}. A running app starts again with it. This takes some minutes. ${leave}`;
    case "start": return `Starting the app. ${leave}`;
    case "stop": return "Stopping the app.";
    case "remove": return "Removing the app and showing public_html again.";
    default: return "";
  }
}

// What to say of a change the server could not bring to an end, or "".
export function unfinishedText(app: Pick<WebsiteContainer, "unfinished" | "set_up">): string {
  if (!app.unfinished) return "";
  const pressed = { set: app.set_up ? "Change" : "Set up an app", start: "Start", stop: "Stop", newest: "Get the newest", remove: "Back to PHP" }[app.unfinished];
  return `The last change, "${pressed}", is only half done: the server could not bring it to an end. Try it again. The server ends what is half done first.`;
}

// What a change did.
export function doneText(operation: "set" | ContainerAction, before: Pick<WebsiteContainer, "image_id" | "set_up">, after: Pick<WebsiteContainer, "image_id" | "status">, domain: string): string {
  const stopped = after.status.state === "stopped";
  switch (operation) {
    case "set": return before.set_up ? `Saved. ${domain} shows the app with its new settings.` : `The app runs, and ${domain} shows it.`;
    case "start": return after.status.listens ? `The app runs, and ${domain} shows it.` : `The app is started. ${domain} shows it once it listens on its port.`;
    case "stop": return "The app is stopped. Visitors get an error until you start it.";
    case "newest":
      if (before.image_id === after.image_id) return `The app has the newest version of its image already.${stopped ? " It stays stopped." : ""}`;
      return stopped ? "The newest version of the app's image is here. The app stays stopped until you press Start." : "The app runs with the newest version of its image.";
    default: return `The app is removed, and ${domain} shows public_html again.`;
  }
}

// Which changes the page offers now.
export function offers(app: WebsiteContainer, siteState: string): Record<"set" | ContainerAction, boolean> {
  const can = app.editable && siteState === "active" && !app.working;
  const { state } = app.status;
  return { set: can && app.offered, start: can && app.set_up && (state === "stopped" || state === "given_up"), stop: can && app.set_up && state !== "stopped", newest: can && app.set_up && app.offered, remove: can && app.set_up };
}

// ---- Reading the server's answers ---------------------------------------------------

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const text = (v: unknown): v is string => typeof v === "string";
const count = (v: unknown): v is number => Number.isSafeInteger(v) && (v as number) >= 0;
const states: readonly string[] = ["", "running", "starting", "failing", "given_up", "stopped", "suspended"];
const workings: readonly string[] = ["", "set", "start", "stop", "newest", "remove"];

export function parseContainer(v: unknown): WebsiteContainer | undefined {
  if (!object(v) || !validAccountId(v.account_id) || !object(v.status)) return undefined;
  if (typeof v.offered !== "boolean" || typeof v.set_up !== "boolean" || typeof v.editable !== "boolean" || !count(v.revision)) return undefined;
  if (!text(v.image) || !text(v.image_id) || !count(v.port) || !text(v.command) || !text(v.working) || !workings.includes(v.working) || !text(v.working_image) || !text(v.unfinished) || !workings.includes(v.unfinished)) return undefined;
  if (!Array.isArray(v.env_names) || !v.env_names.every(text)) return undefined;
  const s = v.status;
  if (!text(s.state) || !states.includes(s.state) || !text(s.since) || !count(s.restarts) || !count(s.exit_status) || typeof s.listens !== "boolean" || !Array.isArray(s.ports) || !s.ports.every(count)) return undefined;
  // An app that is set up has an image, a port and a state.
  if (v.set_up && (!v.image || !v.port || !s.state)) return undefined;
  return {
    account_id: v.account_id, offered: v.offered, set_up: v.set_up, editable: v.editable, revision: v.revision, image: v.image, image_id: v.image_id, port: v.port, command: v.command,
    env_names: v.env_names, working: v.working as WebsiteContainer["working"], working_image: v.working_image, unfinished: v.unfinished as WebsiteContainer["unfinished"],
    status: { state: s.state as ContainerState, since: s.since, restarts: s.restarts, exit_status: s.exit_status, listens: s.listens, ports: s.ports },
  };
}

export function parseContainerLog(v: unknown): ContainerLine[] | undefined {
  if (!object(v) || !Array.isArray(v.lines)) return undefined;
  const lines: ContainerLine[] = [];
  for (const line of v.lines) {
    if (!object(line) || !text(line.at) || !text(line.text)) return undefined;
    lines.push({ at: line.at, text: line.text });
  }
  return lines;
}

// ---- Errors -------------------------------------------------------------------------

export const whatFailed: Record<ContainerOperation, string> = {
  read: "This website's app could not be loaded.",
  log: "The app's last lines could not be loaded.",
  set: "The app was not started.",
  start: "The app was not started.",
  stop: "The app was not stopped.",
  newest: "The app does not run a newer image.",
  remove: "The app was not removed.",
};
const notConfirmed = "The panel could not confirm the change.";
const seeItNow = "Reload the page to see the app as it is now before you try again.";

// message is what happened; why and next are shown under it. For a refusal
// the server's own sentence, in why, ends with the step to take. fields
// holds a message for each part of the form it refused.
export class ContainerApiError extends Error {
  readonly status: number;
  readonly why: string;
  readonly next: string;
  readonly customerNext: string | undefined;
  readonly technical: string;
  readonly fields: ContainerProblems;
  constructor(status: number, what: string, why: string, next: string, technical: string, options: { customerNext?: string; fields?: ContainerProblems } = {}) {
    super(what);
    this.name = "ContainerApiError";
    this.status = status; this.why = why; this.next = next; this.technical = technical;
    this.customerNext = options.customerNext; this.fields = options.fields ?? { env: {} };
  }
}

const serverText = (v: unknown, limit: number): string => text(v) ? v.replace(/\p{Cc}+/gu, " ").trim().slice(0, limit) : "";

export function refusal(operation: ContainerOperation, status: number, value: unknown, where: string, rows: readonly number[] = []): ContainerApiError {
  const body = object(value) ? value : {};
  const fields: ContainerProblems = { env: {} };
  const more: string[] = [];
  for (const item of Array.isArray(body.errors) ? body.errors.slice(0, 80) : []) {
    if (!object(item)) continue;
    const message = serverText(item.message, 700);
    const location = serverText(item.location, 100);
    const row = /^body\.env\[(\d{1,2})\]$/.exec(location);
    if (row && rows[Number(row[1])] !== undefined) fields.env[rows[Number(row[1])]] ??= message;
    else if (location === "body.image" || location === "body.port" || location === "body.command") fields[location.slice(5) as "image" | "port" | "command"] ??= message;
    else if (message) more.push(message);
  }
  const technical = [`${where} returned HTTP ${status}`, ...more].join("\n");
  const detail = serverText(body.detail, 900) || serverText(body.message, 300);
  if (status === 401) return new ContainerApiError(status, whatFailed[operation], "Your sign-in has ended.", "Sign in again, then try again.", technical);
  if (detail) return new ContainerApiError(status, whatFailed[operation], detail, "", technical, { fields });
  const next = operation === "read" || operation === "log" ? "Reload the page to try again." : seeItNow;
  return new ContainerApiError(status, whatFailed[operation], `The server answered with an error (HTTP ${status}).`, next, technical, { customerNext: next });
}

// ---- Requests -------------------------------------------------------------------------

const readTimeoutMs = 20_000;
// The server ends a change by itself after 20 minutes and answers within 23.
export const changeTimeoutMs = 24 * 60_000;

async function request(operation: ContainerOperation, url: string, options: { body?: unknown; csrf?: string; timeoutMs: number; signal?: AbortSignal; rows?: readonly number[] }): Promise<unknown> {
  const sent = options.body !== undefined;
  const where = `${sent ? "POST" : "GET"} ${url}`;
  const controller = new AbortController();
  let timedOut = false;
  const timer = setTimeout(() => { timedOut = true; controller.abort(); }, options.timeoutMs);
  const cancel = () => controller.abort();
  if (options.signal?.aborted) controller.abort();
  options.signal?.addEventListener("abort", cancel, { once: true });
  try {
    let response: Response;
    try {
      response = await fetch(url, {
        method: sent ? "POST" : "GET", credentials: "same-origin", cache: "no-store", signal: controller.signal,
        headers: { Accept: "application/json", ...(sent ? { "Content-Type": "application/json" } : {}), ...(options.csrf ? { "X-CSRF-Token": options.csrf } : {}) },
        ...(sent ? { body: JSON.stringify(options.body) } : {}),
      });
    } catch {
      const why = timedOut ? "The server did not answer in time." : options.signal?.aborted ? "The request was cancelled." : sent ? "The panel lost its connection to the server before it answered. The change may still finish." : "The panel could not reach its server.";
      throw new ContainerApiError(0, sent ? notConfirmed : whatFailed[operation], why, sent ? seeItNow : "Check that Sifruno is running and this computer is online, then try again.",
        `${where}: ${timedOut ? "no answer in time" : options.signal?.aborted ? "cancelled" : "network error"}`, { customerNext: sent ? seeItNow : "Check that this computer is online, then try again." });
    }
    const value: unknown = await response.json().catch(() => undefined);
    if (!response.ok) throw refusal(operation, response.status, value, where, options.rows);
    return value;
  } finally {
    clearTimeout(timer);
    options.signal?.removeEventListener("abort", cancel);
  }
}

function unexpected(operation: ContainerOperation, where: string): ContainerApiError {
  const read = operation === "read" || operation === "log";
  return new ContainerApiError(0, read ? whatFailed[operation] : notConfirmed, "The server's answer was not in the form the panel expects.",
    read ? "Reload the page. If it happens again, the panel and the server may be different versions." : seeItNow, `${where}: response did not match the container contract`, { customerNext: read ? "Reload the page." : seeItNow });
}

function containerURL(operation: ContainerOperation, accountId: string): string {
  if (!validAccountId(accountId)) throw new ContainerApiError(404, whatFailed[operation], "This page does not point to a website.", "Go back to Websites and choose the website there.", "account id is not 32 lowercase hex characters; nothing was sent");
  return `/api/v1/websites/sites/${accountId}/container`;
}

export async function getContainer(accountId: string, options: { signal?: AbortSignal } = {}): Promise<WebsiteContainer> {
  const url = containerURL("read", accountId);
  const app = parseContainer(await request("read", url, { timeoutMs: readTimeoutMs, signal: options.signal }));
  if (!app || app.account_id !== accountId) throw unexpected("read", `GET ${url}`);
  return app;
}

export async function getContainerLog(accountId: string, options: { signal?: AbortSignal } = {}): Promise<ContainerLine[]> {
  const url = `${containerURL("log", accountId)}/log`;
  const lines = parseContainerLog(await request("log", url, { timeoutMs: readTimeoutMs, signal: options.signal }));
  if (!lines) throw unexpected("log", `GET ${url}`);
  return lines;
}

async function change(operation: "set" | ContainerAction, accountId: string, body: unknown, rows?: readonly number[]): Promise<WebsiteContainer> {
  const url = containerURL(operation, accountId) + (operation === "set" ? "" : `/${operation}`);
  const session = await request(operation, "/api/v1/session", { timeoutMs: readTimeoutMs });
  if (!validSession(session) || !session.authenticated) throw new ContainerApiError(401, whatFailed[operation], "Your sign-in has ended.", "Sign in again, then try again.", "GET /api/v1/session: not signed in; nothing was sent");
  const app = parseContainer(await request(operation, url, { body, csrf: session.csrf_token, timeoutMs: changeTimeoutMs, rows }));
  if (!app || app.account_id !== accountId || app.set_up !== (operation !== "remove")) throw unexpected(operation, `POST ${url}`);
  return app;
}

// rows are readDraft's: a message about a variable comes back under its key.
export const setContainer = (accountId: string, input: ContainerInput, revision: number, rows: readonly number[] = []) =>
  change("set", accountId, { ...input, expected_revision: revision }, rows);

export const changeContainer = (accountId: string, action: ContainerAction, revision: number) =>
  change(action, accountId, { expected_revision: revision });
