import type { CompressResult, FileEntry } from "./files-api";
import { archiveKind, baseName, checkName, folderLabel, joinPath, lsnsFolder, maxCompressNameBytes, maxCompressNames } from "./files-api";
import { formatBytes } from "./format";

// Compressing files on a website's Files page: which rows offer it, the
// .zip's name, what the dialog says, and the line that says what happened.
// Pure pieces, so node tests check every sentence; SiteFiles.tsx draws them
// and files-api.ts sends the request.

// A folder's menu offers Compress, except OpenLiteSpeed's working folder
// and what is in it: the server reads nothing there. path is the folder's.
export const canCompress = (entry: Pick<FileEntry, "type">, path: string) =>
  entry.type === "folder" && path !== lsnsFolder && !path.startsWith(`${lsnsFolder}/`);

// What the .zip is named after: the one ticked name, or the folder that
// holds several ("files" in the home folder).
export const zipStem = (names: readonly string[], folder: string) => names.length === 1 ? names[0] : baseName(folder) || "files";

// The .zip's proposed name: stem.zip, or stem-2.zip, stem-3.zip … when the
// folder already holds that name. A stem too long for a name is "archive".
export function zipName(stem: string, taken: ReadonlySet<string>): string {
  const named = (n: number) => `${stem}${n > 1 ? `-${n}` : ""}.zip`;
  for (let n = 1; ; n += 1) {
    const name = stem && checkName(named(n)) === undefined ? named(n) : `archive${n > 1 ? `-${n}` : ""}.zip`;
    if (!taken.has(name)) return name;
  }
}

// What is wrong with a typed .zip name, or undefined. taken: the names in
// the folder the .zip goes in, when it was read.
export function zipNameProblem(name: string, taken: ReadonlySet<string>): string | undefined {
  const wrong = checkName(name);
  if (wrong) return wrong;
  if (archiveKind(name) !== "zip") return "The name must end in .zip: a compress makes a .zip archive.";
  if (taken.has(name)) return `A file or folder named ${name} is already here, and a compress never replaces one. Choose another name.`;
  return undefined;
}

export const zipTo = (folder: string, name: string) => joinPath(folder, name);

// What goes into the .zip: a folder (its contents, at the .zip's top), or
// the names ticked in folder.
export type CompressWhat = { folder: string; entry: FileEntry; entries?: undefined } | { folder: string; entries: FileEntry[]; entry?: undefined };

export function compressWhat(what: CompressWhat, format: (n: number) => string = String): string {
  const where = folderLabel(what.folder);
  if (what.entry) return `Everything in ${what.entry.name} goes into the .zip, at its top. The .zip is made beside it, in ${where}.`;
  if (what.entries.length === 1) return `${what.entries[0].name} goes into the .zip, which is made beside it, in ${where}.`;
  return `The ${format(what.entries.length)} ticked files and folders go into the .zip, which is made beside them, in ${where}.`;
}

// The first few ticked names, and how many more there are.
export function tickedList(entries: readonly FileEntry[], max: number, format: (n: number) => string = String): { shown: string[]; more: string } {
  const rest = entries.length - max;
  return { shown: entries.slice(0, max).map((entry) => entry.name), more: rest > 0 ? `and ${format(rest)} more` : "" };
}

// Why the ticked entries are more than one compress takes, or undefined.
export function tickedProblem(entries: readonly FileEntry[], format: (n: number) => string = String): string | undefined {
  if (entries.length > maxCompressNames) return `${format(entries.length)} are ticked, more than the ${format(maxCompressNames)} one compress takes. Compress the folder that holds them instead, from its menu, or tick fewer.`;
  const bytes = entries.reduce((sum, entry) => sum + new TextEncoder().encode(entry.name).length, 0);
  if (bytes > maxCompressNameBytes) return "The ticked names are too long together: one compress takes 32 KiB of names. Compress the folder that holds them instead, from its menu, or tick fewer.";
  return undefined;
}

// What the dialog says before anything is sent.
export const compressRules = "Links, devices, pipes and sockets are left out. Links are never followed. Only the website’s user can read the .zip (0600). If compression fails, no .zip is made.";
export const extractWarning = "Files cannot extract an empty ZIP, a file over 1 GiB, or a ZIP that expands to more than 16 MiB and more than 200 times its size. For large or highly compressed archives, use SFTP to download and extract them locally.";

function externalExtraction(result: CompressResult) {
  return (result.files === 1 && result.bytes > 2 ** 30) ||
    (result.bytes > 16 * 2 ** 20 && result.bytes > 200 * result.size);
}

export function compressNeedsAttention(result: CompressResult) {
  return result.files + result.folders === 0 || externalExtraction(result) ||
    result.links + result.special + result.locked + result.unusable > 0;
}

export const compressButton = "Compress";

const plural = (n: number, one: string, many: string, format: (n: number) => string) => `${format(n)} ${n === 1 ? one : many}`;
const were = (n: number) => n === 1 ? "was" : "were";

// The line the page shows after a compress: the .zip, its size, what went
// in, then what was left out. format writes a count in the reader's language.
export function compressSummary(r: CompressResult, format: (n: number) => string = String): string {
  const made = `Made ${baseName(r.path)} (${formatBytes(r.size)})`;
  const parts: string[] = [];
  if (r.files > 0 || r.folders > 0) {
    const packed = [r.files > 0 ? plural(r.files, "file", "files", format) : "", r.folders > 0 ? plural(r.folders, "folder", "folders", format) : ""].filter(Boolean).join(" and ");
    parts.push(`${made} from ${packed}.`);
  } else {
    parts.push(`${made}, but there was nothing in it to compress.`);
  }
  if (r.links > 0) parts.push(`${plural(r.links, "link", "links", format)} ${were(r.links)} left out.`);
  if (r.special > 0) parts.push(`${plural(r.special, "device, pipe or socket", "devices, pipes or sockets", format)} ${were(r.special)} left out.`);
  if (r.locked > 0) parts.push(`${lsnsFolder} was left out: it is locked.`);
  if (r.unusable > 0) parts.push(`${plural(r.unusable, "name", "names", format)} the file manager cannot show ${were(r.unusable)} left out; use SFTP for ${r.unusable === 1 ? "it" : "them"}.`);
  if (externalExtraction(r)) parts.push("This ZIP exceeds the extraction limits in Files. Download it with SFTP and extract it locally.");
  else if (r.bytes > 2 ** 30) parts.push("If any file exceeds 1 GiB, download the ZIP with SFTP and extract it locally.");
  return parts.join(" ");
}
