import { contactHost, hostLabel, onlyYourHostCan } from "./your-host";

// The reason an admin gives when suspending a website, which the website's
// customer reads: the field's words, its limit, the trimming and the
// problem sentences (the same rules and words as the server's
// internal/suspendnote CleanReason; both test the same cases), what a
// suspend sends, and the sentences each reader sees. On screen it is
// "Reason", never a note. It is the admin's own text: the screens draw it
// as text, isolated with dir="auto", never as markup.

// At most 200 letters, counted as a person counts them (Unicode code
// points, as the server counts runes), not bytes.
export const reasonLimit = 200;

export const reasonLabel = "Reason, shown to the customer";
export const reasonHint = "Optional. For example: Invoice 1042 is unpaid. The customer sees it on the website's page; visitors of the website do not.";
export const changeReasonHint = "The customer sees it on the website's page; visitors of the website do not. Leave it empty to remove the reason.";

// Go's unicode.IsSpace set, so the panel trims exactly what the server
// trims (String.prototype.trim also removes U+FEFF and keeps U+0085).
// Built from a string: a regular expression literal holding U+2028 does
// not survive the type stripping the node tests load modules through.
const spaces = "[\\t\\n\\v\\f\\r \\u0085\\u00a0\\u1680\\u2000-\\u200a\\u2028\\u2029\\u202f\\u205f\\u3000]+";
const edges = new RegExp(`^${spaces}|${spaces}$`, "g");
export function trimReason(raw: string): string {
  return raw.replace(edges, "");
}

// Letters in the reason, as the limit counts them. One pass over the
// string; a pasted megabyte costs one count.
export function reasonLetters(text: string): number {
  let n = 0;
  for (const _ of text) n++;
  return n;
}

const loneSurrogate = /[\uD800-\uDBFF](?![\uDC00-\uDFFF])|(?<![\uD800-\uDBFF])[\uDC00-\uDFFF]/;
const lineBreak = new RegExp("[\\n\\r\\v\\f\\u0085\\u2028\\u2029]");
const control = /\p{Cc}/u;

// What is wrong with a reason, after trimming, in the server's words; ""
// when it can be sent.
export function reasonProblem(raw: string): string {
  if (loneSurrogate.test(raw)) return "The reason is not valid text. Nothing changed.";
  const reason = trimReason(raw);
  if (lineBreak.test(reason)) return "The reason has a line break. Write it on one line. Nothing changed.";
  if (control.test(reason)) return "The reason has a control character, such as a tab. Remove it. Nothing changed.";
  const n = reasonLetters(reason);
  if (n > reasonLimit) return `The reason is ${n} letters long; it can be at most ${reasonLimit}. Shorten it. Nothing changed.`;
  return "";
}

// The field's count: "23 of 200 letters"; over the limit, by how much.
export function reasonCount(raw: string): string {
  const n = reasonLetters(trimReason(raw));
  return n > reasonLimit ? `${n} of ${reasonLimit} letters: ${n - reasonLimit} too many` : `${n} of ${reasonLimit} letters`;
}

// What a suspend sends besides state and the revision. A first suspend
// with an empty field sends no reason, as before reasons existed. Changing
// the reason of a suspended website always sends one: empty removes it,
// while a suspend sent without the key keeps the reason there is.
export function reasonBody(raw: string, changing: boolean): { reason?: string } {
  const reason = trimReason(raw);
  return changing || reason !== "" ? { reason } : {};
}

// "Reason: “Invoice 1042 is unpaid”": the admin's words, marked as quoted.
// The screens put the quoted words in their own element (dir="auto").
// A sentence kept as data; it is translated where it is drawn.
const msg = <Text extends string>(text: Text): Text => text;

export const reasonPrefix = msg("Reason:");
export function reasonSentence(reason: string): string {
  return `${reasonPrefix} “${reason}”`;
}

// A customer's suspended line: who suspended it, and what that does.
export function customerSuspendedLine(name?: string): string {
  return `Suspended by ${hostLabel(name)}: visitors get an error page instead of the website.`;
}

// A customer's next step for a suspended website: only its host resumes
// it, and the host is the one to ask about the reason.
export function customerSuspendedNext(name?: string): string {
  return `${onlyYourHostCan("resume it", name)} ${contactHost(name)}`;
}

// The admin's Settings row: since when, when the panel kept the time.
// since is already a date in words (the screen formats it).
export function adminSuspendedState(since?: string): string {
  return since ? `Suspended since ${since}: visitors see an error page.` : "Suspended: visitors see an error page.";
}
export const noReasonGiven = "No reason given. The customer sees only that the website is suspended.";

// Who suspended it or last changed the reason, in a person's words. The
// panel's journal names its admin "local-operator" (an API token acts as
// the admin too); any other name is shown as the journal has it.
export function suspendedBy(actor: string): string {
  if (actor === "local-operator") return "By an admin";
  return `By ${actor.startsWith("admin:") ? `admin ${actor.slice("admin:".length)}` : actor}`;
}

// What Saving the reason said.
export function reasonSaved(domain: string, reason: string): string {
  return reason ? `The reason was saved. ${domain} stays suspended, and its customer sees the new reason.` : `The reason was removed. ${domain} stays suspended.`;
}
