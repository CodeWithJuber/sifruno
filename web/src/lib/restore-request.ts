// A customer's request to its host to restore one backup of one website. A
// customer restores its own website itself, except while the website is
// suspended (POST .../backups/restore answers 409 then): this only writes the message, for the customer to send by email, paste
// into the host's support page or chat, or read out on the phone. Nothing
// here sends anything to the panel's server. Pure pieces, so node tests
// check them without a browser (restore-request.test.mjs).

// What the request is about, all of it what the customer's own backups list
// already gives it (GET /api/v1/websites/sites/{account_id}/backups).
export interface RestoreRequestInput {
  domain: string;
  // The backup's time as the list shows it (formatWhen), and as the server
  // gave it (RFC 3339), for the host to match it whatever its time zone.
  when: string;
  time: string;
  // The backup's id: 64 hexadecimal characters, as the admin's restore takes it.
  backupId: string;
  // What the customer typed: what went wrong. Optional.
  note: string;
  // The customer login the request comes from, when known.
  login?: string;
  // The host's name (Settings, Your business), already checked by contactView.
  hostName?: string;
}

// The longest note the request keeps, in letters (as a person counts them).
export const noteMaxLetters = 1000;
// The longest mailto: link the panel builds. Some mail programs and
// browsers cut or refuse links near 2,000 characters; this stays well under.
export const linkMaxLength = 1800;

const lettersOf = (s: string) => Array.from(s);

// The note as it goes into the request: one kind of line break, no control
// characters but line breaks and tabs, no broken surrogate halves (they
// cannot be put in a link), and no blank space at either end.
export function cleanNote(raw: string): string {
  return raw
    .replace(/\r\n?/g, "\n")
    .replace(/[\uD800-\uDBFF](?![\uDC00-\uDFFF])|(?<![\uD800-\uDBFF])[\uDC00-\uDFFF]/g, "�")
    .replace(/[\u0000-\u0008\u000b-\u001f\u007f-\u009f]/g, "")
    .trim();
}

// The first max letters of text, and whether any were left out. One pass.
export function capLetters(text: string, max: number): { text: string; capped: boolean } {
  const letters = lettersOf(text);
  return letters.length <= max ? { text, capped: false } : { text: letters.slice(0, max).join("").trimEnd(), capped: true };
}

export function requestSubject(domain: string): string {
  return `Please restore ${domain} from a backup`;
}

// The request as the customer sends it. Line breaks are "\n"; the mailto:
// link turns them into the "\r\n" mail uses.
export function requestText(input: RestoreRequestInput, note: string): string {
  const name = (input.hostName ?? "").trim();
  const lines = [
    name ? `Hello ${name},` : "Hello,",
    "",
    `Please restore my website ${input.domain} from the backup of ${input.when}.`,
  ];
  if (note) lines.push("", "What went wrong:", note);
  lines.push(
    "",
    "I understand that a restore replaces the website's current files and databases with the ones in the backup. Tell me if you need me to confirm anything first.",
    "",
    `Website: ${input.domain}`,
    `Backup: ${input.when}`,
    ...(input.login ? [`Customer login: ${input.login}`] : []),
    "",
    "Technical details",
    `Backup id: ${input.backupId}`,
    `Backup time (UTC): ${utcTime(input.time)}`,
  );
  return lines.join("\n");
}

// The backup's time in UTC, for the host to match it whatever its time
// zone; a time that cannot be read stays as the server gave it.
export function utcTime(time: string): string {
  const when = new Date(time);
  return Number.isNaN(when.getTime()) ? time : when.toISOString().replace(/\.000Z$/, "Z");
}

// A mailto: link with the subject and body filled in. emailHref is the
// support email as contactView built it ("mailto:support@example.com").
export function mailtoLink(emailHref: string, subject: string, body: string): string {
  return `${emailHref}?subject=${encodeURIComponent(subject)}&body=${encodeURIComponent(body.replace(/\n/g, "\r\n"))}`;
}

export interface PreparedRequest {
  subject: string;
  // The whole request: what the dialog shows and Copy puts on the clipboard.
  text: string;
  // The note's letters in the request, and whether the note was cut to noteMaxLetters.
  noteLetters: number;
  noteCapped: boolean;
  // With a support email: the link, and how many of the note's letters it
  // holds (fewer than the request when the link would grow too long).
  mail?: { href: string; noteLetters: number; capped: boolean };
}

// The request, and with a support email its mailto: link. A long note is
// cut at noteMaxLetters; the link may hold fewer of its letters, so that it
// stays under linkMaxLength. Copy always has the whole request.
export function prepareRequest(input: RestoreRequestInput, emailHref?: string): PreparedRequest {
  const { text: note, capped } = capLetters(cleanNote(input.note), noteMaxLetters);
  const letters = lettersOf(note);
  const subject = requestSubject(input.domain);
  const text = requestText(input, note);
  const out: PreparedRequest = { subject, text, noteLetters: letters.length, noteCapped: capped };
  if (!emailHref) return out;
  const linkWith = (count: number) => {
    const kept = count === letters.length ? note : `${letters.slice(0, count).join("").trimEnd()}…`;
    return mailtoLink(emailHref, subject, requestText(input, count === 0 ? "" : kept));
  };
  if (linkWith(letters.length).length <= linkMaxLength) return { ...out, mail: { href: linkWith(letters.length), noteLetters: letters.length, capped: false } };
  // The most letters that fit: the link grows with each letter, so search.
  let low = 0;
  let high = letters.length - 1;
  if (linkWith(0).length > linkMaxLength) return out;
  while (low < high) {
    const mid = Math.ceil((low + high) / 2);
    if (linkWith(mid).length <= linkMaxLength) low = mid; else high = mid - 1;
  }
  return { ...out, mail: { href: linkWith(low), noteLetters: low, capped: true } };
}

// What the dialog says about a cut note; "" when nothing was cut.
export function capNotice(prepared: PreparedRequest): string {
  const parts: string[] = [];
  if (prepared.noteCapped) parts.push(`Your note is longer than ${noteMaxLetters.toLocaleString("en")} letters, so the request keeps the first ${noteMaxLetters.toLocaleString("en")}.`);
  if (prepared.mail?.capped) {
    parts.push(prepared.mail.noteLetters === 0
      ? "The email has no room for your note, so it is left out of the email. Copy the request to send all of it."
      : `The email has room for the first ${prepared.mail.noteLetters.toLocaleString("en")} letters of your note. Copy the request to send all of it.`);
  }
  return parts.join(" ");
}

// The sentence after Copy, for the live region and beside the button.
export const copiedText = { done: "The request is copied. Paste it into an email, a support page or a chat.", failed: "The request could not be copied. Select the text under “The whole request” and copy it yourself." } as const;
