// One mailbox's automatic reply and spam settings:
// GET /api/v1/websites/sites/{account_id}/email/mailboxes/{name}/settings,
// POST …/email/mailboxes/reply and …/email/mailboxes/spam
// (internal/api/website_email_settings.go). The mail server keeps both, and
// every answer is its own: nothing here is remembered. This module reads the
// answers strictly and checks what a person typed by the helper's rules
// (internal/hostaccounts/mailsettings.go).

import { address, changeTimeoutMs, csrfToken, domainPattern, hostName, notAWebsite, object, readTimeoutMs, request, route, text, unexpected, validAccountId, validAddress, validDay, validName, whole } from "./website-email-api";
import type { Operation, ReplyDays } from "./website-email-api";

export interface AutomaticReply { on: boolean; subject: string; text: string; first_day: string; last_day: string }
export type SpamFolder = "junk" | "inbox";
export interface SpamSettings { folder: SpamFolder; never: string[]; always: string[] }
export interface MailboxSettings {
  account_id: string;
  revision: number;
  domain: string;
  name: string;
  // Off, it may still have the subject and the text of the last one. The
  // days are the server's, in timezone, "" for none.
  reply: AutomaticReply;
  spam: SpamSettings;
  // Rules and senders of this mailbox that this panel did not make.
  others: number;
  // The day it is on the server now.
  today: string;
  timezone: string;
  version: string;
}

// The helper's bounds. A subject in a script such as Chinese comes to its
// bytes first.
export const maxReplySubject = 120;
export const maxReplySubjectBytes = 294;
export const maxReplyBytes = 2047;
export const maxSenders = 100;

// ---- Reading the server's answer ----------------------------------------------

const optionalDay = (v: unknown): string | undefined => (v === undefined ? "" : validDay(v) ? v : undefined);
// Senders made elsewhere may be written in ways this page does not take.
const senders = (v: unknown): v is string[] => Array.isArray(v) && v.length <= 2000 && v.every((s) => text(s) && s !== "" && s.length <= 1000);

export function parseMailboxSettings(v: unknown): MailboxSettings | undefined {
  if (!object(v) || !validAccountId(v.account_id) || !whole(v.revision) || !hostName(v.domain) || !validName(v.name) || !validDay(v.today) || !text(v.timezone) || v.timezone === "" || !text(v.version) || !/^[a-f0-9]{32}$/.test(v.version)) return undefined;
  const r = v.reply, s = v.spam, others = v.others ?? 0;
  if (!object(r) || typeof r.on !== "boolean" || !object(s) || !(s.folder === "junk" || s.folder === "inbox") || !senders(s.never) || !senders(s.always) || !whole(others)) return undefined;
  const subject = r.subject ?? "", body = r.text ?? "", first = optionalDay(r.first_day), last = optionalDay(r.last_day);
  if (!text(subject) || !text(body) || first === undefined || last === undefined) return undefined;
  return {
    account_id: v.account_id, revision: v.revision, domain: v.domain, name: v.name,
    reply: { on: r.on, subject, text: body, first_day: first, last_day: last },
    spam: { folder: s.folder, never: [...s.never], always: [...s.always] },
    others, today: v.today, timezone: v.timezone, version: v.version,
  };
}

// ---- The automatic reply --------------------------------------------------------

// Whether a reply that is switched on has had its last day.
export const replyEnded = ({ reply, today }: Pick<MailboxSettings, "reply" | "today">): boolean => reply.on && reply.last_day !== "" && reply.last_day < today;

// What the form starts with: the last reply's words, and its days only while
// it goes on.
export function replyDraft(settings: Pick<MailboxSettings, "reply" | "today">): AutomaticReply {
  const goesOn = settings.reply.on && !replyEnded(settings);
  return { ...settings.reply, on: goesOn, first_day: goesOn ? settings.reply.first_day : "", last_day: goesOn ? settings.reply.last_day : "" };
}

// What is sent: no signs that nobody can see, pasted in with the text, and
// no space around it. A line's end and a tab stay.
export const cleanSubject = (subject: string): string => subject.replace(/\p{Cc}+/gu, " ").trim();
export const cleanText = (body: string): string => body.replace(/\r\n?/g, "\n").replace(/[^\P{Cc}\n\t]/gu, "").trim();

const utf8Length = (s: string) => new TextEncoder().encode(s).length;
// The text as the mail server counts it, with two bytes for a line's end.
const sentLength = (body: string) => utf8Length(body) + (body.match(/\n/g)?.length ?? 0);

// What to say of a text that is over the mail server's bound. How much must
// go is counted from the end, since letters differ in size.
function tooLong(body: string, max: number, length: (part: string) => number): string | undefined {
  const letters = [...body];
  let size = length(body), over = 0;
  while (size > max) { size -= length(letters[letters.length - 1 - over]); over += 1; }
  return over === 0 ? undefined : `This is too long by ${over === 1 ? "1 character" : `${over} characters`}. Shorten it.`;
}

export interface ReplyProblems { subject?: string; text?: string; first?: string; last?: string }

// What is wrong with a reply that is to go on, {} for nothing.
export function checkReply(draft: AutomaticReply, today: string): ReplyProblems {
  const out: ReplyProblems = {}, subject = cleanSubject(draft.subject), body = cleanText(draft.text);
  const longSubject = tooLong(subject, maxReplySubjectBytes, utf8Length), longText = tooLong(body, maxReplyBytes, sentLength);
  if (!subject) out.subject = "Enter a subject, such as Out of office.";
  else if ([...subject].length > maxReplySubject) out.subject = `Use at most ${maxReplySubject} characters. There are ${[...subject].length} here.`;
  else if (longSubject) out.subject = longSubject;
  if (!body) out.text = "Enter what the reply says.";
  else if (longText) out.text = longText;
  if (draft.first_day && !validDay(draft.first_day)) out.first = "Enter a year from 2000 to 2099.";
  if (draft.last_day && !validDay(draft.last_day)) out.last = "Enter a year from 2000 to 2099.";
  else if (draft.last_day && draft.last_day < today) out.last = "This day is over. Choose today or a later day.";
  else if (draft.last_day && draft.first_day && draft.last_day < draft.first_day) out.last = "Choose the first day or a later one.";
  return out;
}

// "12 January", with the year when it is not the reader's own.
export function dayWords(day: string, now = new Date(), locale?: string): string {
  return (globalThis.panelDate ?? String)(new Intl.DateTimeFormat(locale ?? globalThis.panelLocale, { day: "numeric", month: "long", timeZone: "UTC", ...(Number(day.slice(0, 4)) === now.getFullYear() ? {} : { year: "numeric" }) }).format(new Date(`${day}T00:00:00Z`)));
}

// The line under a mailbox in the list, and after a change.
export function replyLine(days: ReplyDays, now = new Date(), locale?: string): string {
  return ["Replies automatically", days.from && `from ${dayWords(days.from, now, locale)}`, days.until && `until ${dayWords(days.until, now, locale)}`].filter(Boolean).join(" ");
}

// What a change came to, said from the mail server's answer.
export function replyOutcome({ name, domain, reply, today }: MailboxSettings, now = new Date(), locale?: string): string {
  const box = address(name, domain);
  if (!reply.on) return `${box} no longer replies automatically.`;
  const days = { ...(reply.first_day > today && { from: reply.first_day }), ...(reply.last_day && { until: reply.last_day }) };
  return `${box} ${replyLine(days, now, locale).replace(/^R/, "r")}.`;
}

// ---- Spam ------------------------------------------------------------------------

// The senders typed into a list: one on each line, or with commas or spaces
// between them, each once and in lowercase. A domain alone, or with a star
// before the @, means everyone there. Any other star is refused: the mail
// server would look for that very letter.
export const senderList = (input: string): string[] => [...new Set(input.toLowerCase().split(/[\s,;]+/).filter(Boolean)
  .map((s) => s.startsWith("*@") ? s.slice(1) : !s.includes("@") && domainPattern.test(s) ? `@${s}` : s))];

const validSender = (s: string) => s.startsWith("@") ? s.length <= 254 && domainPattern.test(s.slice(1)) : !s.includes("*") && validAddress(s);

function checkSenders(list: readonly string[]): string | undefined {
  const wrong = list.find((s) => !validSender(s));
  if (wrong) return /[^\x20-\x7e]/.test(wrong) ? `“${wrong}” has a letter that mail servers may not know. Use plain letters a to z.` : `“${wrong}” is not a sender. Enter a whole address, such as name@example.com, or @example.com for everyone there.`;
  if (list.length > maxSenders) return `Enter at most ${maxSenders} senders. There are ${list.length} here.`;
  return undefined;
}

export function checkSpam(never: readonly string[], always: readonly string[]): { never?: string; always?: string } {
  const both = always.find((s) => never.includes(s));
  return { never: checkSenders(never), always: checkSenders(always) ?? (both && `“${both}” is on both lists. Keep it on one of them.`) };
}

// ---- Requests --------------------------------------------------------------------

export async function getMailboxSettings(accountId: string, name: string, options: { signal?: AbortSignal } = {}): Promise<MailboxSettings> {
  if (!validAccountId(accountId)) throw notAWebsite("settings");
  const url = `${route(accountId)}/mailboxes/${encodeURIComponent(name)}/settings`;
  const settings = parseMailboxSettings(await request("settings", url, { timeoutMs: readTimeoutMs, signal: options.signal }));
  if (!settings || settings.account_id !== accountId || settings.name !== name) throw unexpected("settings", `GET ${url}`);
  return settings;
}

// shown: what the person saw when they made the change, whose version the
// server compares with what the mail server has now.
async function change(operation: Operation, shown: MailboxSettings, body: Record<string, unknown>): Promise<MailboxSettings> {
  if (!validAccountId(shown.account_id)) throw notAWebsite(operation);
  const csrf = await csrfToken(operation);
  const url = `${route(shown.account_id)}/mailboxes/${operation}`;
  const next = parseMailboxSettings(await request(operation, url, {
    method: "POST", body: { expected_revision: shown.revision, expected_version: shown.version, name: shown.name, ...body }, csrf, timeoutMs: changeTimeoutMs, note: `expected revision ${shown.revision}`,
  }));
  if (!next || next.account_id !== shown.account_id || next.name !== shown.name) throw unexpected(operation, `POST ${url}`);
  return next;
}

export const setReply = (shown: MailboxSettings, draft: AutomaticReply): Promise<MailboxSettings> =>
  change("reply", shown, draft.on ? { on: true, subject: cleanSubject(draft.subject), text: cleanText(draft.text), first_day: draft.first_day, last_day: draft.last_day } : { on: false });

export const setSpam = (shown: MailboxSettings, spam: SpamSettings): Promise<MailboxSettings> =>
  change("spam", shown, { folder: spam.folder, never: spam.never, always: spam.always });
