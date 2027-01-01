// Words of the part "Forwarders on the old server"
// (email/OldForwardersPart.tsx), on the card "Bring mailboxes from the old
// server": what became of each forwarder and of the default address here, why
// one cannot come along and what to do then, and which are still missing when
// the domain's mail is switched. Each is made as any other forwarder or
// catch-all (website-email-api.ts), with the checks of those.
//
// What the old server has is known from a look alone (mail-move.ts). Without
// one nothing here says that there are none.

import type { MailMoveLook, OldDefault, OldForwarder, OldForwarding, OldWhy } from "./mail-move";
import { address, createForwarder, elsewhere, EmailApiError, getWebsiteEmail, localName, maxForwarders, maxForwardTo, setCatchAll } from "./website-email-api";
import type { WebsiteEmail } from "./website-email-api";

type Here = Pick<WebsiteEmail, "domain" | "mailboxes" | "forwarders" | "catch_all" | "forwarders_off">;
type There = Pick<MailMoveLook, "domain" | "mailboxes" | "forwarding" | "file">;

// free: the same can be made now. here: the same is here. other: here it leads
// elsewhere. mailbox: it is a mailbox there too. taken: it is a mailbox here,
// and was none there. needs: it leads to a mailbox that is not here. stays: it
// cannot come along. refused: a default address that refuses mail, or none.
export type OldRowStatus = "free" | "here" | "other" | "mailbox" | "taken" | "needs" | "stays" | "refused";
// One row. name is "" for the default address. note says why it has no tick,
// and what to do. unsure: it can be made, but may not be in use there.
export interface OldRow { name: string; status: OldRowStatus; to: string[]; note: string; unsure?: boolean }

const and = (names: readonly string[], word = "and") => names.length < 2 ? names.join("") : `${names.slice(0, -1).join(", ")} ${word} ${names[names.length - 1]}`;
const some = (names: readonly string[], most = 10) => names.length > most ? `${names.slice(0, most).join(", ")} and ${names.length - most} more` : and(names);
const few = (names: readonly string[]) => some(names, 4);
const say = (...parts: string[]) => parts.filter(Boolean).join(" ");
const same = (a: readonly string[], b: readonly string[]) => a.length === b.length && a.every((one) => b.includes(one));

const hasMailbox = (of: { mailboxes: readonly { name: string }[] }, name: string) => of.mailboxes.some((m) => m.name.toLowerCase() === name);
const hasForwarder = (here: Pick<Here, "forwarders">, name: string) => here.forwarders.some((f) => f.name === name);
// A mailbox there that can come along: this server takes its name.
const canBring = (there: There, name: string) => there.mailboxes.some((m) => m.name.toLowerCase() === name && m.status !== "name");
const below = "“Mail for addresses that do not exist” further down", noSuchAddress = "Addresses that do not exist";

// The parts of a look, and where cPanel shows each.
type Part = OldForwarding["unread"][number];
const partWords: Record<Part, string> = {
  forwarders: "its forwarders", default: "its default address", domain: "its domain forwarders", autoresponders: "its autoresponders", lists: "its mailing lists",
};
const places: Record<Part, string> = {
  forwarders: "Forwarders", default: "Default Address", domain: "Forwarders", autoresponders: "Autoresponders", lists: "Mailing Lists",
};
// The parts that a backup file did not show.
const notInFile = (parts: readonly Part[]) => `Sifruno could not read the domain's ${and(parts.map((part) => partWords[part].slice("its ".length)))} out of the backup file`;
function inCpanel(...parts: Part[]): string {
  const names = [...new Set(parts.map((part) => places[part]))];
  return `Email${names.length > 1 ? ":" : ","} ${and(names)}`;
}

// Where the mail goes when it is not to an address.
const goes: Partial<Record<OldWhy, string>> = {
  program: "a program on the old server", file: "a file or a program on the old server", user: "a hosting account on the old server, which is no address",
  include: "a list of addresses in a file on the old server", unknown: "something Sifruno cannot read",
};

// The kinds whose mail reaches nobody there, and what the old server does with
// it. dead: nothing else gets it either.
const refusals: Partial<Record<OldWhy, { does: string; which: string }>> = {
  fail: { does: "refuses its mail", which: "refuses" }, blackhole: { does: "throws its mail away and tells nobody", which: "throws away" }, defer: { does: "puts its mail off and delivers none", which: "puts off" },
};
const dead = (f: Pick<OldForwarder, "to" | "why">) => f.to.length === 0 && refusals[f.why] !== undefined;
// "refuses or throws away", of these.
const refusing = (of: readonly OldForwarder[]) => and([...new Set(of.map((f) => refusals[f.why]?.which ?? ""))], "or");

// The address before the + when it is here, mailbox or forwarder: the mail
// server delivers info+shop@ to info@.
const plus = "because what follows a + does not count";
const beforePlus = (name: string) => name.includes("+") ? name.slice(0, name.indexOf("+")) : "";
function arrivesAt(name: string, here: Here): string {
  const before = beforePlus(name);
  return before !== "" && (hasMailbox(here, before) || hasForwarder(here, before)) ? before : "";
}
// Whether the mail there ends up where it arrives here.
const sameThere = (f: OldForwarder, at: string, here: Here) => (f.why === "" || f.why === "name") && f.to.length > 0
  && (f.to.every((to) => localName(to, here.domain) === at) || same(f.to, here.forwarders.find((one) => one.name === at)?.to ?? []));

// The addresses whose mail reaches nobody there and has no place of its own
// here: a catch-all here gets it.
const loose = (there: There, here: Here) => (there.forwarding?.forwarders ?? []).filter((f) => dead(f) && !hasMailbox(here, f.name) && !hasForwarder(here, f.name) && arrivesAt(f.name, here) === "");

// ---- The rows -----------------------------------------------------------------

// The names of the domain that these addresses lead to and that are no
// mailboxes here.
const lacking = (to: readonly string[], here: Here) => [...new Set(to.map((a) => localName(a, here.domain)))].filter((name) => name !== "" && !hasMailbox(here, name));

function needsWords(names: string[], there: There, here: Here): string {
  const full = (list: string[]) => and(list.map((name) => address(name, here.domain)));
  const chain = names.filter((name) => here.forwarders.some((f) => f.name === name)), left = names.filter((name) => !chain.includes(name));
  const bring = left.filter((name) => hasMailbox(there, name)), make = left.filter((name) => !bring.includes(name));
  return say(
    bring.length > 0 ? `Bring the mailbox${bring.length === 1 ? "" : "es"} ${full(bring)} first.` : "",
    make.length > 0 ? `Make the mailbox${make.length === 1 ? "" : "es"} ${full(make)} first: ${make.length === 1 ? "it is" : "they are"} neither here nor on the old server.` : "",
    chain.length > 0 ? `${full(chain)} ${chain.length === 1 ? "is a forwarder" : "are forwarders"} here, and a forwarder cannot lead to another one. Make this one by hand, to where the mail should end up.` : "",
  );
}

// What becomes of the mail to a mailbox there that has a forwarder too.
function mailboxFate(f: OldForwarder, there: There, here: Here, taker: string): string {
  const at = arrivesAt(f.name, here);
  if (dead(f)) return hasMailbox(here, f.name) ? "Here the mailbox takes that mail in. Tell whoever uses it."
    : at ? `Here that mail arrives at ${address(at, here.domain)}, ${plus}.`
    : canBring(there, f.name) ? `The mailbox can come along, and takes that mail in then.${taker ? "" : " If nobody should get it, leave the mailbox there."}` : "";
  return say(hasMailbox(here, f.name) ? "The mailbox is here, so its mail is not passed on here."
    : at ? `Mail to it arrives at ${address(at, here.domain)} here, ${plus}, and is not passed on.`
    : canBring(there, f.name) ? "The mailbox can come along, and its mail is then no longer passed on." : "This server does not take its name, so the mailbox cannot come along.", "Tell whoever relies on that before new mail arrives here.");
}

// taker is the address that gets mail to addresses that do not exist here, or
// will with the ticks as they are, and "" when it is refused.
function forwarderNote(f: OldForwarder, status: OldRowStatus, there: There, here: Here, taker: string): string {
  const also = f.to.length > 0 ? `You can make a forwarder to ${some(f.to)} by hand.` : "", refusal = dead(f) ? refusals[f.why] : undefined;
  switch (status) {
    case "here": return "It is here already.";
    case "other": return `A forwarder with this address is here already, and it leads to ${some(here.forwarders.find((one) => one.name === f.name)?.to ?? [])}. If that is not right, change it under Forwarders further down.`;
    case "mailbox": {
      if (refusal) return say(`It is a mailbox on the old server, and a forwarder there ${refusal.does}.`, mailboxFate(f, there, here, taker));
      const to = [f.to.length > 0 ? `${some(f.to)}${f.why === "many" ? " and more" : ""}` : "", goes[f.why] ?? ""].filter(Boolean);
      return `It is a mailbox on the old server that also passes its mail on${to.length > 0 ? ` to ${and(to)}` : ""}. Here an address is one or the other. ${mailboxFate(f, there, here, taker)}`;
    }
    case "taken": return refusal ? `The old server ${refusal.does}. It is a mailbox here, which takes that mail in. Tell whoever uses it.` : "It is a mailbox here, so its mail stays in that mailbox and is not passed on. Tell whoever got it until now.";
    case "needs": return needsWords(lacking(f.to, here), there, here);
    case "stays": {
      const at = arrivesAt(f.name, here), before = beforePlus(f.name);
      if (at) return say(refusal ? `The old server ${refusal.does}.` : "", `Here mail to it arrives at ${address(at, here.domain)}, ${plus}.`,
        refusal ? "" : sameThere(f, at, here) ? "There is nothing to do." : "It is not passed on as it is there. Tell whoever got it until now.");
      if (before && (canBring(there, before) || there.forwarding?.forwarders.some((one) => one.name === before && one.why === ""))) return `Once ${address(before, here.domain)} is here, mail to this address arrives there too, ${plus}.`;
      if (refusal && taker) return `The old server ${refusal.does}. ${here.catch_all ? `Here it goes to the catch-all ${taker}. If that is not right, change it under ${below}.` : `Here it goes to ${taker} with the tick at “${noSuchAddress}”.`}`;
      if (!refusal && refusals[f.why]) return say("On the old server one of the places it leads to takes no mail.", also);
      switch (f.why) {
        case "program": case "file": return say(`It leads to ${goes[f.why]}, and Sifruno has nothing like that. If it is still needed, make a mailbox with this address and let the program read it there over IMAP.`, also);
        case "user": return say(`It leads to ${goes.user}. If its mail is still needed, make a mailbox with this address.`, also);
        case "include": return say(`It leads to ${goes.include}. Make a forwarder by hand to those that are still needed, at most ${maxForwardTo}.`, also);
        case "fail": return "The old server refuses its mail. An address that does not exist is refused here too, so there is nothing to do.";
        case "blackhole": return "The old server throws its mail away and tells nobody. Here such mail is refused and the sender is told, so there is nothing to do.";
        case "defer": return "The old server puts its mail off and delivers none. If its mail is still needed, make a mailbox with this address.";
        case "name": return `Its name is one this server does not take: letters, digits, dots, hyphens and underscores only, with a letter or digit first and last. Choose another address, and tell whoever writes to this one.`;
        case "circle": return "It leads back to itself, by way of other forwarders or straight away. Make it by hand, to where the mail should end up.";
        case "many": return `It leads to more than ${maxForwardTo} addresses, and a forwarder here has at most ${maxForwardTo}. Make it by hand to the ones that need it most, or make a mailbox that everyone reads.`;
      }
      return say("It leads to something Sifruno cannot read. Look in cPanel there, under Forwarders, and make it here by hand if it is still needed.", also);
    }
  }
  return "";
}

function defaultNote(d: OldDefault, status: OldRowStatus, there: There, here: Here, unsure: boolean): string {
  const choose = here.catch_all === "" ? ` Here it is refused and the sender is told. To keep it, choose a mailbox under ${below}.` : "";
  switch (status) {
    case "free": {
      const refused = loose(there, here);
      return say(`That mailbox then also gets the spam sent to guessed addresses${unsure ? "" : ", as it does now"}.`,
        refused.length > 0 ? `Mail to ${few(refused.map((f) => address(f.name, here.domain)))}, which the old server ${refusing(refused)}, then goes there as well.` : "",
        unsure ? `${there.file ? "The backup file does not say" : "The old server did not show"} whether a domain forwarder sends this mail elsewhere instead. Before you make it here, look in cPanel ${there.file ? "on the old server" : "there"}, under ${inCpanel("domain")}.` : "");
    }
    case "refused": return here.catch_all ? `The old server refuses it. Here it goes to the catch-all ${here.catch_all}. If that is not right, change it under ${below}.` : "The old server refuses it, as this one does. There is nothing to do.";
    case "here": return "It is here already.";
    case "other": return `Here it goes to ${here.catch_all}. If that is not right, change it under ${below}.`;
    case "needs": return needsWords([d.name], there, here);
    case "stays": switch (d.why) {
      case "domain": return `This is not in use there, because all of that mail goes to ${there.forwarding?.domain_to || "another domain"}.`;
      case "user": return `It goes to the old hosting account's own mailbox, which does not come along.${choose}`;
      case "blackhole": return "The old server throws it away and tells nobody. Here it is refused and the sender is told, so there is nothing to do.";
      case "address": return `It goes to ${some(d.to)}, and here only a mailbox of this website can take it in.${choose}`;
      case "defer": return `The old server puts it off and delivers none.${choose}`;
    }
      return `It goes to ${goes[d.why] ?? goes.unknown}, and Sifruno has nothing like that.${choose}`;
  }
  return "";
}

function rowOf(f: OldForwarder, there: There, here: Here, taker: string): OldRow {
  const own = here.forwarders.find((one) => one.name === f.name);
  const status: OldRowStatus = own ? f.why === "" && same(own.to, f.to) ? "here" : "other"
    : hasMailbox(there, f.name) ? "mailbox" : hasMailbox(here, f.name) ? "taken" : f.why !== "" ? "stays" : lacking(f.to, here).length > 0 ? "needs" : "free";
  return { name: f.name, status, to: f.to, note: forwarderNote(f, status, there, here, taker) };
}

function defaultRow(d: OldDefault, there: There, here: Here): OldRow {
  const to = d.name ? [address(d.name, there.domain)] : d.to;
  const status: OldRowStatus = d.none ? "refused" : here.catch_all !== "" ? d.why === "" && here.catch_all === to[0] ? "here" : "other"
    : d.why !== "" ? "stays" : hasMailbox(here, d.name) ? "free" : "needs";
  // A domain forwarder overrides the default address, and nobody knows of one.
  const unsure = there.forwarding?.unread.includes("domain") ?? false;
  return { name: "", status, to, note: defaultNote(d, status, there, here, unsure), ...(unsure && { unsure }) };
}

// Every forwarder of the domain and its default address, as things are here
// now: the page's own list is newer than the look. A server without
// forwarders (forwarders_off) can make none. ticked are the rows that will be
// made: with the default address among them, its mailbox gets the mail to
// addresses that the old server refuses.
export function oldRows(there: There, here: Here, ticked: readonly OldRow[] = []): OldRow[] {
  const { forwarders = [], default: fallback } = there.forwarding ?? {}, taker = here.catch_all || (ticked.find((row) => row.name === "")?.to[0] ?? "");
  return [...forwarders.map((f) => rowOf(f, there, here, taker)), ...(fallback ? [defaultRow(fallback, there, here)] : [])];
}
export const canMake = (row: OldRow, here: Pick<Here, "forwarders_off">) => row.status === "free" && !(row.name !== "" && here.forwarders_off);

// Where a row's mail goes when that is no address, in a few words.
export function kindWords(there: There, name: string): string {
  const f = there.forwarding, why = name ? f?.forwarders.find((one) => one.name === name)?.why : f?.default?.none ? "fail" : f?.default?.why;
  return { program: "A program", file: "A file or a program", user: "A hosting account", fail: "Refused", blackhole: "Thrown away", defer: "Put off", include: "A list in a file", unknown: "Something else" }[why as string] ?? "";
}

// The rows that have a tick: those the person ticked (own), and as many of
// the others that can be made as a website may have, but none that may not be
// in use.
export function tickedRows(rows: readonly OldRow[], own: Record<string, boolean>, here: Pick<Here, "forwarders" | "forwarders_off">): OldRow[] {
  const can = rows.filter((row) => canMake(row, here)), chose = (row: OldRow) => Object.hasOwn(own, row.name) ? own[row.name] : undefined;
  let room = maxForwarders - here.forwarders.length - can.filter((row) => row.name !== "" && chose(row)).length;
  return can.filter((row) => chose(row) ?? (!row.unsure && (row.name === "" || room-- > 0)));
}

// Why the ticked rows cannot be made as they are, or "".
export function checkRows(chosen: readonly OldRow[], here: Pick<Here, "forwarders">): string {
  const more = chosen.filter((row) => row.name !== "").length, all = here.forwarders.length + more;
  if (chosen.length === 0) return "Tick at least one row.";
  return more > 0 && all > maxForwarders ? `A website may have at most ${maxForwarders} forwarders, and with these it would have ${all}. Tick fewer.` : "";
}

// ---- Words --------------------------------------------------------------------

export const rowLabel = (row: Pick<OldRow, "name">, domain: string) => row.name ? address(row.name, domain) : noSuchAddress;

const forwardersWord = (n: number) => `${n} forwarder${n === 1 ? "" : "s"}`;

// What is here now, once the ticked ones were made.
export function madeRowsWords(made: readonly OldRow[], domain: string): string {
  const forwarders = made.filter((row) => row.name !== "").length, fallback = made.find((row) => row.name === "");
  return say(forwarders > 0 ? `Made ${forwardersWord(forwarders)}.` : "", fallback ? `Mail to addresses of ${domain} that do not exist now goes to ${fallback.to[0]}.` : "");
}

// ---- Making them --------------------------------------------------------------

// What became of the ticked rows. refused: what the server said of those it
// did not take, by name. problem: what stopped it before the others.
export interface MadeRows { made: OldRow[]; refused: Record<string, string>; problem?: EmailApiError }

// Makes the ticked rows here, one after the other, the default address last.
// Each goes out with the email as the answer before it left it, and only
// while its row can still be made. A refusal is about one row, and the others
// go on. Anything else ends it. After either the page's own read decides: a
// lost answer is none for a row that is here. took gets the email after each,
// and says whether the page is still there.
export async function makeRows(chosen: readonly OldRow[], there: There, email: WebsiteEmail, took: (email: WebsiteEmail, done: number) => boolean): Promise<MadeRows> {
  const refused: Record<string, string> = {};
  const now = (name: string) => oldRows(there, email).find((row) => row.name === name);
  const made = () => chosen.filter((row) => now(row.name)?.status === "here");
  for (const { name } of [...chosen].sort((a, b) => Number(a.name === "") - Number(b.name === ""))) {
    const row = now(name);
    if (!row || !canMake(row, email)) continue;
    try {
      email = name ? await createForwarder(email, name, row.to) : await setCatchAll(email, localName(row.to[0], email.domain));
    } catch (error) {
      if (!(error instanceof EmailApiError)) throw error;
      const next = await getWebsiteEmail(email.account_id).catch(() => undefined);
      if (next) email = next;
      if (now(name)?.status !== "here") {
        if (!next || error.status !== 409 && error.status !== 422) { took(email, made().length); return { made: made(), refused, problem: error }; }
        refused[name] = say(error.why, error.next);
      }
    }
    if (!took(email, made().length)) break;
  }
  return { made: made(), refused };
}

// What is said once all were tried.
export function doneWords({ made, refused }: MadeRows, domain: string): string {
  const left = Object.keys(refused).length;
  return say(madeRowsWords(made, domain), left > 0 ? `${left} could not be made: the row${left === 1 ? "" : "s"} below say${left === 1 ? "s" : ""} why.` : "");
}

// What stopped it, with what is here from before that.
export function stoppedProblem(problem: EmailApiError, made: number, total: number): { what: string; why: string; next: string; technical: string } {
  return { what: problem.message, why: say(problem.why, made > 0 ? `${made} of ${total} ${made === 1 ? "is" : "are"} here.` : ""), next: problem.next, technical: problem.technical };
}

// ---- What else to say -----------------------------------------------------------

// Whether one of these passes mail on to another provider.
export const leadsAway = (rows: readonly OldRow[], domain: string): boolean => rows.some((row) => elsewhere(row.to, domain).length > 0);

// What mail can be lost by.
export const unreadMatters = (forwarding: OldForwarding): boolean => forwarding.unread.some((part) => part === "forwarders" || part === "default" || part === "domain");
// file: they were read out of a backup file.
export const unreadWords = (forwarding: OldForwarding, file = false): string => forwarding.unread.length === 0 ? "" : file ? `${notInFile(forwarding.unread)}, so nobody can tell from here whether there are any. Look in cPanel on the old server, under Email.` : `The old server did not show ${and(forwarding.unread.map((part) => partWords[part]))}, so nobody can tell from here whether there are any. Press Look again, or look in cPanel there, under Email.`;

// What there is no such thing for here.
export function extraWords(there: There): string[] {
  const f = there.forwarding, whole = (names: string[]) => some(names.map((name) => address(name, there.domain)));
  if (!f) return [];
  return [
    f.domain_to ? `Mail to addresses of ${there.domain} that do not exist goes to the same names at ${f.domain_to} on the old server. Make a forwarder here for each of them that is still used.` : "",
    f.autoresponders.length > 0 ? `${whole(f.autoresponders)} ${f.autoresponders.length === 1 ? "answers" : "answer"} by ${f.autoresponders.length === 1 ? "itself" : "themselves"} on the old server. Automatic replies do not come along. Once the mailbox is here, turn one on in its menu on this page.` : "",
    f.lists.length > 0 ? `${whole(f.lists)} ${f.lists.length === 1 ? "is a mailing list" : "are mailing lists"} on the old server, and Sifruno has none. A forwarder can lead to at most ${maxForwardTo} addresses.` : "",
  ].filter(Boolean);
}

// Nothing to show but this: no forwarder, and mail to other addresses refused
// there as here.
export const nothingThere = (there: There): boolean => {
  const f = there.forwarding;
  return f !== undefined && f.unread.length + f.forwarders.length + f.autoresponders.length + f.lists.length === 0 && f.domain_to === "" && f.default?.none === true;
};

// ---- When the domain's mail is switched ---------------------------------------

// What nobody has read of the old server, so that some of it may be missing
// here: without a look in this visit, from a server whose Sifruno is older
// than all this, or because the old server did not show it.
export const notRead = (there: There | undefined): string[] => {
  const unread = there?.forwarding?.unread ?? ["forwarders", "default"];
  return [unread.includes("forwarders") ? "forwarders" : "", unread.includes("default") || unread.includes("domain") ? "the default address" : ""].filter(Boolean);
};

// Where mail to addresses that do not exist goes there. "" when it reaches
// nobody there, or the old server did not show it.
function fallbackThere(there: There): string {
  const f = there.forwarding, d = f?.default;
  if (f?.domain_to) return `the same names at ${f.domain_to}`;
  if (!d || d.none || dead(d)) return "";
  return d.name ? address(d.name, there.domain) : d.to.length > 0 ? some(d.to, 4) : kindWords(there, "").toLowerCase();
}

// What else changes for somebody with the switch, though the address is here
// or has nobody behind it there. Each is half a sentence.
function changes(there: There, here: Here): string[] {
  const f = there.forwarding, d = f?.default, full = (names: readonly string[]) => some(names.map((name) => address(name, here.domain)));
  if (!f) return [];
  const at = (one: OldForwarder) => arrivesAt(one.name, here), own = (one: OldForwarder) => hasMailbox(here, one.name) || hasForwarder(here, one.name);
  const elsewhere = f.forwarders.filter((one) => at(one) !== "" && !sameThere(one, at(one), here)).map((one) => one.name);
  const status = new Map(oldRows(there, here).map((row) => [row.name, row.status]));
  const passed = (...as: OldRowStatus[]) => f.forwarders.filter((one) => !dead(one) && at(one) === "" && as.some((is) => status.get(one.name) === is)).map((one) => one.name);
  const stops = passed("mailbox", "taken"), differs = passed("other");
  const caught = here.catch_all ? loose(there, here) : [], accepted = f.forwarders.filter((one) => dead(one) && own(one)), fallback = here.catch_all ? fallbackThere(there) : "";
  // What the default address there does with it when nobody gets it, and what
  // of all this is only what it says: a domain forwarder would override it.
  const nobody = here.catch_all && !f.domain_to && d && (d.none || dead(d)) ? refusals[d.none ? "fail" : d.why]?.which ?? "" : "", unsure = f.unread.includes("domain");
  const names = (of: OldForwarder[]) => `mail to ${full(of.map((one) => one.name))}, which the old server ${refusing(of)},`;
  return [
    stops.length > 0 ? `mail to ${full(stops)} is no longer passed on as on the old server` : "",
    differs.length > 0 ? `mail to ${full(differs)} is passed on, but not to the same places as on the old server` : "",
    elsewhere.length > 0 ? `mail to ${full(elsewhere)} arrives at the address before the +` : "",
    accepted.length > 0 ? `${names(accepted)} is accepted` : "",
    caught.length > 0 ? `${names(caught)} goes to the catch-all ${here.catch_all}` : "",
    nobody ? `mail to addresses that do not exist, which the old server${unsure ? "'s default address" : ""} ${nobody}, goes to the catch-all ${here.catch_all}` : "",
    fallback && fallback !== here.catch_all ? `mail to addresses that do not exist goes to ${here.catch_all}, ${unsure ? `while the old server's default address leads to ${fallback}` : `not to ${fallback} as on the old server`}` : "",
    f.lists.length > 0 ? `the mailing list${f.lists.length === 1 ? "" : "s"} ${full(f.lists)} ${f.lists.length === 1 ? "does" : "do"} not go on` : "",
    f.autoresponders.length > 0 ? `${full(f.autoresponders)} no longer ${f.autoresponders.length === 1 ? "answers by itself" : "answer by themselves"}` : "",
  ].filter(Boolean);
}

// What a person should know of the old server's forwarders before new mail
// arrives here, or once it does (arrives): nothing when nothing changes for
// anybody. there is the last look of this visit. Without one, or with an
// account service here that is older than all this, nobody has looked.
//
// first is the sentences up to the changes, two of them at the most among
// them. More are a list with a lead of its own; rest comes after it.
export interface NotHere { first: string; lead: string; list: string[]; rest: string }
const onlyFirst = (first: string): NotHere => ({ first, lead: "", list: [], rest: "" });
// An address keeps its first letter.
const asLine = (change: string) => `${change.replace(/^(mail|the) /, (word) => word[0].toUpperCase() + word.slice(1))}.`;

export function notHere(there: There | undefined, here: Here, arrives = false): NotHere {
  if (!there) return onlyFirst(`Whether the old server has forwarders that are not here was not looked up since this page was opened. The card shows them once it is connected, and cPanel there has them under ${inCpanel("forwarders")}.`);
  if (!there.forwarding) return onlyFirst(`The old server's forwarders and default address were not looked up, because the Panel helper on this server is older than this panel. cPanel there has them under ${inCpanel("forwarders", "default")}.`);
  const { unread, forwarders } = there.forwarding, fallback = here.catch_all ? "" : fallbackThere(there), unsure = fallback !== "" && unread.includes("domain");
  const gone = new Set(forwarders.filter((f) => dead(f) || arrivesAt(f.name, here) !== "").map((f) => f.name));
  const left = oldRows(there, here).filter((row) => row.name !== "" && ["free", "needs", "stays"].includes(row.status) && !gone.has(row.name)).map((row) => address(row.name, here.domain));
  const one = left.length === 1, once = arrives ? "" : " once new mail arrives here", is = arrives ? "is" : "will be";
  const fate = here.catch_all ? `${arrives ? "goes" : "will go"} to the catch-all ${here.catch_all}` : `${is} refused`;
  const others = changes(there, here), unknown = unread.filter((part) => !(unsure && part === "domain"));
  const listed = others.length > 2, when = arrives ? "Here" : left.length > 0 ? "Then" : "Once new mail arrives here";
  return {
    first: say(
      left.length > 0 ? `${forwardersWord(left.length)} of the old server ${one ? "is" : "are"} not here: ${some(left)}. Mail to ${one ? "it" : "them"} ${fate}${once}.` : "",
      others.length > 0 && !listed ? `${when === "Then" ? when : `${when},`} ${others.join(", and ")}.` : "",
    ),
    lead: listed ? `${when}:` : "",
    list: listed ? others.map(asLine) : [],
    rest: say(
      !fallback ? "" : unsure ? `Mail to addresses that do not exist ${is} refused here. On the old server it goes to ${fallback}, unless a domain forwarder sends it elsewhere: ${there.file ? "the backup file does not say" : "the old server did not show"} that, so look in cPanel there, under ${inCpanel("domain")}.`
        : `Mail to addresses that do not exist goes to ${fallback} on the old server, and ${is} refused here.`,
      unknown.length > 0 ? `${there.file ? notInFile(unknown) : `The old server did not show ${and(unknown.map((part) => partWords[part]))}`}, so nobody can tell from here what else changes. Look in cPanel there, under ${inCpanel(...unknown)}.` : "",
    ),
  };
}
