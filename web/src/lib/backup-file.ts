import type { BackupFile, BackupFileType } from "./site-backups-api";
import type { FileEntry } from "./files-api";

// One file or folder out of a backup: which ones can be restored by
// themselves, the name proposed for a copy, and the words for what the
// website has there now. The server checks all of it again
// (internal/hostaccounts/backup_files.go); this is the preview.

// The home folder and public_html come back with a whole restore, and
// .lsns is the web server's own.
export function whyNotAlone(path: string, type: BackupFileType): string {
  if (type === "link") return "A link is not restored by itself. Restore the folder it is in.";
  if (type === "other") return "This is not a file or folder, so it is not in a restore.";
  if (path === "public_html") return "Open it to restore something inside it. To bring all of it back, use Restore beside the backup.";
  if (path === ".lsns" || path.startsWith(".lsns/")) return "The web server makes this folder itself.";
  return "";
}

const bytes = (name: string) => new TextEncoder().encode(name).length;

// index.php of the backup of 24 November: index-backup-2026-11-24.php. A
// leading dot belongs to the name (.htaccess has no extension), and a
// folder has none. taken are the names the website has in that folder now.
export function copyNameFor(name: string, type: BackupFileType, day: string, taken: ReadonlySet<string>): string {
  const dot = type === "file" ? name.lastIndexOf(".") : -1;
  const [stem, ext] = dot > 0 ? [name.slice(0, dot), name.slice(dot)] : [name, ""];
  for (let n = 1; ; n++) {
    const end = `-backup-${day}${n > 1 ? `-${n}` : ""}${ext}`;
    const letters = [...stem];
    while (letters.length && bytes(letters.join("") + end) > 255) letters.pop();
    const proposed = letters.join("") + end;
    if (!taken.has(proposed)) return proposed;
  }
}

// The day of a backup in the server's own timezone, as YYYY-MM-DD.
export function backupDay(iso: string, timezone: string): string {
  const options: Intl.DateTimeFormatOptions = { year: "numeric", month: "2-digit", day: "2-digit" };
  let parts: Intl.DateTimeFormatPart[];
  try { parts = new Intl.DateTimeFormat("en-US", { ...options, timeZone: timezone || undefined }).formatToParts(new Date(iso)); } catch { parts = new Intl.DateTimeFormat("en-US", { ...options, timeZone: "UTC" }).formatToParts(new Date(iso)); }
  const part = (type: string) => parts.find((p) => p.type === type)?.value ?? "";
  return `${part("year")}-${part("month")}-${part("day")}`;
}

// What the website has under that name now: the entry, nothing, or no
// folder to look in any more; unknown when it could not be read.
export type Now = { state: "there"; entry: FileEntry } | { state: "free" } | { state: "no-folder" } | { state: "unknown" };

// Why "Restore here" cannot work, before anything is asked of the server.
export function whyNotHere(item: Pick<BackupFile, "type">, now: Now): string {
  if (now.state !== "there" || now.entry.type === item.type) return "";
  const has = { file: "a file", folder: "a folder", link: "a link", other: "something else" }[now.entry.type];
  return `The website has ${has} under this name now, which a ${item.type} cannot replace.`;
}

// What "Restore here" does, for the item and what is there now.
export function hereEffect(item: Pick<BackupFile, "type">, now: Now): string {
  const first = "First, the website is backed up as it is now.";
  if (now.state === "free") return `${first} Then the ${item.type} is put back where it was.`;
  if (item.type === "folder") return `${first} Then every file the backup has in this folder replaces the one there now. Files added since the backup stay.`;
  return `${first} Then this file replaces the one there now.`;
}
export const copyEffect = "The copy goes beside the original, in the same folder. Nothing on the website is replaced.";
