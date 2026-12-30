// Client and words of the steps that switch the domain's mail over to this
// server once the old mail is here, on the card "Bring mailboxes from the old
// server" (email/MailFinishPart.tsx): GET
// /api/v1/websites/sites/{account_id}/email/move/arrival, which asks DNS where
// new mail arrives now (internal/api/website_email_move_arrival.go), and POST
// .../finish, which ends the move of the mailboxes named
// (internal/api/website_email_move_finish.go).
//
// What was not looked up is never said to be so, and what Sifruno cannot see,
// such as Email Routing on the old server, never gets a tick.

import { formatDateTime, formatNumber } from "./format";
import { and, boxesCopiedAgain, cameWords, cannotGoOn, change, fileAlone, itsNewest, messages, named, newestWords, notCopiedWords, openBoxes, readyBoxes, sentence, staysThere } from "./mail-copy";
import { list, moveRoute, object, text, unexpected, whole } from "./mail-move";
import type { MailMove, MailMoveLook, MovedMailbox } from "./mail-move";
import { notRead } from "./old-forwards";
import { address, recordHost } from "./website-email-api";
import type { WebsiteEmail } from "./website-email-api";
import { request, WordPressApiError } from "./wordpress-api";

// The panel answers a look within a minute. It gives the account service
// seven to finish, after it found the website (mail-copy.ts has the table).
export const arrivalTimeoutMs = 75 * 1000;
export const finishTimeoutMs = 9 * 60 * 1000;

export const mailFinishFailed = {
  look: "Where new mail arrives could not be looked up.",
  finish: "Something went wrong while finishing the move.",
} as const;

// ---- Where new mail arrives ---------------------------------------------------

// Where a name leads, by its A and AAAA records, compared with this server's
// public address.
export interface ArrivalName { name: string; state: "points_here" | "partly_here" | "points_elsewhere" | "no_record" | "not_checked"; addresses: string[]; technical: string }
// ours: it names this server's mail host. address is missing when the panel
// does not know this server's public address. local: this server has a loopback
// address for its own mail host, so where others go was not found out.
export interface MxRecord { host: string; preference: number; ours: boolean; local: boolean; address?: ArrivalName }
// address: with no_record alone, where the domain itself leads, since mail
// goes there then.
export interface MailArrival {
  checked_at: string;
  mail_host: string;
  state: "here" | "partly_here" | "elsewhere" | "no_record" | "no_mail" | "not_checked";
  records: MxRecord[];
  address?: ArrivalName;
  problem: "" | "timeout" | "failed";
  technical: string;
}

const one = <T extends string>(v: unknown, of: readonly T[]): v is T => (of as readonly unknown[]).includes(v);

function parseName(v: unknown): ArrivalName | undefined {
  if (!object(v) || !text(v.name) || !one(v.state, ["points_here", "partly_here", "points_elsewhere", "no_record", "not_checked"]) || !Array.isArray(v.addresses) || v.addresses.length > 16 || !v.addresses.every((a) => text(a, 45))) return undefined;
  const technical = v.technical ?? "";
  return text(technical, 2000) ? { name: v.name, state: v.state, addresses: v.addresses as string[], technical } : undefined;
}

export function parseMailArrival(v: unknown): MailArrival | undefined {
  if (!object(v) || !text(v.checked_at, 40) || !text(v.mail_host) || v.mail_host === "" || !one(v.state, ["here", "partly_here", "elsewhere", "no_record", "no_mail", "not_checked"])) return undefined;
  const problem = v.problem ?? "", technical = v.technical ?? "", at = v.address === undefined ? undefined : parseName(v.address);
  const records = list(v.records, 16, (r): MxRecord | undefined => {
    const leads = r.address === undefined ? undefined : parseName(r.address);
    if (r.address !== undefined && !leads) return undefined;
    const local = r.local ?? false;
    return text(r.host) && r.host !== "" && whole(r.preference) && typeof r.ours === "boolean" && typeof local === "boolean" ? { host: r.host, preference: r.preference, ours: r.ours, local, ...(leads && { address: leads }) } : undefined;
  });
  if (!records || v.address !== undefined && !at || !one(problem, ["", "timeout", "failed"]) || !text(technical, 2000)) return undefined;
  // "here" stands for a tick, so its records have to say the same.
  if (v.state === "here" && (records.length === 0 || !records.every((r) => r.ours))) return undefined;
  return { checked_at: v.checked_at, mail_host: v.mail_host, state: v.state, records, ...(at && { address: at }), problem, technical };
}

const pause = (ms: number, signal?: AbortSignal) => new Promise<void>((resolve) => {
  const timer = setTimeout(resolve, ms);
  signal?.addEventListener("abort", () => { clearTimeout(timer); resolve(); }, { once: true });
});

// The server looks for a website only so often, five seconds apart
// (dnsCheckInterval in internal/api/dns_check.go). Whoever asks sooner, after
// the records were written for example, waits for it here.
export async function getMailArrival(accountId: string, options: { signal?: AbortSignal; pauseMs?: number } = {}): Promise<MailArrival> {
  const url = `${moveRoute(accountId)}/arrival`;
  for (let left = 3; ; left--) {
    try {
      const arrival = parseMailArrival(await request("move", url, { timeoutMs: arrivalTimeoutMs, signal: options.signal, what: mailFinishFailed.look }));
      if (!arrival) throw unexpected(mailFinishFailed.look, `GET ${url}`);
      return arrival;
    } catch (error) {
      if (!(error instanceof WordPressApiError) || error.status !== 429) throw error;
      if (left > 0) await pause(options.pauseMs ?? 5000, options.signal);
      if (left === 0 || options.signal?.aborted) throw new WordPressApiError(429, mailFinishFailed.look, error.detail, "Wait a few seconds, then press Look again.", error.technical);
    }
  }
}

// Where mail for the domain ends up. partly: here and somewhere else too.
// nowhere: nobody can write to it. unsure: the record is right, but where it
// leads is not known. unknown: the records were not looked up.
export type Lands = "here" | "partly" | "elsewhere" | "nowhere" | "unsure" | "unknown";

const leads = (to: ArrivalName | undefined, ours: boolean): Lands => {
  switch (to?.state) {
    case "points_here": return "here";
    case "partly_here": return "partly";
    case "points_elsewhere": return "elsewhere";
    case "no_record": return "nowhere";
  }
  // Another server's name stays one until it is known to lead here.
  return ours ? "unsure" : "elsewhere";
};

export function lands(arrival: MailArrival): Lands {
  switch (arrival.state) {
    case "not_checked": return "unknown";
    case "no_mail": return "nowhere";
    case "no_record": return leads(arrival.address, true);
  }
  const each = arrival.records.map((r) => leads(r.address, r.ours));
  if (each.every((to) => to === each[0])) return each[0];
  return each.some((to) => to === "here" || to === "partly" || to === "unsure") ? "partly" : "elsewhere";
}

// Mail goes to any of a name's addresses, and the AAAA record is easily forgotten.
const takeOut = (name: string) => `Take the other address out of the A and AAAA records of ${name}, where the domain's DNS is hosted.`;
const unique = (names: readonly string[]) => [...new Set(names)];
const at = (to: ArrivalName | undefined) => to && to.addresses.length > 0 ? ` (${to.addresses.slice(0, 3).join(", ")})` : "";

const ownAddress = "Run install.sh on this server again as root with --public-ip and its public address, then press Look again.";
const lookAgain = "Press Look again.";

// Where new mail arrives, and what to do about it besides the MX record
// itself (mxFix).
export interface ArrivalWords { where: Lands; words: string; next: string }
export function arrivalWords(arrival: MailArrival, domain: string): ArrivalWords {
  const where = lands(arrival), { mail_host: host, records } = arrival;
  const say = (words: string, next = ""): ArrivalWords => ({ where, words, next });
  if (arrival.state === "not_checked") return say(`Where new mail arrives could not be looked up just now: ${arrival.problem === "timeout" ? "DNS did not answer in time" : "the lookup failed"}.`, lookAgain);
  if (arrival.state === "no_mail") return say("The domain's MX record says that it takes no mail, so mail from elsewhere arrives nowhere.");
  if (arrival.state === "no_record") {
    const goes = `the domain has no MX record, so it goes where ${domain} itself leads`;
    switch (where) {
      case "here": return say(`New mail arrives here: ${goes}, and that is this server. Add the MX record all the same: without it the mail moves away when the website does.`);
      case "partly": return say(`Only a part of new mail arrives here: ${goes}, and that is this server and another one${at(arrival.address)}.`, takeOut(domain));
      case "elsewhere": return say(`New mail does not arrive here: ${goes}, and that is another server${at(arrival.address)}.`);
      case "nowhere": return say("New mail arrives nowhere: the domain has neither an MX record nor an address.");
    }
    return arrival.address ? say(`The domain has no MX record, so new mail goes where ${domain} itself leads. That could not be looked up just now.`, lookAgain)
      : say(`The domain has no MX record, so new mail goes where ${domain} itself leads. Sifruno does not know this server's public address, so it cannot tell whether that is here.`, ownAddress);
  }
  const names = records.length === 1 ? "the MX record names" : "the MX records name", all = unique(records.map((r) => r.host)), others = all.filter((name) => name !== host), own = records.find((r) => r.ours);
  // Every record is right, and the rest hangs on where the name leads.
  if (own && others.length === 0) switch (where) {
    case "here": return say(`New mail arrives here: ${names} ${host}, and that name leads to this server.`);
    case "partly": return say(`Only a part of new mail arrives here: ${names} ${host}, and that name leads to this server and to another one${at(own.address)}.`, takeOut(host));
    case "elsewhere": return say(`New mail does not arrive here: ${names} ${host}, as it should, but that name leads to another server${at(own.address)}.`, `Point ${host} to this server, where the domain's DNS is hosted.`);
    case "nowhere": return say(`New mail arrives nowhere: ${names} ${host}, as it should, but that name has no address.`, `Point ${host} to this server, where the domain's DNS is hosted.`);
    default: if (own.local) return say(`The MX record names ${host}, as it should. Sifruno cannot tell where that name leads for other mail servers, because this server has a local address for it.`, `Look ${host} up on another computer. It has to lead to this server's public address.`);
      return own.address ? say(`The MX record names ${host}, as it should. Where that name leads could not be looked up just now.`, lookAgain)
        : say(`The MX record names ${host}, as it should. Sifruno does not know this server's public address, so it cannot tell whether that name leads here.`, ownAddress);
  }
  switch (where) {
    case "here": return say(`New mail arrives here: ${names} ${and(all)}, and ${all.length === 1 ? "that name leads" : "those names lead"} to this server. Put ${host} there all the same: that is this server's name for mail.`);
    case "nowhere": return say(`New mail arrives nowhere: ${names} ${and(all)}, and ${all.length === 1 ? "that name has" : "those names have"} no address.`);
    case "partly": if (all.length === 1) return say(`Only a part of new mail arrives here: ${names} ${all[0]}, and that name leads to this server and to another one${at(records[0].address)}.`, takeOut(all[0]));
      return own ? say(`Only a part of new mail arrives here: the MX records name ${host}, and also ${and(others)}.`, "Take out every MX record that names another server. What arrives there stays there.")
        : say(`Only a part of new mail arrives here: ${names} ${and(others)}, and not all of that leads to this server.`);
  }
  return say(`New mail arrives at ${and(unique(records.filter((r) => leads(r.address, r.ours) !== "nowhere").map((r) => r.host)))}, not here.`);
}

// What DNS said to every lookup that failed.
export const arrivalTechnical = (arrival: MailArrival): string => unique([arrival.technical, arrival.address?.technical ?? "", ...arrival.records.map((r) => r.address?.technical ?? "")]).filter(Boolean).join("\n");

// Whether the MX record itself has to change, and how. write: the button of
// the records does it. waits: the zone here has it already. blocked: the
// records say why this server does not write it. copy: it is changed where
// the domain's DNS is hosted. "": it is right, or was not looked up.
export type MxFix = "" | "write" | "waits" | "blocked" | "copy";
export function mxFix(email: Pick<WebsiteEmail, "dns" | "records">, arrival: MailArrival): MxFix {
  const mx = mxRecord(email);
  if (!mx || arrival.state === "here" || arrival.state === "not_checked") return "";
  if (email.dns.state !== "hosted") return "copy";
  return mx.blocked ? "blocked" : mx.state === "ok" ? "waits" : "write";
}
const mxRecord = (email: Pick<WebsiteEmail, "records">) => email.records.find((r) => r.type === "MX");
// The record to copy, as DNS hosts ask for it.
export const mxToCopy = (email: Pick<WebsiteEmail, "records" | "domain">): { host: string; value: string } | undefined => {
  const mx = mxRecord(email);
  return mx && { host: recordHost(mx.name, email.domain), value: mx.value };
};

export const mxFixWords: Record<Exclude<MxFix, "">, string> = {
  write: "This server hosts the domain's DNS zone. Press Write these records, further down, to change the MX record there.",
  waits: "The DNS zone on this server has the right MX record already. Others may still see the old one for up to a day. If it stays so, the domain's name servers are somewhere else: change the MX record there.",
  blocked: "This server does not change the MX record by itself. The DNS records further down say why, and what it has to be.",
  copy: "Where the domain's DNS is hosted, put this in the place of the domain's MX records:",
};
// Said before the change, when it still helps.
export const ttlWords = "A day before the change, set the time to live (TTL) of the MX record to 5 minutes, where the domain's DNS is hosted. Other mail servers then see the change much sooner.";

// Said before the change: what still arrives on the old server and will not
// arrive here. look is the last one through the old server's mailboxes, if
// there was one. The forwarders that it read are named apart (notHere in
// old-forwards.ts).
export function refusedWords(email: Pick<WebsiteEmail, "catch_all">, look: Pick<MailMoveLook, "domain" | "mailboxes" | "forwarding"> | undefined): string {
  const left = look?.mailboxes.filter((box) => box.status === "free" || box.status === "name").length, others = notRead(look);
  const kinds = [...(left === 0 && others.length === 0 ? [] : [`mailboxes that were not brought${left === undefined ? "" : ` (${left === 0 ? "none" : formatNumber(left)} in the last look)`}`]), ...others];
  const may = kinds.length === 0 ? "" : ` The old server may have addresses that are not here: ${kinds.length < 3 ? kinds.join(" and ") : `${kinds.slice(0, -1).join(", ")}, and ${kinds[kinds.length - 1]}`}.`;
  return email.catch_all === ""
    ? `Once new mail arrives here, this server refuses mail to every address that it does not have.${may} Before that, make here what people still write to.`
    : `Once new mail arrives here, mail to every address that this server does not have goes to ${email.catch_all}, the catch-all here.${may} Before that, make here what needs an address of its own.`;
}

// ---- The steps ------------------------------------------------------------------

// The mailboxes by what the steps have to say of them. here: their old mail is
// here, up to a time. rest: it is still to come. stuck: it cannot come. begun:
// finishing their move did not get to the end. notReady: they were not brought
// to the end, so no mail is copied into them.
export interface Boxes { here: MovedMailbox[]; rest: MovedMailbox[]; stuck: MovedMailbox[]; begun: MovedMailbox[]; notReady: MovedMailbox[] }

const notReady = (move: MailMove) => move.mailboxes.filter((m) => m.state !== "ready");
const isHere = (m: MovedMailbox) => m.copy !== undefined && (m.copy.state === "done" || m.copy.up_to !== "" || m.copy.later);

// undefined while there is no step to take: no old mail is here yet, and some
// can come; or every move is finished.
export function stepsOf(move: MailMove | undefined): Boxes | undefined {
  if (!move) return undefined;
  const open = openBoxes(move), here = open.filter(isHere), others = open.filter((m) => !isHere(m));
  const stuck = others.filter(cannotGoOn), rest = others.filter((m) => !cannotGoOn(m)), begun = readyBoxes(move).filter((m) => m.finish === "begun");
  return begun.length > 0 || here.length > 0 || stuck.length > 0 && rest.length === 0 ? { here, rest, stuck, begun, notReady: notReady(move) } : undefined;
}
// Every mailbox that was brought is finished, or was to be brought.
export const allFinished = (move: MailMove): boolean => move.mailboxes.length > 0 && move.mailboxes.every((m) => m.finish === "done");

// Up to when all of them have their old mail, "" when one does not say.
const upTo = (boxes: readonly MovedMailbox[]): string => {
  const times = boxes.map((m) => m.copy?.up_to ?? "");
  return times.length === 0 || times.includes("") ? "" : times.reduce((first, time) => Date.parse(time) < Date.parse(first) ? time : first);
};
const when = (time: string) => time && formatDateTime(time, "auto");

// The first step: whether the old mail is here, and up to when.
export function hereWords(boxes: Boxes, domain: string): { done: boolean; words: string } {
  const { here, rest, stuck, notReady: open } = boxes, file = here.filter(fileAlone), others = here.filter((m) => !fileAlone(m)), time = upTo(others);
  const kept = (of: MovedMailbox[]) => of.reduce((sum, m) => sum + (m.copy?.not_copied ?? 0), 0), but = kept(others);
  // Each mailbox has the count of its last copy. Over a connection that is what
  // stays on the old server, and nothing of the file.
  const files = kept(file.filter((m) => m.copy?.last_from_file)), servers = kept(file) - files;
  const newest = file.map((m) => m.copy?.newest ?? "").reduce((last, at) => at && (!last || Date.parse(at) > Date.parse(last)) ? at : last, "");
  const words = sentence(others.length === 0 ? "" : `${time ? `What had arrived on the old server before ${when(time)} is here` : "The old mail is here"}${but > 0 ? `, but for ${messages(but)} that could not be copied` : ""}.`,
    file.length === 0 ? "" : `${files > 0 ? "What could be copied out of the backup file" : "The mail that the backup file has"}${others.length > 0 ? ` ${files > 0 ? "for" : "of"} ${named(file, domain)}` : ""} is here.`, newestWords(newest),
    file.length === 0 ? "" : "What came to the old server after the backup was made is not in it.", notCopiedWords(files, true), notCopiedWords(servers, false));
  return { done: here.length > 0 && rest.length + stuck.length + open.length === 0, words: sentence(words,
    rest.length > 0 ? `Not yet the old mail of ${named(rest, domain)}: copy it first, in the list above.` : "",
    stuck.length > 0 ? `Sifruno cannot copy the old mail of ${named(stuck, domain)}: the list above says why, and what to do.` : "",
    open.length > 0 ? `${named(open, domain)} ${open.length === 1 ? "is" : "are"} not finished here, and nothing was copied for ${open.length === 1 ? "it" : "them"}: the list above says why, and what to do.` : "") };
}

// What the last copy of new mail found, with its time.
export const cameAt = (move: MailMove): string => cameWords(move, when(upTo(boxesCopiedAgain(move))));
// Those that the old server may have more for: their old mail is here and the
// last copy did not get to the end, or they were not brought to the end.
export function notAllNew(move: MailMove): string {
  const cut = openBoxes(move).filter((m) => isHere(m) && m.copy?.state !== "done"), open = notReady(move);
  return sentence(cut.length === 0 ? "" : `The last copy did not get to the end for ${named(cut, move.domain)}. The list above says why.`,
    open.length === 0 ? "" : `Nothing is copied for ${named(open, move.domain)}: ${open.length === 1 ? "that mailbox is" : "those mailboxes are"} not finished here.`);
}

// Said where a person decides to finish, whatever DNS says at that moment: it
// says it to this server, and others may still hold the old answer. again: new
// mail can still be copied.
// file: it comes with a newer backup file (newerIsFile).
export const dayWords = (again: boolean, file = false): string =>
  `Other mail servers may go on delivering to the old server for up to a day after the MX record changed. ${again && file ? "Make one more backup there after that day, copy what is new out of it, and finish the move after that." : again ? "Copy new mail once more after that day, and finish the move after that." : "Sifruno can no longer copy what arrives there: read it there before you close the old account."}`;

// The step that copies new mail, before its button. file: as for dayWords.
// unpacked: what is connected is a backup file; undefined: nothing is.
export function newMailWords(file: boolean, unpacked?: boolean): string {
  const again = "Do it once more after a day, before you finish.";
  if (file) return `Once new mail arrives here, make a new backup in cPanel on the old server. ${unpacked === undefined ? "Connect with that file further down" : "Press Disconnect further down, connect with that file"}, and copy again. Only what is not here yet is added. ${again}`;
  return sentence("Once new mail arrives here, copy what came to the old server until then.", again, unpacked ? "Connected now is a backup file, which has only what came before it was made. For what came later, press Disconnect further down and connect to the old server." : "");
}

// Said once, where new mail is copied.
export const notFollowed = "What someone deletes, moves or reads on the old server after the first copy stays as it is here. What someone deleted here does not come back.";

// That Sifruno's keys for copying end soon, or have ended. Nothing while there
// is more than a week.
const week = 7 * 24 * 3600 * 1000;
export function keyEnds(move: MailMove, now = new Date()): string {
  const open = openBoxes(move), left = (m: MovedMailbox) => Date.parse(m.copy_until) - now.getTime();
  const known = open.filter((m) => m.copy_until !== "").sort((a, b) => left(a) - left(b));
  const over = known.filter((m) => left(m) <= 0), soon = known.filter((m) => left(m) > 0 && left(m) < week);
  const into = (boxes: MovedMailbox[]) => boxes.length === open.length ? boxes.length === 1 ? "this mailbox" : "these mailboxes" : named(boxes, move.domain);
  return sentence(
    over.length > 0 ? `Old mail can no longer be copied into ${into(over)}: Sifruno's ${over.length === 1 ? "key for that has" : "keys for that have"} ended. What is missing can be copied with a mail program that has both accounts.` : "",
    soon.length > 0 ? `Old mail can be copied into ${into(soon)} until ${formatDateTime(soon[0].copy_until)}: ${soon.length === 1 ? "then Sifruno's key for it ends" : "then the first of Sifruno's keys for it ends"}. Copy what is new and finish the move before that.` : "");
}

// Whether where new mail arrives is to be looked up again before a person
// finishes the move. A clock that was set back makes an answer old too.
export const lookedUpLongAgo = (at: Date | undefined, now = new Date()): boolean => {
  const age = at ? now.getTime() - at.getTime() : NaN;
  return !(age >= 0 && age <= 60_000);
};

// ---- Finish ---------------------------------------------------------------------

// One mailbox in the dialog. ticked: its old mail is here, or cannot come, so
// it is among those to finish unless the person takes it out. loses: finishing
// it leaves mail behind that is known of.
export interface FinishBox { name: string; ticked: boolean; words: string; loses: boolean }

export function finishBoxes(move: MailMove): FinishBox[] {
  return readyBoxes(move).filter((m) => m.finish !== "done").map((m): FinishBox => {
    const { copy } = m, stays = copy ? staysThere(copy) : "", left = copy ? Math.max(0, copy.found - copy.copied - copy.not_copied) : 0;
    const box = (ticked: boolean, words: string, loses: boolean): FinishBox => ({ name: m.name, ticked, words: sentence(m.finish === "begun" ? "Finishing it did not get to the end the last time." : "", words, stays), loses: loses || stays !== "" });
    if (!isHere(m)) return box(m.finish === "begun" || cannotGoOn(m), cannotGoOn(m) ? "Its old mail could not be copied, or not all of it." : "Its old mail is not here yet.", true);
    const here = copy && fileAlone(m) ? sentence(copy.found === 0 && copy.newest === "" ? "The backup file has no mail of it." : `${copy.last_from_file && copy.not_copied > 0 ? "What could be copied of it out of the backup file" : "The mail that the backup file has of it"} is here.`, itsNewest(copy), "What came later is not in it.") : copy?.up_to ? `Old mail is here up to ${when(copy.up_to)}.` : `Its old mail was copied by ${when(copy?.changed_at ?? "")}.`;
    // A later copy that did not get to the end.
    const open = copy?.state !== "done";
    return box(true, sentence(here, open ? copy?.state === "running" ? "A copy of it is on and is stopped first." : `Its last copy did not get to the end${left > 0 ? `: ${messages(left)} ${left === 1 ? "is" : "are"} still to come` : ""}.` : ""), open);
  });
}

// What the dialog says of new mail, before the person decides. arrival is
// undefined when the last look failed. alarm: what arrives elsewhere from now
// on is left behind.
export function finishArrival(arrival: MailArrival | undefined, domain: string): { words: string; alarm: boolean } {
  if (!arrival) return { words: "Where new mail arrives now is not known: it could not be looked up.", alarm: true };
  const { where, words } = arrivalWords(arrival, domain);
  return { words: sentence(words, where === "partly" || where === "elsewhere" ? "What arrives there after the last copy stays there: Sifruno cannot fetch it once the move is finished." : ""), alarm: where !== "here" };
}

export const finishEnds = "Sifruno then removes its keys for copying old mail, and its lists of what was copied. After that, mail that is still on the old server can no longer be copied. The mailboxes here, their mail and their passwords stay as they are.";

// The record once the mailboxes named are finished.
export const finishMailMove = (accountId: string, revision: number, names: string[]) =>
  change(accountId, "finish", { expected_revision: revision, names }, finishTimeoutMs, mailFinishFailed.finish,
    "The server's answer did not arrive, so this page cannot tell which mailboxes are finished.", "Look at the list of mailboxes, which says how far each is, then press Finish again.");

// Finish stops a copy that is on. This one did not stop.
export const stillCopying = () => new WordPressApiError(0, mailFinishFailed.finish, "The copy that is on has not stopped yet, so nothing was finished.", "Wait until the list says that it stopped, then press Finish again.", "The answer to stop still names a copy.", { code: "copying" });

export function finishedWords(names: readonly string[], domain: string, arrival: MailArrival | undefined): string {
  const { words, alarm } = arrival ? finishArrival(arrival, domain) : { words: "", alarm: false };
  return sentence(names.length === 1 ? `The move of ${address(names[0], domain)} is finished.` : `The move of ${names.length} mailboxes is finished.`, names.length === 1 ? "Sifruno's key for copying old mail into it is gone." : "Sifruno's keys for copying old mail into them are gone.", alarm ? words : "");
}

export const finished = (move: MailMove | undefined, names: readonly string[]): boolean =>
  move !== undefined && names.every((name) => move.mailboxes.some((m) => m.name === name && m.finish === "done"));

// Whether the connection to the old server is of no more use: nothing is left
// that mail could still come to.
export const nothingLeft = (move: MailMove, finishing: readonly string[]): boolean =>
  readyBoxes(move).every((m) => m.finish === "done" || finishing.includes(m.name)) && notReady(move).length === 0;

// Whether a move is under way: a copy is on or waits, or a mailbox that was
// brought is not finished. The Email page then shows it above everything else.
export const moveUnderWay = (move: MailMove): boolean => move.copy !== undefined || move.mailboxes.length > 0 && !allFinished(move);
