import { hostLabel } from "./your-host";
import type { MailCheck, MailCheckKind, MailCheckState, MailHealth } from "./mail-health-api";

// The words of Mail health (email/MailHealth.tsx): one verdict, then a line
// per check in plain words with its technical name small beside it, and for
// each problem why it matters and what to do, by who is reading and where
// the domain's DNS is. Pure, so node tests read every state without a
// browser. Names from DNS are parts of their own ({ name }), which the
// screen puts in <bdi>.

export type Words = (string | { name: string })[];
export type Tone = "success" | "warning" | "danger" | "neutral";

export const healthTitle = "Mail health";
export const healthIntro = "Whether mail from this domain should reach inboxes, as other mail servers see its DNS now.";
export const checkAgainLabel = "Check again";
export const checkingLabel = "Checking…";
export const writeLabel = "Write the records";

export const checkWords: Record<MailCheckKind, { title: string; technical: string }> = {
  mx: { title: "Mail comes to this server", technical: "MX" },
  spf: { title: "This server may send for the domain", technical: "SPF" },
  dkim: { title: "Messages carry the domain's signature", technical: "DKIM" },
  dmarc: { title: "Providers know what to do with fakes", technical: "DMARC" },
  ptr: { title: "This server's address has a matching name", technical: "Reverse DNS (PTR)" },
};

export const stateWords: Record<MailCheckState, { label: string; tone: Tone }> = {
  ok: { label: "OK", tone: "success" },
  fix: { label: "Needs fixing", tone: "warning" },
  not_checked: { label: "Could not be checked", tone: "neutral" },
};

export function verdictWords(health: Pick<MailHealth, "verdict" | "to_fix">): { tone: Tone; words: string } {
  switch (health.verdict) {
    case "ok": return { tone: "success", words: "Mail from this domain should reach inboxes." };
    case "spam": return { tone: "warning", words: `Some mail may land in spam: ${health.to_fix} ${health.to_fix === 1 ? "thing" : "things"} to fix.` };
    case "refused": return { tone: "danger", words: "Mail from this domain is refused by big providers: fix this first." };
    case "unknown": return { tone: "neutral", words: "Nothing to fix was found, but some checks could not be done. Check again in a minute." };
  }
}

// The lines in the order to read them: what needs fixing, then what could
// not be checked, then what is OK (folded away by the screen).
export function ordered(checks: readonly MailCheck[]): { problems: MailCheck[]; ok: MailCheck[] } {
  const rank = { fix: 0, not_checked: 1, ok: 2 } as const;
  const sorted = [...checks].sort((a, b) => rank[a.state] - rank[b.state]);
  return { problems: sorted.filter((c) => c.state !== "ok"), ok: sorted.filter((c) => c.state === "ok") };
}

// Some answers came from this server's resolver, which may keep an old one.
export const fallbackNote = "Some answers came from this server's DNS resolver instead of the domain's own name server. A change made in the last hour may not show yet.";

// How to fix a line. write: the Email page writes the records into the zone
// here; add: the records go in at the company that runs the domain's DNS;
// address: the company that runs this server's address sets the PTR record
// (records to copy for an admin); none: words only.
export type FixWay = "write" | "add" | "address" | "none";

export interface LineView {
  // Why, for a line that is not OK; a short note on an OK one.
  why?: Words;
  next?: Words;
  fix: FixWay;
  // "Add this record …" before the records to copy.
  lead?: string;
}

export interface Reader {
  // A customer's login: never sent to a place it cannot go.
  customer: boolean;
  // The host's name (Settings, Your business), for "ask your host".
  hostName?: string;
  // This login may write the records into the zone here now.
  canWrite: boolean;
}

const checkLater: Words = ["Check again in a minute."];

export function lineView(c: MailCheck, health: Pick<MailHealth, "domain" | "mail_host" | "address" | "zone">, reader: Reader): LineView {
  const host = hostLabel(reader.hostName);
  const mailHost = { name: health.mail_host };
  const address = { name: health.address ?? "" };
  // Records for the domain's zone: written here, added elsewhere, or asked for.
  const zoneFix = (): Pick<LineView, "next" | "fix" | "lead"> => {
    if (c.records.length === 0) return { fix: "none" };
    if (health.zone === "hosted") return reader.canWrite
      ? { fix: "write", next: [`${writeLabel} above puts ${c.records.length === 1 ? "it" : "them"} into the domain's zone on this server.`] }
      : { fix: "none", next: [`Ask ${host} to write the email records for this website.`] };
    const one = c.records.length === 1;
    const change = c.check === "spf" && c.found.length > 0;
    return { fix: "add", lead: change ? "Change the SPF record at the company that runs your DNS to this value, then check again:" : `Add ${one ? "this record" : "these records"} at the company that runs your DNS, then check again:` };
  };
  if (c.state === "not_checked") {
    switch (c.problem) {
      case "timeout": return { why: ["DNS did not answer in time."], next: checkLater, fix: "none" };
      case "failed": return { why: ["DNS answered with an error."], next: checkLater, fix: "none" };
      case "pending": return { why: ["This server has not made the domain's signing key yet."], next: ["Check again in a few minutes."], fix: "none" };
      case "no_address": return {
        why: [`The panel does not know this server's public IPv4 address, so it cannot tell ${c.check === "ptr" ? "what the address is called" : "whether the SPF record allows it"}.`],
        next: [reader.customer ? `Ask ${host} to look at this.` : "Give the panel this server's public address (install.sh --public-ip), then check again."], fix: "none",
      };
      default: return { fix: "none" };
    }
  }
  if (c.state === "ok") {
    if (c.note === "policy_none") return { why: ["It asks providers only to report fakes (p=none), which is a safe start."], fix: "none" };
    if (c.note === "other_name") return { why: ["The name is ", { name: c.found[0] ?? "" }, ", not ", mailHost, ". That works while it leads back to the address."], fix: "none" };
    return { fix: "none" };
  }
  switch (c.check) {
    case "mx": switch (c.problem) {
      case "missing": return { why: ["The domain has no MX record, so other mail servers do not know where to deliver its mail."], ...zoneFix() };
      case "elsewhere": return { why: ["The domain's MX record names another mail server, so its mail goes there, not to this server."], ...zoneFix() };
      case "partly": return { why: ["The domain's MX records name this server and others, so some of its mail goes elsewhere."], ...zoneFix() };
      default: return { why: ["The domain's MX record says it takes no mail."], ...zoneFix() };
    }
    case "spf": switch (c.problem) {
      case "missing": return { why: ["The domain has no SPF record, so providers cannot tell that this server may send its mail."], ...zoneFix() };
      case "several": return { why: ["The domain has more than one SPF record, and providers then ignore all of them."], next: ["Keep one SPF record: put what the others allow into it, then delete the others."], fix: "none" };
      case "too_many_lookups": return { why: ["The domain's SPF record needs more than 10 DNS lookups, so providers treat it as broken."], next: ["Take out include: terms for services the domain no longer sends through, or put ip4: addresses in their place."], fix: "none" };
      case "broken": return { why: ["The domain's SPF record has a mistake, so providers cannot use it."], next: ["Correct the record. Technical details show what is wrong."], fix: "none" };
      default: return c.note === "needs_mx"
        ? { why: ["The SPF record lets the domain's mail servers send, but the MX record does not name this server."], next: ["Fix where mail comes first: this record then allows this server too."], fix: "none" }
        : { why: ["The domain's SPF record does not let this server send its mail."], ...zoneFix() };
    }
    case "dkim": return c.problem === "different"
      ? { why: ["The domain's DKIM record holds another key than the one this server signs with."], ...zoneFix() }
      : { why: ["The domain has no DKIM record with this server's signing key, so providers cannot check the signature on its mail."], ...zoneFix() };
    case "dmarc": switch (c.problem) {
      case "missing": return { why: ["The domain has no DMARC record, so providers decide alone what to do with mail that fakes it."], ...zoneFix() };
      case "several": return { why: ["The domain has more than one DMARC record, and providers then ignore all of them."], next: ["Delete all but one."], fix: "none" };
      default: return { why: ["The domain's DMARC record has no valid policy (p=), so providers ignore it."], next: ["Correct the record. Technical details show what is wrong."], fix: "none" };
    }
    case "ptr": {
      const why: Words = c.problem === "not_back"
        ? ["This server's address ", address, " is called ", { name: c.found[0] ?? "" }, ", but that name does not lead back to the address. Big providers refuse mail from it."]
        : ["This server's address ", address, " has no name. Big providers refuse mail from an address without one."];
      if (reader.customer) return { why, next: [`Only the company that runs this server can set it. Ask ${host} to give the address the name `, mailHost, "."], fix: "none" };
      return { why, next: ["Only the company that runs this server can set it, often as Reverse DNS or PTR in its control panel. Give ", address, " the name ", mailHost, ", and make sure that name leads to the address."], fix: "address", lead: "The record to ask for:" };
    }
  }
}

// What the check looked at, for its Technical details.
export function technicalLines(c: MailCheck, health: Pick<MailHealth, "name_server">): string[] {
  const out: string[] = [];
  if (c.name) out.push(`${checkWords[c.check].technical} of ${c.name}`);
  if (c.source === "name_server") out.push(`Asked the domain's name server${health.name_server ? ` ${health.name_server}` : ""}.`);
  if (c.source === "resolver") out.push("Asked this server's DNS resolver; it may keep an answer for a while after a change.");
  if (c.name) out.push(c.found.length === 0 ? "DNS gave no record." : `DNS gave: ${c.found.join(" | ")}`);
  if (c.technical) out.push(c.technical);
  return out;
}

// The announcement when a check ends.
export function announce(health: Pick<MailHealth, "verdict" | "to_fix">): string {
  return `Mail checked. ${verdictWords(health).words}`;
}

// After a write: DNS may take a moment to show the new records.
export const afterWrite = "The records were written. The check below asks DNS again now; if a record still shows as missing, check again in a minute.";
