// Client and words of the card "Bring mailboxes from the old server"
// (email/MailMoveCard.tsx): GET and POST
// /api/v1/websites/sites/{account_id}/email/move
// (internal/api/website_email_move.go). An admin connects to the old cPanel
// server as for a move (migration-api.ts), looks which mailboxes it has and
// makes the ticked ones here with their old passwords. The passwords
// themselves never reach this page, scrambled or not; a new one that a
// person types is sent once and is in no message this module makes.

import { address, givenMb, maxMailboxes } from "./website-email-api";
import type { WebsiteEmail } from "./website-email-api";
import { csrfToken, request, WordPressApiError } from "./wordpress-api";

// A mailbox that was brought. ready: it has its password, the old one or a
// new one. needs_password: nobody knows its password; again says that it may
// be brought once more. making: the server is at it.
export interface MovedMailbox { name: string; state: "making" | "ready" | "needs_password"; password: "old" | "new"; problem: "" | "interrupted" | "hash_refused"; again: boolean }
export interface MailMove {
  account_id: string;
  revision: number;
  domain: string;
  // The website came from a cPanel server, or mailboxes did.
  offered: boolean;
  source_host: string;
  mailboxes: MovedMailbox[];
}

// An address of the old server. free, and unfinished (making it here was cut
// off), can be brought; the others are here already or cannot be.
export type OldStatus = "free" | "unfinished" | "moved" | "mailbox" | "forwarder" | "name";
export interface OldMailbox {
  name: string;
  status: OldStatus;
  used_bytes: number;
  // 0 is no limit.
  quota_bytes: number;
  // The size proposed for it here.
  size_mb: number;
  // old: the old password can come along.
  password: "old" | "new";
  suspended: boolean;
  // How the old server keeps its mail, when Sifruno cannot read that.
  format: "" | "mdbox" | "both";
}
export interface MailMoveLook {
  domain: string;
  source_host: string;
  source_user: string;
  mailboxes: OldMailbox[];
  others: { domain: string; mailboxes: number }[];
  account_bytes: number;
  passwords_unread: boolean;
}

// ---- Reading the server's answer ----------------------------------------------

type ObjectValue = Record<string, unknown>;
const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
const text = (v: unknown, max = 253): v is string => typeof v === "string" && v.length <= max;
const whole = (v: unknown): v is number => Number.isSafeInteger(v) && (v as number) >= 0;
const one = <T extends string>(v: unknown, of: readonly T[]): v is T => (of as readonly unknown[]).includes(v);

function list<T>(v: unknown, max: number, read: (item: ObjectValue) => T | undefined): T[] | undefined {
  if (!Array.isArray(v) || v.length > max) return undefined;
  const out: T[] = [];
  for (const item of v) {
    const parsed = object(item) ? read(item) : undefined;
    if (parsed === undefined) return undefined;
    out.push(parsed);
  }
  return out;
}

export function parseMailMove(v: unknown): MailMove | undefined {
  if (!object(v) || !text(v.account_id, 32) || !/^[a-f0-9]{32}$/.test(v.account_id) || !whole(v.revision) || !text(v.domain) || typeof v.offered !== "boolean") return undefined;
  const host = v.source_host ?? "";
  const mailboxes = list(v.mailboxes, 1000, (m): MovedMailbox | undefined => {
    const problem = m.problem ?? "", again = m.again ?? false;
    return text(m.name, 64) && m.name !== "" && one(m.state, ["making", "ready", "needs_password"]) && one(m.password, ["old", "new"]) && one(problem, ["", "interrupted", "hash_refused"]) && typeof again === "boolean"
      ? { name: m.name, state: m.state, password: m.password, problem, again } : undefined;
  });
  return text(host) && mailboxes ? { account_id: v.account_id, revision: v.revision, domain: v.domain, offered: v.offered, source_host: host, mailboxes } : undefined;
}

export function parseMailMoveLook(v: unknown): MailMoveLook | undefined {
  if (!object(v) || !text(v.domain) || !text(v.source_host) || !text(v.source_user, 64) || !whole(v.account_bytes) || typeof v.passwords_unread !== "boolean") return undefined;
  const mailboxes = list(v.mailboxes, 5000, (m): OldMailbox | undefined => {
    const format = m.format ?? "", suspended = m.suspended ?? false;
    return text(m.name, 64) && m.name !== "" && one(m.status, ["free", "unfinished", "moved", "mailbox", "forwarder", "name"]) && whole(m.used_bytes) && whole(m.quota_bytes) && whole(m.size_mb)
      && one(m.password, ["old", "new"]) && typeof suspended === "boolean" && one(format, ["", "mdbox", "both"])
      ? { name: m.name, status: m.status, used_bytes: m.used_bytes, quota_bytes: m.quota_bytes, size_mb: m.size_mb, password: m.password, suspended, format } : undefined;
  });
  const others = list(v.others ?? [], 5000, (o) => text(o.domain) && o.domain !== "" && whole(o.mailboxes) ? { domain: o.domain, mailboxes: o.mailboxes } : undefined);
  return mailboxes && others ? { domain: v.domain, source_host: v.source_host, source_user: v.source_user, mailboxes, others, account_bytes: v.account_bytes, passwords_unread: v.passwords_unread } : undefined;
}

// ---- Asking the server --------------------------------------------------------

export const mailMoveFailed = {
  read: "The mailboxes from the old server could not be loaded.",
  look: "The old server's mailboxes could not be listed.",
  bring: "Not every mailbox was made.",
} as const;

const readTimeoutMs = 30000;
// The server reads the old one for up to two minutes, and gives a batch of
// mailboxes seven in all (internal/hostaccounts/mailmove.go).
const lookTimeoutMs = 3 * 60 * 1000;
const bringTimeoutMs = 8 * 60 * 1000;

const route = (accountId: string) => `/api/v1/websites/sites/${accountId}/email/move`;
const unexpected = (what: string, where: string, code = "") =>
  new WordPressApiError(0, what, "The server's answer was not in the form the panel expects.", "Reload the page. If it happens again, the panel and the server may be different versions.", `${where}: response did not match the email move contract`, code ? { code } : {});

// Its error carries the whole problem, as the page's reads want it
// (websites/state.ts, useRead).
export async function getMailMove(accountId: string, options: { signal?: AbortSignal } = {}): Promise<MailMove> {
  const url = route(accountId);
  try {
    const move = parseMailMove(await request("move", url, { timeoutMs: readTimeoutMs, signal: options.signal, what: mailMoveFailed.read }));
    if (!move || move.account_id !== accountId) throw unexpected(mailMoveFailed.read, `GET ${url}`);
    return move;
  } catch (error) {
    throw Object.assign(new Error(mailMoveFailed.read), mailMoveProblem(error, mailMoveFailed.read));
  }
}

// migration is the open connection to the old server (migration-api.ts,
// MigrationSource.id).
export async function lookMailMove(accountId: string, revision: number, migration: string): Promise<MailMoveLook> {
  const csrf = await csrfToken();
  const url = `${route(accountId)}/look`;
  const look = parseMailMoveLook(await request("move", url, { method: "POST", body: { expected_revision: revision, migration }, csrf, timeoutMs: lookTimeoutMs, what: mailMoveFailed.look }));
  if (!look) throw unexpected(mailMoveFailed.look, `POST ${url}`);
  return look;
}

// One mailbox to make. new_password goes with "new" alone.
export interface BringMailbox { name: string; size_mb: number; password: "old" | "new"; new_password?: string }

export async function bringMailboxes(accountId: string, revision: number, migration: string, mailboxes: BringMailbox[]): Promise<MailMove> {
  const csrf = await csrfToken();
  const url = `${route(accountId)}/mailboxes`;
  let value: unknown;
  try {
    value = await request("move", url, { method: "POST", body: { expected_revision: revision, migration, mailboxes }, csrf, timeoutMs: bringTimeoutMs, what: mailMoveFailed.bring });
  } catch (error) {
    // No answer is not a no: some of them may be here.
    if (error instanceof WordPressApiError && error.status === 0) throw new WordPressApiError(0, mailMoveFailed.bring, "The server's answer did not arrive, so the panel cannot tell which mailboxes were made.", "Look at the list of mailboxes, then bring the ones that are missing.", error.technical, { code: "stopped" });
    throw error;
  }
  const move = parseMailMove(value);
  if (!move || move.account_id !== accountId) throw unexpected(mailMoveFailed.bring, `POST ${url}`, "stopped");
  return move;
}

// What went wrong, for the card to show. code is the server's word for the
// refusals it acts on: ended (connect again), changed (look again), stopped
// (some mailboxes may be here: read them again). A connection the server no
// longer knows has ended too.
export type MailMoveCode = "" | "ended" | "changed" | "stopped";
export interface MailMoveProblem { what: string; why: string; next: string; technical: string; status: number; code: MailMoveCode }
export function mailMoveProblem(error: unknown, what: string): MailMoveProblem {
  if (!(error instanceof WordPressApiError)) return { what, why: "Something unexpected went wrong in the panel.", next: "Reload the page and try again.", technical: error instanceof Error ? error.name : "unknown error", status: 0, code: "" };
  const code = one(error.problem.code, ["ended", "changed", "stopped"] as const) ? error.problem.code : "";
  return { what, why: error.detail, next: error.status === 401 ? "Sign in again, then open this page again." : error.next, technical: error.technical, status: error.status, code };
}

// ---- What a person ticks --------------------------------------------------------

// The choice for one address: whether it comes along, its size here, and the
// new password typed for it, if any, which lives only on this page until it
// is sent.
export interface Choice { ticked: boolean; size_mb: number; password: string }
export type Choices = Record<string, Choice>;

export const canBring = (box: OldMailbox) => box.status === "free" || box.status === "unfinished";
export const toBring = (look: MailMoveLook) => look.mailboxes.filter(canBring);

// The choice for every mailbox that can be brought: what the person chose
// (own), or else the size proposed, and a tick when the old password can
// come along. A password typed for a mailbox whose old one can come along
// after all, as another look found, is dropped.
export function choicesOf(look: MailMoveLook, own: Choices): Choices {
  const choices: Choices = {};
  for (const box of toBring(look)) {
    const kept = Object.hasOwn(own, box.name) ? own[box.name] : undefined;
    choices[box.name] = kept ? { ...kept, password: box.password === "new" ? kept.password : "" } : { ticked: box.password === "old", size_mb: box.size_mb, password: "" };
  }
  return choices;
}

// The look as things are here now: a mailbox may have been brought, made or
// deleted since. made is the record of those that were brought, email the
// page's own read.
export function lookNow(look: MailMoveLook, email: Pick<WebsiteEmail, "mailboxes" | "forwarders">, made: readonly MovedMailbox[]): MailMoveLook {
  const brought = new Map(made.map((m) => [m.name, m]));
  const mailboxes = new Set(email.mailboxes.map((m) => m.name)), forwarders = new Set(email.forwarders.map((f) => f.name));
  const status = (box: OldMailbox): OldStatus => {
    const m = brought.get(box.name);
    if (box.status === "name") return "name";
    if (m?.state === "ready") return "moved";
    if (m?.again) return "unfinished";
    return m || mailboxes.has(box.name) ? "mailbox" : forwarders.has(box.name) ? "forwarder" : "free";
  };
  return { ...look, mailboxes: look.mailboxes.map((box) => ({ ...box, status: status(box) })) };
}

export const ticked = (look: MailMoveLook, choices: Choices) => toBring(look).filter((box) => choices[box.name]?.ticked);

// Why the ticked mailboxes cannot be made as they are: no_password names
// those that still need one; problem is about all of them together.
// allowance: a larger one would help. size writes a number of MiB.
export interface ChoiceCheck { no_password: string[]; problem: string; allowance: boolean }
export function checkChoices(email: Pick<WebsiteEmail, "mailboxes" | "allowance_mb">, look: MailMoveLook, choices: Choices, size: (mb: number) => string): ChoiceCheck {
  const chosen = ticked(look, choices);
  const names = new Set(chosen.map((box) => box.name));
  // One that is brought again is here already, and gets the size chosen now.
  const stay = email.mailboxes.filter((m) => !names.has(m.name));
  const need = givenMb(stay) + chosen.reduce((sum, box) => sum + choices[box.name].size_mb, 0);
  const no_password = chosen.filter((box) => box.password === "new" && !choices[box.name].password).map((box) => box.name);
  if (chosen.length === 0) return { no_password, problem: "Tick at least one mailbox.", allowance: false };
  if (stay.length + chosen.length > maxMailboxes) return { no_password, problem: `A website may have at most ${maxMailboxes} mailboxes, and with these it would have ${stay.length + chosen.length}. Tick fewer.`, allowance: false };
  if (need > email.allowance_mb) return { no_password, problem: `${stay.length > 0 ? "With these, the mailboxes" : "The mailboxes"} need ${size(need)} and this website may use ${size(email.allowance_mb)}. Raise the email allowance, or make some smaller.`, allowance: true };
  return { no_password, problem: "", allowance: false };
}

// What is sent, at most batchSize mailboxes at a time (the server takes 20),
// so that a person sees them arrive.
const batchSize = 10;
export function batches(look: MailMoveLook, choices: Choices): BringMailbox[][] {
  const all = ticked(look, choices).map((box): BringMailbox => {
    const choice = choices[box.name];
    return box.password === "old" ? { name: box.name, size_mb: choice.size_mb, password: "old" } : { name: box.name, size_mb: choice.size_mb, password: "new", new_password: choice.password };
  });
  const out: BringMailbox[][] = [];
  for (let i = 0; i < all.length; i += batchSize) out.push(all.slice(i, i + batchSize));
  return out;
}

// ---- Words ----------------------------------------------------------------------

const mailboxesWord = (n: number) => `${n} mailbox${n === 1 ? "" : "es"}`;

// The heading over the mailboxes that were brought, or "" when there is none
// yet that a person can sign in to.
export function madeWords(mailboxes: readonly MovedMailbox[]): string {
  const ready = mailboxes.filter((m) => m.state === "ready"), old = ready.filter((m) => m.password === "old").length, fresh = ready.length - old;
  if (ready.length === 0) return "";
  const here = `${mailboxesWord(ready.length)} ${ready.length === 1 ? "is" : "are"} here`;
  if (fresh === 0) return `${here}, with ${old === 1 ? "its old password" : "their old passwords"}`;
  if (old === 0) return `${here}, with ${fresh === 1 ? "a new password" : "new passwords"}`;
  return `${here}: ${old} with ${old === 1 ? "its old password" : "their old passwords"}, ${fresh} with a new one`;
}

// Why a mailbox that was brought is not ready, and what to do. connected: the
// card lists the old server's mailboxes below, this one among them.
export function unfinishedWords(m: MovedMailbox, connected = false): string {
  if (m.state === "making") return "The server is making it, or was stopped while it did. Reload the page in a minute.";
  const why = m.problem === "hash_refused" ? "The mail server did not take its old password, so nobody can sign in to it." : "Making it was cut off, so it has no password that anyone knows.";
  return `${why} Set a password for it in the list above, or ${!m.again ? "delete it there and bring it again" : connected ? "bring it again below" : "connect to the old server and bring it again"}.`;
}

// Why an address of the old server cannot be brought, or "" when it can be or
// was.
export function staysWords(box: OldMailbox): string {
  switch (box.status) {
    case "mailbox": return "exists here already. Its mail is not touched.";
    case "forwarder": return "is a forwarder here. To bring the mailbox, delete the forwarder, then press Look again.";
    case "name": return "has a name this server does not take: letters, digits, dots, hyphens and underscores only, with a letter or digit first and last.";
  }
  return "";
}

// What to know about one address before it is ticked. unread: no password
// can come along, which is said once for all of them.
export function boxNotes(box: OldMailbox, size_mb: number, unread: boolean): string[] {
  const notes: string[] = [];
  if (box.status === "unfinished") notes.push("It is here, but making it was cut off before it had its password. Bring it again.");
  if (box.password === "new" && box.suspended) notes.push("Sign-in to it is suspended on the old server, so its old password cannot come along.");
  else if (box.password === "new" && !unread) notes.push("Its old password is in a form that cannot come along.");
  if (box.used_bytes > size_mb * 1024 * 1024) notes.push("It holds more on the old server than it may hold here.");
  return notes;
}

// The mailboxes whose mail the old server keeps in a form Sifruno cannot
// read, by form.
export function unreadableMail(look: MailMoveLook, format: "mdbox" | "both"): string[] {
  return toBring(look).filter((box) => box.format === format).map((box) => address(box.name, look.domain));
}

// "4 addresses of shop2.test stay on the old server. ..."
export const othersWords = (other: { domain: string; mailboxes: number }) =>
  `${other.mailboxes === 1 ? "1 address" : `${other.mailboxes} addresses`} of ${other.domain} ${other.mailboxes === 1 ? "stays" : "stay"} on the old server. To bring ${other.mailboxes === 1 ? "it" : "them"}, first add ${other.domain} as a website here, then open its Email page.`;

// What closing the connection did with its key.
export const disconnectedWords = (result: { removed_from_source: boolean; detail: string }) => result.removed_from_source
  ? "Disconnected. The old server no longer accepts Sifruno's key, and this server deleted its copy."
  : `Disconnected. This server deleted its key. ${result.detail}`.trim();
