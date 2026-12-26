// Client and words of "Copy the old mail", a part of the card "Bring
// mailboxes from the old server" (email/MailCopyPart.tsx): POST
// /api/v1/websites/sites/{account_id}/email/move/copy and .../stop, GET
// .../report/{name} (internal/api/website_email_move_copy.go). The panel
// copies one mailbox after the other by itself (internal/mailmove); the page
// starts and stops that and reads how far it is with the card's record.
//
// The limits, in the order page, panel, account service. Each waits longer
// than the one behind it, so that no answer comes to nobody:
//   start    3 min |                 at most 135 s: three asks of 45 s, it copies nothing itself |
//   stop     3 min | at most 175 s: 40 s for the copy to end, three asks of 45 s around it       | 30 s
//   report   2 min |                 at most 90 s: two asks of 45 s                              |
//   copying  none  | 26 min          | 25 min, of which it copies for 20 min
//   finish   9 min | 7 min, and up to 45 s before it to find the website | 5 min (mail-finish.ts)

import { formatBytes, formatDateTime, formatNumber } from "./format";
import { list, moveRoute, object, parseMailMove, text, unexpected, whole } from "./mail-move";
import type { CopyJob, LookFirst, MailCopy, MailMove, MovedMailbox } from "./mail-move";
import { address } from "./website-email-api";
import { csrfToken, request, WordPressApiError } from "./wordpress-api";

export const copyTimeoutMs = 3 * 60 * 1000;
export const stopTimeoutMs = 3 * 60 * 1000;
export const reportTimeoutMs = 2 * 60 * 1000;

// Each is true whatever came before it.
export const mailCopyFailed = {
  start: "The copy could not be started.",
  goOn: "The copy could not go on.",
  stop: "Something went wrong while stopping the copy.",
  report: "The list could not be loaded.",
} as const;

// ---- Asking the server --------------------------------------------------------

// The record as it is once the copy was asked for, or was stopped. No answer
// is not a no: its error has the code stopped, and the record says what is.
export async function change(accountId: string, action: "copy" | "stop" | "finish", body: object, timeoutMs: number, what: string, lost: string, next: string): Promise<MailMove> {
  const csrf = await csrfToken();
  const url = `${moveRoute(accountId)}/${action}`;
  let value: unknown;
  try {
    value = await request("move", url, { method: "POST", body, csrf, timeoutMs, what });
  } catch (error) {
    if (error instanceof WordPressApiError && (error.status === 0 || error.status >= 500 && typeof error.problem.next !== "string")) throw new WordPressApiError(0, what, lost, next, error.technical, { code: "stopped" });
    throw error;
  }
  const move = parseMailMove(value);
  if (!move || move.account_id !== accountId) throw unexpected(what, `POST ${url}`, "stopped");
  return move;
}

// migration is the open connection to the old server. names join those that
// are still to copy.
export const copyMail = (accountId: string, revision: number, migration: string, mailboxes: string[], what: string = mailCopyFailed.start) =>
  change(accountId, "copy", { expected_revision: revision, migration, mailboxes }, copyTimeoutMs, what,
    "The server's answer did not arrive, so this page cannot tell whether the mail is being copied.", "Reload the page. It then says how far the copy is.");

export const stopMailCopy = (accountId: string) =>
  change(accountId, "stop", {}, stopTimeoutMs, mailCopyFailed.stop,
    "The server's answer did not arrive, so this page cannot tell whether the copy stopped.", "Reload the page. If the copy is still on, press Stop again.");

export interface NotCopied { folder: string; date: string; bytes: number; reason: string }
export interface FolderMoved { folder: string; here: string; reason: string }
// unfetched: how many messages the old server listed and did not hand over.
// They count as not copied, and the lists cannot name them.
export interface CopyReport { name: string; not_copied: NotCopied[]; folders: FolderMoved[]; unfetched: number }

export function parseCopyReport(v: unknown): CopyReport | undefined {
  if (!object(v) || !text(v.name, 64)) return undefined;
  const unfetched = v.unfetched ?? 0;
  if (!whole(unfetched)) return undefined;
  const not_copied = list(v.not_copied, 1000, (m): NotCopied | undefined => {
    const date = m.date ?? "";
    return text(m.folder, 256) && text(date, 40) && whole(m.bytes) && text(m.reason, 40) ? { folder: m.folder, date, bytes: m.bytes, reason: m.reason } : undefined;
  });
  const folders = list(v.folders, 1000, (f): FolderMoved | undefined => text(f.folder, 256) && text(f.here, 256) && text(f.reason, 40) ? { folder: f.folder, here: f.here, reason: f.reason } : undefined);
  return not_copied && folders ? { name: v.name, not_copied, folders, unfetched } : undefined;
}

export async function getCopyReport(accountId: string, name: string, options: { signal?: AbortSignal } = {}): Promise<CopyReport> {
  const url = `${moveRoute(accountId)}/report/${encodeURIComponent(name)}`;
  const report = parseCopyReport(await request("move", url, { timeoutMs: reportTimeoutMs, signal: options.signal, what: mailCopyFailed.report }));
  if (!report || report.name !== name) throw unexpected(mailCopyFailed.report, `GET ${url}`);
  return report;
}

// Reads of the record and the answers of changes, in the order in which they
// were asked for: one that a later one has overtaken is not shown. A
// change's answer overtakes every read that was on its way.
export function inOrder() {
  let begun = 0, shown = 0;
  return {
    begin: () => ++begun,
    take: (n: number) => { if (n <= shown) return false; shown = n; return true; },
    changed: () => { shown = ++begun; },
  };
}

// ---- What is on -----------------------------------------------------------------

export const readyBoxes = (move: Pick<MailMove, "mailboxes">) => move.mailboxes.filter((m) => m.state === "ready");
// Those that old mail can still come to: their move was not ended.
export const openBoxes = (move: Pick<MailMove, "mailboxes">) => readyBoxes(move).filter((m) => m.finish === "");

// Whether a copy over a connection to the old server got to the end once.
const wasReached = (m: MovedMailbox) => m.copy !== undefined && m.copy.up_to !== "";
// All of it that is here came from a backup file, so nothing says up to when
// it has what arrived on the old server. A copy over a connection changes that
// once it got to the end, and not before.
export const fileAlone = (m: MovedMailbox) => m.copy !== undefined && m.copy.from_file && !wasReached(m);
// Whether newer mail comes with a newer backup file, and not from the old server
// itself. unpacked: what is connected is a file; undefined: nothing is, and the
// mail that is here tells. Where the old server was reached once it is the one
// to ask again: it has more than any file.
export const newerIsFile = (move: Pick<MailMove, "mailboxes">, unpacked?: boolean): boolean =>
  !openBoxes(move).some(wasReached) && (unpacked ?? openBoxes(move).some(fileAlone));
// Whether what ended under a copy that waits for a connection was a backup file.
// The mailbox that it cut off says so. undefined: it had begun none then, so
// nothing does.
export function endedFromFile(move: Pick<MailMove, "mailboxes">): boolean | undefined {
  const last = move.mailboxes.reduce<MailCopy | undefined>((last, { copy }) => copy && !(last && Date.parse(last.changed_at) > Date.parse(copy.changed_at)) ? copy : last, undefined);
  return last?.problem === "connection_ended" ? last.last_from_file : undefined;
}

// Whether anything is being copied, or waits to be. A mailbox can still run
// without a copy that is on: after Stop, or while the panel forgot it.
export const copyIsOn = (move: MailMove) => move.copy !== undefined || move.mailboxes.some((m) => m.copy?.state === "running");

// Those that a copy can be asked for: the ones the copy that is on does not
// have.
export const copyable = (move: MailMove) => openBoxes(move).filter((m) => !move.copy?.mailboxes.includes(m.name) && m.copy?.state !== "running");

// Asking for these again leads nowhere.
const final = ["no_key", "both_forms", "too_many", "mailbox_gone"];
// Whether its copy stopped for good before it got to the end.
export const cannotGoOn = (m: MovedMailbox) => m.copy?.state === "stopped" && final.includes(m.copy.problem);

// Whether a mailbox has old mail that can still be copied, as far as the
// record says.
export const toBeCopied = (m: MovedMailbox) => m.finish === "" && m.copy?.state !== "done" && !cannotGoOn(m);

// Ticked, unless a person chose otherwise (own): what is still to be copied.
// While a copy is on nothing is, so that it stays the one thing to see.
export function tickedToCopy(move: MailMove, own: Record<string, boolean>): string[] {
  return copyable(move).filter((m) => Object.hasOwn(own, m.name) ? own[m.name] : !copyIsOn(move) && toBeCopied(m)).map((m) => m.name);
}

// The mailboxes of "Copy new mail": every one that the old server may have
// something new for.
export const toCopyAgain = (move: MailMove): string[] => copyable(move).filter((m) => !cannotGoOn(m)).map((m) => m.name);

export function copyLabel(move: MailMove, names: readonly string[]): string {
  return names.length === 0 || names.length === openBoxes(move).length ? "Copy the mail" : `Copy the mail of ${names.length === 1 ? "1 mailbox" : `${names.length} mailboxes`}`;
}

// What to hand over to a new connection: the copy waits for one, and these of
// its mailboxes are still here.
export function toGoOn(move: MailMove | undefined): string[] {
  if (!move?.copy || move.copy.stopping || move.copy.waiting !== "connection") return [];
  const here = new Set(openBoxes(move).map((m) => m.name));
  return move.copy.mailboxes.filter((name) => here.has(name));
}

// ---- Words ----------------------------------------------------------------------

export const messages = (n: number) => `${formatNumber(n)} message${n === 1 ? "" : "s"}`;
export const sentence = (...parts: string[]) => parts.filter(Boolean).join(" ");
export const and = (names: readonly string[]) => names.length < 2 ? names.join("") : `${names.slice(0, -1).join(", ")} and ${names[names.length - 1]}`;
// Their addresses, at most four things to read.
export function named(boxes: readonly MovedMailbox[], domain: string): string {
  const names = boxes.map((m) => address(m.name, domain));
  return and(names.length > 4 ? [...names.slice(0, 3), `${names.length - 3} more`] : names);
}

// Said before a person starts, and once more when all is here.
export const trashWords = {
  before: "Mail in Trash and Junk is copied too, but this server deletes mail that has been in those two folders for 30 days, counted from its arrival here. What someone wants to keep belongs in another folder.",
  after: "This server deletes mail that has been in Trash or Junk for 30 days, the copied mail too. What someone wants to keep belongs in another folder.",
} as const;

const mailServer = "Check the stalwart service on this server (systemctl status stalwart).";
const accountLog = "The account service's log on this server says more (journalctl -u sifruno-broker).";

// Why a copy stopped, or cannot go on now, and what to do about it. The words
// are the account service's (internal/hostaccounts/mailcopy.go) and the
// runner's (internal/mailmove/runner.go). file: the copy was from a backup file.
// reached: the old server itself gave this mailbox's mail before.
export function copyCause(problem: string, first?: LookFirst, file = false, reached = false): { why: string; next: string } {
  if (file && reached && ["old_mailbox", "mdbox"].includes(problem)) return { why: copyCause(problem, first, file).why, next: "Its mail came from the old server itself before: connect to that again." };
  if (file) switch (problem) {
    case "connection_ended": return { why: "What this server had unpacked of the backup file was deleted in the middle.", next: "Connect with the file again, further down." };
    case "old_mailbox": return { why: "The backup file has no mail folder for this mailbox.", next: "Connect with a backup file that has it." };
    case "mdbox": return { why: "Its mail in the backup file is in a form Sifruno cannot read (mdbox).", next: "In WHM on the old server, open Mailbox Conversion and convert the account to maildir. Make a new backup after that, and connect with it." };
    case "both_forms": return { why: "The backup file has its mail both as maildir and as mdbox. One of the two is out of date, and nothing says which.", next: "Read its old mail on the old server." };
    case "too_many": return { why: `The backup file has more than ${formatNumber(500000)} messages of it, more than Sifruno copies.`, next: "Copy it with a mail program that has both accounts." };
  }
  switch (problem) {
    case "": case "asked": return { why: "The copy was stopped.", next: "" };
    case "interrupted": return { why: "The account service on this server was restarted in the middle.", next: "" };
    case "connection_ended": return { why: "The connection to the old server ended in the middle.", next: "" };
    case "old_server": return { why: "The old server does not answer, or refused.", next: "Check that it is on, that SSH to it works, and that root there still has Sifruno's key." };
    case "old_mailbox": return { why: "Sifruno found no mail folder for this mailbox on the old server.", next: first
      ? `${first === "look" ? 'Press "Look again" first (next to Disconnect)' : "Sign in to WHM again first, further down"}: the hosting account can have another name there now. Check in cPanel there, too, that the mailbox still exists.`
      : "Check in cPanel there that the mailbox still exists." };
    case "mail_server": return { why: "The mail server here does not answer.", next: mailServer };
    case "mail_refused": return { why: "The mail server here takes no message at all.", next: "Its log on this server says why (journalctl -u stalwart)." };
    case "certificate": return { why: "The mail server's certificate has run out, or is not the one Sifruno knows.", next: "Check the certificate of this server's mail name. Once it is renewed the copy can go on." };
    case "mailbox_full": return { why: "This mailbox is full.", next: "Give it more room in the list above (Change size)." };
    case "no_key": return { why: "Sifruno has no working key any more to add old mail to this mailbox. The key ends 30 days after the mailbox was brought here, and the mail server can refuse it before that.", next: "Copy the rest with a mail program that has both accounts." };
    case "mdbox": return { why: "The old server keeps its mail in a form Sifruno cannot read (mdbox).", next: "In WHM, open Mailbox Conversion and convert the account to maildir." };
    case "both_forms": return { why: "The old server has its mail both as maildir and as mdbox. One of the two is out of date, and nothing says which.", next: "Read its old mail on the old server." };
    case "too_many": return { why: `The old server has more than ${formatNumber(500000)} messages of it, more than Sifruno copies.`, next: "Copy it with a mail program that has both accounts." };
    case "disk_full": return { why: "This server has no room for more mail.", next: "Free some disk space on it (df -h says how much is left)." };
    case "unsaved": return { why: "This server could not write down what it copied.", next: "Check that it has free disk space (df -h)." };
    case "email_off": return { why: "Email was turned off, or the website suspended, in the middle.", next: "" };
    case "busy": return { why: "An earlier copy on this server has not ended yet.", next: accountLog };
    case "changing": return { why: "The website is busy with another change.", next: accountLog };
    case "no_answer": return { why: "The account service on this server does not answer.", next: "Check it (systemctl status sifruno-broker)." };
    case "old_service": return { why: "The account service on this server is older than this panel and cannot copy mail yet.", next: "Restart it as root (systemctl restart sifruno-broker). If that does not help, update Sifruno." };
    case "mailbox_gone": return { why: "The mailbox was deleted here in the middle.", next: "Reload the page to see which mailboxes are still here." };
    case "failed": return { why: "The copy broke off on this server.", next: accountLog };
    case "recovery": return { why: "A change to this website was cut off, and its account has to be repaired first.", next: accountLog };
  }
  return { why: "Something went wrong for which this page has no words.", next: accountLog };
}

// Once all of it is copied: what can still be missing. After a file and a
// connection nothing simple says since when.
export function allCopiedWords(move: MailMove): string {
  const copies = openBoxes(move).filter((m) => m.copy), files = copies.filter((m) => m.copy?.last_from_file);
  const newer = files.length === 0 ? "Mail that arrived on the old server after it" : files.length === copies.length && files.every(fileAlone) ? "Mail that arrived on the old server after the backup was made" : "What is newer on the old server";
  return `This copy is finished. ${newer} is not here yet: the steps below say what comes next.`;
}

// "4,200 of 10,000 messages copied, 5,797 left. 3 cannot be copied." Nothing
// before the old server's list was read.
export function countWords(copy: MailCopy | undefined): string {
  if (!copy || copy.found === 0) return "";
  const left = Math.max(0, copy.found - copy.copied - copy.not_copied);
  return `${formatNumber(copy.copied)} of ${messages(copy.found)} copied, ${formatNumber(left)} left.${copy.not_copied > 0 ? ` ${formatNumber(copy.not_copied)} cannot be copied.` : ""}`;
}

// One mailbox of the list. bar: how much of its mail is dealt with, when that
// is known and not all. tone attention: a person has to do something.
export interface CopyLine { state: "none" | "waits" | "runs" | "stopped" | "done"; words: string; next: string; attention: boolean; bar?: { value: number; max: number } }
export function copyLine(m: MovedMailbox, job: CopyJob | undefined, first?: LookFirst): CopyLine {
  const copy = m.copy, counts = countWords(copy);
  const bar = copy && copy.found > 0 && copy.state !== "done" ? { value: Math.min(copy.copied + copy.not_copied, copy.found), max: copy.found } : undefined;
  const line = (state: CopyLine["state"], words: string, next = "", attention = false): CopyLine => ({ state, words, next, attention, ...(bar && { bar }) });
  if (m.finish === "begun") return line("stopped", "Finishing its move did not get to the end. No more old mail can be copied into it, and Sifruno's key for that may still be there.", "Press Finish again.", true);
  if (m.finish === "done") return line("done", sentence(copy ? copy.state === "done" ? doneWords(copy) : counts || "Its old mail was not copied." : "Its old mail was not copied.", "Its move is finished."));
  const at = job ? job.mailboxes.indexOf(m.name) : -1;
  // The record may be the last copy's until this one begins.
  if (copy?.state === "running" || at === 0 && job?.waiting === "" && !job.stopping)
    return line("runs", copy?.state === "running" && copy.found === 0 ? copy.last_from_file ? "The list of messages in the backup file is being read." : "The old server's list of messages is being read." : copy?.state === "done" ? "Looking for mail that is not here yet." : counts || "The copy begins.");
  if (at >= 0) return line("waits", sentence(at === 0 || job?.stopping ? "" : "Its turn comes after the ones before it.", copy?.state === "done" ? "" : counts) || (copy?.state === "done" ? doneWords(copy) : "Not copied yet."));
  if (!copy) return line("none", "Not copied yet.");
  if (copy.state === "done") return line("done", doneWords(copy));
  if (copy.state === "paused") return line("stopped", sentence("The copy was stopped.", counts));
  const { why, next } = copyCause(copy.problem, first, copy.last_from_file, wasReached(m));
  const again = final.includes(copy.problem) ? "" : copy.problem === "mdbox" ? "Then copy it again." : `${next ? "Then copy" : "Copy"} it again: it goes on where it was.`;
  return line("stopped", sentence(why, counts), sentence(next, again), !["", "asked"].includes(copy.problem));
}

export function doneWords(copy: MailCopy): string {
  if (copy.found === 0) return copy.from_file ? "The backup file has no mail of it." : "The old server had no mail of it.";
  const when = formatDateTime(copy.changed_at), came = copiedAgain(copy) ? copy.added === 0 ? "The last copy found nothing new." : `The last copy brought ${messages(copy.added)}.` : "";
  if (copy.from_file && copy.not_copied === 0) return sentence(`${copy.found === 1 ? "The one message that the backup file has of it was" : `All ${messages(copy.found)} that the backup file has of it were`} copied by ${when}.`, itsNewest(copy), came);
  if (copy.not_copied === 0) return sentence(`${copy.found === 1 ? "Its one message was" : `All ${messages(copy.found)} were`} copied by ${when}.`, came);
  return sentence(`${messages(copy.copied)} ${copy.copied === 1 ? "was" : "were"} copied by ${when}.`, itsNewest(copy), came, staysThere(copy));
}
// Up to when a backup file goes, as far as anything says that: for one mailbox,
// and for all of them.
export const itsNewest = (copy: MailCopy): string => copy.newest && `Its newest message in the file is from ${formatDateTime(copy.newest)}.`;
export const newestWords = (newest: string): string => newest && `The newest message in it is from ${formatDateTime(newest)}.`;
// What was not copied. After a copy from a backup file (file) that counts what
// an earlier source could not deliver either, and nothing says how many each
// had. The list of a server has only its own.
export const notCopiedWords = (n: number, file: boolean): string => n === 0 ? "" : `${messages(n)} could not be copied${file ? "" : ` and ${n === 1 ? "stays" : "stay"} on the old server`}.`;
export const staysThere = (copy: MailCopy): string => notCopiedWords(copy.not_copied, copy.last_from_file);

// Whether added is what is new since an earlier copy. The numbers do not tell:
// everything can be new, in a mailbox that was empty the first time.
const toTheEnd = (copy: MailCopy) => copy.state === "done" && (copy.up_to !== "" || copy.from_file);
export const copiedAgain = (copy: MailCopy) => toTheEnd(copy) && copy.later;
const copiedOnce = (copy: MailCopy) => toTheEnd(copy) && !copy.later;

// The mailboxes whose last copy was a later one that got to the end.
export const boxesCopiedAgain = (move: MailMove) => openBoxes(move).filter((m) => m.copy && copiedAgain(m.copy));

// What the last "Copy new mail" brought to the mailboxes together, "" when
// there was none that got to the end. when: how old that answer is. People
// finish the move on the word that the old server has nothing new, so it is
// said only when this is so for every mailbox whose move is not finished. Those
// copied for the first time are named: nobody looked yet what is new for them.
// A copy from a backup file says nothing of the old server, only of the file.
export function cameWords(move: MailMove, when = ""): string {
  const again = boxesCopiedAgain(move), added = again.reduce((sum, m) => sum + (m.copy?.added ?? 0), 0);
  if (again.length === 0) return "";
  const file = again.filter((m) => m.copy?.from_file), every = move.mailboxes.every((m) => m.finish === "done" || again.includes(m)) && (file.length === 0 || file.length === again.length);
  const newest = file.map((m) => m.copy?.newest ?? "").reduce((last, time) => time && (!last || Date.parse(time) > Date.parse(last)) ? time : last, "");
  const found = added > 0 ? `The last copy brought ${formatNumber(added)} new ${added === 1 ? "message" : "messages"}` : every ? file.length > 0 ? "The backup file has nothing that is not here already" : "Nothing new on the old server" : `Nothing new for ${named(again, move.domain)}`;
  const once = openBoxes(move).filter((m) => m.copy && copiedOnce(m.copy)), count = (boxes: MovedMailbox[]) => messages(boxes.reduce((sum, m) => sum + (m.copy?.copied ?? 0), 0));
  return sentence(`${found}${when && file.length === 0 ? ` (looked at ${when})` : ""}.`, newest && `The newest message in the backup file is from ${formatDateTime(newest)}.`,
    once.length === 0 ? "" : `Copied for the first time: ${once.length > 3 ? `${once.length} mailboxes (${count(once)})` : and(once.map((m) => `${address(m.name, move.domain)} (${count([m])})`))}.`);
}

export const doubledWords = (copy: MailCopy | undefined): string => !copy?.doubled ? ""
  : copy.doubled === 1 ? "The copy was cut off once, so one message may be here twice. The mailbox's owner can delete the second one."
  : `The copy was cut off, so up to ${messages(copy.doubled)} may be here twice. The mailbox's owner can delete the second ones.`;

// What the copy as a whole does now. wait: it cannot go on by itself, or not
// yet for a cause that a person may have to deal with.
// file: what it waits for was a backup file (endedFromFile).
export interface JobWords { words: string; next: string; wait: "" | "info" | "warning" }
export function jobWords(job: CopyJob, file?: boolean): JobWords {
  if (job.stopping) return job.problem
    ? { words: "Stop was pressed, and the account service on this server has not confirmed it yet. Sifruno asks it again until it does.", next: copyCause(job.problem).next, wait: "warning" }
    : { words: "The copy is stopping: the last messages are on their way.", next: "", wait: "" };
  const { why, next } = copyCause(job.problem);
  switch (job.waiting) {
    case "turn": return { words: "This copy waits until another website's mail is copied. It begins by itself then.", next: "", wait: "info" };
    case "connection": if (file === undefined) return { words: "The copy waits, because what it was to come from is not connected any more. What was copied stays.", next: "Connect to the old server, or with a backup file. The copy then goes on where it was.", wait: "warning" };
      if (file) return { words: "The copy waits, because what this server had unpacked of the backup file is deleted. What was copied stays.", next: "Connect with the backup file again, or to the old server. The copy then goes on where it was.", wait: "warning" };
      return { words: "The copy waits, because the connection to the old server has ended. What was copied stays.", next: "Connect to the old server again. The copy then goes on where it was.", wait: "warning" };
    case "suspended": return { words: "The copy waits while this website is suspended. What was copied stays.", next: "Resume the website. The copy then goes on by itself.", wait: "warning" };
    case "retry": return { words: `The copy waits. ${why} Sifruno tries again by itself${job.retry_at ? `, next at ${formatDateTime(job.retry_at, "auto")}` : ""}.`, next, wait: "warning" };
  }
  return { words: "The old mail is being copied. You can close this page: the copy goes on without it.", next: "", wait: "" };
}

// What a screen reader hears when the record changed from before to after:
// that a copy started, waits, goes on or ended, or had to leave a mailbox,
// and never a number that only grew, nor that something is only tried again.
export function copyNews(before: MailMove, after: MailMove, first?: LookFirst): string {
  const was = before.copy, is = after.copy;
  if (was && !is) return endWords(after, first);
  const left = notToTheEnd(after).filter((m) => copyLine(m, is).attention && !before.mailboxes.some((b) => b.name === m.name && b.copy?.state === "stopped" && b.copy.problem === m.copy?.problem));
  const boxes = is ? left.map((m) => boxWords(m, after, first)) : [];
  if (!is || was && was.waiting === is.waiting && was.problem === is.problem && was.stopping === is.stopping || was?.waiting === "retry" && is.waiting === "" && !is.stopping) return sentence(...boxes);
  const { words, next } = jobWords({ ...is, retry_at: "" }, endedFromFile(after));
  return sentence(...boxes, words, next);
}

const notToTheEnd = (move: MailMove) => copyable(move).filter((m) => m.copy && m.copy.state !== "done");
const boxWords = (m: MovedMailbox, move: MailMove, first?: LookFirst) => { const { words, next } = copyLine(m, move.copy, first); return `${address(m.name, move.domain)}: ${sentence(words, next)}`; };

// How a copy ended. Each mailbox that is not copied to the end is said, up
// to three of them.
export function endWords(move: MailMove, first?: LookFirst): string {
  const open = notToTheEnd(move), done = openBoxes(move).filter((m) => m.copy?.state === "done"), came = cameWords(move), kept = done.reduce((sum, m) => sum + (m.copy?.not_copied ?? 0), 0);
  const all = done.length === 0 ? "" : `${done.length === 1 ? "1 mailbox is" : `${formatNumber(done.length)} mailboxes are`} copied to the end${kept > 0 ? `, but for ${messages(kept)} that could not be copied` : ""}.`;
  return sentence(open.length > 0 || done.length === 0 ? "The copy has ended." : "The copy is finished.", came, all,
    ...open.length > 3 ? [`${formatNumber(open.length)} mailboxes are not copied to the end. The list says why.`] : open.map((m) => boxWords(m, move, first)));
}

// ---- What was not copied ----------------------------------------------------------

const messageReasons: Record<string, string> = {
  too_large: `Larger than ${formatBytes(50 * 1024 * 1024)}, the most the mail server here takes for one message`,
  name_too_long: "The name of its file on the old server is too long",
  odd_place: "It lies outside the mailbox's folders, where a mail program does not show it",
  empty: "Its file on the old server is empty",
  compressed: "The old server keeps it compressed, in a form Sifruno cannot read",
  unreadable: "Its file could not be read",
  refused: "The mail server here did not take it",
  not_in_file: "The backup file only names it: its text is in a part of the file that Sifruno does not read, such as another domain's mail",
};
// What brings it all the same, where there is something.
const messageSteps: Record<string, string> = {
  not_in_file: "Connect to the old server over SSH or with the WHM login, and copy again.",
};
const folderReasons: Record<string, string> = {
  too_deep: "it lies more than ten folders deep",
  name_unusable: "its name cannot be read, or cannot be a folder's name here",
  too_many: `a mailbox can have ${formatNumber(250)} folders here`,
  folder_refused: "the mail server here did not take a folder of its name",
};
const known = (words: Record<string, string>, reason: string) => Object.hasOwn(words, reason) ? words[reason] : undefined;

export const messageReason = (reason: string) => known(messageReasons, reason) ?? "It could not be copied";
// Of a message that is only named nobody knows the size.
export const messageDetails = (m: NotCopied) => `${m.date ? formatDateTime(m.date, "date") : "Date not known"}${m.reason === "not_in_file" ? "" : `, ${formatBytes(m.bytes)}`}`;
export const folderReason = (reason: string) => known(folderReasons, reason) ?? "it could not be made here";

// file: the last copy was from a backup file, which is not where they are.
export const unfetchedWords = (n: number, file = false): string => `The old server listed ${messages(n)} that it did not hand over, though it was asked twice. ${n === 1 ? "It" : "They"} may have been deleted or moved there in the meantime. ${file ? "Connect to it over SSH or with the WHM login, and copy" : "Copy"} again to try ${n === 1 ? "it" : "them"} once more.`;

// The messages by reason, in the order in which the reasons come. next: what to
// do, "" when nothing here helps.
export function byReason(notCopied: readonly NotCopied[]): { why: string; next: string; messages: NotCopied[] }[] {
  const groups = new Map<string, NotCopied[]>();
  for (const m of notCopied) {
    const why = messageReason(m.reason);
    groups.set(why, [...groups.get(why) ?? [], m]);
  }
  return [...groups].map(([why, messages]) => ({ why, next: known(messageSteps, messages[0].reason) ?? "", messages }));
}
