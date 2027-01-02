// The mail queue (/api/v1/mail-queue, an admin's own session only): the
// messages that wait to leave this server, who sends most of them, and why
// each is still here in plain words. The panel never gets a subject or a
// text. Pure pieces and the three requests; no React.

export type OwnerKind = "mailbox" | "forwarder" | "notice" | "other";
export interface QueueOwner { kind: OwnerKind; account_id?: string; website?: string; name?: string }
export interface QueueSender { sender: string; owner: QueueOwner; messages: number; recipients: number; bytes: number; oldest: string }
export interface QueueRecipient { address: string; attempts: number; next_try?: string; gave_up: boolean; why: string; server: string; code: number; enhanced: string; answer: string }
export interface QueueMessage { id: string; sender: string; owner: QueueOwner; bytes: number; since: string; next_try?: string; attempts: number; to: QueueRecipient[]; to_more: number; delivered: number }
export interface MailQueue { available: boolean; total: number; read: number; matching: number; offset: number; page_size: number; senders: QueueSender[]; messages: QueueMessage[]; ids: string[] }
export interface QueueChange { done: number; gone: number; failed: number }
export type QueueAction = "retry" | "remove";

export const mailQueueURL = "/api/v1/mail-queue";
export const mailQueueRoute = "GET /api/v1/mail-queue";
// The most messages one request may name.
export const maxChange = 500;
const noSender = "<>";

// ---- The list in the address ------------------------------------------------------

// page counts from 1.
export interface QueueView { sender: string; page: number }
export function queueView(search: Readonly<Record<string, unknown>>): QueueView {
  const page = Number(search.page);
  return { sender: typeof search.from === "string" ? search.from.slice(0, 320) : "", page: Number.isInteger(page) && page >= 1 && page <= 41 ? page : 1 };
}
export const queueSearch = (view: QueueView): Record<string, string | undefined> => ({ from: view.sender || undefined, page: view.page > 1 ? String(view.page) : undefined });
export const pageSize = 50;
export const pageCount = (queue: MailQueue) => Math.max(1, Math.ceil(queue.matching / queue.page_size));
// The page that was read, while the one asked for is still on its way.
export const shownPage = (queue: MailQueue) => Math.floor(queue.offset / queue.page_size) + 1;

// ---- Words --------------------------------------------------------------------------

const count = (n: number) => n.toLocaleString(globalThis.panelLocale);
const some = (n: number, one: string, many: string) => n === 1 ? `1 ${one}` : `${count(n)} ${many}`;
export const messagesText = (n: number) => some(n, "message", "messages");

export function queueText(queue: MailQueue): string {
  if (!queue.total) return "No message is waiting.";
  const all = `${messagesText(queue.total)} ${queue.total === 1 ? "waits" : "wait"} to leave this server.`;
  return queue.read < queue.total ? `${all} This page looks at the ${count(queue.read)} that are tried next.` : all;
}

export const senderName = (sender: string) => sender === noSender ? "The mail server itself" : sender;

// What is known of the sender; ownerAddress, a name of its own that is not
// translated, comes after it.
export function ownerText(owner: QueueOwner): string {
  switch (owner.kind) {
    case "mailbox": return owner.website ? "Mailbox of" : "Signed in with a mailbox that no website here has now";
    case "forwarder": return owner.name ? "Came from outside to the forwarder" : owner.website ? "Came from outside to a forwarder of" : "Came from outside to a forwarder";
    case "notice": return "Notices that mail could not be delivered, and reports";
    default: return "Not a mailbox of a website here";
  }
}

export const ownerAddress = (owner: QueueOwner) => owner.kind === "forwarder" && owner.name ? `${owner.name}@${owner.website}` : owner.website ?? "";

export const senderCount = (s: QueueSender) => `${messagesText(s.messages)} to ${some(s.recipients, "address", "addresses")}`;

// One sender with half of a long queue, or more: what a mailbox that someone
// else got into looks like, and also a newsletter.
export const standsOut = (s: QueueSender, queue: MailQueue) => s.owner.kind === "mailbox" && s.messages >= 50 && s.messages * 2 >= queue.read;

// Why one recipient has not got it. What the other server said itself is
// under Technical details; only its numbers are read here (RFC 3463).
export function whyText(r: QueueRecipient): string {
  const domain = r.address.slice(r.address.lastIndexOf("@") + 1);
  const answered = r.enhanced.split(".").slice(1).join(".");
  switch (r.why) {
    case "": return r.attempts > 0 ? "It waits for its next try." : "It has not been tried yet.";
    case "dns": return `No mail server was found for ${domain}. The address may have a typing mistake, or that domain's DNS does not answer.`;
    case "connection": return `The mail server of ${domain} did not answer, or the connection broke off.`;
    case "encryption": return `A safe connection to the mail server of ${domain} could not be made.`;
    case "limit": return "This server sends a limited number of messages an hour for each website and to each domain, and that number was reached. It goes on by itself.";
    case "busy": return "Too many messages were being sent at the same moment. It goes on by itself.";
    case "answer":
      if (answered === "2.2") return `The mailbox at ${domain} is full.`;
      if (answered.startsWith("1.")) return `The mail server of ${domain} does not accept this address.`;
      if (answered.startsWith("7.")) return `The mail server of ${domain} ${r.gave_up ? "refused" : "holds back"} it under its own rules, for example because it got too many messages, does not trust this server yet, or takes the message for spam.`;
      if (r.gave_up) return `The mail server of ${domain} refused it.`;
      return `The mail server of ${domain} asked to try again later. Many do this with a sender they do not know.`;
    default: return "It could not be delivered. Technical details has what the mail server wrote down.";
  }
}

export interface Reason { text: string; recipients: number; gaveUp: boolean }
// A message's reasons, each once, the one with the most recipients first.
export function reasons(message: QueueMessage): Reason[] {
  const out: Reason[] = [];
  for (const r of message.to) {
    const text = whyText(r);
    const same = out.find((reason) => reason.text === text && reason.gaveUp === r.gave_up);
    if (same) same.recipients++;
    else out.push({ text, recipients: 1, gaveUp: r.gave_up });
  }
  return out.sort((a, b) => b.recipients - a.recipients);
}

export const moreRecipients = (message: QueueMessage) => message.to_more > 0 ? `and ${some(message.to_more, "more address", "more addresses")}` : "";
export const deliveredText = (message: QueueMessage) => message.delivered > 0 ? `${some(message.delivered, "other address has", "other addresses have")} it already.` : "";
export const attemptsText = (n: number) => n === 0 ? "Not tried yet" : n === 1 ? "Tried once" : n === 2 ? "Tried twice" : `Tried ${count(n)} times`;

// The server's own words, one recipient to a line, with the message's id.
export function technicalText(message: QueueMessage): string {
  const lines = message.to.map((r) => {
    const answer = [r.code || "", r.enhanced, r.answer].filter(Boolean).join(" ");
    const said = answer ? `${r.server ? `${r.server}: ` : ""}${answer}` : r.server || (r.why ? r.why : "no answer yet");
    return `${r.address}: ${said}; attempts ${r.attempts}; ${r.gave_up ? "no further try" : r.next_try ? `next try ${r.next_try}` : "next try not set"}`;
  });
  if (message.to_more) lines.push(`${message.to_more} more not listed`);
  return [...lines, `Message ${message.id}, since ${message.since}`].join("\n");
}

// What to do where a mailbox sends what its owner did not write.
export const hackedSteps: readonly string[] = [
  "Ask the owner of the mailbox whether they sent these messages. A newsletter looks the same from here.",
  "If they did not, open the website's Email page and give the mailbox a new password. Whoever used the old one can then send nothing more. For a website that sends by itself, suspend the website in its Settings.",
  "Come back here and remove what still waits from that sender.",
];

// ---- Ticked messages -----------------------------------------------------------------

// What is ticked and still in the list: one that left the queue meanwhile is
// not counted.
export function stillTicked(ticked: ReadonlySet<string>, queue: MailQueue): string[] {
  if (!ticked.size) return [];
  const here = new Set([...queue.ids, ...queue.messages.map((m) => m.id)]);
  return [...ticked].filter((id) => here.has(id)).slice(0, maxChange);
}
export function pageTicked(ticked: readonly string[], messages: readonly QueueMessage[]): "none" | "some" | "all" {
  const on = new Set(ticked);
  const n = messages.filter((m) => on.has(m.id)).length;
  return n === 0 ? "none" : n === messages.length ? "all" : "some";
}
// The offer to tick more than the page, once the whole page is ticked.
export function tickAllText(ticked: readonly string[], queue: MailQueue, sender: string): string {
  if (pageTicked(ticked, queue.messages) !== "all" || queue.ids.length <= ticked.length || queue.matching <= queue.messages.length) return "";
  const from = sender ? " from this sender" : "";
  return queue.ids.length < queue.matching ? `Tick the first ${count(queue.ids.length)}${from}` : `Tick all ${count(queue.ids.length)}${from}`;
}

export const removeQuestion = (n: number) => n === 1 ? "Remove this message from the queue?" : `Remove ${count(n)} messages from the queue?`;
export const removeWords = (n: number) => n === 1
  ? "It is deleted and will not be delivered. The sender is not told, and neither is anyone it was for. This cannot be undone."
  : "They are deleted and will not be delivered. The senders are not told, and neither is anyone they were for. This cannot be undone.";

// How a change ended: whole sentences, only those that say something. The mail
// server holds a message while it tries it, and waits up to five minutes for
// another server that says nothing.
export function changeWords(action: QueueAction, c: QueueChange): string {
  const out: string[] = [];
  if (c.done) out.push(action === "retry" ? `The mail server is trying ${messagesText(c.done)} now. What cannot be delivered stays here with the reason.` : `${messagesText(c.done)} removed.`);
  if (c.gone) out.push(`${some(c.gone, "message was", "messages were")} not in the queue any more.`);
  if (c.failed) out.push(`${some(c.failed, "message was", "messages were")} being sent at that moment and ${c.failed === 1 ? "stays as it is" : "stay as they are"}. Try again in a few minutes.`);
  return out.join(" ");
}

// ---- Reading the server's answer ------------------------------------------------------

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const text = (v: unknown): v is string => typeof v === "string";
const whole = (v: unknown): v is number => typeof v === "number" && Number.isInteger(v) && v >= 0;
const time = (v: unknown): v is string => text(v) && v.length <= 40 && !Number.isNaN(Date.parse(v));
const messageID = (v: unknown): v is string => text(v) && /^[a-z0-9]{1,13}$/.test(v);
const kinds: readonly string[] = ["mailbox", "forwarder", "notice", "other"];
const optionalText = (v: unknown): v is string | undefined => v === undefined || text(v);

function parseOwner(v: unknown): QueueOwner | undefined {
  if (!object(v) || !kinds.includes(v.kind as string) || !optionalText(v.account_id) || !optionalText(v.website) || !optionalText(v.name)) return undefined;
  if (v.account_id !== undefined && !/^[a-f0-9]{32}$/.test(v.account_id)) return undefined;
  return { kind: v.kind as OwnerKind, ...(v.account_id && v.website ? { account_id: v.account_id, website: v.website, ...(v.name ? { name: v.name } : {}) } : {}) };
}

function parseRecipient(v: unknown): QueueRecipient | undefined {
  if (!object(v) || !text(v.address) || !whole(v.attempts) || (v.next_try !== undefined && !time(v.next_try)) || !optionalText(v.why) || !optionalText(v.server) || (v.code !== undefined && !whole(v.code)) || !optionalText(v.enhanced) || !optionalText(v.answer)) return undefined;
  return { address: v.address, attempts: v.attempts, gave_up: v.gave_up === true, why: v.why ?? "", server: v.server ?? "", code: (v.code as number | undefined) ?? 0, enhanced: v.enhanced ?? "", answer: v.answer ?? "", ...(v.next_try !== undefined ? { next_try: v.next_try as string } : {}) };
}

export function parseMailQueue(v: unknown): MailQueue | undefined {
  if (!object(v) || typeof v.available !== "boolean" || !whole(v.total) || !whole(v.read) || !whole(v.matching) || !whole(v.offset) || !whole(v.page_size) || v.page_size < 1) return undefined;
  if (!Array.isArray(v.senders) || !Array.isArray(v.messages) || !Array.isArray(v.ids) || v.senders.length > 100 || v.messages.length > 500 || v.ids.length > maxChange || !v.ids.every(messageID)) return undefined;
  const senders: QueueSender[] = [];
  for (const s of v.senders) {
    const owner = object(s) ? parseOwner(s.owner) : undefined;
    if (!object(s) || !owner || !text(s.sender) || !s.sender || !whole(s.messages) || !whole(s.recipients) || !whole(s.bytes) || !time(s.oldest)) return undefined;
    senders.push({ sender: s.sender, owner, messages: s.messages, recipients: s.recipients, bytes: s.bytes, oldest: s.oldest });
  }
  const messages: QueueMessage[] = [];
  for (const m of v.messages) {
    const owner = object(m) ? parseOwner(m.owner) : undefined;
    if (!object(m) || !owner || !messageID(m.id) || !text(m.sender) || !m.sender || !whole(m.bytes) || !time(m.since) || (m.next_try !== undefined && !time(m.next_try)) || !whole(m.attempts) || !Array.isArray(m.to)) return undefined;
    if ((m.to_more !== undefined && !whole(m.to_more)) || (m.delivered !== undefined && !whole(m.delivered))) return undefined;
    const to = m.to.map(parseRecipient);
    if (to.some((r) => !r)) return undefined;
    messages.push({ id: m.id, sender: m.sender, owner, bytes: m.bytes, since: m.since, attempts: m.attempts, to: to as QueueRecipient[], to_more: (m.to_more as number | undefined) ?? 0, delivered: (m.delivered as number | undefined) ?? 0, ...(m.next_try !== undefined ? { next_try: m.next_try as string } : {}) });
  }
  return { available: v.available, total: v.total, read: v.read, matching: v.matching, offset: v.offset, page_size: v.page_size, senders, messages, ids: v.ids as string[] };
}

export function parseQueueChange(v: unknown, asked: number): QueueChange | undefined {
  if (!object(v) || !whole(v.done) || !whole(v.gone) || !whole(v.failed) || v.done + v.gone + v.failed !== asked) return undefined;
  return { done: v.done, gone: v.gone, failed: v.failed };
}

// ---- Errors -----------------------------------------------------------------------------

export type Operation = "read" | QueueAction;
export const whatFailed: Record<Operation, string> = {
  read: "The mail queue could not be loaded.",
  retry: "The messages could not be tried again.",
  remove: "The messages could not be removed.",
};

// message is what happened; why and next are shown under it; technical goes
// under "Technical details". old: the mail server was set up before the
// panel had this page.
export class MailQueueError extends Error {
  readonly status: number;
  readonly why: string;
  readonly next: string;
  readonly technical: string;
  readonly old: boolean;
  constructor(status: number, what: string, why: string, next: string, technical: string, old = false) {
    super(what);
    this.name = "MailQueueError";
    this.status = status; this.why = why; this.next = next; this.technical = technical; this.old = old;
  }
}

function serverText(v: unknown, limit: number): string {
  return text(v) ? v.replace(/\p{Cc}+/gu, " ").trim().slice(0, limit) : "";
}

// The server's own sentence says what to do next, where it has one.
function explain(operation: Operation, status: number, detail: string): { why: string; next: string } {
  switch (status) {
    case 401: return { why: "Your sign-in has ended.", next: "Sign in again, then try again." };
    case 403: return { why: detail || "Only an admin of this server can do this.", next: "Reload the page, sign in as an admin if asked, and try again." };
    case 429: return { why: "Too many requests in a short time.", next: "Wait a minute, then try again." };
    default: return detail ? { why: detail, next: "" } : { why: `The server answered with an error (HTTP ${status}).`, next: operation === "read" ? "Try again. If it keeps failing, check the Sifruno service log." : "Reload the page to see what still waits, then try again." };
  }
}

// ---- Requests ------------------------------------------------------------------------------

export const timeoutMs = 90_000;
const unsure: Record<QueueAction, string> = { retry: "The panel could not confirm that the messages are tried again.", remove: "The panel could not confirm that the messages were removed." };

async function request(operation: Operation, url: string, options: { body?: unknown; csrf?: string; signal?: AbortSignal }): Promise<unknown> {
  const sent = operation !== "read";
  const method = sent ? "POST" : "GET";
  const where = `${method} ${url.split("?")[0]}`;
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
        method, credentials: "same-origin", cache: "no-store", signal: controller.signal,
        headers: { Accept: "application/json", ...(sent ? { "Content-Type": "application/json" } : {}), ...(options.csrf ? { "X-CSRF-Token": options.csrf } : {}) },
        ...(options.body !== undefined ? { body: JSON.stringify(options.body) } : {}),
      });
    } catch {
      const what = operation === "read" ? whatFailed.read : unsure[operation];
      const next = sent ? "Reload the page to see what still waits." : "Check that Sifruno is running and this computer is online, then try again.";
      const seconds = Math.round(timeoutMs / 1000);
      if (timedOut) throw new MailQueueError(0, what, `The server did not answer within ${seconds} seconds.`, next, `${where}: no answer within ${seconds} s`);
      const cancelled = Boolean(options.signal?.aborted);
      throw new MailQueueError(0, what, cancelled ? "The request was cancelled." : "The panel could not reach its server.", next, `${where}: ${cancelled ? "cancelled" : "network error"}`);
    }
    const value: unknown = await response.json().catch(() => undefined);
    if (!response.ok) {
      const problem = object(value) ? value : {};
      const first = Array.isArray(problem.errors) && object(problem.errors[0]) ? problem.errors[0] : {};
      const technical = serverText(first.message, 4000);
      const { why, next } = explain(operation, response.status, serverText(problem.detail, 900));
      throw new MailQueueError(response.status, operation !== "read" && response.status === 503 ? unsure[operation] : whatFailed[operation], why, next, `${where} returned HTTP ${response.status}${technical ? `; ${technical}` : ""}`, response.status === 409 && problem.error === "mail_queue_old");
    }
    return value;
  } finally {
    clearTimeout(timer);
    options.signal?.removeEventListener("abort", cancel);
  }
}

const unexpected = (operation: Operation, where: string) => new MailQueueError(0, operation === "read" ? whatFailed.read : unsure[operation],
  "The server's answer was not in the form the panel expects.", "Reload the page. If it happens again, the panel and the server may be different versions.", `${where}: response did not match the mail queue contract`);

export async function getMailQueue(view: QueueView, options: { signal?: AbortSignal } = {}): Promise<MailQueue> {
  const query = new URLSearchParams();
  if (view.sender) query.set("sender", view.sender);
  if (view.page > 1) query.set("offset", String((view.page - 1) * pageSize));
  const queue = parseMailQueue(await request("read", query.size ? `${mailQueueURL}?${query}` : mailQueueURL, options));
  if (!queue) throw unexpected("read", `GET ${mailQueueURL}`);
  return queue;
}

export async function changeMailQueue(action: QueueAction, ids: readonly string[], csrf: string, options: { signal?: AbortSignal } = {}): Promise<QueueChange> {
  if (!csrf) throw new MailQueueError(401, whatFailed[action], "Your sign-in has ended.", "Sign in again, then try again.", "not sent: no session");
  const url = `${mailQueueURL}/${action}`;
  const change = parseQueueChange(await request(action, url, { body: { ids }, csrf, signal: options.signal }), ids.length);
  if (!change) throw unexpected(action, `POST ${url}`);
  return change;
}
