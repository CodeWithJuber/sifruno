// "Find in this folder" on a website's Files page: filters the names of the
// folder shown, as listed by the server, in the browser. Nothing is sent and
// no subfolder is searched.
//
// The rules, kept small so a result is predictable:
// - Case and accents are ignored: "readme" finds README.md, "cafe" finds
//   café.txt. Letters are compared after Unicode decomposition with their
//   combining marks removed.
// - Plain text matches anywhere in the name: "config" finds wp-config.php.
// - With * (any characters) or ? (one character) the pattern must match the
//   whole name: "*.php" finds index.php but not index.php.bak.
// - Spaces at the ends of what was typed are ignored.

export interface Named { name: string }

// The form two names are compared in.
export function foldName(value: string): string {
  return value.normalize("NFD").replace(/\p{M}+/gu, "").toLowerCase();
}

const wildcard = /[*?]/;

// Whether name matches a pattern of plain characters, * and ?, as a whole.
// It walks both once and, on a mismatch, goes back only to the last *, so
// the work is at most name length times pattern length. A regular
// expression built from the pattern (".*" for each *) is not used: with
// several * it can take minutes on one long name and freeze the page.
export function wildcardMatch(pattern: readonly string[], name: readonly string[]): boolean {
  let p = 0;
  let n = 0;
  let star = -1;
  let resume = 0;
  while (n < name.length) {
    if (p < pattern.length && pattern[p] === "*") { star = p; p += 1; resume = n; continue; }
    if (p < pattern.length && (pattern[p] === "?" || pattern[p] === name[n])) { p += 1; n += 1; continue; }
    if (star < 0) return false;
    // The last * takes one more character of the name.
    p = star + 1;
    resume += 1;
    n = resume;
  }
  while (p < pattern.length && pattern[p] === "*") p += 1;
  return p === pattern.length;
}

// A test for one name, or undefined when nothing was typed (all match).
export function nameMatcher(query: string): ((name: string) => boolean) | undefined {
  const wanted = foldName(query.trim());
  if (!wanted) return undefined;
  if (!wildcard.test(wanted)) return (name) => foldName(name).includes(wanted);
  // By character, not by UTF-16 unit, so ? is one emoji as well as one letter.
  const pattern = Array.from(wanted);
  return (name) => wildcardMatch(pattern, Array.from(foldName(name)));
}

// The entries whose names match, in the order given.
export function filterEntries<T extends Named>(entries: readonly T[], query: string): T[] {
  const matches = nameMatcher(query);
  return matches ? entries.filter((entry) => matches(entry.name)) : [...entries];
}

export const findActive = (query: string) => query.trim() !== "";

// The count beside the field: "12 of 340 match".
export function findCountText(shown: number, total: number, format: (n: number) => string = String): string {
  return `${format(shown)} of ${format(total)} ${shown === 1 ? "matches" : "match"}`;
}

// What a screen reader hears once typing has paused.
export function findAnnouncement(query: string, shown: number, total: number, format: (n: number) => string = String): string {
  if (!findActive(query)) return `Showing all ${format(total)} ${total === 1 ? "entry" : "entries"} in this folder.`;
  if (shown === 0) return `Nothing in this folder matches ${query.trim()}.`;
  return `${findCountText(shown, total, format)} ${query.trim()}.`;
}

// The field's hint: it searches this folder only. A folder the server cut
// short or that holds names the file manager cannot show is searched only
// in the names listed.
export function findHint(folderLabel: string, partial: boolean): string {
  const base = `Searches the names in ${folderLabel} only, not inside its folders. * matches any characters, as in *.php.`;
  return partial ? `${base} Only the names listed here are searched.` : base;
}
