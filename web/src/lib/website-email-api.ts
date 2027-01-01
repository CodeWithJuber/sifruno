// Client for a website's email on the Email page:
// GET /api/v1/websites/sites/{account_id}/email and its changes
// (internal/api/website_email.go), which reach Stalwart and the website's
// DNS zone through the root broker. This module reads every answer
// strictly, checks what a person typed before it is sent, makes passwords,
// and says what went wrong. A password is sent and forgotten: it is in no
// message and no note this module makes.

import { validSession } from "./sites-api";
import { hostLabel } from "./your-host";

// The websites on this server whose forwarders lead to an address: at most
// ten domains, and how many more. A customer is told of a mailbox only that
// another website's does: there are no domains then.
export interface NamedBy { domains: string[]; more: number }
// A mailbox that replies automatically, or will: from its first day while
// that is to come, until its last, each a day in the server's time zone.
export interface ReplyDays { from?: string; until?: string }
export interface Mailbox { name: string; quota_mb: number; used_bytes: number; created_at: string; named_by?: NamedBy; reply?: ReplyDays }
export interface MissingAddress { address: string; named_by?: NamedBy }
// An address without a mailbox that passes its mail on: name is the part
// before the @, to the whole addresses it goes to. lost are those of them
// whose domain's email is on this server and that do not exist there.
export interface Forwarder { name: string; to: string[]; lost: string[] }
export type RecordState = "ok" | "missing" | "different" | "unknown";
export interface EmailRecord { name: string; type: "MX" | "TXT"; value: string; state: RecordState; current: string[]; after: string[]; blocked: string }
export type EmailAction = "enabled" | "disabled" | "allowance" | "mailbox_created" | "mailbox_password" | "mailbox_quota" | "mailbox_deleted" | "forwarder_created" | "forwarder_changed" | "forwarder_deleted" | "catch_all_set" | "catch_all_off" | "reply_on" | "reply_off" | "spam_set" | "refused" | "failed";
export interface EmailEvent { sequence: number; action: EmailAction; mailbox: string; size_mb: number; actor: string; recorded_at: string }
export interface WebsiteEmail {
  account_id: string;
  revision: number;
  live: boolean;
  available: boolean;
  domain: string;
  hosted: boolean;
  mail_host: string;
  // Where webmail is for the mailboxes: https://mail_host/, when it runs here
  // and no website on this server has the mail host's name. Absent otherwise.
  webmail_url?: string;
  allowance_mb: number;
  mailboxes: Mailbox[];
  forwarders: Forwarder[];
  // The whole address that gets the mail for addresses that do not exist,
  // or "" while that mail is refused.
  catch_all: string;
  // Addresses of the domain that forwarders on this server name and that do
  // not exist here: also said while email is off. missing_more are those the
  // list leaves out.
  missing: MissingAddress[];
  missing_more: number;
  // What a change of the forwarders, the catch-all or a mailbox's deletion
  // was made for: "" while email is off.
  version: string;
  // The mail server was set up by a release without forwarders, or without
  // automatic replies and spam settings (mailbox-settings.ts).
  forwarders_off: boolean;
  settings_off: boolean;
  // Which mailboxes reply automatically could not be read just now.
  replies_unread: boolean;
  records: EmailRecord[];
  dns: { state: "hosted" | "elsewhere" | "unread"; serial: number };
  recent: EmailEvent[];
  written: { name: string; type: string }[];
}

// The broker's bounds (internal/hostaccounts/email.go), in MiB.
export const minMailboxMb = 50;
export const maxMailboxMb = 50 * 1024;
export const maxAllowanceMb = 1024 * 1024;
export const maxMailboxes = 100;
export const maxForwarders = 50;
export const maxForwardTo = 10;
const maxRecords = 12;
export const readTimeoutMs = 30000;
// The DNS action writes up to a handful of sets, one after another.
export const changeTimeoutMs = 120000;

// What a mail program is told (the installer's listeners).
export const imapPort = 993;
export const smtpPort = 465;

// ---- Reading the server's answer ----------------------------------------------
// What is exported here and not used elsewhere on the page is for
// mailbox-settings.ts, one mailbox's own settings.

type ObjectValue = Record<string, unknown>;
export const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
export const text = (v: unknown): v is string => typeof v === "string";
export const whole = (v: unknown): v is number => typeof v === "number" && Number.isSafeInteger(v) && v >= 0;
export const validAccountId = (v: unknown): v is string => text(v) && /^[a-f0-9]{32}$/.test(v);
export const hostName = (v: unknown): v is string => text(v) && v.length <= 253 && /^[a-z0-9_-]+(\.[a-z0-9_-]+)+$/.test(v);
const textList = (v: unknown): v is string[] => Array.isArray(v) && v.length <= 100 && v.every((s) => text(s) && s.length <= 4000);
const optionalList = (v: unknown) => (v === undefined ? [] : textList(v) ? [...v] : undefined);

const namePattern = /^[a-z0-9](?:[a-z0-9._-]{0,62}[a-z0-9])?$/;
export const validName = (v: unknown): v is string => text(v) && namePattern.test(v) && !v.includes("..");

// A whole address as the broker takes it (validForwardAddress): lowercase
// ASCII, because the mail server loses mail to others without a word. The
// broker also refuses a bare IP address and the panel's own domain.
const localPattern = /^[a-z0-9!#$%&'*+/=?^_`{|}~-]+(?:\.[a-z0-9!#$%&'*+/=?^_`{|}~-]+)*$/;
export const domainPattern = /^(?:[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/;
export function validAddress(v: unknown): v is string {
  if (!text(v) || v.length > 254) return false;
  const at = v.indexOf("@"), local = v.slice(0, at), domain = v.slice(at + 1);
  return at > 0 && at <= 64 && localPattern.test(local) && domainPattern.test(domain);
}

function parseList<T>(v: unknown, max: number, one: (item: ObjectValue) => T | undefined): T[] | undefined {
  if (!Array.isArray(v) || v.length > max) return undefined;
  const out: T[] = [];
  for (const item of v) {
    const parsed = object(item) ? one(item) : undefined;
    if (parsed === undefined) return undefined;
    out.push(parsed);
  }
  return out;
}

const states = new Set(["ok", "missing", "different", "unknown"]);
const actions = new Set(["enabled", "disabled", "allowance", "mailbox_created", "mailbox_password", "mailbox_quota", "mailbox_deleted", "forwarder_created", "forwarder_changed", "forwarder_deleted", "catch_all_set", "catch_all_off", "reply_on", "reply_off", "spam_set", "refused", "failed"]);

// A whole day of the calendar, as the server writes one.
export const validDay = (v: unknown): v is string => {
  if (!text(v) || !/^20\d\d-\d\d-\d\d$/.test(v)) return false;
  // Of a day that is not in the calendar a browser makes another day, or no
  // date at all.
  const day = new Date(`${v}T00:00:00Z`);
  return !Number.isNaN(day.getTime()) && day.toISOString().startsWith(v);
};

function lostOf(f: ObjectValue): string[] | undefined {
  const lost = f.lost ?? [], to = f.to;
  return Array.isArray(lost) && Array.isArray(to) && lost.every((a) => to.includes(a)) ? [...lost] : undefined;
}

// null when nothing is said, undefined for what is no such answer.
function namedByOf(v: unknown): NamedBy | null | undefined {
  if (v === undefined) return null;
  if (!object(v)) return undefined;
  const domains = v.domains ?? [], more = v.more ?? 0;
  return Array.isArray(domains) && domains.length <= 10 && domains.every(hostName) && whole(more) && (more === 0 || domains.length > 0) ? { domains: [...domains], more } : undefined;
}

// null when the mailbox does not reply, undefined for what is no such answer.
function replyOf(v: unknown): ReplyDays | null | undefined {
  if (v === undefined || v === null) return null;
  if (!object(v) || !(v.from === undefined || validDay(v.from)) || !(v.until === undefined || validDay(v.until))) return undefined;
  return { ...(v.from !== undefined && { from: v.from }), ...(v.until !== undefined && { until: v.until }) };
}

export function parseWebsiteEmail(v: unknown): WebsiteEmail | undefined {
  if (!object(v) || !validAccountId(v.account_id) || !whole(v.revision) || typeof v.live !== "boolean" || typeof v.available !== "boolean" || typeof v.hosted !== "boolean" || !hostName(v.domain)) return undefined;
  const mailHost = v.mail_host ?? "", allowance = v.allowance_mb ?? 0;
  if (!text(mailHost) || !whole(allowance) || (v.hosted && (!v.available || !hostName(mailHost) || allowance === 0))) return undefined;
  // Only the mail host's own address, as the server builds it.
  const webmailURL = v.webmail_url;
  if (webmailURL !== undefined && (!text(webmailURL) || webmailURL !== `https://${mailHost}/`)) return undefined;
  const mailboxes = parseList(v.mailboxes, maxMailboxes, (m): Mailbox | undefined => {
    const by = namedByOf(m.named_by), reply = replyOf(m.reply);
    return validName(m.name) && whole(m.quota_mb) && m.quota_mb > 0 && whole(m.used_bytes) && text(m.created_at) && by !== undefined && reply !== undefined
      ? { name: m.name, quota_mb: m.quota_mb, used_bytes: m.used_bytes, created_at: m.created_at, ...(by && { named_by: by }), ...(reply && { reply }) } : undefined;
  });
  const forwarders = parseList(v.forwarders, maxForwarders, (f): Forwarder | undefined =>
    validName(f.name) && Array.isArray(f.to) && f.to.length > 0 && f.to.length <= maxForwardTo && f.to.every(validAddress) && lostOf(f) ? { name: f.name, to: [...f.to], lost: lostOf(f) ?? [] } : undefined);
  const missing = parseList(v.missing ?? [], 100, (m): MissingAddress | undefined => {
    const by = namedByOf(m.named_by);
    return validAddress(m.address) && m.address.endsWith(`@${String(v.domain)}`) && by !== undefined ? { address: m.address, ...(by && { named_by: by }) } : undefined;
  });
  const missingMore = v.missing_more ?? 0, version = v.version ?? "";
  if (!missing || !whole(missingMore) || !text(version) || !(v.hosted ? /^[a-f0-9]{32}$/.test(version) : version === "")) return undefined;
  const catchAll = v.catch_all ?? "", forwardersOff = v.forwarders_off ?? false, settingsOff = v.settings_off ?? false, repliesUnread = v.replies_unread ?? false;
  if (!(catchAll === "" || validAddress(catchAll)) || typeof forwardersOff !== "boolean" || typeof settingsOff !== "boolean" || typeof repliesUnread !== "boolean") return undefined;
  const records = parseList(v.records, maxRecords, (r): EmailRecord | undefined => {
    const current = optionalList(r.current), after = optionalList(r.after), blocked = r.blocked ?? "";
    if (!text(r.name) || !(r.type === "MX" || r.type === "TXT") || !text(r.value) || !r.value || !text(r.state) || !states.has(r.state) || !current || !after || !text(blocked)) return undefined;
    return { name: r.name, type: r.type, value: r.value, state: r.state as RecordState, current, after, blocked };
  });
  const recent = parseList(v.recent, 50, (e): EmailEvent | undefined => {
    const mailbox = e.mailbox ?? "", size = e.size_mb ?? 0;
    return whole(e.sequence) && text(e.action) && actions.has(e.action) && text(mailbox) && whole(size) && text(e.actor) && text(e.recorded_at)
      ? { sequence: e.sequence, action: e.action as EmailAction, mailbox, size_mb: size, actor: e.actor, recorded_at: e.recorded_at } : undefined;
  });
  const written = v.written === undefined ? [] : parseList(v.written, maxRecords, (w) => (text(w.name) && text(w.type) ? { name: w.name, type: w.type } : undefined));
  const dns = v.dns;
  if (!mailboxes || !forwarders || !records || !recent || !written || !object(dns) || !(dns.state === "hosted" || dns.state === "elsewhere" || dns.state === "unread")) return undefined;
  const serial = dns.serial ?? 0;
  if (!whole(serial) || (dns.state === "hosted" && serial === 0) || (!v.hosted && (mailboxes.length > 0 || forwarders.length > 0 || catchAll !== "" || records.length > 0)) || (forwardersOff && forwarders.length > 0)) return undefined;
  return {
    account_id: v.account_id, revision: v.revision, live: v.live, available: v.available, domain: v.domain, hosted: v.hosted, mail_host: mailHost, allowance_mb: allowance,
    ...(webmailURL === undefined ? {} : { webmail_url: webmailURL }),
    mailboxes, forwarders, catch_all: catchAll, missing, missing_more: missingMore, version, forwarders_off: forwardersOff, settings_off: settingsOff, replies_unread: repliesUnread, records, dns: { state: dns.state, serial }, recent, written,
  };
}

// ---- Checking what a person typed ---------------------------------------------

export const address = (name: string, domain: string) => `${name}@${domain}`;

// Webmail's sign-in page with a mailbox's address filled in (Roundcube reads
// it from _user). No password is ever in the link. undefined when webmail is
// not shown for the website.
export const webmailSignIn = (webmailURL: string | undefined, mailboxAddress: string): string | undefined =>
  webmailURL ? `${webmailURL}?_user=${encodeURIComponent(mailboxAddress)}` : undefined;
export const recordHost = (name: string, domain: string) => (name === "@" ? domain : `${name}.${domain}`);

// A mailbox's name as typed: lowercase, and a whole address of this domain
// shortened to its name.
export function mailboxName(input: string, domain: string): string {
  const n = input.trim().toLowerCase();
  return n.endsWith(`@${domain}`) ? n.slice(0, -(domain.length + 1)) : n;
}

export function checkMailboxName(input: string, domain: string, taken: readonly Pick<Mailbox, "name">[] = [], forwarders: readonly Pick<Forwarder, "name">[] = []): string | undefined {
  const n = mailboxName(input, domain);
  if (!n) return "Enter the part of the address before the @, such as info.";
  if (!validName(n)) return "Use lowercase letters, digits, dots, hyphens and underscores, starting and ending with a letter or digit, at most 64 characters, and no two dots together.";
  if (taken.some((m) => m.name === n)) return `${address(n, domain)} exists already, as a mailbox. Choose another name.`;
  if (forwarders.some((f) => f.name === n)) return `${address(n, domain)} exists already, as a forwarder. Choose another name, or change or delete that forwarder.`;
  return undefined;
}

// The name an address of the domain leads to, "" for another domain's: mail
// for info+shop@ goes to info@.
export function localName(whole: string, domain: string): string {
  const at = whole.lastIndexOf("@");
  return whole.slice(at + 1) === domain ? whole.slice(0, at).split("+")[0] : "";
}

// The addresses typed into a forwarder's field: one a line, or with commas
// or spaces between them; each once, in lowercase as the mail server keeps them.
export const forwardAddresses = (input: string): string[] => [...new Set(input.toLowerCase().split(/[\s,;]+/).filter(Boolean))];

// The addresses of other providers, whose rules this server does not make.
export const elsewhere = (to: readonly string[], domain: string) => to.filter((a) => validAddress(a) && !a.endsWith(`@${domain}`));

export function checkForwardTo(to: readonly string[], name: string, email: Pick<WebsiteEmail, "domain" | "mailboxes" | "forwarders">): string | undefined {
  if (to.length === 0) return "Enter at least one whole address, such as name@example.net.";
  const wrong = to.find((a) => !validAddress(a));
  if (wrong) return /[^\x20-\x7e]/.test(wrong) ? `${wrong} has a letter that mail servers may not know. Use an address in plain letters a to z.` : `${wrong} is not a whole address, such as name@example.net.`;
  if (to.length > maxForwardTo) return `Enter at most ${maxForwardTo} addresses. There are ${to.length} here.`;
  const own = to.map((a) => ({ whole: a, name: localName(a, email.domain) })).filter((a) => a.name);
  const self = own.find((a) => a.name === name);
  if (self) return `${self.whole} is this forwarder's own address. Enter where its mail should go.`;
  const chained = own.find((a) => email.forwarders.some((f) => f.name === a.name));
  if (chained) return `${chained.whole} is a forwarder itself, and one forwarder cannot lead to another. Enter the addresses that it goes to.`;
  const missing = own.find((a) => !email.mailboxes.some((m) => m.name === a.name));
  if (missing) return `${missing.whole} does not exist: this website has no such mailbox. Check its spelling, or make the mailbox first.`;
  return undefined;
}

// What goes with a mailbox that is deleted, as the broker does it
// (detachAddress): its address comes out of the forwarders, one left with no
// address is deleted, and a catch-all that leads there is turned off.
export interface GoesToo { catchAll: boolean; changed: string[]; deleted: string[] }
export function goesToo(email: Pick<WebsiteEmail, "domain" | "forwarders" | "catch_all">, mailbox: string): GoesToo {
  const leads = (a: string) => localName(a, email.domain) === mailbox;
  const names = (list: Forwarder[]) => list.map((f) => f.name);
  return {
    catchAll: leads(email.catch_all),
    changed: names(email.forwarders.filter((f) => f.to.some(leads) && !f.to.every(leads))),
    deleted: names(email.forwarders.filter((f) => f.to.every(leads))),
  };
}

export function checkPassword(password: string): string | undefined {
  if ([...password].length < 8) return "Enter at least 8 characters, or generate a password.";
  if (new TextEncoder().encode(password).length > 128) return "Use at most 128 characters (fewer with accented or non-Latin letters).";
  if (/[\p{C}\p{Zl}\p{Zp}]|(?! )\p{Zs}/u.test(password)) return "Use only characters that can be typed on a keyboard.";
  // The mail server takes these for the start of an already scrambled password.
  if (/^[${]/.test(password)) return "Begin the password with something other than $ or {.";
  return undefined;
}

export type SizeUnit = "MB" | "GB";
// A size as typed, in whole MiB, or what is wrong with it.
export function checkSize(input: string, unit: SizeUnit, max = maxMailboxMb): { mb: number } | { problem: string } {
  const typed = input.trim();
  const mb = /^[0-9]{1,7}(\.[0-9]{1,3})?$/.test(typed) ? Math.round(Number(typed) * (unit === "GB" ? 1024 : 1)) : NaN;
  if (Number.isNaN(mb)) return { problem: "Enter a number, such as 2 or 1.5." };
  if (mb < minMailboxMb || mb > max) return { problem: `Choose from ${minMailboxMb} MB to ${max >= maxAllowanceMb ? "1 TB" : `${max / 1024} GB`}.` };
  return { mb };
}
// A size back into the two fields.
export function sizeFields(mb: number): { value: string; unit: SizeUnit } {
  return mb % 1024 === 0 ? { value: String(mb / 1024), unit: "GB" } : { value: String(mb), unit: "MB" };
}

export const givenMb = (mailboxes: readonly Pick<Mailbox, "quota_mb">[]) => mailboxes.reduce((sum, m) => sum + m.quota_mb, 0);
// What a new mailbox starts at: 1 GiB, or what is left of the allowance
// when that is less and still a mailbox.
export const startingMb = (email: Pick<WebsiteEmail, "allowance_mb" | "mailboxes">) =>
  Math.max(minMailboxMb, Math.min(1024, email.allowance_mb - givenMb(email.mailboxes)));

// ---- Passwords ----------------------------------------------------------------

// Letters and digits that cannot be mistaken for each other (no 0 O 1 l I),
// and four signs a phone's keyboard has.
const alphabet = "abcdefghijkmnopqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789-_.!";
export const passwordLength = 20;

// Each character is drawn evenly: a random byte at or above the last whole
// multiple of the alphabet's length is drawn again.
export function generatePassword(random: (into: Uint8Array<ArrayBuffer>) => void = (into) => { crypto.getRandomValues(into); }): string {
  const limit = 256 - (256 % alphabet.length);
  const bytes = new Uint8Array(64);
  let out = "";
  while (out.length < passwordLength) {
    random(bytes);
    for (const b of bytes) if (b < limit && out.length < passwordLength) out += alphabet[b % alphabet.length];
  }
  return out;
}

// ---- Words ----------------------------------------------------------------------

export const stateWords: Record<RecordState, string> = { ok: "In place", missing: "Missing", different: "Different", unknown: "Not checked" };

// The records the DNS action would write: what stands there now (nothing
// for a new one) and what takes its place. Other values of a set stay.
export interface DnsChange { name: string; type: string; now: string[]; after: string[] }
export const dnsChanges = (email: Pick<WebsiteEmail, "records">): DnsChange[] =>
  email.records.filter((r) => r.after.length > 0).map((r) => ({ name: r.name, type: r.type, now: r.current, after: r.after }));

export const hasDkim = (email: Pick<WebsiteEmail, "records">) => email.records.some((r) => r.name.endsWith("._domainkey"));

// How the DNS records stand, in the page's first line. action: what the
// button beside it says, where there is something to look up further down.
export function dnsSummary(email: Pick<WebsiteEmail, "records" | "dns">): { tone: "success" | "warning" | "neutral"; words: string; action?: string } {
  if (email.dns.state === "elsewhere") return { tone: "neutral", words: "Its DNS is hosted elsewhere, so the records are not checked", action: "Show the records" };
  if (email.dns.state === "unread") return { tone: "neutral", words: "The DNS records could not be checked just now", action: "Show the records" };
  const total = email.records.length, wrong = email.records.filter((r) => r.state === "missing" || r.state === "different");
  if (wrong.length > 0) return { tone: "warning", words: `${wrong.length} of ${total} DNS records ${wrong.length === 1 ? "is" : "are"} ${wrong.every((r) => r.state === "missing") ? "missing" : "not right"}`, action: "Show what to fix" };
  // The signing key, and so its record, comes a little after email is on.
  if (!hasDkim(email)) return { tone: "neutral", words: "One DNS record is still being made", action: "Show the records" };
  // A record that is kept at another service stays as it is.
  const elsewhere = email.records.filter((r) => r.state === "unknown").length;
  if (elsewhere > 0) return { tone: "neutral", words: `${total - elsewhere} of ${total} DNS records are right, and ${elsewhere} ${elsewhere === 1 ? "is" : "are"} kept elsewhere`, action: "Show the records" };
  return { tone: "success", words: `All ${total} DNS records are right in this server's zone` };
}

// What a change did, and the same words for one that was only tried.
function changeWords(e: EmailEvent, domain: string, size: (mb: number) => string): { done: string; tried: string } {
  const box = e.mailbox ? address(e.mailbox, domain) : "";
  const words = (done: string, attempt: string, rest: string) => ({ done: `${done} ${rest}`, tried: `Tried to ${attempt} ${rest}` });
  switch (e.action) {
    case "enabled": return words("Turned on", "turn on", `email with ${size(e.size_mb)}`);
    case "disabled": return { done: "Turned off email and deleted its mail", tried: "Tried to turn off email and delete its mail" };
    case "allowance": return words("Changed", "change", `the allowance to ${size(e.size_mb)}`);
    case "mailbox_created": return words("Made", "make", `${box} (${size(e.size_mb)})`);
    case "mailbox_password": return words("Gave", "give", `${box} a new password`);
    case "mailbox_quota": return words("Changed", "change", `the size of ${box} to ${size(e.size_mb)}`);
    case "mailbox_deleted": return words("Deleted", "delete", box);
    case "forwarder_created": return words("Made", "make", `the forwarder ${box}`);
    case "forwarder_changed": return words("Changed", "change", `where the forwarder ${box} passes mail on to`);
    case "forwarder_deleted": return words("Deleted", "delete", `the forwarder ${box}`);
    case "catch_all_set": return words("Made", "make", `${box} the catch-all`);
    case "catch_all_off": return words("Turned off", "turn off", "the catch-all");
    case "reply_on": return words("Turned on", "turn on", `the automatic reply of ${box}`);
    case "reply_off": return words("Turned off", "turn off", `the automatic reply of ${box}`);
    case "spam_set": return words("Changed", "change", `the spam settings of ${box}`);
    // Their change is older than the rows shown, or "failed" is a suspend's
    // or a resume's, whose mailboxes did not follow.
    case "refused": return words("The mail server refused", "make", box ? `a change to ${box}` : "a change");
    case "failed": return words("The mail server did not confirm", "make", box ? `a change to ${box}` : "a change");
  }
}

export interface RecentChange { sequence: number; words: string; actor: string; recorded_at: string }

// The journal's rows, newest first. The broker writes a change before it is
// made, and a row after it when the mail server refused it or did not
// confirm it: those two are one line here, so nothing reads as done that was
// not. The second row has the same actor and mailbox as the first, or, for
// turning email on or off, the allowance and the catch-all, no mailbox
// either. A suspend writes only a "failed" row like that, about no change;
// the broker ends a change within a minute, so one that comes later is its.
const lastsAtMostMs = 120000;
export function recentChanges(events: EmailEvent[], domain: string, size: (mb: number) => string): RecentChange[] {
  const out: RecentChange[] = [];
  for (const [i, e] of events.entries()) {
    const words = changeWords(e, domain, size), before = i > 0 ? events[i - 1] : undefined;
    const ends = before && (e.action === "refused" || e.action === "failed") && before.action !== "refused" && before.action !== "failed" &&
      before.mailbox === e.mailbox && before.actor === e.actor && Date.parse(e.recorded_at) - Date.parse(before.recorded_at) <= lastsAtMostMs;
    if (ends) {
      const outcome = e.action === "refused" ? "the mail server refused it" : "the mail server did not confirm it";
      out[out.length - 1].words = `${changeWords(before, domain, size).tried}; ${outcome}`;
    } else out.push({ sequence: e.sequence, words: words.done, actor: e.actor, recorded_at: e.recorded_at });
  }
  return out.reverse();
}

export function actorWords(actor: string, customer: boolean, host?: string): string {
  if (!customer) return actor;
  switch (actor) {
    case "you": return "you";
    case "customer": return "another login of this website";
    default: return hostLabel(host);
  }
}

// ---- Errors -------------------------------------------------------------------

export type Operation = "read" | "enable" | "allowance" | "disable" | "create" | "password" | "quota" | "delete" | "forward" | "forward-change" | "forward-delete" | "catch-all" | "dns" | "settings" | "reply" | "spam";
export const whatFailed: Record<Operation, string> = {
  read: "This website's email could not be loaded.",
  enable: "Email was not turned on.",
  allowance: "The allowance was not changed.",
  disable: "Email was not turned off.",
  create: "The mailbox was not made.",
  password: "The password was not changed.",
  quota: "The size was not changed.",
  delete: "The mailbox was not deleted.",
  forward: "The forwarder was not made.",
  "forward-change": "The forwarder was not changed.",
  "forward-delete": "The forwarder was not deleted.",
  "catch-all": "The catch-all was not changed.",
  dns: "The DNS records were not all written.",
  settings: "This mailbox's settings could not be loaded.",
  reply: "The automatic reply was not changed.",
  spam: "The spam settings were not changed.",
};
const reads = (operation: Operation) => operation === "read" || operation === "settings";
const versions = "Reload the page. If it happens again, the panel and the server may be different versions.";
const seeItNow = "Reload the page to see the email as it is now before you try again.";
const notConfirmed = "The panel could not confirm the change.";
// The server's words for a change it cannot vouch for.
const cannotTell = /cannot tell whether/;

export class EmailApiError extends Error {
  readonly status: number;
  readonly why: string;
  readonly next: string;
  readonly technical: string;
  readonly customerNext: string | undefined;
  constructor(status: number, what: string, why: string, next: string, technical: string, customerNext?: string) {
    super(what);
    this.name = "EmailApiError";
    this.status = status; this.why = why; this.next = next; this.technical = technical; this.customerNext = customerNext;
  }
}

// The change may have been made all the same: the answer did not come, or
// did not say.
export const mayHaveChanged = (error: unknown): boolean => error instanceof EmailApiError && error.message === notConfirmed;

function serverText(v: unknown, limit = 900): string {
  return text(v) ? v.replace(/\p{Cc}+/gu, " ").trim().slice(0, limit) : "";
}

// The server's 409, 422, 429 and 503 sentences already end with what to do,
// so their step stands alone; the steps here stand in when it sent none.
function explain(operation: Operation, status: number, detail: string): { why: string; next: string; customerNext?: string } {
  const change = !reads(operation);
  switch (status) {
    case 400: case 413: case 415: return { why: detail || "The server could not read the request.", next: versions, customerNext: "Reload the page." };
    case 401: return { why: "Your sign-in has ended.", next: "Sign in again, then try again." };
    case 403: return { why: detail || "The panel refused the request because the session or page origin did not match.", next: "Reload the page, sign in if asked, and try again." };
    // A mailbox that is gone: its sentence says what to do.
    case 404: return operation === "settings" && /^There is no mailbox/.test(detail) ? { why: detail, next: "" } : { why: detail || "That website was not found.", next: "Choose another website, or go to Websites." };
    case 409: return detail ? { why: detail, next: "" } : { why: "The website or its email changed.", next: seeItNow };
    case 422: return detail ? { why: detail, next: "" } : { why: "The server did not accept what was sent.", next: "Change what you entered, then try again." };
    case 429: return detail ? { why: detail, next: "" } : { why: "This website's email was changed many times in a short while, so nothing was changed now.", next: "Wait a few minutes, then try again." };
    case 503: return detail ? { why: detail, next: "" } : { why: "A part of the server that this needs is not available right now.", ...(change ? { next: seeItNow } : { next: "Try again in a minute. If it keeps failing, check the Sifruno services on this server.", customerNext: "Try again in a minute." }) };
    default: return { why: detail || `The server answered with an error (HTTP ${status}).`, ...(change ? { next: seeItNow } : { next: "Try again. If it keeps failing, check the Sifruno service log.", customerNext: "Try again." }) };
  }
}

// ---- Requests -----------------------------------------------------------------

interface RequestOptions { method?: "GET" | "POST"; body?: unknown; csrf?: string; timeoutMs: number; signal?: AbortSignal; note?: string }

export async function request(operation: Operation, url: string, options: RequestOptions): Promise<unknown> {
  const method = options.method ?? "GET";
  const where = `${method} ${url}`;
  const note = options.note ? `; ${options.note}` : "";
  const sent = method === "POST";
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
        method, credentials: "same-origin", cache: "no-store", signal: controller.signal,
        headers: { Accept: "application/json", ...(sent ? { "Content-Type": "application/json" } : {}), ...(options.csrf ? { "X-CSRF-Token": options.csrf } : {}) },
        ...(options.body !== undefined ? { body: JSON.stringify(options.body) } : {}),
      });
    } catch {
      const what = sent ? notConfirmed : whatFailed[operation];
      const why = timedOut ? `The server did not answer within ${Math.round(options.timeoutMs / 1000)} seconds.` : sent ? "The panel lost its connection to the server before it answered. The change may still finish." : "The panel could not reach its server.";
      throw new EmailApiError(0, what, why, sent ? seeItNow : "Check that Sifruno is running and this computer is online, then try again.", `${where}: ${timedOut ? "timed out" : "network error"}${note}`, sent ? undefined : "Check that this computer is online, then try again.");
    }
    const value: unknown = await response.json().catch(() => undefined);
    if (!response.ok) {
      const problem = object(value) ? value : {};
      const title = serverText(problem.title, 100);
      const said = Array.isArray(problem.errors) ? problem.errors.map((e) => (object(e) ? serverText(e.message, 300) : "")).filter(Boolean).join("; ") : "";
      const detail = serverText(problem.detail);
      const { why, next, customerNext } = explain(operation, response.status, detail);
      // An answer that is not one of the handler's own refusals (a proxy's
      // 502, a crash's 500) says nothing about the change either.
      const unknown = sent && !reads(operation) && (cannotTell.test(detail) || (response.status >= 500 && detail === ""));
      throw new EmailApiError(response.status, unknown ? notConfirmed : whatFailed[operation], why, next, `${where} returned HTTP ${response.status}${title ? ` (${title})` : ""}${said ? `; ${said}` : ""}${note}`, customerNext);
    }
    return value;
  } finally {
    clearTimeout(timer);
    options.signal?.removeEventListener("abort", cancel);
  }
}

export const route = (accountId: string) => `/api/v1/websites/sites/${accountId}/email`;
export const notAWebsite = (operation: Operation) => new EmailApiError(404, whatFailed[operation], "This address does not point to a website.", "Choose a website on the Email page.", "account id is not 32 lowercase hex characters; nothing was sent");

export function unexpected(operation: Operation, where: string): EmailApiError {
  return reads(operation)
    ? new EmailApiError(0, whatFailed[operation], "The server's answer was not in the form the panel expects.", versions, `${where}: response did not match the website email contract`, "Reload the page.")
    : new EmailApiError(0, notConfirmed, "The server's answer was not in the form the panel expects, so the panel cannot tell whether the change was made.", seeItNow, `${where}: response did not match the website email contract`);
}

export async function getWebsiteEmail(accountId: string, options: { signal?: AbortSignal } = {}): Promise<WebsiteEmail> {
  if (!validAccountId(accountId)) throw notAWebsite("read");
  const url = route(accountId);
  const email = parseWebsiteEmail(await request("read", url, { timeoutMs: readTimeoutMs, signal: options.signal }));
  if (!email || email.account_id !== accountId) throw unexpected("read", `GET ${url}`);
  return email;
}

// The CSRF token comes from the current session. Nothing was sent if this fails.
export async function csrfToken(operation: Operation): Promise<string> {
  const ended = (technical: string) => new EmailApiError(401, whatFailed[operation], "Your sign-in has ended.", "Sign in again, then try again.", technical);
  let value: unknown;
  try {
    value = await request(operation, "/api/v1/session", { timeoutMs: readTimeoutMs });
  } catch (error) {
    if (error instanceof EmailApiError && error.status === 401) throw ended("GET /api/v1/session returned HTTP 401");
    throw error;
  }
  if (!validSession(value)) throw new EmailApiError(0, whatFailed[operation], "The server's answer was not in the form the panel expects.", versions, "GET /api/v1/session: response did not match the session contract; nothing was changed", "Reload the page.");
  if (!value.authenticated) throw ended("GET /api/v1/session: not signed in");
  return value.csrf_token;
}

async function change(operation: Operation, email: WebsiteEmail, action: string, body: Record<string, unknown>): Promise<WebsiteEmail> {
  if (!validAccountId(email.account_id)) throw notAWebsite(operation);
  const csrf = await csrfToken(operation);
  const url = `${route(email.account_id)}/${action}`;
  const value = await request(operation, url, { method: "POST", body: { expected_revision: email.revision, ...body }, csrf, timeoutMs: changeTimeoutMs, note: `expected revision ${email.revision}` });
  const next = parseWebsiteEmail(value);
  if (!next || next.account_id !== email.account_id) throw unexpected(operation, `POST ${url}`);
  return next;
}

export const enableEmail = (email: WebsiteEmail, allowanceMb: number) => change("enable", email, "enable", { allowance_mb: allowanceMb });
export const setAllowance = (email: WebsiteEmail, allowanceMb: number) => change("allowance", email, "allowance", { allowance_mb: allowanceMb });
export const disableEmail = (email: WebsiteEmail, domain: string) => change("disable", email, "disable", { domain });
export const createMailbox = (email: WebsiteEmail, name: string, password: string, quotaMb: number) =>
  change("create", email, "mailboxes", { name: mailboxName(name, email.domain), password, quota_mb: quotaMb });
export const setMailboxPassword = (email: WebsiteEmail, name: string, password: string) => change("password", email, "mailboxes/password", { name, password });
export const setMailboxQuota = (email: WebsiteEmail, name: string, quotaMb: number) => change("quota", email, "mailboxes/quota", { name, quota_mb: quotaMb });
export const createForwarder = (email: WebsiteEmail, name: string, to: string[]) => change("forward", email, "forwarders", { name: mailboxName(name, email.domain), to });
// These four name the version the person saw, and are refused when someone
// else changed the mailboxes, forwarders or catch-all since.
export const deleteMailbox = (email: WebsiteEmail, name: string) => change("delete", email, "mailboxes/delete", { expected_version: email.version, name });
export const changeForwarder = (email: WebsiteEmail, name: string, to: string[]) => change("forward-change", email, "forwarders/change", { expected_version: email.version, name, to });
export const deleteForwarder = (email: WebsiteEmail, name: string) => change("forward-delete", email, "forwarders/delete", { expected_version: email.version, name });
// An empty name turns the catch-all off.
export const setCatchAll = (email: WebsiteEmail, name: string) => change("catch-all", email, "catch-all", { expected_version: email.version, name });
export const writeEmailDns = (email: WebsiteEmail) => change("dns", email, "dns", { expected_serial: email.dns.serial });
