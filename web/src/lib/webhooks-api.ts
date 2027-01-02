// Tell other programs (/api/v1/webhooks): up to five addresses of an admin's
// other programs, each told of the events ticked for it, and how the last
// messages went. Only an admin's own session reaches these routes. An address
// may hold a token, so the server never answers it, only its host name; the
// signing secret is in the answer that made it and in no other, and nothing
// here keeps it. The words, the rules and the requests; no React.

import { webhookProblem } from "./alerts-api";

export interface Program {
  id: string; name: string; host: string; events: string[]; on: boolean;
  secret_at: string; old_secret_until: string | null;
  waiting: number; failing_since: string | null; dropped: number; dropped_at: string | null;
}
export interface Delivery {
  id: string; webhook_id: string; event: string; subject: string; at: string;
  tried_at: string | null; tries: number; delivered: boolean; status: number; reason: string; next_try: string | null;
}
export interface Programs {
  webhooks: Program[]; most: number; most_waiting: number; events: string[];
  deliveries: Delivery[]; queue_saved: boolean; revision: number; secret: string;
}

export const webhooksURL = "/api/v1/webhooks";
export const readRoute = "GET /api/v1/webhooks";

// ---- The events ---------------------------------------------------------------

// Every event the server knows, in the words of the form, under what it is
// about. One of a newer server is shown by its own name.
export const eventGroups: readonly { label: string; events: readonly (readonly [string, string])[] }[] = [
  { label: "Websites", events: [
    ["website.created", "Created"], ["website.suspended", "Suspended"], ["website.resumed", "Resumed"],
    ["website.deleted", "Deleted"], ["website.plan_changed", "Plan changed"],
  ] },
  { label: "Customers", events: [
    ["customer.created", "Added"], ["customer.turned_off", "Sign-in turned off"], ["customer.turned_on", "Sign-in turned on"], ["customer.removed", "Removed"],
  ] },
  { label: "Backups", events: [
    ["backup.failed", "A backup failed"], ["restore.finished", "A restore finished"], ["restore.failed", "A restore failed"],
  ] },
];

const sentences: Record<string, string> = {
  "website.created": "Website created", "website.suspended": "Website suspended", "website.resumed": "Website resumed",
  "website.deleted": "Website deleted", "website.plan_changed": "Website's plan changed",
  "customer.created": "Customer added", "customer.turned_off": "Customer's sign-in turned off", "customer.turned_on": "Customer's sign-in turned on", "customer.removed": "Customer removed",
  "backup.failed": "Backup failed", "restore.finished": "Restore finished", "restore.failed": "Restore failed",
  "webhook.test": "Test",
};
export const eventName = (event: string): string => Object.hasOwn(sentences, event) ? sentences[event] : event;

// The groups of the form for what this server can send.
export function groupsFor(events: readonly string[]): { label: string; events: (readonly [string, string])[] }[] {
  const known = eventGroups.map((group) => ({ label: group.label, events: group.events.filter(([event]) => events.includes(event)) }));
  const others = events.filter((event) => !Object.hasOwn(sentences, event)).map((event) => [event, event] as const);
  return [...known, { label: "Others", events: others }].filter((group) => group.events.length > 0);
}

// ---- What a program's row says ---------------------------------------------------

export function programState(p: Pick<Program, "on" | "host" | "events">, all: readonly string[]): string {
  const told = p.events.length >= all.length ? "every event" : p.events.length === 1 ? "1 event" : `${p.events.length} events`;
  return p.on ? `On: ${p.host} is told of ${told}.` : `Off. Nothing is sent to ${p.host}.`;
}

const day = 24 * 60 * 60 * 1000;

// What is wrong with a program, in the order it matters; when is a time in
// words. bad: the admin has to look at it.
export function programNotes(p: Program, most: number, now: Date, when: (at: string) => string): { text: string; bad: boolean }[] {
  const notes: { text: string; bad: boolean }[] = [];
  const failing = p.failing_since ? now.getTime() - new Date(p.failing_since).getTime() : 0;
  if (p.failing_since && failing >= day) {
    notes.push({ bad: true, text: `Nothing has arrived since ${when(p.failing_since)}.${p.waiting ? " The panel keeps trying." : ""} Check that the program runs and that its address is still right, then send a test.` });
  } else if (p.failing_since) notes.push({ bad: false, text: `The last message did not arrive. ${p.waiting ? "It is tried again." : "Why is under Last messages."}` });
  if (p.dropped > 0 && p.dropped_at) {
    notes.push({ bad: true, text: `${p.dropped === 1 ? "1 event was" : `${p.dropped} events were`} thrown away because more than ${most} waited, the last ${when(p.dropped_at)}. The program was never told of ${p.dropped === 1 ? "it" : "them"}.` });
  }
  if (p.waiting > 0) notes.push({ bad: false, text: `${p.waiting === 1 ? "1 event waits" : `${p.waiting} events wait`} to be sent.` });
  if (p.old_secret_until) notes.push({ bad: false, text: `Messages are signed with the old secret too until ${when(p.old_secret_until)}.` });
  return notes;
}

// One message in words: what came of it, and whether there is another try.
export function deliveryWords(d: Delivery, when: (at: string) => string): { state: "arrived" | "waiting" | "failed"; result: string; next: string } {
  if (d.delivered) return { state: "arrived", result: d.reason, next: "" };
  if (d.tries === 0) return { state: "waiting", result: "Waiting to be sent.", next: "" };
  if (d.next_try) return { state: "waiting", result: d.reason, next: `Tried ${d.tries === 1 ? "once" : `${d.tries} times`}. Next try ${when(d.next_try)}.` };
  return { state: "failed", result: d.reason, next: d.event === "webhook.test" ? "A test is not tried again." : `Given up after ${d.tries} tries.` };
}

// What a test did, for the line under the row. The newest delivery is the test.
export const testWords = (data: Programs, id: string): { arrived: boolean; text: string } => {
  const test = data.deliveries.find((d) => d.webhook_id === id && d.event === "webhook.test");
  return test?.delivered ? { arrived: true, text: `The test arrived: the program answered HTTP ${test.status}.` } : { arrived: false, text: test?.reason ?? "The test's result is not known." };
};

// ---- The form --------------------------------------------------------------------

export interface Draft { name: string; address: string; events: string[]; on: boolean }
export type DraftField = "name" | "address" | "events";
export const maxName = 60;

// Why the form cannot be saved, by field. keep: the saved address stays when
// the field is left empty.
export function draftProblems(draft: Draft, keep: boolean): Partial<Record<DraftField, string>> {
  const name = draft.name.trim();
  const address = draft.address.trim();
  const wrong = address === "" ? (keep ? "" : "Enter the address the program gave you.") : webhookProblem(address);
  return {
    ...(name === "" ? { name: "Enter a name, such as Billing." } : [...name].length > maxName ? { name: `Use at most ${maxName} characters.` } : {}),
    ...(wrong ? { address: wrong } : {}),
    ...(draft.events.length === 0 ? { events: "Tick at least one event." } : {}),
  };
}

const draftBody = (draft: Draft, revision: number) => ({
  name: draft.name.trim(), ...(draft.address.trim() ? { address: draft.address.trim() } : {}), events: draft.events, on: draft.on, expected_revision: revision,
});

// ---- Reading the server's answer ---------------------------------------------------

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const text = (v: unknown, max = 1000): v is string => typeof v === "string" && v.length <= max;
const moment = (v: unknown): v is string => text(v, 64) && !Number.isNaN(new Date(v).getTime());
const maybe = (v: unknown): v is string | null => v === null || moment(v);
const count = (v: unknown): v is number => Number.isSafeInteger(v) && (v as number) >= 0;
const texts = (v: unknown): v is string[] => Array.isArray(v) && v.every((one) => text(one, 100));
const webhookId = /^wh_[0-9a-f]{16}$/;

function parseProgram(v: unknown): Program | undefined {
  if (!object(v) || !text(v.id) || !webhookId.test(v.id) || !text(v.name) || !text(v.host) || !texts(v.events) || typeof v.on !== "boolean" || !moment(v.secret_at) || !maybe(v.old_secret_until) || !count(v.waiting) || !maybe(v.failing_since) || !count(v.dropped) || !maybe(v.dropped_at)) return undefined;
  return { id: v.id, name: v.name, host: v.host, events: v.events, on: v.on, secret_at: v.secret_at, old_secret_until: v.old_secret_until, waiting: v.waiting, failing_since: v.failing_since, dropped: v.dropped, dropped_at: v.dropped_at };
}

function parseDelivery(v: unknown): Delivery | undefined {
  if (!object(v) || !text(v.id) || !text(v.webhook_id) || !text(v.event) || !text(v.subject) || !moment(v.at) || !maybe(v.tried_at) || !count(v.tries) || typeof v.delivered !== "boolean" || !count(v.status) || !text(v.reason) || !maybe(v.next_try)) return undefined;
  return { id: v.id, webhook_id: v.webhook_id, event: v.event, subject: v.subject, at: v.at, tried_at: v.tried_at, tries: v.tries, delivered: v.delivered, status: v.status, reason: v.reason, next_try: v.next_try };
}

export function parsePrograms(v: unknown): Programs | undefined {
  if (!object(v) || !Array.isArray(v.webhooks) || !Array.isArray(v.deliveries) || !count(v.most) || !count(v.most_waiting) || !texts(v.events) || typeof v.queue_saved !== "boolean" || !count(v.revision) || !text(v.secret)) return undefined;
  if (v.secret !== "" && !v.secret.startsWith("whsec_")) return undefined;
  const webhooks = v.webhooks.map(parseProgram);
  const deliveries = v.deliveries.map(parseDelivery);
  if (webhooks.includes(undefined) || deliveries.includes(undefined)) return undefined;
  return { webhooks: webhooks as Program[], most: v.most, most_waiting: v.most_waiting, events: v.events, deliveries: deliveries as Delivery[], queue_saved: v.queue_saved, revision: v.revision, secret: v.secret };
}

// ---- Errors ------------------------------------------------------------------------

export type Operation = "read" | "add" | "change" | "remove" | "secret" | "test";
export const whatFailed: Record<Operation, string> = {
  read: "The programs could not be loaded",
  add: "The program was not added",
  change: "The change was not saved",
  remove: "The program was not removed",
  secret: "The secret was not replaced",
  test: "The test was not sent",
};

// message is what happened; why and next are shown under it; technical goes
// under "Technical details". stale: the page shows something that is no longer
// so. field: the server refused that field of the form.
export class WebhooksError extends Error {
  readonly status: number;
  readonly why: string;
  readonly next: string;
  readonly technical: string;
  readonly stale: boolean;
  readonly field?: DraftField;
  constructor(status: number, what: string, why: string, next: string, technical: string, field?: DraftField) {
    super(what);
    this.name = "WebhooksError";
    this.status = status; this.why = why; this.next = next; this.technical = technical;
    this.stale = status === 409 || status === 404;
    if (field) this.field = field;
  }
}

const clean = (v: unknown, limit: number): string => typeof v === "string" ? v.replace(/\p{Cc}+/gu, " ").trim().slice(0, limit) : "";

function explain(status: number, detail: string): { why: string; next: string } {
  switch (status) {
    case 401: return { why: "Your sign-in has ended.", next: "Sign in again, then try again." };
    case 403: return { why: detail || "Only an admin of this server can see and change which programs are told.", next: "Reload the page, sign in as an admin if asked, and try again." };
    // The server's own sentence says what to do next.
    case 404: case 409: return detail ? { why: detail, next: "" } : { why: "Someone changed these settings after this page loaded them.", next: "Load what is saved now, then make your change again." };
    case 413: case 422: return detail ? { why: detail, next: "" } : { why: "The server did not accept it.", next: "Check the form, then save again." };
    case 429: return { why: "Too many requests in a short time.", next: "Wait a minute, then try again." };
    case 503: return detail ? { why: detail, next: "" } : { why: "The panel cannot keep these settings right now.", next: "Try again in a minute. If it keeps failing, check the Sifruno service log." };
    default: return { why: detail || `The server answered with an error (HTTP ${status}).`, next: "Try again. If it keeps failing, check the Sifruno service log." };
  }
}

// ---- Requests ------------------------------------------------------------------------

// A test waits up to 10 seconds for the program.
export const timeoutMs = 25000;

async function request(operation: Operation, url: string, options: { body?: unknown; csrf?: string; signal?: AbortSignal }): Promise<Programs> {
  const sent = operation !== "read";
  const where = `${sent ? "POST" : "GET"} ${url}`;
  if (sent && !options.csrf) throw new WebhooksError(401, whatFailed[operation], "Your sign-in has ended.", "Sign in again, then try again.", "not sent: no session");
  const limit = AbortSignal.timeout(timeoutMs);
  const unsure = operation === "test" ? "The panel could not confirm whether the test was sent" : "The panel could not confirm the change";
  let response: Response;
  try {
    response = await fetch(url, {
      method: sent ? "POST" : "GET", credentials: "same-origin", cache: "no-store", signal: options.signal ? AbortSignal.any([options.signal, limit]) : limit,
      headers: { Accept: "application/json", ...(sent ? { "Content-Type": "application/json", "X-CSRF-Token": options.csrf ?? "" } : {}) },
      ...(sent ? { body: JSON.stringify(options.body) } : {}),
    });
  } catch {
    // A secret that was made and did not arrive cannot be read again.
    const next = operation === "add" || operation === "secret" ? "Reload the page to see what is saved. If it was saved, replace its secret: the one made now was not shown." : "Reload the page to see what is saved.";
    throw new WebhooksError(0, sent ? unsure : whatFailed.read,
      limit.aborted ? `The server did not answer within ${timeoutMs / 1000} seconds.` : "The panel could not reach its server.",
      sent ? next : "Check that Sifruno is running and this computer is online, then try again.",
      `${where}: ${limit.aborted ? "no answer in time" : options.signal?.aborted ? "cancelled" : "network error"}`);
  }
  const value: unknown = await response.json().catch(() => undefined);
  if (!response.ok) {
    const problem = object(value) ? value : {};
    const first = Array.isArray(problem.errors) && object(problem.errors[0]) ? problem.errors[0] : {};
    const { why, next } = explain(response.status, clean(problem.detail, 900));
    const technical = clean(first.message, 600);
    const field = (["name", "address", "events"] as const).find((name) => first.location === `body.${name}`);
    throw new WebhooksError(response.status, whatFailed[operation], why, next, `${where} returned HTTP ${response.status}${technical ? `; ${technical}` : ""}`, field);
  }
  const programs = parsePrograms(value);
  if (!programs) throw new WebhooksError(0, sent ? unsure : whatFailed.read, "The server's answer was not in the form the panel expects.", "Reload the page. If it happens again, the panel and the server may be different versions.", `${where}: response did not match the webhooks contract`);
  return programs;
}

const one = (id: string) => `${webhooksURL}/${encodeURIComponent(id)}`;

export const getPrograms = (options: { signal?: AbortSignal } = {}) => request("read", webhooksURL, options);
export const addProgram = (draft: Draft, revision: number, csrf: string) => request("add", webhooksURL, { body: draftBody(draft, revision), csrf });
export const changeProgram = (id: string, draft: Draft, revision: number, csrf: string) => request("change", one(id), { body: draftBody(draft, revision), csrf });
export const removeProgram = (id: string, revision: number, csrf: string) => request("remove", `${one(id)}/remove`, { body: { expected_revision: revision }, csrf });
export const replaceSecret = (id: string, revision: number, csrf: string) => request("secret", `${one(id)}/secret`, { body: { expected_revision: revision }, csrf });
export const sendTest = (id: string, csrf: string) => request("test", `${one(id)}/test`, { body: {}, csrf });
