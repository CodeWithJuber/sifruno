// Client and words of the card "Bring mailboxes from the old server"
// (email/MailMoveCard.tsx): GET and POST
// /api/v1/websites/sites/{account_id}/email/move
// (internal/api/website_email_move.go). An admin connects to the old cPanel
// server as for a move (migration-api.ts), looks which mailboxes it has and
// makes the ticked ones here with their old passwords. The passwords
// themselves never reach this page, scrambled or not; a new one that a
// person types is sent once and is in no message this module makes.

import { formatDateTime, formatNumber } from "./format";
import { preferredHostKey } from "./migration-api";
import type { MigrationSource } from "./migration-api";
import { address, givenMb, maxMailboxes } from "./website-email-api";
import type { WebsiteEmail } from "./website-email-api";
import { csrfToken, request, WordPressApiError } from "./wordpress-api";

// A mailbox that was brought. ready: it has its password, the old one or a
// new one. needs_password: it was not finished, and the server cannot tell
// which password it has; again says that it may be brought once more. making:
// the server is at it.
// copy: how far its old mail is, when that was ever copied (mail-copy.ts).
// copy_until: when Sifruno's key for copying into it ends, "" when that is not
// known. finish: its move was ended (mail-finish.ts); begun: that did not get
// to the end, and nothing can be copied any more.
export interface MovedMailbox { name: string; state: "making" | "ready" | "needs_password"; password: "old" | "new"; problem: "" | "interrupted" | "hash_refused"; again: boolean; copy?: MailCopy; copy_until: string; finish: "" | "begun" | "done" }
// found messages the old server listed last: copied are here, not_copied
// cannot be, the rest is still to come. All are 0 until its list was read.
// doubled: at most so many may be here twice. problem goes with stopped.
// up_to: all mail that had arrived on the old server before it is here or was
// counted in not_copied; "" until a copy got to the end. added: how many
// messages the last copy brought; it says nothing while up_to is "". later: a
// copy got to the end before that one, so these are new since then. Without it
// they are the first copy's, or an older account service did not say.
// from_file: the mail that is here came from a backup file and not from the old
// server, the last time that a copy got to the end; up_to is as the last one
// from there left it. newest: the date of the newest message that the file has
// of this mailbox, "" when it has none. What came to the old server later is not
// in it, and that stays so while another copy is on or did not get to the end:
// what that one is from says last_from_file, and the numbers are its own.
export interface MailCopy { state: "running" | "paused" | "stopped" | "done"; problem: string; found: number; copied: number; not_copied: number; doubled: number; added: number; later: boolean; up_to: string; from_file: boolean; newest: string; last_from_file: boolean; changed_at: string }
// The copy that is on, or waits: the mailboxes still to copy, the next one
// first. waiting "": it is at the first one, or about to be. With stopping,
// problem says that the account service has not confirmed the stop.
export interface CopyJob { mailboxes: string[]; waiting: "" | "turn" | "connection" | "suspended" | "retry"; problem: string; retry_at: string; stopping: boolean }
export interface MailMove {
  account_id: string;
  revision: number;
  domain: string;
  // The website came from a cPanel server, or mailboxes did.
  offered: boolean;
  source_host: string;
  mailboxes: MovedMailbox[];
  copy?: CopyJob;
}

// An address of the old server. free, and unfinished (it is here, but was not
// finished), can be brought; the others are here already or cannot be.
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
  // Why an unfinished one is not finished.
  problem: MovedMailbox["problem"];
  suspended: boolean;
  // How the old server keeps its mail, when Sifruno cannot read that.
  format: "" | "mdbox" | "both";
  // How many of its messages a backup file only names: their text is in a part
  // of the file that Sifruno does not read.
  missing: number;
}
export interface MailMoveLook {
  domain: string;
  source_host: string;
  source_user: string;
  mailboxes: OldMailbox[];
  others: { domain: string; mailboxes: number }[];
  account_bytes: number;
  passwords_unread: boolean;
  // Missing when this server's Sifruno is older than it.
  forwarding?: OldForwarding;
  // Set when the look was into a backup file, which then has all this, and not
  // the old server.
  file?: { newest: string; left_out: number };
}

// Where the mail of the domain's other addresses goes on the old server
// (old-forwards.ts has what is said of it). to: the addresses the mail reaches
// in the end, at most ten. why: what it is that cannot come along, "" when
// the same can be made here; to are only some of the addresses then.
export const oldWhys = ["program", "file", "user", "fail", "blackhole", "defer", "include", "unknown", "name", "circle", "many", "address", "domain"] as const;
export type OldWhy = "" | (typeof oldWhys)[number];
export interface OldForwarder { name: string; to: string[]; why: OldWhy }
// Mail to addresses that do not exist. name: the mailbox of the domain that
// gets it. none: the old server refuses it.
export interface OldDefault { none: boolean; name: string; to: string[]; why: OldWhy }
export const oldParts = ["forwarders", "default", "domain", "autoresponders", "lists"] as const;
// unread: the parts the old server did not show, so that nobody knows whether
// there are any. domain_to: the domain that gets mail to addresses that do
// not exist, instead of the default address.
export interface OldForwarding { unread: (typeof oldParts)[number][]; forwarders: OldForwarder[]; default?: OldDefault; domain_to: string; autoresponders: string[]; lists: string[] }

// ---- Reading the server's answer ----------------------------------------------

type ObjectValue = Record<string, unknown>;
export const object = (v: unknown): v is ObjectValue => typeof v === "object" && v !== null && !Array.isArray(v);
export const text = (v: unknown, max = 253): v is string => typeof v === "string" && v.length <= max;
export const whole = (v: unknown): v is number => Number.isSafeInteger(v) && (v as number) >= 0;
const one = <T extends string>(v: unknown, of: readonly T[]): v is T => (of as readonly unknown[]).includes(v);

export function list<T>(v: unknown, max: number, read: (item: ObjectValue) => T | undefined): T[] | undefined {
  if (!Array.isArray(v) || v.length > max) return undefined;
  const out: T[] = [];
  for (const item of v) {
    const parsed = object(item) ? read(item) : undefined;
    if (parsed === undefined) return undefined;
    out.push(parsed);
  }
  return out;
}

const reason = (v: unknown): v is string => v === "" || text(v, 40) && /^[a-z][a-z_]*$/.test(v);

// That the numbers add up is not asked: one that is late must not take the
// card and its Stop away. What is left is never shown below 0 (mail-copy.ts).
function parseMailCopy(v: unknown): MailCopy | undefined {
  if (!object(v)) return undefined;
  const { state, found, copied, not_copied, changed_at } = v, problem = v.problem ?? "", doubled = v.doubled ?? 0, added = v.added ?? 0, later = v.later ?? false, up_to = v.up_to ?? "", from_file = v.from_file ?? false, newest = v.newest ?? "", last_from_file = v.last_from_file ?? false;
  return one(state, ["running", "paused", "stopped", "done"]) && reason(problem) && whole(found) && whole(copied) && whole(not_copied) && whole(doubled) && whole(added) && typeof later === "boolean" && text(up_to, 40) && typeof from_file === "boolean" && text(newest, 40) && typeof last_from_file === "boolean" && text(changed_at, 40)
    ? { state, problem, found, copied, not_copied, doubled, added, later, up_to, from_file, newest, last_from_file, changed_at } : undefined;
}

// A Stop for a copy that the panel does not know of names no mailbox.
function parseCopyJob(v: unknown): CopyJob | undefined {
  if (!object(v) || !Array.isArray(v.mailboxes) || v.mailboxes.length === 0 && v.stopping !== true || v.mailboxes.length > 1000 || !v.mailboxes.every((name) => text(name, 64) && name !== "")) return undefined;
  const waiting = v.waiting ?? "", problem = v.problem ?? "", retry_at = v.retry_at ?? "", stopping = v.stopping ?? false;
  return one(waiting, ["", "turn", "connection", "suspended", "retry"]) && reason(problem) && text(retry_at, 40) && typeof stopping === "boolean"
    ? { mailboxes: v.mailboxes as string[], waiting, problem, retry_at, stopping } : undefined;
}

export function parseMailMove(v: unknown): MailMove | undefined {
  if (!object(v) || !text(v.account_id, 32) || !/^[a-f0-9]{32}$/.test(v.account_id) || !whole(v.revision) || !text(v.domain) || typeof v.offered !== "boolean") return undefined;
  const host = v.source_host ?? "";
  const mailboxes = list(v.mailboxes, 1000, (m): MovedMailbox | undefined => {
    const problem = m.problem ?? "", again = m.again ?? false, copy_until = m.copy_until ?? "", finish = m.finish ?? "", copy = parseMailCopy(m.copy);
    if (m.copy !== undefined && !copy) return undefined;
    return text(m.name, 64) && m.name !== "" && one(m.state, ["making", "ready", "needs_password"]) && one(m.password, ["old", "new"]) && one(problem, ["", "interrupted", "hash_refused"]) && typeof again === "boolean" && text(copy_until, 40) && one(finish, ["", "begun", "done"])
      ? { name: m.name, state: m.state, password: m.password, problem, again, copy_until, finish, ...(copy && { copy }) } : undefined;
  });
  let copy = parseCopyJob(v.copy);
  if (v.copy !== undefined && !copy) return undefined;
  // After its restart the panel finds the account service busy with the very
  // copy it asks for, and waits: for the page that copy just goes on.
  if (copy?.waiting === "retry" && copy.problem === "busy" && !copy.stopping && mailboxes?.some((m) => m.copy?.state === "running")) copy = { ...copy, waiting: "", problem: "", retry_at: "" };
  return text(host) && mailboxes ? { account_id: v.account_id, revision: v.revision, domain: v.domain, offered: v.offered, source_host: host, mailboxes, ...(copy && { copy }) } : undefined;
}

// What it cannot make out counts as not read, and leaves the mailboxes alone.
// The server's own status of each is not used: the page's list is newer.
function parseForwarding(v: unknown): OldForwarding {
  const names = (of: unknown, max: number, limit: number): string[] | undefined => Array.isArray(of) && of.length <= max && of.every((name) => text(name, limit) && name !== "") ? of as string[] : undefined;
  const kind = (why: unknown): OldWhy | undefined => why === undefined ? "" : one(why, oldWhys) ? why : reason(why) ? "unknown" : undefined;
  const forwarding = object(v) ? ((): OldForwarding | undefined => {
    const unread = Array.isArray(v.unread) && v.unread.every((part) => one(part, oldParts)) ? v.unread as OldForwarding["unread"] : undefined;
    const forwarders = list(v.forwarders, 1000, (f): OldForwarder | undefined => {
      const to = names(f.to, 10, 254), why = kind(f.why);
      return text(f.name, 254) && f.name !== "" && to && why !== undefined && (to.length > 0 || why !== "") ? { name: f.name, to, why } : undefined;
    });
    const autoresponders = names(v.autoresponders, 1000, 254), lists = names(v.lists, 1000, 254), domain_to = v.domain_to ?? "";
    if (!unread || !forwarders || !autoresponders || !lists || !text(domain_to) || object(v.default) === unread.includes("default")) return undefined;
    if (!object(v.default)) return { unread, forwarders, domain_to, autoresponders, lists };
    const d = v.default, name = d.name ?? "", to = names(d.to, 10, 254), why = kind(d.why), none = d.status === "none";
    return text(name, 64) && to && why !== undefined && (none || name !== "" || why !== "") ? { unread, forwarders, default: { none, name, to, why }, domain_to, autoresponders, lists } : undefined;
  })() : undefined;
  return forwarding ?? { unread: [...oldParts], forwarders: [], domain_to: "", autoresponders: [], lists: [] };
}

export function parseMailMoveLook(v: unknown): MailMoveLook | undefined {
  if (!object(v) || !text(v.domain) || !text(v.source_host) || !text(v.source_user, 64) || !whole(v.account_bytes) || typeof v.passwords_unread !== "boolean") return undefined;
  const mailboxes = list(v.mailboxes, 5000, (m): OldMailbox | undefined => {
    const format = m.format ?? "", suspended = m.suspended ?? false, problem = m.problem ?? "", missing = m.missing ?? 0;
    return text(m.name, 64) && m.name !== "" && one(m.status, ["free", "unfinished", "moved", "mailbox", "forwarder", "name"]) && whole(m.used_bytes) && whole(m.quota_bytes) && whole(m.size_mb)
      && one(m.password, ["old", "new"]) && one(problem, ["", "interrupted", "hash_refused"]) && typeof suspended === "boolean" && one(format, ["", "mdbox", "both"]) && whole(missing)
      ? { name: m.name, status: m.status, used_bytes: m.used_bytes, quota_bytes: m.quota_bytes, size_mb: m.size_mb, password: m.password, problem, suspended, format, missing } : undefined;
  });
  const others = list(v.others ?? [], 5000, (o) => text(o.domain) && o.domain !== "" && whole(o.mailboxes) ? { domain: o.domain, mailboxes: o.mailboxes } : undefined);
  const from = object(v.file) ? v.file : undefined, newest = from?.newest ?? "", left_out = from?.left_out ?? 0;
  if (!text(newest, 40) || !whole(left_out)) return undefined;
  return mailboxes && others ? { ...(from && { file: { newest, left_out } }), domain: v.domain, source_host: v.source_host, source_user: v.source_user, mailboxes, others, account_bytes: v.account_bytes, passwords_unread: v.passwords_unread, ...(v.forwarding !== undefined && { forwarding: parseForwarding(v.forwarding) }) } : undefined;
}

// ---- Asking the server --------------------------------------------------------

export const mailMoveFailed = {
  read: "The mailboxes from the old server could not be loaded.",
  look: "The old server's mailboxes could not be listed.",
  bring: "Not every mailbox was made.",
} as const;

// A read that ends before the server's answer loses nothing.
const readTimeoutMs = 30000;
// The server reads the old one for up to two minutes, and gives a batch of
// mailboxes seven in all (internal/hostaccounts/mailmove.go). Before that it
// asks WHM, for a connection made with the WHM login: two minutes for a look,
// one and a half to bring (internal/whmsource/mail.go).
const lookTimeoutMs = 5 * 60 * 1000;
const bringTimeoutMs = 10 * 60 * 1000;

export const moveRoute = (accountId: string) => `/api/v1/websites/sites/${accountId}/email/move`;
export const unexpected = (what: string, where: string, code = "") =>
  new WordPressApiError(0, what, "The server's answer was not in the form the panel expects.", "Reload the page. If it happens again, the panel and the server may be different versions.", `${where}: response did not match the email move contract`, code ? { code } : {});

// Its error carries the whole problem, as the page's reads want it
// (websites/state.ts, useRead).
export async function getMailMove(accountId: string, options: { signal?: AbortSignal } = {}): Promise<MailMove> {
  const url = moveRoute(accountId);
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
  const url = `${moveRoute(accountId)}/look`;
  const look = parseMailMoveLook(await request("move", url, { method: "POST", body: { expected_revision: revision, migration }, csrf, timeoutMs: lookTimeoutMs, what: mailMoveFailed.look }));
  if (!look) throw unexpected(mailMoveFailed.look, `POST ${url}`);
  return look;
}

// One mailbox to make. new_password goes with "new" alone.
export interface BringMailbox { name: string; size_mb: number; password: "old" | "new"; new_password?: string }

export async function bringMailboxes(accountId: string, revision: number, migration: string, mailboxes: BringMailbox[]): Promise<MailMove> {
  const csrf = await csrfToken();
  const url = `${moveRoute(accountId)}/mailboxes`;
  let value: unknown;
  try {
    value = await request("move", url, { method: "POST", body: { expected_revision: revision, migration, mailboxes }, csrf, timeoutMs: bringTimeoutMs, what: mailMoveFailed.bring });
  } catch (error) {
    // No answer is not a no: some of them may be here. Nor is one that is not
    // this server's own, which names a next step: a proxy's, or a crash's.
    if (error instanceof WordPressApiError && (error.status === 0 || error.status >= 500 && typeof error.problem.next !== "string")) throw new WordPressApiError(0, mailMoveFailed.bring, "The server's answer did not arrive, so the panel cannot tell which mailboxes were made.", "Look at the list of mailboxes, then bring the ones that are missing.", error.technical, { code: "stopped" });
    throw error;
  }
  const move = parseMailMove(value);
  if (!move || move.account_id !== accountId) throw unexpected(mailMoveFailed.bring, `POST ${url}`, "stopped");
  return move;
}

// What went wrong, for the card to show. code is the server's word for the
// refusals it acts on: ended (connect again), signed_out (sign in to WHM again;
// the connection still copies mail), changed (look again), stopped (some of it
// may be done: read the record again), copying (old mail is being copied: stop
// that first). A connection the server no longer knows has ended too.
export type MailMoveCode = "" | "ended" | "signed_out" | "changed" | "stopped" | "copying";
export interface MailMoveProblem { what: string; why: string; next: string; technical: string; status: number; code: MailMoveCode }
export function mailMoveProblem(error: unknown, what: string): MailMoveProblem {
  if (!(error instanceof WordPressApiError)) return { what, why: "Something unexpected went wrong in the panel.", next: "Reload the page and try again.", technical: error instanceof Error ? error.name : "unknown error", status: 0, code: "" };
  const code = one(error.problem.code, ["ended", "signed_out", "changed", "stopped", "copying"] as const) ? error.problem.code : "";
  return { what, why: error.detail, next: error.status === 401 ? "Sign in again, then open this page again." : error.next, technical: error.technical, status: error.status, code };
}

// notMade is a refusal while mailboxes were being made, with what it left: done
// of total are here from the requests before it. After "stopped" some of the
// refused request's own may be here too, and the server's words say so.
export function notMade(problem: MailMoveProblem, done: number, total: number): MailMoveProblem {
  if (problem.code === "stopped") return problem;
  const left = done === 0 ? "No mailbox was made." : `${done} of ${total} mailboxes ${done === 1 ? "is" : "are"} here, and the others were not made.`;
  return { ...problem, why: `${problem.why} ${left}` };
}

// The words for an upload of a backup file without its good end. all: all of the
// file had been sent, so without the server's word on it nobody knows whether it
// took the file. Its id is in the answer alone, so what it unpacked then is a
// connection that no page can end.
const leftUnpacked = "What the server unpacked all the same is deleted after 24 hours.";
export function uploadProblem(problem: MailMoveProblem, all: boolean): MailMoveProblem {
  const unknown = "This page cannot tell whether the server took the backup file.";
  if (problem.code === "stopped") return { ...problem, what: unknown };
  return all && [0, 502, 504].includes(problem.status)
    ? { ...problem, what: unknown, why: "All of the file was sent, and no answer of the server says what became of it.", next: `Check that this computer is online, then press Upload again. ${leftUnpacked}` }
    : { ...problem, what: "The backup file was not taken." };
}
export const uploadStopped = (all: boolean): string => all ? `The upload was stopped after all of the file had been sent. ${leftUnpacked}` : "The upload was stopped. Nothing of the file was kept.";

// ---- The connection to the old server ------------------------------------------

// Where the card is. signedOut: the panel has the WHM login of this connection
// no longer, until a look shows that it is back. The line to run on the old
// server stays in sight until a look got through: that is what a first one most
// often fails for.
export type MailMoveStage = "closed" | "connect" | "sign_in" | "confirm" | "looking" | "choose";
export function stageOf({ source, asked, signedOut, looked, looking }: { source: boolean; asked: boolean; signedOut: boolean; looked: boolean; looking: boolean }): MailMoveStage {
  if (!source) return asked ? "connect" : "closed";
  if (looking) return looked ? "choose" : "looking";
  return signedOut ? "sign_in" : looked ? "choose" : "confirm";
}

// What to press before mail is copied again of a mailbox that was not found on
// the old server. Over SSH every copy asks whose the domain is. With the WHM
// login only a look does, and signing in again ends in one.
export type LookFirst = "look" | "sign_in" | undefined;
export const lookFirst = (via: MigrationSource["via"] | undefined, { looked, signedOut }: { looked: boolean; signedOut: boolean }): LookFirst =>
  via !== "whm" ? undefined : signedOut ? "sign_in" : looked ? "look" : undefined;

// The connection that old mail can come over: one that a look got through.
// Without the WHM login nobody can look, and mail comes over SSH all the same.
export const copyOver = (source: string | undefined, { looked, signedOut }: { looked: boolean; signedOut: boolean }) => looked || signedOut ? source : undefined;

// Whether a look can be made at once, without a key to confirm.
export const canLook = (source: Pick<MigrationSource, "pinned_fingerprint" | "via">) => source.pinned_fingerprint !== "" || source.via === "mail_file";

// The key that is confirmed already, or else the one to confirm with one
// button: with the WHM login nobody has to look for it on the old server.
export const keyToConfirm = (source: MigrationSource) => source.pinned_fingerprint || (source.via === "whm" ? preferredHostKey(source.host_keys)?.fingerprint ?? "" : "");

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

// What the page had read when a look was made: its own list and the record.
export interface Seen { look: MailMoveLook; email: WebsiteEmail; record: MailMove | undefined }

// The look as it is to be shown. It was made after what the page had read by
// then, so it stands until one of the two is read again.
export const lookOf = (seen: Seen, email: WebsiteEmail, record: MailMove | undefined): MailMoveLook =>
  seen.email === email && seen.record === record ? seen.look : lookNow(seen.look, email, record?.mailboxes ?? []);

// The look as things are here now: a mailbox may have been brought, made or
// deleted since. made is the record of those that were brought, email the
// page's own read. One the mail server did not take the old password of needs
// a new one, as does one that was given a new one before.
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
  return { ...look, mailboxes: look.mailboxes.map((box): OldMailbox => {
    const now = status(box), m = now === "unfinished" ? brought.get(box.name) : undefined;
    return { ...box, status: now, problem: m?.problem ?? "", password: m && (m.problem === "hash_refused" || m.password === "new") ? "new" : box.password };
  }) };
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

export const unfinishedHeading = (n: number) => n === 1 ? "One mailbox is not finished" : `${n} mailboxes are not finished`;

// What a screen reader says once mailboxes were brought.
export function broughtWords(mailboxes: readonly MovedMailbox[]): string {
  const open = mailboxes.filter((m) => m.state !== "ready").length;
  return [madeWords(mailboxes), open > 0 ? unfinishedHeading(open) : ""].filter(Boolean).map((sentence) => `${sentence}.`).join(" ");
}

// Why a mailbox that was brought is not ready, and what to do. connected: the
// card lists the old server's mailboxes below, this one among them.
export function unfinishedWords(m: MovedMailbox, connected = false): string {
  if (m.state === "making") return "The server is making it, or was stopped while it did. Reload the page in a minute.";
  const refused = m.problem === "hash_refused";
  const why = refused ? "The mail server did not take its old password, so nobody can sign in to it." : "It was not finished, and Sifruno cannot tell which password it has.";
  return `${why} Set a password for it in the list above, or ${!m.again ? "delete it there and bring it again" : connected ? "bring it again below" : "connect to the old server and bring it again"}${refused && m.again ? " with a new one" : ""}.`;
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
  const unfinished = box.status === "unfinished";
  if (unfinished) notes.push(box.problem === "hash_refused" ? "It is here, but the mail server did not take its old password. Set a new one, then bring it again."
    : `It is here, but was not finished. ${box.password === "new" ? "Set a new password, then bring" : "Bring"} it again.`);
  if (box.password === "new" && box.suspended) notes.push("Sign-in to it is suspended on the old server, so its old password cannot come along.");
  else if (box.password === "new" && !unread && !unfinished) notes.push("Its old password is in a form that cannot come along.");
  if (box.used_bytes > size_mb * 1024 * 1024) notes.push("It holds more on the old server than it may hold here.");
  if (box.missing > 0) notes.push(`${box.missing === 1 ? "The backup file only names 1 of its messages: the text of it is" : `The backup file only names ${formatNumber(box.missing)} of its messages: their text is`} in a part of the file that Sifruno does not read, such as another domain's mail. A copy from the old server over SSH or with the WHM login brings ${box.missing === 1 ? "it" : "them"}.`);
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

// What a look into a backup file found, before anything is chosen: up to when
// its mail goes, and what was not taken. Without newest there can still be mail:
// in a form that Sifruno cannot read, or with dates that cannot be right.
export function fileWords(file: { newest: string }, mailboxes: readonly OldMailbox[]): string {
  const unread = mailboxes.some((box) => box.format !== ""), some = unread || mailboxes.some((box) => box.used_bytes > 0 || box.missing > 0);
  if (file.newest === "" && !some) return "It has no mail of this domain.";
  return `${file.newest === "" ? "It has mail of this domain, but no date that says up to when." : `The newest message ${unread ? "that Sifruno can read " : ""}in it is from ${formatDateTime(file.newest)}.`} Mail that came to the old server after the backup was made is not in it.`;
}
export const leftOutWords = (n: number): string => n === 0 ? ""
  : `${n === 1 ? "1 entry among its mail was" : `${formatNumber(n)} entries among its mail were`} left out. That happens to links that are no messages of their own, to special files, and to what lies too deep or in a folder whose name no mailbox can have. If a message is missing here, that can be why.`;

// What closing the connection did with its key, or with what was unpacked of a
// backup file (file), which left no key anywhere.
export const disconnectedWords = (result: { removed_from_source: boolean; detail: string }, file = false) => file ? `Disconnected. ${result.detail}`.trim() : result.removed_from_source
  ? "Disconnected. The old server no longer accepts Sifruno's key, and this server deleted its copy."
  : `Disconnected. This server deleted its key. ${result.detail}`.trim();
