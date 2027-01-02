import type { WebsiteNote } from "./websites-api";

// The admin's own note of a website: what the host wants to remember about
// it. Only an admin's own session gets one from the server; a customer never
// does. The field's words, its limit, the cleaning and the problem sentences
// (the same rules and words as the server's internal/adminnote Clean; both
// test the same cases), and what a list shows of a long one. A note is the
// admin's own text: the screens draw it as text with its line breaks,
// isolated with dir="auto", never as markup.

// At most 1000 letters, counted as a person counts them (Unicode code
// points, as the server counts runes), not bytes.
export const noteLimit = 1000;

export const noteLabel = "Note";
export const noteWho = "Only the admins of this panel see it. The website's customer never does.";
export const noteHint = "For example: pays by bank transfer; ask before an update.";
export const noNote = "None. Write down what you want to remember about this website; its customer never sees it.";
export const noteNotKnown = "The panel could not read its notes, so it does not know whether there is one. Saving one says what is wrong.";
// Above the Websites list, where a row without a note would read as none.
export const notesNotKnown = "The panel could not read your notes, so the list shows none and a search does not find their words. Saving a note says what is wrong.";

// Every way a new line is written becomes one line feed, then Go's
// unicode.IsSpace set is trimmed at both ends. Built from strings: a regular
// expression literal holding U+2028 does not survive the type stripping the
// node tests load modules through.
const lineBreaks = new RegExp("\\r\\n|[\\r\\v\\f\\u0085\\u2028\\u2029]", "g");
const spaces = "[\\t\\n\\v\\f\\r \\u0085\\u00a0\\u1680\\u2000-\\u200a\\u2028\\u2029\\u202f\\u205f\\u3000]+";
const edges = new RegExp(`^${spaces}|${spaces}$`, "g");
// Only letters nobody can see, such as a zero-width space, is no note.
const seenLetter = new RegExp("[^\\s\\p{Cf}]", "u");
export function cleanNote(raw: string): string {
  const note = raw.replace(lineBreaks, "\n").replace(edges, "");
  return seenLetter.test(note) ? note : "";
}

// Letters in the note, as the limit counts them, in one pass.
function letters(text: string): number {
  let n = 0;
  for (const _ of text) n++;
  return n;
}

const loneSurrogate = /[\uD800-\uDBFF](?![\uDC00-\uDFFF])|(?<![\uD800-\uDBFF])[\uDC00-\uDFFF]/;
// A control character other than a tab and a line feed.
const hidden = new RegExp("(?![\\t\\n])\\p{Cc}", "u");

// What is wrong with a note, in the server's words; "" when it can be sent.
// The notice to customers has the same rules (customer-notice.ts), and so has
// a customer's request and its answer (customer-requests.ts).
export function noteProblem(raw: string, what = "The note", limit = noteLimit): string {
  if (loneSurrogate.test(raw)) return `${what} is not valid text. Nothing changed.`;
  const note = cleanNote(raw);
  if (hidden.test(note)) return `${what} has a hidden control character. Write it again without it. Nothing changed.`;
  const n = letters(note);
  if (n > limit) return `${what} is ${n} letters long; it can be at most ${limit}. Shorten it. Nothing changed.`;
  return "";
}

// The field's count: "23 of 1000 letters"; over the limit, by how much.
export function noteCount(raw: string, limit = noteLimit): string {
  const n = letters(cleanNote(raw));
  return n > limit ? `${n} of ${limit} letters: ${n - limit} too many` : `${n} of ${limit} letters`;
}

// A website with the note it has now, or with none. Whether the notes could
// be read was said by an older answer, and a saved note answers it.
export function withNote<T extends { note?: WebsiteNote; note_unknown?: true }>(site: T, note: WebsiteNote | undefined): T {
  const { note: _old, note_unknown: _unknown, ...rest } = site;
  return { ...rest, ...(note ? { note } : {}) } as T;
}

// The part of a note a list has room for, on one line. A search that found
// the website by a word further on shows the note from there, so the reader
// sees why it is listed.
const previewLetters = 90;
export function notePreview(text: string, query = ""): string {
  const line = [...text.replace(/\s+/g, " ").trim()];
  if (line.length <= previewLetters) return line.join("");
  const lower = line.map((letter) => letter.toLowerCase());
  const found = query.toLowerCase().split(/\s+/).filter(Boolean).map((word) => {
    const at = lower.join("").indexOf(word);
    // The place as letters: an emoji is one letter and two units.
    return at < 0 ? -1 : [...lower.join("").slice(0, at)].length;
  }).filter((at) => at >= 0);
  const first = found.length ? Math.min(...found) : 0;
  // Whole while it is near the beginning, and never less than there is room for.
  const start = first < previewLetters - 20 ? 0 : Math.min(first - 20, line.length - previewLetters);
  const end = start + previewLetters;
  let part = line.slice(start, end).join("");
  // Cut between words, where there is a place for it near the ends.
  if (start > 0) part = part.replace(/^\S{0,15}\s/, "");
  if (end < line.length && line[end] !== " ") part = part.replace(/\s\S{0,15}$/, "");
  return `${start > 0 ? "…" : ""}${part.trim()}${end < line.length ? "…" : ""}`;
}

// Who wrote it, in a person's words; changed is already a date in words.
export function noteChanged(note: Pick<WebsiteNote, "changed_by">, changed: string): string {
  return `${note.changed_by ? `By ${note.changed_by}` : "Written with the access key"}, ${changed}.`;
}

export const noteSaved = (domain: string, note: WebsiteNote | undefined): string => note ? `The note of ${domain} was saved.` : `The note of ${domain} was removed.`;
